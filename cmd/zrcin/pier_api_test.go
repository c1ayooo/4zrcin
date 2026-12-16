package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zpier/pier/tunnel"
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

// 复现：隧道接口把中继凭据原样给出去操作员就能看到口令；auth 必须打码，
// 发布端口的可达状态原样上报，引擎没在跑时如实说 alive=false。
func TestPierTunnelMasksAuthAndReportsForwards(t *testing.T) {
	data := t.TempDir()
	h := &hub{cfg: hubConfig{DataDir: data}}
	pm, err := newPierManager(h)
	if err != nil {
		t.Fatal(err)
	}
	h.pier = pm
	if err := pm.store.PutRelay(pierdeploy.RelayRecord{
		Addr: "203.0.113.5:18443", Auth: "pier:secret-pw",
		HubPort: 28095, ConsolePort: 28096, PublishAddr: "127.0.0.1", JoinHost: "127.0.0.1",
	}); err != nil {
		t.Fatal(err)
	}
	// 生产路径里 m.relay 在 newPierManager 时从记录装入、发布时更新；测试直接给同值。
	cp := pierdeploy.RelayRecord{
		Addr: "203.0.113.5:18443", Auth: "pier:secret-pw",
		HubPort: 28095, ConsolePort: 28096, PublishAddr: "127.0.0.1", JoinHost: "127.0.0.1",
	}
	pm.relay = &cp
	rec, out := pierCall(t, h, http.MethodGet, "/api/pier/tunnel", "")
	if rec.Code != http.StatusOK || out["relay"] == nil || out["published"] != nil {
		t.Fatalf("no-tunnel response = %d %v", rec.Code, out)
	}
	relay := out["relay"].(map[string]any)
	if relay["auth"] != "pier:***" {
		t.Fatalf("auth = %v，应当打码", relay["auth"])
	}

	fwd := tunnel.ForwardStatus{
		Forward: tunnel.Forward{PublishPort: 28095, Local: "127.0.0.1:18767", Bind: "127.0.0.1"},
		Host:    "127.0.0.1:28095",
	}
	live := true
	fwd.Reachable = &live
	pm.tunnel = &fakePublished{fw: []tunnel.ForwardStatus{fwd}}
	rec, out = pierCall(t, h, http.MethodGet, "/api/pier/tunnel", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tunnel = %d %v", rec.Code, out)
	}
	pub := out["published"].(map[string]any)
	if pub["alive"] != true {
		t.Fatalf("published = %v", pub)
	}
	forwards := pub["forwards"].([]any)
	if len(forwards) != 1 || forwards[0].(map[string]any)["publish_port"] != float64(28095) {
		t.Fatalf("forwards = %v", pub["forwards"])
	}
	if strings.Contains(rec.Body.String(), "secret-pw") {
		t.Fatal("tunnel response leaked the relay password")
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

type fakePublished struct {
	closed bool
	fw     []tunnel.ForwardStatus
}

func (f *fakePublished) Host(int) string { return "relay.example:28095" }
func (f *fakePublished) Status() []tunnel.ForwardStatus {
	return append([]tunnel.ForwardStatus(nil), f.fw...)
}
func (f *fakePublished) Close() { f.closed = true }

// 复现：控制面重启后，持久化的部署记录描述的发布不会自己回来，已部署节点被
// 孤立在中继后面。恢复按记录重建同一份发布：同样的端口、绑定地址与转发目标，
// 恢复成功后节点自己回连，不需要重新部署。
func TestPierResumeRebuildsTheRecordedPublication(t *testing.T) {
	data := t.TempDir()
	h := &hub{cfg: hubConfig{DataDir: data, ConsoleAddr: "127.0.0.1:28091"}}
	pm, err := newPierManager(h)
	if err != nil {
		t.Fatal(err)
	}
	rec := pierdeploy.RelayRecord{
		Addr: "203.0.113.5:18443", Auth: "pier:pw",
		HubPort: 28095, ConsolePort: 28096, PublishAddr: "127.0.0.1", JoinHost: "127.0.0.1",
	}
	if err := pm.store.PutRelay(rec); err != nil {
		t.Fatal(err)
	}

	// The recorded publication rebuilds to the same spec, whatever the
	// session-facing console base says.
	// The console endpoint is the local listener; the published address the
	// node's sessions use is computed from the record.
	got, spec, hubHost, apiBase, err := pm.resumeTarget("http://127.0.0.1:18767", "http://127.0.0.1:28091", "4zrouter")
	if err != nil {
		t.Fatalf("resumeTarget: %v", err)
	}
	if len(spec.Forwards) != 2 ||
		spec.Forwards[0].PublishPort != 28095 || spec.Forwards[0].Local != "127.0.0.1:18767" ||
		spec.Forwards[1].PublishPort != 28096 || spec.Forwards[1].Local != "127.0.0.1:28091" ||
		spec.Forwards[0].Bind != "127.0.0.1" {
		t.Fatalf("spec = %+v", spec)
	}
	if hubHost != "127.0.0.1:28095" || apiBase != "http://127.0.0.1:28096" {
		t.Fatalf("addresses = %q %q", hubHost, apiBase)
	}
	if got.Addr != rec.Addr || got.Auth != rec.Auth {
		t.Fatalf("record = %+v", got)
	}
	// Missing engine or a broken record is a named refusal, never a partial
	// publication.
	if _, _, _, _, err := pm.resumeTarget("http://127.0.0.1:18767", "http://127.0.0.1:28091", ""); err == nil {
		t.Fatal("missing engine should be refused")
	}
	if _, _, _, _, err := pm.resumeTarget("not-a-url", "http://127.0.0.1:28091", "4zrouter"); err == nil {
		t.Fatal("bad hub endpoint should be refused")
	}
}

// 复现：恢复不是一次性的——中继暂时够不着时按退避重试，直到发布回来；成功后
// 记录被认领，同一条记录的重复恢复不再重启引擎。
func TestPierResumeOnceRetriesUntilTheRelayAnswers(t *testing.T) {
	data := t.TempDir()
	h := &hub{cfg: hubConfig{DataDir: data, ConsoleAddr: "127.0.0.1:28091"}, ctx: context.Background()}
	pm, err := newPierManager(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.store.PutRelay(pierdeploy.RelayRecord{
		Addr: "203.0.113.5:18443", Auth: "pier:pw",
		HubPort: 28095, ConsolePort: 28096, PublishAddr: "127.0.0.1", JoinHost: "127.0.0.1",
	}); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	pm.publish = func(context.Context, tunnel.Spec, func(string, ...any)) (pierdeploy.Tunneler, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("dial tcp: i/o timeout")
		}
		return &fakePublished{}, nil
	}
	if done, err := pm.resumeOnce(h.ctx, "http://127.0.0.1:18767", "http://127.0.0.1:28091", "4zrouter"); done || err == nil {
		t.Fatalf("first attempt = %v %v, want a failure", done, err)
	}
	if pm.tunnel != nil {
		t.Fatal("a failed attempt must not adopt a publication")
	}
	done, err := pm.resumeOnce(h.ctx, "http://127.0.0.1:18767", "http://127.0.0.1:28091", "4zrouter")
	if !done || err != nil {
		t.Fatalf("second attempt = %v %v, want success", done, err)
	}
	if pm.tunnel == nil || pm.relay == nil || pm.relay.HubPort != 28095 {
		t.Fatalf("adopted state = %+v %+v", pm.tunnel, pm.relay)
	}
	// The same record again is a reuse, not a second engine.
	if _, err := pm.resumeOnce(h.ctx, "http://127.0.0.1:18767", "http://127.0.0.1:28091", "4zrouter"); err != nil {
		t.Fatalf("repeat resume: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("publish attempts = %d, want 2 (reuse does not publish)", attempts)
	}

	// An instance without a deployment record has nothing to resume.
	empty, err := newPierManager(&hub{cfg: hubConfig{DataDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() { empty.resumeLoop(ctx); close(loopDone) }()
	cancel()
	select {
	case <-loopDone:
	case <-time.After(time.Second):
		t.Fatal("resumeLoop without a record did not exit at once")
	}
}
