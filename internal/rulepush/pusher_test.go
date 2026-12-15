package rulepush

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/nodesync"
	"github.com/c1ayooo/4zrcin/internal/rules"
)

// hub is a fake Hub management API: it records every rule trigger and answers
// the agent list with the one connected node.
type hub struct {
	t        *testing.T
	mu       sync.Mutex
	triggers []trigger
	content  []bool // whether the node's rules dir already had the revision when the trigger arrived
	mark     func() string
	failNext bool
	confErr  string
	srv      *httptest.Server
}

type trigger struct {
	Revision string
	Nonce    string
}

func newHub(t *testing.T, nodeID string, mark func() string) *hub {
	h := &hub{t: t, mark: mark}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "ConfigService/UpdateConfig"):
			body, _ := io.ReadAll(r.Body)
			var doc struct {
				Config struct {
					Extensions map[string]map[string]string `json:"extensions"`
				} `json:"config"`
			}
			_ = json.Unmarshal(body, &doc)
			section := doc.Config.Extensions["rules"]
			h.mu.Lock()
			if h.failNext {
				h.failNext = false
				h.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"code":"internal","message":"try later"}`))
				return
			}
			h.triggers = append(h.triggers, trigger{Revision: section["rules_revision"], Nonce: section["rules_nonce"]})
			h.content = append(h.content, h.mark() == section["rules_revision"])
			h.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"config":{}}`))
		case strings.HasSuffix(r.URL.Path, "AgentService/ListAgents"):
			h.mu.Lock()
			confErr := h.confErr
			h.mu.Unlock()
			out, _ := json.Marshal(map[string]any{"agents": []any{map[string]any{
				"hello":  map[string]any{"nodeId": nodeID, "name": "remote"},
				"status": map[string]any{"configError": confErr, "bound": true},
			}}})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hub) triggerList() []trigger {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]trigger(nil), h.triggers...)
}

func (h *hub) contentBefore() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.content...)
}

// nodeLoop is one deployed node's command loop against the real node face.
type nodeLoop struct {
	t      *testing.T
	root   string
	rules  string
	client *nodesync.Client
	agent  *nodesync.Agent
	stop   context.CancelFunc
}

func newNodeLoop(t *testing.T, faceURL, token string, client *http.Client, rulesDir string) *nodeLoop {
	t.Helper()
	n := &nodeLoop{t: t, rules: rulesDir}
	n.client = &nodesync.Client{Base: faceURL, Token: token, HTTP: client}
	n.agent = nodesync.NewAgent(n.client, t.Logf)
	n.agent.RulesDir = rulesDir
	return n
}

func (n *nodeLoop) start() {
	ctx, cancel := context.WithCancel(context.Background())
	n.stop = cancel
	go func() {
		for ctx.Err() == nil {
			cmd, ok, err := n.client.Next(ctx, 5*time.Second)
			if err != nil {
				if ctx.Err() == nil {
					time.Sleep(20 * time.Millisecond)
				}
				continue
			}
			if !ok {
				continue
			}
			ack := n.agent.Handle(ctx, cmd)
			_ = n.client.Ack(ctx, ack)
		}
	}()
	n.t.Cleanup(cancel)
}

func (n *nodeLoop) halt() { n.stop() }

// setup builds one control plane library, one registry node and its face.
func setup(t *testing.T) (*rules.Store, string, *nodesync.Registry, *nodesync.Queue, *nodesync.Coordinator, string, string) {
	t.Helper()
	cpRules := filepath.Join(t.TempDir(), "cp-rules")
	store := rules.New(cpRules)
	if _, err := store.Put("fingers/http/a.yaml", "- name: a\n  rule:\n    - regexps:\n        body:\n          - a-marker\n", ""); err != nil {
		t.Fatal(err)
	}
	reg, err := nodesync.OpenRegistry("")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := reg.Issue("remote", "203.0.113.5")
	if err != nil {
		t.Fatal(err)
	}
	queue := nodesync.NewQueue()
	face := &nodesync.Face{Registry: reg, Queue: queue, Sync: &nodesync.CaseSync{RulesDir: cpRules}, Locate: func(string) (string, bool) { return "", false }, Logf: t.Logf}
	srv := httptest.NewServer(face)
	t.Cleanup(srv.Close)
	coord := nodesync.NewCoordinator(reg, queue)
	coord.AckWait = 5 * time.Second
	coord.Logf = t.Logf
	return store, cpRules, reg, queue, coord, srv.URL, token
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	waitForWithin(t, what, 5*time.Second, cond)
}

