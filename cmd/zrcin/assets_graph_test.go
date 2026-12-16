package main

// The instance-level identity graph at boot (docs/assets.md「全局资产图与项目
// 挂接」): the file is created beside the projects, attach wires it into every
// project's mirror service and runs the membership link, fact writes double-
// write into it, deleting a project clears only its rows, and a blocked graph
// path degrades to nil without touching the project libraries.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// assetsGraphHubFixture is assetsHubFixture with the instance graph opened on
// the same temp root the projects live under — the boot shape of a real data
// directory.
func assetsGraphHubFixture(t *testing.T) (*hub, *project.Project) {
	t.Helper()
	root := t.TempDir()
	m, err := project.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := newBootHub(ctx, m)
	h.globalAssets = openGlobalAssets(root)
	if h.globalAssets == nil {
		t.Fatal("the graph must open on a clean data dir")
	}
	k := h.attach(p)
	if k == nil || k.assets == nil || k.assets.Global == nil {
		t.Fatal("attach must wire the instance graph into the project's mirror service")
	}
	t.Cleanup(func() {
		waitAssetBackfill(k, 5*time.Second)
		_ = k.assets.Store.Close()
		_ = h.globalAssets.Store.Close()
		_ = p.Store.Close()
	})
	return h, p
}

// 启动即建图：graph.db 落在数据目录的 assets/ 下，attach 的启动流程把项目
// 成员链接进图并写标记；事实写入双写，图里的成员归属本项目。
func TestAttachCreatesTheInstanceGraphAndLinksMembers(t *testing.T) {
	h, p := assetsGraphHubFixture(t)
	if _, err := os.Stat(filepath.Join(filepath.Dir(p.Dir), "assets", "graph.db")); err != nil {
		t.Fatalf("graph file missing beside the projects: %v", err)
	}
	k := h.kit(p.ID)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if assetsmirror.GlobalLinked(k.assets) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("attach did not link the fresh project into the graph (no marker)")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := p.Store.AddFact(model2Fact("host", "graph.example.com")); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for {
		members, err := k.assets.Global.MemberAssets(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(members) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fact write was not mirrored into the identity graph")
		}
		time.Sleep(10 * time.Millisecond)
	}
	members, err := k.assets.Global.MemberAssets(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if members[0].Via != "fact" {
		t.Fatalf("graph membership via = %q, want fact", members[0].Via)
	}
}

// 删项目清行：该项目的成员与来源行从图里清掉，身份行留着——其他项目可能还
// 共享它，图里的 id 不动。完整 hub 夹具（createOptionsHub）：删除流程会走到
// 漏洞库的 orphan 标记，newBootHub 没有那件东西。
func TestDeleteProjectClearsItsGraphRows(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	p, err := mgr.Create("doomed", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h.globalAssets = openGlobalAssets(filepath.Dir(p.Dir))
	if h.globalAssets == nil {
		t.Fatal("the graph must open on a clean data dir")
	}
	t.Cleanup(func() { _ = h.globalAssets.Store.Close() })
	k := h.attach(p)
	if k == nil || k.assets == nil || k.assets.Global == nil {
		t.Fatal("attach must wire the instance graph into the project's mirror service")
	}
	t.Cleanup(k.cancel)
	if _, err := p.Store.AddFact(model2Fact("host", "doomed.example.com")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		members, err := k.assets.Global.MemberAssets(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(members) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fact never reached the identity graph")
		}
		time.Sleep(10 * time.Millisecond)
	}
	roots, err := h.globalAssets.Store.Roots()
	if err != nil || len(roots) == 0 {
		t.Fatalf("graph roots before delete = %+v, %v", roots, err)
	}
	rowID := roots[0].ID

	rec := httptest.NewRecorder()
	h.deleteProject(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+p.ID+"?confirm="+p.ID, nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	members, err := h.globalAssets.Store.MemberAssets(p.ID)
	if err != nil || len(members) != 0 {
		t.Fatalf("graph members after delete = %+v, %v; want this project's rows gone", members, err)
	}
	kept := false
	rows, _ := h.globalAssets.Store.Roots()
	for _, r := range rows {
		if r.ID == rowID {
			kept = true
		}
	}
	if !kept {
		t.Fatal("the identity row did not survive the project delete")
	}
}

// 图打不开（路径被占、磁盘故障）只降级为 nil：项目库照常镜像，接口少一个
// 字段，启动不失败。
func TestGraphOpenFailureDegradesToNil(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "assets")
	if err := os.WriteFile(blocked, []byte("a file, not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if svc := openGlobalAssets(dir); svc != nil {
		_ = svc.Store.Close()
		t.Fatal("a blocked graph path must degrade to nil")
	}
}
