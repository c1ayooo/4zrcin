// 发布信标的 4zrcin 适配层：版本来源、GitHub release 读取、产物下载校验。
// 通用的版本比较和缓存逻辑在 4zherald；这里不做停机、替换或重启。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zherald"
	"github.com/c1ayooo/4zops/github"
)

const (
	heraldRepo           = "c1ayooo/4zrcin"
	maxReleaseAssetBytes = 512 << 20
)

var (
	buildCommit = ""
	buildTime   = ""
	buildDirty  = false
)

func currentVersion() herald.Version {
	return herald.Version{Tag: buildVersion, Commit: buildCommit, BuildTime: buildTime, Dirty: buildDirty}
}

type githubReleaseSource struct {
	client *github.Client
	repo   string
}

func newGitHubReleaseSource(repo string, token string) (*githubReleaseSource, error) {
	client, err := github.New(github.Config{Token: token})
	if err != nil {
		return nil, err
	}
	return &githubReleaseSource{client: client, repo: repo}, nil
}

type releaseRow struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

func (s *githubReleaseSource) Latest(ctx context.Context) (herald.Release, error) {
	url := strings.TrimRight(s.client.Base, "/") + "/repos/" + s.repo + "/releases/latest"
	resp, err := s.client.Get(ctx, url)
	if err != nil {
		return herald.Release{}, err
	}
	defer resp.Body.Close()
	var row releaseRow
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&row); err != nil {
		return herald.Release{}, fmt.Errorf("GitHub 最新发布无法解析：%w", err)
	}
	out := herald.Release{
		Tag:         strings.TrimSpace(row.TagName),
		URL:         strings.TrimSpace(row.HTMLURL),
		Notes:       row.Body,
		PublishedAt: row.PublishedAt,
	}
	for _, a := range row.Assets {
		if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.BrowserDownloadURL) == "" {
			continue
		}
		out.Assets = append(out.Assets, herald.Asset{Name: a.Name, URL: a.BrowserDownloadURL, Size: a.Size})
	}
	return out, nil
}

// Release assets are upstream data, never trusted URLs. Only GitHub's hosts and
// the configured API base (for isolated tests/enterprise deployments) are fetched.
func (s *githubReleaseSource) safeURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("发布产物地址不合法：%q", raw)
	}
	base, _ := url.Parse(s.client.Base)
	allowed := map[string]bool{}
	if base != nil && base.Host != "" {
		allowed[strings.ToLower(base.Hostname())] = true
	}
	for _, host := range []string{"api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"} {
		allowed[host] = true
	}
	if !allowed[strings.ToLower(u.Hostname())] {
		return "", fmt.Errorf("发布产物地址不在允许主机内：%s", u.Hostname())
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && base != nil && strings.EqualFold(u.Hostname(), base.Hostname())) {
		return "", fmt.Errorf("发布产物必须使用 HTTPS：%s", u.Scheme)
	}
	return u.String(), nil
}

func (s *githubReleaseSource) fetch(ctx context.Context, rawURL string) ([]byte, error) {
	safe, err := s.safeURL(rawURL)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Get(ctx, safe)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseAssetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取发布产物失败：%w", err)
	}
	if len(data) > maxReleaseAssetBytes {
		return nil, fmt.Errorf("发布产物超过 %d MiB 上限", maxReleaseAssetBytes>>20)
	}
	return data, nil
}

type updateService struct {
	dataDir string
	source  *githubReleaseSource
	checker *herald.Checker
	initErr error

	mu   sync.Mutex
	last herald.Status
}

func newUpdateService(dataDir string) *updateService {
	src, err := newGitHubReleaseSource(heraldRepo, os.Getenv("GITHUB_TOKEN"))
	s := &updateService{dataDir: dataDir, source: src, initErr: err}
	if err == nil {
		s.checker = herald.NewChecker(src, 30*time.Minute)
	}
	return s
}

