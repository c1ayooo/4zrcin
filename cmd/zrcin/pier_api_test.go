package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/nodesync"
	"github.com/c1ayooo/4zrcin/internal/pierdeploy"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func pierCall(t *testing.T, h *hub, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.servePier(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

// The pier routes say why they are unavailable instead of answering 404 or
// pretending an empty registry.
func TestPierIsUnavailableWithoutAManager(t *testing.T) {
	h := &hub{pierErr: "部署记录损坏"}
	rec, out := pierCall(t, h, http.MethodGet, "/api/pier/nodes", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(out["error"].(string), "部署记录损坏") {
		t.Fatalf("unavailable pier = %d %v", rec.Code, out)
	}
}

// The node list is the deployment record joined with what the node reports
// by heartbeat: online is recent heartbeat, project comes from the record.
func TestPierNodeListJoinsRecordAndHeartbeat(t *testing.T) {
	data := t.TempDir()
	reg, _ := nodesync.OpenRegistry("")
	node, _, err := reg.Issue("lab", "203.0.113.5")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Update(node.ID, func(n *nodesync.Node) *nodesync.Node {
		n.LastSeen, n.Version, n.ScanRunning = time.Now(), "dev", true
		n.OS, n.Arch, n.RulesRevision = "linux", "amd64", "abcdef1234567890"
		return n
	}); err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{DataDir: data}, nodes: reg}
	pm, err := newPierManager(h)
	if err != nil {
		t.Fatal(err)
	}
	h.pier = pm
	if err := pm.store.PutNode(pierdeploy.NodeRecord{ID: node.ID, Name: "lab", Host: "203.0.113.5", Service: "zrcin-node-" + node.ID[:8], Dir: "/opt/4zpier/node-" + node.ID[:8], Project: "p1"}); err != nil {
		t.Fatal(err)
	}
	rec, out := pierCall(t, h, http.MethodGet, "/api/pier/nodes", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %v", rec.Code, out)
	}
	nodes, _ := out["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %v", out["nodes"])
	}
	item := nodes[0].(map[string]any)
	if item["online"] != true || item["scan_running"] != true || item["scan_node"] != "scan_"+node.ID ||
		item["project"] != "p1" || item["rules_revision"] != "abcdef1234567890" || item["service"] != "zrcin-node-"+node.ID[:8] {
		t.Fatalf("item = %v", item)
	}
	// An old heartbeat reads as offline.
	if err := reg.Update(node.ID, func(n *nodesync.Node) *nodesync.Node {
		n.LastSeen = time.Now().Add(-5 * time.Minute)
		return n
	}); err != nil {
		t.Fatal(err)
	}
	if _, out := pierCall(t, h, http.MethodGet, "/api/pier/nodes", ""); out["nodes"].([]any)[0].(map[string]any)["online"] != false {
		t.Fatalf("old heartbeat should be offline: %v", out)
	}
	rec, _ = pierCall(t, h, http.MethodGet, "/api/pier/unknown", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown route = %d", rec.Code)
	}
}

// Bad deploy requests are refused by name before anything touches a host.
func TestPierDeployRefusesRequestsItCannotRun(t *testing.T) {
	data := t.TempDir()
	reg, _ := nodesync.OpenRegistry("")
	h := &hub{cfg: hubConfig{DataDir: data, APIBase: "http://127.0.0.1:18095"}, nodes: reg}
	pm, err := newPierManager(h)
	if err != nil {
		t.Fatal(err)
	}
	h.pier = pm
	for name, tc := range map[string]struct {
		path string
		body string
		want string
	}{
		"没有主机":     {"/api/pier/deploy-node", `{"name":"lab","relay":{"mode":"none"}}`, "主机地址与用户必填"},
		"没有用户":     {"/api/pier/deploy-node", `{"name":"lab","host":{"addr":"203.0.113.5"},"relay":{"mode":"none"}}`, "主机地址与用户必填"},
		"重发不存在的节点": {"/api/pier/nodes/nope/redeploy", `{"host":{"addr":"203.0.113.5","user":"root"}}`, "没有部署记录"},
		"宿主不在线":    {"/api/pier/deploy-node", `{"name":"lab","host":{"addr":"203.0.113.5","user":"root"},"relay":{"mode":"none"}}`, "宿主不在线"},
	} {
		rec, out := pierCall(t, h, http.MethodPost, tc.path, tc.body)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s：status = %d %v", name, rec.Code, out)
			continue
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, tc.want) {
			t.Errorf("%s：error = %q，想要包含 %q", name, msg, tc.want)
		}
	}
	rec, _ := pierCall(t, h, http.MethodGet, "/api/pier/deploy-node", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET deploy-node = %d", rec.Code)
	}
}

// Binding puts the node into the project allowlist and makes it the default
// only when the project has none; a later node is appended without replacing
// the default.
func TestPierBindingAddsNodeAndKeepsAnExistingDefault(t *testing.T) {
	mgr, err := project.Open(filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("demo", "")
	if err != nil {
		t.Fatal(err)
	}
	pm := &pierManager{h: &hub{cfg: hubConfig{DataDir: t.TempDir()}, mgr: mgr}}
	if err := pm.bindProject(p.ID, "scan_a"); err != nil {
		t.Fatal(err)
	}
	nodes, def := p.NodeBinding()
	if len(nodes) != 1 || nodes[0] != "scan_a" || def != "scan_a" {
		t.Fatalf("binding = %v default %q", nodes, def)
	}
	if err := pm.bindProject(p.ID, "scan_b"); err != nil {
		t.Fatal(err)
	}
	nodes, def = p.NodeBinding()
	if len(nodes) != 2 || nodes[1] != "scan_b" || def != "scan_a" {
		t.Fatalf("second binding = %v default %q", nodes, def)
	}
	if err := pm.bindProject("no-such-project", "scan_c"); err == nil {
		t.Fatal("binding to a missing project should fail")
	}
}
