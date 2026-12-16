package nodesync

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/rules"
)

// 复现：控制面的规则库改动后，节点要能拿到同一版本的内容，整库换上新版本、旧版本
// 不留残余；控制面只给当前版本的内容，别的版本拒绝。
func TestRulesArriveOnANodeAndSwapTheWholeLibrary(t *testing.T) {
	l := newLoop(t)
	cpLib := filepath.Join(t.TempDir(), "cp-rules")
	nodeLib := filepath.Join(t.TempDir(), "node-rules")
	l.face.Sync = &CaseSync{RulesDir: cpLib}
	l.agent.RulesDir = nodeLib
	store := rules.New(cpLib)
	if _, err := store.Put("fingers/http/a.yaml", "- name: a\n  rule:\n    - regexps:\n        body:\n          - a-marker\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put("pocs/p-1.yaml", "id: p-1\ninfo:\n  name: p1\n  severity: info\n", ""); err != nil {
		t.Fatal(err)
	}
	rev, err := store.Revision()
	if err != nil {
		t.Fatal(err)
	}
	// The node's own report directory is not part of what it is sent.
	put(t, filepath.Join(cpLib, ".node/state.json"), `{"node":"cp"}`)
	// A stale file on the node goes away with the swap.
	put(t, filepath.Join(nodeLib, "fingers/old.yaml"), "stale")

	l.startNode()
	if err := l.coord.PushRules(context.Background(), l.nodeID, rev); err != nil {
		t.Fatalf("下发规则：%v", err)
	}
	if got := RulesRevision(nodeLib); got != rev {
		t.Fatalf("节点规则库版本 = %q，想要 %q", got, rev)
	}
	if _, ok := read(t, filepath.Join(nodeLib, "fingers/http/a.yaml")); !ok {
		t.Error("节点上缺少指纹 a")
	}
	if _, ok := read(t, filepath.Join(nodeLib, "pocs/p-1.yaml")); !ok {
		t.Error("节点上缺少 POC p-1")
	}
	if _, ok := read(t, filepath.Join(nodeLib, "fingers/old.yaml")); ok {
		t.Error("换库后旧文件还在")
	}
	if _, ok := read(t, filepath.Join(nodeLib, ".node/state.json")); ok {
		t.Error("控制面的节点报告不该下发")
	}

	// The same revision again is a no-op: the node answers without fetching.
	if err := l.coord.PushRules(context.Background(), l.nodeID, rev); err != nil {
		t.Fatalf("同版本再推应当无事：%v", err)
	}

	// A revision the library is not at is refused; the node keeps its library.
	if err := l.coord.PushRules(context.Background(), l.nodeID, "0000000000000000"); !errors.Is(err, ErrNodeFailed) || !strings.Contains(err.Error(), "没有这个版本") {
		t.Fatalf("不存在的版本应当被拒绝：%v", err)
	}
	if got := RulesRevision(nodeLib); got != rev {
		t.Fatalf("被拒之后节点的规则库变了：%q", got)
	}

	// A second revision replaces the first.
	if _, err := store.Put("fingers/http/b.yaml", "- name: b\n  rule:\n    - regexps:\n        body:\n          - b-marker\n", ""); err != nil {
		t.Fatal(err)
	}
	rev2, _ := store.Revision()
	if err := l.coord.PushRules(context.Background(), l.nodeID, rev2); err != nil {
		t.Fatal(err)
	}
	if RulesRevision(nodeLib) != rev2 {
		t.Fatalf("节点规则库版本 = %q", RulesRevision(nodeLib))
	}

	// No rules dir configured: the face says so instead of serving.
	l.face.Sync = &CaseSync{}
	_, token, _ := l.reg.Issue("lab", "")
	client := &Client{Base: l.server.URL, Token: token, HTTP: l.server.Client()}
	if _, err := client.FetchRules(context.Background(), rev2); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "503") {
		t.Fatalf("没配置规则目录应当 503：%v", err)
	}
}

// 复现：规则包的版本若与要求的版本不符（内容与标记对不上），节点不能用它换掉现有
// 规则库；旧库要原样保留。
func TestNodeRefusesARulesArchiveAtAnotherRevision(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("- name: x\n")
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "fingers/x.yaml", Mode: 0o644, Size: int64(len(body))})
	tw.Write(body)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: rules.RevisionFile, Mode: 0o644, Size: 4})
	tw.Write([]byte("old\n"))
	tw.Close()
	gz.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(buf.Bytes())
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "rules")
	put(t, filepath.Join(dir, "fingers/keep.yaml"), "- name: keep\n")
	put(t, filepath.Join(dir, rules.RevisionFile), "keep-rev\n")
	agent := NewAgent(&Client{Base: srv.URL, Token: "t", HTTP: srv.Client()}, t.Logf)
	agent.RulesDir = dir
	if _, err := agent.applyRules(context.Background(), "want-rev"); err == nil || !strings.Contains(err.Error(), "要的是") {
		t.Fatalf("版本不符应当拒绝：%v", err)
	}
	if got, _ := read(t, filepath.Join(dir, "fingers/keep.yaml")); got == "" {
		t.Error("旧规则库被动了")
	}
	if _, ok := read(t, filepath.Join(dir, "fingers/x.yaml")); ok {
		t.Error("不符的包被换上了")
	}
}
