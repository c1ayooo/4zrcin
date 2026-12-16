package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/nodesync"
)

// The join file is the node's whole configuration; anything missing or
// unusable in it is refused before the agent starts, by name.
func TestReadJoinRefusesWhatItCannotRunWith(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "join.json")
	write := func(mut func(*JoinFile)) string {
		j := JoinFile{ServerURL: "http://tok@relay:18766", APIURL: "http://relay:18095", NodeToken: "t",
			NodeID: "abc", NodeName: "worker", Workspace: "/opt/cases"}
		mut(&j)
		data, _ := json.Marshal(j)
		os.WriteFile(path, data, 0o600)
		return path
	}
	if j, err := readJoin(write(func(*JoinFile) {})); err != nil || j.NodeID != "abc" {
		t.Fatalf("合法的接入文件被拒绝：%+v %v", j, err)
	}
	for name, mut := range map[string]func(*JoinFile){
		"没有 Hub 地址": func(j *JoinFile) { j.ServerURL = "" },
		"没有控制台地址":   func(j *JoinFile) { j.APIURL = " " },
		"没有节点令牌":    func(j *JoinFile) { j.NodeToken = "" },
		"没有节点标识":    func(j *JoinFile) { j.NodeID = "" },
		"工作目录是相对的":  func(j *JoinFile) { j.Workspace = "cases" },
		"工作目录没规范化":  func(j *JoinFile) { j.Workspace = "/opt/cases/" },
		"节点标识带空格":   func(j *JoinFile) { j.NodeID = "a b" },
		"节点标识带斜杠":   func(j *JoinFile) { j.NodeName = "a/b" },
	} {
		if _, err := readJoin(write(mut)); err == nil {
			t.Errorf("%s 应当被拒绝", name)
		}
	}
	os.WriteFile(path, []byte("{broken"), 0o600)
	if _, err := readJoin(path); err == nil {
		t.Error("损坏的接入文件应当被拒绝")
	}
	if _, err := readJoin(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("不存在的接入文件应当被拒绝")
	}
}

// The node agent's command loop, against a real node face: a command the
// control plane queues is done and answered; a failing one is answered with
// its reason and the loop goes on.
func TestNodeCommandLoopAnswersThroughTheFace(t *testing.T) {
	reg, _ := nodesync.OpenRegistry("")
	node, token, _ := reg.Issue("lab", "")
	cases := t.TempDir()
	cpCase := filepath.Join(cases, "in_1")
	os.MkdirAll(filepath.Join(cpCase, ".zrcin/skills"), 0o755)
	os.WriteFile(filepath.Join(cpCase, ".zrcin/skills/SKILL.md"), []byte("skill"), 0o644)
	face := &nodesync.Face{Registry: reg, Queue: nodesync.NewQueue(), Sync: &nodesync.CaseSync{},
		Locate: func(dir string) (string, bool) { return "p1", dir == cpCase }}
	srv := httptest.NewServer(face)
	t.Cleanup(srv.Close)

	nodeRoot := t.TempDir()
	client := &nodesync.Client{Base: srv.URL, Token: token, HTTP: srv.Client()}
	agent := nodesync.NewAgent(client, t.Logf)
	agent.Local = map[string]string{cases: nodeRoot}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var mu sync.Mutex
	var logged []string
	logf := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, strings.TrimSpace(fmt.Sprintf(format, args...)))
	}
	go commandLoop(ctx, client, agent, logf)

	// Unknown kinds are answered with a reason, not dropped.
	coord := nodesync.NewCoordinator(reg, face.Queue)
	coord.AckWait = 5 * time.Second
	if err := coord.Prepare(ctx, "scan_"+node.ID, cpCase); err != nil {
		t.Fatalf("准备：%v", err)
	}
	if b, err := os.ReadFile(filepath.Join(nodeRoot, "in_1/.zrcin/skills/SKILL.md")); err != nil || string(b) != "skill" {
		t.Fatalf("节点上没有拿到案例：%q %v", b, err)
	}
	_, err := face.Queue.Deliver(ctx, node.ID, nodesync.Command{Kind: "teleport"}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "不认识的命令") {
		t.Fatalf("不认识的命令应当带回原因：%v", err)
	}
	// The loop is still going.
	if err := coord.Prepare(ctx, "scan_"+node.ID, cpCase); err != nil {
		t.Fatalf("出过一次错之后循环应当继续：%v", err)
	}
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		mu.Unlock()
		if strings.Contains(strings.Join(logged, "\n"), "teleport") || time.Now().After(deadline) {
			break
		}
	}
	if !strings.Contains(strings.Join(logged, "\n"), "teleport") {
		t.Fatalf("没有完成的命令应当被记下来：%v", logged)
	}
}
