package nodesync

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LongPollMax bounds how long a node may hold a next request open.
const LongPollMax = 30 * time.Second

// Heartbeat is what a node says about itself.
type Heartbeat struct {
	Version       string `json:"version"`
	Bin           string `json:"bin,omitempty"`
	OS            string `json:"os,omitempty"`
	Arch          string `json:"arch,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	ScanRunning   bool   `json:"scan_running"`
	RulesRevision string `json:"rules_revision,omitempty"`
}

// Sync is what the face needs beyond the registry and the queue: the case
// operations. Nil leaves those routes unanswered with a reason.
type Sync interface {
	// Bundle writes the case as a tar.gz stream.
	Bundle(caseDir string, w http.ResponseWriter) error
	// Upload stores files the node wrote under the case.
	Upload(nodeID, caseDir string, r *http.Request) (files int, bytes int64, err error)
}

// RulesSource is the optional rule library: it serves a revision of the
// library as a tar.gz stream, or answers that the revision is unknown.
type RulesSource interface {
	Rules(revision string, w http.ResponseWriter) error
}

// Face is the node face: /node/api/..., authenticated by node token.
type Face struct {
	Registry *Registry
	Queue    *Queue
	// Locate maps an absolute case directory to the project that owns it;
	// false for anything that is not a case of a loaded project.
	Locate func(caseDir string) (projectID string, ok bool)
	// Sync supplies the case and rule operations.
	Sync Sync
	Logf func(string, ...any)
}

// FacePrefix is where the face is mounted.
const FacePrefix = "/node/api/"

// ServeHTTP authenticates the node and routes its request.
func (f *Face) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	node, ok := f.authenticate(r)
	if !ok {
		fail(w, http.StatusUnauthorized, "节点令牌无效", nil)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == FacePrefix+"heartbeat" {
		f.heartbeat(w, r, node)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == FacePrefix+"next" {
		f.next(w, r, node)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == FacePrefix+"case/ack" {
		f.ack(w, r, node)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == FacePrefix+"case":
		f.bundle(w, r, node)
	case r.Method == http.MethodPost && r.URL.Path == FacePrefix+"case/files":
		f.upload(w, r, node)
	case r.Method == http.MethodGet && r.URL.Path == FacePrefix+"rules":
		f.rules(w, r, node)
	default:
		fail(w, http.StatusNotFound, "节点面没有这个接口", nil)
	}
}

// authenticate resolves the bearer token to a deployed node.
func (f *Face) authenticate(r *http.Request) (*Node, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 8 || !strings.EqualFold(auth[:7], "bearer ") {
		return nil, false
	}
	return f.Registry.Lookup(strings.TrimSpace(auth[7:]))
}

func (f *Face) logf(format string, args ...any) {
	if f.Logf != nil {
		f.Logf(format, args...)
	}
}

// heartbeat records what the node reports and when.
func (f *Face) heartbeat(w http.ResponseWriter, r *http.Request, node *Node) {
	var hb Heartbeat
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&hb); err != nil {
		fail(w, http.StatusBadRequest, "心跳内容无法解析", err)
		return
	}
	err := f.Registry.Update(node.ID, func(n *Node) *Node {
		n.LastSeen, n.Version, n.Bin = time.Now(), hb.Version, hb.Bin
		n.OS, n.Arch, n.Workspace, n.ScanRunning = hb.OS, hb.Arch, hb.Workspace, hb.ScanRunning
		n.RulesRevision = hb.RulesRevision
		return n
	})
	if err != nil {
		fail(w, http.StatusInternalServerError, "心跳没有记下", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": node.ID, "server_time": time.Now().UTC()})
}

// next is the node's long poll for commands.
func (f *Face) next(w http.ResponseWriter, r *http.Request, node *Node) {
	wait := LongPollMax
	if v := strings.TrimSpace(r.URL.Query().Get("wait")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			fail(w, http.StatusBadRequest, "wait 无效：需要时间段，例如 25s", err)
			return
		}
		wait = min(d, LongPollMax)
	}
	cmd, ok := f.Queue.Next(r.Context(), node.ID, wait)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, cmd)
}

// ack takes the node's answer to a command.
func (f *Face) ack(w http.ResponseWriter, r *http.Request, node *Node) {
	var ack Ack
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&ack); err != nil {
		fail(w, http.StatusBadRequest, "回执无法解析", err)
		return
	}
	if err := f.Queue.Ack(node.ID, ack.CommandID, ack); err != nil {
		fail(w, http.StatusConflict, err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// caseDir validates the case a request names: an existing case directory of
// a loaded project, under that project's cases root.
func (f *Face) caseDir(w http.ResponseWriter, r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("case"))
	if raw == "" {
		fail(w, http.StatusBadRequest, "需要 case 参数：案例目录的绝对路径", nil)
		return "", false
	}
	if !filepath.IsAbs(raw) {
		fail(w, http.StatusBadRequest, "case 必须是绝对路径", nil)
		return "", false
	}
	if f.Locate == nil {
		fail(w, http.StatusServiceUnavailable, "这个实例不能定位案例", nil)
		return "", false
	}
	if _, ok := f.Locate(raw); !ok {
		fail(w, http.StatusNotFound, "不是这个实例的案例目录", nil)
		return "", false
	}
	return raw, true
}

func (f *Face) bundle(w http.ResponseWriter, r *http.Request, node *Node) {
	caseDir, ok := f.caseDir(w, r)
	if !ok {
		return
	}
	if f.Sync == nil {
		fail(w, http.StatusServiceUnavailable, "这个实例没有启用节点文件同步", nil)
		return
	}
	if err := f.Sync.Bundle(caseDir, w); err != nil {
		f.logf("node %s: 案例包 %s 失败：%v", node.ID, caseDir, err)
	}
}

func (f *Face) upload(w http.ResponseWriter, r *http.Request, node *Node) {
	caseDir, ok := f.caseDir(w, r)
	if !ok {
		return
	}
	if f.Sync == nil {
		fail(w, http.StatusServiceUnavailable, "这个实例没有启用节点文件同步", nil)
		return
	}
	// The body as a whole is bounded too, before it is parsed.
	r.Body = http.MaxBytesReader(w, r.Body, MaxFlushBytes+(64<<10))
	files, bytes, err := f.Sync.Upload(node.ID, caseDir, r)
	if err != nil {
		f.logf("node %s: 接收 %s 的文件：%d 个、%d 字节后中止：%v", node.ID, caseDir, files, bytes, err)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "上传超过一次的上限", nil)
			return
		}
		fail(w, statusCode(err), "上传被拒绝", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": files, "bytes": bytes})
}

func (f *Face) rules(w http.ResponseWriter, r *http.Request, node *Node) {
	revision := strings.TrimSpace(r.URL.Query().Get("revision"))
	if revision == "" {
		fail(w, http.StatusBadRequest, "需要 revision 参数", nil)
		return
	}
	src, ok := f.Sync.(RulesSource)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "这个实例没有启用节点规则同步", nil)
		return
	}
	if err := src.Rules(revision, w); err != nil {
		f.logf("node %s: 规则包 %s 失败：%v", node.ID, revision, err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fail answers an error. err's text is added only for a bad request: for
// the others the reason is already the operator-facing sentence, and the
// error may carry a path or a credential.
func fail(w http.ResponseWriter, status int, reason string, err error) {
	msg := reason
	if status == http.StatusBadRequest && err != nil {
		msg = reason + "：" + err.Error()
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

// ErrTooLarge says an upload went over a limit; the file is named.
var ErrTooLarge = errors.New("文件超过大小上限")

// parseLimit reads an integer header with a default.
func parseLimit(s string, def, max int64) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return def
	}
	return min(v, max)
}
