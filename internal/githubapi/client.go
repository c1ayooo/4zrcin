// GitHub's REST API client used by the rule source. It carries the token, an
// optional dedicated proxy, Retry-After backoff, and a redirect rule that
// keeps the token off the download host.
//
// The request shape follows 4zreco's GitHub client (internal/vulnintel/poc.go,
// AGPL-3.0, same author); the redirect handling is new here.
package githubapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBase is GitHub's public API root. Callers may override Base for a
	// test server.
	DefaultBase = "https://api.github.com"
	// MaxDownloadBytes bounds one tarball read. The public templates tree is
	// about ten thousand small files; 128 MiB leaves ample room while keeping a
	// wrong URL from filling memory.
	MaxDownloadBytes = 128 << 20
	maxRedirects     = 10
	// RateLimitWaitCap is the longest Retry-After the client will sit through.
	// A longer one is reported to the caller instead of stalling a background
	// job for an hour.
	RateLimitWaitCap = 60 * time.Second
)

// Config is one client's credentials and egress. Base is normally empty (the
// public API); tests point it at a local server.
type Config struct {
	Base  string
	Token string
	Proxy string
}

// Client talks to the GitHub REST API. Base is overridable for tests.
type Client struct {
	Base  string
	HTTP  *http.Client
	Token string
	// Sleep is the rate-limit wait seam. Nil waits on ctx; tests replace it to
	// keep a backoff test fast.
	Sleep func(context.Context, time.Duration) error
	// waits records the Retry-After waits this client performed, so the caller
	// can report that the rate limit was hit instead of hiding it.
	waits []time.Duration
}

// New builds the client. An empty proxy means the process environment's proxy
// settings (Go's default), else direct.
func New(cfg Config) (*Client, error) {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if p := strings.TrimSpace(cfg.Proxy); p != "" {
		u, err := url.Parse(p)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("GitHub 代理不是合法地址：%q", p)
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("GitHub 代理的协议必须是 http、https 或 socks5：%q", p)
		}
		transport.Proxy = http.ProxyURL(u)
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.Base), "/")
	if base == "" {
		base = DefaultBase
	}
	c := &Client{Base: base, Token: strings.TrimSpace(cfg.Token), Sleep: sleepContext}
	c.HTTP = &http.Client{Timeout: 90 * time.Second, Transport: transport}
	c.HTTP.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("GitHub 重定向次数过多")
		}
		if len(via) > 0 {
			prev := via[len(via)-1]
			if req.URL.Host != prev.URL.Host || req.URL.Scheme != prev.URL.Scheme {
				// The tarball endpoint answers with a codeload URL; the token
				// authenticates api.github.com, not the download host.
				req.Header.Del("Authorization")
			}
		}
		return nil
	}
	return c, nil
}

// LatestCommit returns the newest commit of a branch or tag. The commits
// endpoint resolves both; the tarball endpoint then takes the immutable SHA.
func (c *Client) LatestCommit(ctx context.Context, repo, ref string) (string, error) {
	raw := fmt.Sprintf("%s/repos/%s/commits?sha=%s&per_page=1", c.base(), repo, url.QueryEscape(ref))
	resp, err := c.Get(ctx, raw)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var rows []struct {
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rows); err != nil {
		return "", fmt.Errorf("GitHub 提交列表无法解析：%w", err)
	}
	if len(rows) == 0 || strings.TrimSpace(rows[0].SHA) == "" {
		return "", fmt.Errorf("分支或标签 %s 不存在", ref)
	}
	return strings.TrimSpace(rows[0].SHA), nil
}

// Tarball downloads the repository tree at one commit.
func (c *Client) Tarball(ctx context.Context, repo, commit string) ([]byte, error) {
	raw := fmt.Sprintf("%s/repos/%s/tarball/%s", c.base(), repo, url.PathEscape(commit))
	resp, err := c.Get(ctx, raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxDownloadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub 下载内容失败：%w", err)
	}
	if len(data) > MaxDownloadBytes {
		return nil, fmt.Errorf("GitHub 下载超过 %d MiB 上限", MaxDownloadBytes>>20)
	}
	return data, nil
}

// RateLimitNote says whether the request had to wait out a rate limit.
func (c *Client) RateLimitNote() string {
	if len(c.waits) == 0 {
		return ""
	}
	var total time.Duration
	for _, wait := range c.waits {
		total += wait
	}
	return fmt.Sprintf("GitHub 限速，按 Retry-After 等待 %d 秒后重试", int(total.Seconds()))
}

func (c *Client) base() string {
	base := strings.TrimRight(strings.TrimSpace(c.Base), "/")
	if base == "" {
		return DefaultBase
	}
	return base
}

// Get performs one GET with the token and maps GitHub's answers to the
// operator-facing failures the console shows. A rate limit with a short
// Retry-After is waited out once and recorded; a long one is reported.
func (c *Client) Get(ctx context.Context, raw string) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "4zrcin-githubapi")
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("访问 GitHub 失败：%w", err)
		}
		switch resp.StatusCode {
		case http.StatusOK:
			return resp, nil
		case http.StatusUnauthorized:
			resp.Body.Close()
			return nil, errors.New("GitHub 令牌无效或已过期（HTTP 401）")
		case http.StatusNotFound:
			resp.Body.Close()
			return nil, errors.New("仓库或分支不存在，或私有仓需要令牌（HTTP 404）")
		case http.StatusTooManyRequests, http.StatusForbidden:
			wait, limited := retryAfter(resp)
			if resp.StatusCode == http.StatusForbidden && !limited {
				body := readSmall(resp.Body)
				resp.Body.Close()
				return nil, fmt.Errorf("GitHub 拒绝访问（HTTP 403）：%s", body)
			}
			resp.Body.Close()
			if attempt == 0 && wait <= RateLimitWaitCap {
				if wait < 0 {
					wait = 0
				}
				sleep := c.Sleep
				if sleep == nil {
					sleep = sleepContext
				}
				if err := sleep(ctx, wait); err != nil {
					return nil, err
				}
				c.waits = append(c.waits, wait)
				continue
			}
			return nil, fmt.Errorf("GitHub 限速：请 %d 秒后重试", int(wait.Seconds()))
		default:
			body := readSmall(resp.Body)
			resp.Body.Close()
			return nil, fmt.Errorf("GitHub 返回 HTTP %d：%s", resp.StatusCode, body)
		}
	}
}

// retryAfter reads GitHub's wait hint: Retry-After (seconds or HTTP date),
// else the rate-limit reset timestamp. The bool says the response really was
// a rate limit, not a plain 403.
func retryAfter(resp *http.Response) (time.Duration, bool) {
	if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
			return time.Duration(secs) * time.Second, true
		}
		if at, err := http.ParseTime(raw); err == nil {
			if wait := time.Until(at); wait > 0 {
				return wait, true
			}
			return 0, true
		}
	}
	if raw := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); raw != "" {
		if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if wait := time.Until(time.Unix(secs, 0)); wait > 0 {
				return wait, true
			}
			return 0, true
		}
	}
	return 0, false
}

func readSmall(r io.Reader) string {
	data, _ := io.ReadAll(io.LimitReader(r, 512))
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "（无正文）"
	}
	return text
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