func (s *updateService) Check(ctx context.Context, refresh bool) (herald.Status, error) {
	if s == nil || s.checker == nil {
		reason := "发布信标未初始化"
		if s != nil && s.initErr != nil {
			reason = s.initErr.Error()
		}
		st := herald.Status{State: herald.StateCheckFailed, Current: currentVersion(), Reason: reason, CheckedAt: time.Now()}
		return st, errors.New(reason)
	}
	var (
		st  herald.Status
		err error
	)
	if refresh {
		st, err = s.checker.Refresh(ctx, currentVersion())
	} else {
		st, err = s.checker.Check(ctx, currentVersion())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last.Prepared != "" && s.last.Latest.Tag == st.Latest.Tag {
		st.Prepared = s.last.Prepared
		st.Verified = s.last.Verified
	} else if s.last.Latest.Tag != "" && s.last.Latest.Tag != st.Latest.Tag {
		st.Prepared = ""
		st.Verified = false
	}
	s.last = st
	return st, err
}

func (s *updateService) Prepare(ctx context.Context) (herald.Status, error) {
	if s == nil || s.source == nil || s.checker == nil {
		return herald.Status{State: herald.StateCheckFailed, Current: currentVersion(), Reason: "发布信标未初始化"}, errors.New("发布信标未初始化")
	}
	st, err := s.Check(ctx, false)
	if err != nil {
		return st, err
	}
	if !st.UpdateAvailable {
		return st, nil
	}
	asset, ok := herald.PickAsset(st.Latest, runtime.GOOS, runtime.GOARCH)
	if !ok {
		err := fmt.Errorf("最新发布没有匹配 %s/%s 的产物", runtime.GOOS, runtime.GOARCH)
		st.State, st.Reason = herald.StateCheckFailed, err.Error()
		return st, err
	}
	want := ""
	for _, candidate := range st.Latest.Assets {
		if strings.EqualFold(candidate.Name, "SHA256SUMS") {
			sums, err := s.source.fetch(ctx, candidate.URL)
			if err != nil {
				return st, err
			}
			want = herald.ParseChecksums(sums)[asset.Name]
			break
		}
	}
	if want == "" {
		want = asset.SHA256
	}
	if want == "" {
		err := fmt.Errorf("发布清单没有 %s 的 SHA-256", asset.Name)
		st.State, st.Reason = herald.StateCheckFailed, err.Error()
		return st, err
	}
	data, err := s.source.fetch(ctx, asset.URL)
	if err != nil {
		return st, err
	}
	if !herald.VerifySHA256(data, want) {
		err := fmt.Errorf("发布产物 SHA-256 不匹配：%s", asset.Name)
		st.State, st.Reason = herald.StateCheckFailed, err.Error()
		return st, err
	}

	// Asset names are upstream data: strip both separator styles and keep only
	// the final component before touching the staging directory.
	assetName := filepath.Base(strings.ReplaceAll(asset.Name, "\\", "/"))
	if assetName == "" || assetName == "." || assetName == ".." || strings.ContainsAny(assetName, `/\`) {
		err := fmt.Errorf("发布产物名称不合法：%q", asset.Name)
		st.State, st.Reason = herald.StateCheckFailed, err.Error()
		return st, err
	}
	dir := filepath.Join(s.dataDir, "update", "staging")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return st, err
	}
	tmp, err := os.CreateTemp(dir, ".herald-*")
	if err != nil {
		return st, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return st, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return st, err
	}
	if err := tmp.Close(); err != nil {
		return st, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return st, err
	}
	path := filepath.Join(absDir, assetName)
	if filepath.Dir(path) != absDir {
		err := fmt.Errorf("发布产物名称越界：%q", asset.Name)
		st.State, st.Reason = herald.StateCheckFailed, err.Error()
		return st, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return st, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return st, err
	}

	st.Prepared = path
	st.Verified = true
	s.mu.Lock()
	s.last = st
	s.mu.Unlock()
	return st, nil
}

// serveUpdateCheck is GET /api/update/check: the release beacon's view. A
// failed fresh check with a cached release is still a useful projection: the
// UI shows the raw reason plus the stale tag, never invents "no update".
func (h *hub) serveUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	st, err := h.herald.Check(r.Context(), r.URL.Query().Get("refresh") == "1")
	if err != nil && st.Latest.Tag == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": st.Reason})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// serveUpdatePrepare is POST /api/update/prepare: download and verify the
// prepared artifact. It never replaces the running binary.
func (h *hub) serveUpdatePrepare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	st, err := h.herald.Prepare(r.Context())
	if err != nil && st.Latest.Tag == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": st.Reason})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