func waitForWithin(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

// waitOnline waits until the node's command loop has asked for commands:
// the control plane only pushes content to a node it has heard from.
func waitOnline(t *testing.T, p *Pusher, id string) {
	t.Helper()
	waitFor(t, "节点开始取命令", func() bool { return p.online(id) })
}

func markOf(dir string) func() string {
	return func() string { return nodesync.RulesRevision(dir) }
}

// 复现：内容没到节点之前不该发触发；每次改动都先送内容再触发，触发带新序号，
// 每个节点的结果都留下来。
func TestContentGoesBeforeTriggerAndEveryEditReachesTheNode(t *testing.T) {
	store, _, reg, queue, coord, faceURL, token := setup(t)
	nodeRules := filepath.Join(t.TempDir(), "node-rules")
	h := newHub(t, reg.List()[0].ID, markOf(nodeRules))
	n := newNodeLoop(t, faceURL, token, h.srv.Client(), nodeRules)
	n.start()
	p := New(store, reg, coord, queue, func() (string, string) { return h.srv.URL, "host-token" }, t.Logf)
	p.ReloadWait, p.Poll, p.ReconcileEvery = 400*time.Millisecond, 20*time.Millisecond, time.Hour
	store.SetOnChange(p.OnChange)
	waitOnline(t, p, reg.List()[0].ID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.Run(ctx)

	rev1, _ := store.Revision()
	// A wake at start: the node has no library yet, so content is pushed and
	// then triggered.
	p.OnChange(rev1)
	waitFor(t, "节点拿到第一版", func() bool { return markOf(nodeRules)() == rev1 })
	waitFor(t, "第一次触发", func() bool { return len(h.triggerList()) == 1 })
	first := h.triggerList()[0]
	if first.Revision != rev1 || first.Nonce == "" {
		t.Fatalf("触发内容 = %+v", first)
	}
	if !h.contentBefore()[0] {
		t.Fatal("触发先于内容到了：节点还没有这一版")
	}

	if _, err := store.Put("fingers/http/b.yaml", "- name: b\n  rule:\n    - regexps:\n        body:\n          - b-marker\n", ""); err != nil {
		t.Fatal(err)
	}
	rev2, _ := store.Revision()
	waitFor(t, "节点拿到第二版", func() bool { return markOf(nodeRules)() == rev2 })
	waitFor(t, "第二次触发", func() bool { return len(h.triggerList()) == 2 })
	triggers := h.triggerList()
	if triggers[1].Revision != rev2 || triggers[1].Nonce == first.Nonce {
		t.Fatalf("第二次触发的版本或序号不对：%+v", triggers[1])
	}
	if !h.contentBefore()[1] {
		t.Fatal("第二次触发先于内容到了")
	}
	waitFor(t, "重载结果", func() bool {
		st := p.Status()
		return len(st.Nodes) == 1 && st.Nodes[0].Content == StateOK && st.Nodes[0].Reload == StateOK
	})
	if st := p.Status(); st.Revision != rev2 || st.TriggerError != "" || st.Nodes[0].Revision != rev2 {
		t.Fatalf("状态 = %+v", st)
	}
}

// 复现：节点离线时改动不会丢；它回来之后控制面补内容，再补一次带新序号的触发。
func TestAnOfflineNodeCatchesUpWhenItComesBack(t *testing.T) {
	store, _, reg, queue, coord, faceURL, token := setup(t)
	nodeRules := filepath.Join(t.TempDir(), "node-rules")
	h := newHub(t, reg.List()[0].ID, markOf(nodeRules))
	n := newNodeLoop(t, faceURL, token, h.srv.Client(), nodeRules)
	n.start()
	p := New(store, reg, coord, queue, func() (string, string) { return h.srv.URL, "host-token" }, t.Logf)
	p.ReloadWait, p.Poll, p.OnlineWithin = 300*time.Millisecond, 20*time.Millisecond, 150*time.Millisecond
	ctx := context.Background()
	rev1, _ := store.Revision()
	waitOnline(t, p, reg.List()[0].ID)
	p.Sync(ctx)
	waitFor(t, "第一版到节点", func() bool { return markOf(nodeRules)() == rev1 })
	// Let the long poll settle so Seen is fresh, then stop the node.
	waitFor(t, "节点在线", func() bool { return p.online(reg.List()[0].ID) })
	n.halt()
	time.Sleep(300 * time.Millisecond)

	if _, err := store.Put("fingers/http/c.yaml", "- name: c\n  rule:\n    - regexps:\n        body:\n          - c-marker\n", ""); err != nil {
		t.Fatal(err)
	}
	rev2, _ := store.Revision()
	p.Sync(ctx)
	if got := markOf(nodeRules)(); got != rev1 {
		t.Fatalf("离线的节点不该被改：%q", got)
	}
	waitFor(t, "离线记录", func() bool {
		st := p.Status()
		return len(st.Nodes) == 1 && st.Nodes[0].Content == StatePending && strings.Contains(st.Nodes[0].Error, "不在线")
	})
	// The local scan still gets its trigger: the revision changed.
	if got := len(h.triggerList()); got != 2 {
		t.Fatalf("离线节点在线时也应触发本机节点：%d 次", got)
	}

	// The node comes back: content first, then another trigger with a fresh nonce.
	n2 := newNodeLoop(t, faceURL, token, h.srv.Client(), nodeRules)
	n2.start()
	waitOnline(t, p, reg.List()[0].ID)
	p.Sync(ctx)
	waitFor(t, "节点离线期间的一版补上", func() bool { return markOf(nodeRules)() == rev2 })
	waitFor(t, "补发后的触发", func() bool { return len(h.triggerList()) == 3 })
	triggers := h.triggerList()
	if triggers[2].Revision != rev2 || !h.contentBefore()[2] {
		t.Fatalf("补发触发不对：%+v content=%v", triggers[2], h.contentBefore()[2])
	}
	if triggers[2].Nonce == triggers[0].Nonce || triggers[2].Nonce == triggers[1].Nonce {
		t.Fatal("每次触发的序号应当不同")
	}
	waitFor(t, "补发后节点重载结果", func() bool {
		st := p.Status()
		return len(st.Nodes) == 1 && st.Nodes[0].Content == StateOK && st.Nodes[0].Reload == StateOK
	})
}

// 复现：宿主拒绝触发时不能当作成功；下次同步要重发，直到被接受。
func TestAFailedTriggerIsRetriedNotHidden(t *testing.T) {
	store, _, reg, queue, coord, faceURL, token := setup(t)
	nodeRules := filepath.Join(t.TempDir(), "node-rules")
	h := newHub(t, reg.List()[0].ID, markOf(nodeRules))
	h.failNext = true
	n := newNodeLoop(t, faceURL, token, h.srv.Client(), nodeRules)
	n.start()
	p := New(store, reg, coord, queue, func() (string, string) { return h.srv.URL, "host-token" }, t.Logf)
	p.ReloadWait, p.Poll = 200*time.Millisecond, 20*time.Millisecond
	rev1, _ := store.Revision()
	waitOnline(t, p, reg.List()[0].ID)
	p.Sync(context.Background())
	waitFor(t, "第一版到节点", func() bool { return markOf(nodeRules)() == rev1 })
	if st := p.Status(); st.TriggerError == "" || len(h.triggerList()) != 0 {
		t.Fatalf("被拒绝的触发应当记下：%+v", st)
	}
	if _, err := store.Put("fingers/http/d.yaml", "- name: d\n  rule:\n    - regexps:\n        body:\n          - d-marker\n", ""); err != nil {
		t.Fatal(err)
	}
	rev2, _ := store.Revision()
	p.Sync(context.Background())
	waitFor(t, "重发后的触发", func() bool { return len(h.triggerList()) == 1 })
	if h.triggerList()[0].Revision != rev2 {
		t.Fatalf("重发的触发版本 = %+v", h.triggerList()[0])
	}
	waitFor(t, "重载结果", func() bool {
		st := p.Status()
		return len(st.Nodes) == 1 && st.Nodes[0].Reload == StateOK && st.TriggerError == ""
	})
}

// 复现：节点报告了配置错误时，重载结果不能写成成功。
func TestAReloadErrorFromTheNodeIsRecordedAsFailure(t *testing.T) {
	store, _, reg, queue, coord, faceURL, token := setup(t)
	nodeRules := filepath.Join(t.TempDir(), "node-rules")
	h := newHub(t, reg.List()[0].ID, markOf(nodeRules))
	h.confErr = "rule library is at revision x, asked for y"
	n := newNodeLoop(t, faceURL, token, h.srv.Client(), nodeRules)
	n.start()
	p := New(store, reg, coord, queue, func() (string, string) { return h.srv.URL, "host-token" }, t.Logf)
	p.ReloadWait, p.Poll = 300*time.Millisecond, 20*time.Millisecond
	waitOnline(t, p, reg.List()[0].ID)
	p.Sync(context.Background())
	waitFor(t, "重载失败记录", func() bool {
		st := p.Status()
		return len(st.Nodes) == 1 && st.Nodes[0].Content == StateOK && st.Nodes[0].Reload == StateFailed && strings.Contains(st.Nodes[0].Error, "asked for")
	})
}
