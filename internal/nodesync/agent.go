package nodesync

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrRefused is an answer the control plane refused, with its reason.
var ErrRefused = errors.New("控制面拒绝了请求")

// Client is the node's side of the node face.
type Client struct {
	// Base is the console's URL as this node reaches it.
	Base  string
	Token string
	HTTP  *http.Client
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	// A long poll is held open by design; only the connect has a short bound.
	return &http.Client{Timeout: 0, Transport: &http.Transport{
		ResponseHeaderTimeout: LongPollMax + time.Minute,
		IdleConnTimeout:       90 * time.Second,
	}}
}

// do sends one authenticated request and turns a refusal into ErrRefused
// with the control plane's reason.
func (c *Client) do(ctx context.Context, method, url string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		resp.Body.Close()
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(body))
		}
		if e.Error == "" {
			e.Error = resp.Status
		}
		return nil, fmt.Errorf("%w（%d）：%s", ErrRefused, resp.StatusCode, e.Error)
	}
	return resp, nil
}

func (c *Client) url(path string) string { return strings.TrimRight(c.Base, "/") + path }

// Heartbeat reports the node.
func (c *Client) Heartbeat(ctx context.Context, hb Heartbeat) error {
	body, _ := json.Marshal(hb)
	resp, err := c.do(ctx, http.MethodPost, c.url(FacePrefix+"heartbeat"), strings.NewReader(string(body)), "application/json")
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Next long-polls for a command. ok is false when none came in time.
func (c *Client) Next(ctx context.Context, wait time.Duration) (cmd Command, ok bool, err error) {
	resp, err := c.do(ctx, http.MethodGet, c.url(FacePrefix+"next?wait="+wait.String()), nil, "")
	if err != nil {
		return Command{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return Command{}, false, nil
	}
	err = json.NewDecoder(resp.Body).Decode(&cmd)
	return cmd, err == nil, err
}

// Ack answers a command.
func (c *Client) Ack(ctx context.Context, ack Ack) error {
	body, _ := json.Marshal(ack)
	resp, err := c.do(ctx, http.MethodPost, c.url(FacePrefix+"case/ack"), strings.NewReader(string(body)), "application/json")
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// FetchCase opens the case's archive. The caller closes the body.
func (c *Client) FetchCase(ctx context.Context, caseDir string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, c.url(FacePrefix+"case?case="+urlQuery(caseDir)), nil, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func urlQuery(s string) string { return url.QueryEscape(s) }

// UpFile is one file to send: its case-relative path and where it is.
type UpFile struct {
	Rel  string
	Path string
	Mode os.FileMode
}

// UploadResult is what the control plane took.
type UploadResult struct {
	Files int
	Bytes int64
	// Missing names paths a flush was asked for that the node does not have.
	Missing []string
}

// Upload sends files as one multipart body.
func (c *Client) Upload(ctx context.Context, caseDir string, files []UpFile) (UploadResult, error) {
	var out UploadResult
	if len(files) == 0 {
		return out, nil
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		var err error
		defer func() { pw.CloseWithError(err) }()
		for _, f := range files {
			var part io.Writer
			// The path goes in a header of its own: a multipart file name
			// is cut down to its last segment by the parser, which would put
			// raw/proof.txt at the case root and hide a path that escapes.
			if part, err = mw.CreatePart(map[string][]string{
				"Content-Disposition": {`form-data; name="file"; filename="file"`},
				"Content-Type":        {"application/octet-stream"},
				"X-Zrcin-Path":        {f.Rel},
				"X-Zrcin-Mode":        {fmt.Sprintf("%04o", f.Mode.Perm())},
			}); err != nil {
				return
			}
			var fh *os.File
			if fh, err = os.Open(f.Path); err != nil {
				return
			}
			_, err = io.Copy(part, fh)
			fh.Close()
			if err != nil {
				return
			}
		}
		err = mw.Close()
	}()
	resp, err := c.do(ctx, http.MethodPost, c.url(FacePrefix+"case/files?case="+urlQuery(caseDir)), pr, mw.FormDataContentType())
	if err != nil {
		pr.CloseWithError(err)
		return out, err
	}
	defer resp.Body.Close()
	var got struct {
		Files int   `json:"files"`
		Bytes int64 `json:"bytes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		return out, err
	}
	return UploadResult{Files: got.Files, Bytes: got.Bytes}, nil
}

// FetchRules opens a rule library revision's archive (rules.go serves it).
func (c *Client) FetchRules(ctx context.Context, revision string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, c.url(FacePrefix+"rules?revision="+urlQuery(revision)), nil, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Agent is what a node does with the commands it is given. It keeps no
// state of its own beyond what it last sent, so a restart costs one repeat
// upload and nothing else.
type Agent struct {
	Client *Client
	Logf   func(string, ...any)
	// RulesDir is this node's copy of the rule library: CmdRules brings it to
	// the revision the control plane names, swapping the directory.
	RulesDir string
	// Local maps a control-plane case root to where the same cases live on
	// this node. A node keeps the control plane's paths (the brief names
	// them, so they have to resolve), so the map is normally the identity;
	// a test on one machine maps the roots onto two directories. A case
	// under no mapped root is where the control plane says it is.
	Local map[string]string

	mu   sync.Mutex
	sent map[string]map[string]string // local case dir → path → digest last sent
}

func NewAgent(client *Client, logf func(string, ...any)) *Agent {
	return &Agent{Client: client, Logf: logf, sent: map[string]map[string]string{}}
}

// local is where a case the control plane named lives on this node.
func (a *Agent) local(caseDir string) string {
	for root, to := range a.Local {
		if rel, err := filepath.Rel(root, caseDir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "." {
			return filepath.Join(to, rel)
		}
	}
	return caseDir
}

func (a *Agent) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

// Handle does one command and returns the answer to send.
func (a *Agent) Handle(ctx context.Context, cmd Command) Ack {
	ack := Ack{CommandID: cmd.ID}
	var err error
	switch cmd.Kind {
	case CmdPrepare:
		var files int
		files, err = a.prepare(ctx, cmd.Case)
		ack.Files = files
	case CmdFlush:
		var up UploadResult
		up, err = a.flush(ctx, cmd.Case, cmd.Paths)
		ack.Files, ack.Bytes, ack.Missing = up.Files, up.Bytes, up.Missing
	case CmdRules:
		ack.Files, err = a.applyRules(ctx, cmd.Revision)
	default:
		err = fmt.Errorf("不认识的命令 %q", cmd.Kind)
	}
	if err != nil {
		ack.OK, ack.Error = false, err.Error()
	} else {
		ack.OK = true
	}
	return ack
}

// prepare brings the case to this node: the archive is overlaid on the case
// directory, which is created if this is its first run here.
func (a *Agent) prepare(ctx context.Context, caseDir string) (int, error) {
	body, err := a.Client.FetchCase(ctx, caseDir)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	local := a.local(caseDir)
	files, err := Extract(local, body)
	if err != nil {
		return files, fmt.Errorf("解压案例包：%w", err)
	}
	// What came down is the control plane's copy: count it as sent, so a
	// flush does not send it straight back.
	a.mu.Lock()
	if a.sent[local] == nil {
		a.sent[local] = map[string]string{}
	}
	a.mu.Unlock()
	return files, nil
}

// flush sends what changed under the case since last time: only the paths a
// node may write, and only those asked for when the command names any.
func (a *Agent) flush(ctx context.Context, caseDir string, only []string) (UploadResult, error) {
	var out UploadResult
	want := map[string]bool{}
	for _, p := range only {
		want[p] = true
	}
	type candidate struct {
		file UpFile
		sum  string
	}
	var send []candidate
	var missing []string
	// The filter is decided once: the set is consumed as matches are found,
	// which must not turn a named flush into a full one.
	named := len(want) > 0
	local := a.local(caseDir)
	err := filepath.WalkDir(local, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, rerr := CaseRel(local, p)
		if rerr != nil || DirectionOf(rel) != Up {
			return nil
		}
		if named && !want[rel] {
			return nil
		}
		delete(want, rel)
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if info.Size() > MaxFileBytes {
			return fmt.Errorf("%w：%s 超过单个文件 %d MiB 的上限", ErrTooLarge, rel, MaxFileBytes>>20)
		}
		sum, err := fileDigest(p)
		if err != nil {
			return err
		}
		a.mu.Lock()
		last := a.sent[local][rel]
		a.mu.Unlock()
		if last == sum {
			return nil
		}
		send = append(send, candidate{UpFile{Rel: rel, Path: p, Mode: info.Mode().Perm()}, sum})
		return nil
	})
	if err != nil {
		return out, err
	}
	for rel := range want {
		missing = append(missing, rel)
	}
	files := make([]UpFile, len(send))
	for i, c := range send {
		files[i] = c.file
	}
	up, err := a.Client.Upload(ctx, caseDir, files)
	if err != nil {
		return out, err
	}
	up.Missing = missing
	a.mu.Lock()
	if a.sent[local] == nil {
		a.sent[local] = map[string]string{}
	}
	for _, c := range send {
		a.sent[local][c.file.Rel] = c.sum
	}
	a.mu.Unlock()
	a.logf("flush %s: %d 个文件，%d 字节", caseDir, up.Files, up.Bytes)
	return up, nil
}

// Extract overlays a tar.gz archive onto dir. Only regular files with
// case-relative paths are taken; a path that would leave dir, or an entry
// that is not a regular file, fails the whole extraction.
func Extract(dir string, r io.Reader) (int, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return files, err
		}
		if hdr.Typeflag != tar.TypeReg {
			return files, fmt.Errorf("压缩包里的 %s 不是普通文件", hdr.Name)
		}
		if err := ValidateRel(hdr.Name); err != nil {
			return files, fmt.Errorf("压缩包里的路径 %q 不可用：%w", hdr.Name, err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, filepath.FromSlash(hdr.Name))), 0o755); err != nil {
			return files, err
		}
		mode := os.FileMode(hdr.Mode).Perm()
		if mode == 0 {
			mode = 0o644
		}
		n, err := storeFile(dir, hdr.Name, mode, tr)
		if err != nil {
			return files, err
		}
		_ = n
		files++
	}
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
