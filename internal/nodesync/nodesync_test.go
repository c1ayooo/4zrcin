package nodesync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The token a node is given exists only in the call that minted it; the
// record keeps its hash, and only that token opens the node's face.
func TestRegistryKeepsOnlyTheTokenHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.json")
	reg, err := OpenRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	node, token, err := reg.Issue("lab", "203.0.113.10")
	if err != nil {
		t.Fatal(err)
	}
	if len(token) < 32 || node.Hash == token {
		t.Fatalf("令牌或摘要不对：%q %q", token, node.Hash)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), token) {
		t.Fatal("令牌明文落了盘")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("记录文件权限应为 0600：%v", info.Mode())
	}
	if _, ok := reg.Lookup(token); !ok {
		t.Fatal("正确的令牌应当找到节点")
	}
	for _, bad := range []string{"", token + "x", "token-" + token[8:], strings.ToUpper(token)} {
		if _, ok := reg.Lookup(bad); ok {
			t.Fatalf("令牌 %q 不该找到节点", bad)
		}
	}

	again, err := OpenRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := again.Lookup(token); !ok || got.ID != node.ID || got.Name != "lab" {
		t.Fatalf("重新加载后应当认出同一个节点：%+v %v", got, ok)
	}
	if err := again.Update(node.ID, func(n *Node) *Node { n.Bin = "/opt/zrcin/zrcin"; n.LastSeen = time.Now(); return n }); err != nil {
		t.Fatal(err)
	}
	third, _ := OpenRegistry(path)
	if got, _ := third.Get(node.ID); got.Bin != "/opt/zrcin/zrcin" {
		t.Fatalf("更新没有落盘：%+v", got)
	}
	if err := third.Update("no-such", func(n *Node) *Node { return n }); err == nil {
		t.Fatal("更新不存在的节点应当报错")
	}
	if err := third.Update(node.ID, func(n *Node) *Node { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := third.Lookup(token); ok {
		t.Fatal("删除后令牌不该再有效")
	}
}

// 复现：记录文件读不出来时若返回一个空登记，已部署的节点会被当成不存在，下一次部署
// 再发一个新令牌。读不出就是读不出。
func TestRegistryRefusesAnUnreadableRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenRegistry(path); err == nil {
		t.Fatal("损坏的记录应当报错")
	}
	if _, err := OpenRegistry(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Fatalf("没有记录文件是空登记：%v", err)
	}
}

func TestDirectionOfFollowsTheCaseRule(t *testing.T) {
	for rel, want := range map[string]Direction{
		".zrcin/worker-note.md":         Up,
		".zrcin/facts.jsonl":            Up,
		"raw/http/login.txt":            Up,
		"proof.zip":                     Up,
		".zrcin/skills/x/SKILL.md":      Down,
		".zrcin/inputs/in_1/graph.json": Down,
		".zrcin/kb/entries/a.json":      Down,
		".zrcin/access/index.json":      Down,
		".zrcin/run-input.json":         Down,
		".zrcin/identity.json":          Neither,
		".zrcin/auth":                   Neither,
		".zrcin/aop-session.json":       Neither,
		".zrcin/facts.offset":           Neither,
		".zrcin/briefs/r_1.md":          Neither,
		".zrcin/media/x.png":            Neither,
		".ops/tasks/t.json":             Neither,
		".shells/x.json":                Neither,
		"":                              Neither,
		".":                             Neither,
		"/etc/passwd":                   Neither,
		"../other/secret":               Neither,
		".zrcin/../identity.json":       Neither,
		"a//b":                          Neither,
		"a\\b":                          Neither,
	} {
		if got := DirectionOf(rel); got != want {
			t.Errorf("DirectionOf(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestCaseRelStaysInsideTheCase(t *testing.T) {
	root := t.TempDir()
	cases := filepath.Join(root, "cases")
	caseDir := filepath.Join(cases, "in_1")
	if err := os.MkdirAll(filepath.Join(caseDir, ".zrcin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cases, "neighbour"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{caseDir, cases, filepath.Join(cases, "neighbour"), root, caseDir + string(filepath.Separator) + ".."} {
		if _, err := CaseRel(caseDir, in); err == nil {
			t.Errorf("%q 不该算案例内的路径", in)
		}
	}
	rel, err := CaseRel(caseDir, filepath.Join(caseDir, "raw", "a.txt"))
	if err != nil || rel != "raw/a.txt" {
		t.Fatalf("CaseRel = %q, %v", rel, err)
	}
}

// A node takes a command by asking; the control plane's call returns when
// the node answers, and says which of the two failed when it does not.
func TestQueueDeliversAndWaitsForTheAck(t *testing.T) {
	q := NewQueue()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if !q.Seen("n1").IsZero() {
		t.Fatal("没取过命令的节点不该有取命令时间")
	}

	// The call is made first; the node's poll takes the command.
	done := make(chan Ack, 1)
	go func() {
		ack, err := q.Deliver(ctx, "n1", Command{Kind: CmdFlush, Case: "/c"}, 5*time.Second)
		if err != nil {
			t.Errorf("Deliver: %v", err)
		}
		done <- ack
	}()
	cmd, ok := q.Next(ctx, "n1", time.Second)
	if !ok || cmd.Kind != CmdFlush || cmd.Case != "/c" || cmd.ID == "" {
		t.Fatalf("取到的命令不对：%+v %v", cmd, ok)
	}
	if q.Seen("n1").IsZero() {
		t.Fatal("取过命令的节点应当有取命令时间")
	}
	if err := q.Ack("n1", "bogus", Ack{OK: true}); err == nil {
		t.Fatal("回答一条没下发过的命令应当报错")
	}
	if err := q.Ack("n1", cmd.ID, Ack{OK: true, Files: 3, Bytes: 42}); err != nil {
		t.Fatal(err)
	}
	if err := q.Ack("n1", cmd.ID, Ack{OK: true}); err == nil {
		t.Fatal("同一条命令不能回答两次")
	}
	select {
	case got := <-done:
		if got.Files != 3 || got.Bytes != 42 || got.CommandID != cmd.ID {
			t.Fatalf("调用方应当拿到回执：%+v", got)
		}
	case <-ctx.Done():
		t.Fatal("调用方没有收到回执")
	}

	// A failing answer is an error that carries the node's reason.
	ackErr := make(chan error, 1)
	go func() {
		_, err := q.Deliver(ctx, "n1", Command{Kind: CmdPrepare}, 5*time.Second)
		ackErr <- err
	}()
	// A poll already waiting gets the command as soon as it is queued.
	polled := make(chan Command, 1)
	go func() {
		c, _ := q.Next(ctx, "n1", time.Second)
		polled <- c
	}()
	var failing Command
	select {
	case failing = <-polled:
	case <-ctx.Done():
		t.Fatal("等待中的轮询没有拿到命令")
	}
	if err := q.Ack("n1", failing.ID, Ack{OK: false, Error: "磁盘满"}); err != nil {
		t.Fatal(err)
	}
	if err := <-ackErr; !errors.Is(err, ErrNodeFailed) || !strings.Contains(err.Error(), "磁盘满") {
		t.Fatalf("失败的回答应当带回节点的原因：%v", err)
	}

	// Nobody asks: the call reports the node away, not a failure.
	start := time.Now()
	if _, err := q.Deliver(ctx, "away", Command{Kind: CmdPrepare}, 200*time.Millisecond); !errors.Is(err, ErrNodeAway) || time.Since(start) > 2*time.Second {
		t.Fatalf("节点不在线应当报不在线：%v", err)
	}
	// The command left for the away node is dropped with the call.
	if c, ok := q.Next(ctx, "away", 20*time.Millisecond); ok {
		t.Fatalf("超时的命令不该再被取到：%+v", c)
	}
	// Cancelled by the caller.
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	if _, err := q.Deliver(cctx, "away", Command{Kind: CmdPrepare}, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("调用方取消应当直接返回：%v", err)
	}
	// No command within the wait: Next reports none.
	if _, ok := q.Next(ctx, "quiet", 30*time.Millisecond); ok {
		t.Fatal("没有命令时 Next 不该返回命令")
	}
}

func TestFaceAuthenticatesNodesAndTracksThem(t *testing.T) {
	reg, _ := OpenRegistry("")
	node, token, _ := reg.Issue("lab", "203.0.113.10")
	_, otherToken, _ := reg.Issue("other", "")
	cases := t.TempDir()
	mine := filepath.Join(cases, "in_1")
	os.MkdirAll(mine, 0o755)
	face := &Face{Registry: reg, Queue: NewQueue(), Locate: func(dir string) (string, bool) {
		return "p1", dir == mine
	}}
	call := func(method, target string, token string, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		face.ServeHTTP(rec, req)
		return rec
	}

	// A missing, wrong or altered token is refused the same way. Another
	// node's token is a valid token: it authenticates as that node.
	for name, tok := range map[string]string{"没有令牌": "", "错误的令牌": "nope", "改了一个字符的令牌": token[:31] + flip(token[31:]), "不是Bearer": "Basic " + token} {
		if rec := call("POST", FacePrefix+"heartbeat", tok, `{}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 应当 401，得到 %d %s", name, rec.Code, rec.Body.String())
		}
	}
	rec := call("POST", FacePrefix+"heartbeat", token, `{"version":"1.2","bin":"/opt/zrcin/zrcin","os":"linux","arch":"amd64","scan_running":true,"rules_revision":"abc"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("心跳：%d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("节点面的响应应当 no-store")
	}
	got, _ := reg.Get(node.ID)
	if got.Bin != "/opt/zrcin/zrcin" || got.Version != "1.2" || !got.ScanRunning || got.RulesRevision != "abc" || got.LastSeen.IsZero() {
		t.Fatalf("心跳没有记下：%+v", got)
	}
	if rec := call("POST", FacePrefix+"heartbeat", token, `{broken`); rec.Code != http.StatusBadRequest {
		t.Fatalf("坏的心跳应当 400，得到 %d", rec.Code)
	}

	// A command queued for this node is handed to its poll; another node's
	// poll does not get it.
	answered := make(chan Ack, 1)
	go func() {
		a, err := face.Queue.Deliver(context.Background(), node.ID, Command{Kind: CmdPrepare, Case: mine}, 5*time.Second)
		if err != nil {
			t.Errorf("Deliver: %v", err)
		}
		answered <- a
	}()
	rec = call("GET", FacePrefix+"next?wait=3s", token, "")
	if rec.Code != 200 {
		t.Fatalf("next：%d %s", rec.Code, rec.Body.String())
	}
	var cmd Command
	if err := json.Unmarshal(rec.Body.Bytes(), &cmd); err != nil || cmd.Kind != CmdPrepare {
		t.Fatalf("取到的命令不对：%s", rec.Body.String())
	}
	rec = call("GET", FacePrefix+"next?wait=10ms", otherToken, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("别的节点不该拿到这条命令：%d", rec.Code)
	}
	if rec := call("POST", FacePrefix+"case/ack", token, `{"command_id":"`+cmd.ID+`","ok":true,"files":7}`); rec.Code != 200 {
		t.Fatalf("回执：%d %s", rec.Code, rec.Body.String())
	}
	select {
	case a := <-answered:
		if a.Files != 7 {
			t.Fatalf("回执内容不对：%+v", a)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("调用方没有收到回执")
	}
	if rec := call("POST", FacePrefix+"case/ack", token, `{"command_id":"`+cmd.ID+`","ok":true}`); rec.Code != http.StatusConflict {
		t.Fatalf("重复回执应当 409，得到 %d", rec.Code)
	}
	if rec := call("GET", FacePrefix+"next?wait=nonsense", token, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("坏的 wait 应当 400，得到 %d", rec.Code)
	}
	if rec := call("GET", FacePrefix+"nothing-here", token, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("未知接口应当 404，得到 %d", rec.Code)
	}
}

// A case the request names must be a case of a loaded project: the cases
// root, a path outside every project, or a relative path is refused before
// any file is touched. Without case operations the routes say so.
func TestFaceRefusesWhatIsNotACase(t *testing.T) {
	reg, _ := OpenRegistry("")
	_, token, _ := reg.Issue("lab", "")
	cases := t.TempDir()
	mine := filepath.Join(cases, "in_1")
	os.MkdirAll(mine, 0o755)
	face := &Face{Registry: reg, Queue: NewQueue(), Locate: func(dir string) (string, bool) {
		return "p1", dir == mine
	}}
	for name, target := range map[string]string{
		"没有参数": FacePrefix + "case",
		"相对路径": FacePrefix + "case?case=in_1",
		"案例根":  FacePrefix + "case?case=" + cases,
		"别的目录": FacePrefix + "case?case=" + t.TempDir(),
		"嵌套路径": FacePrefix + "case?case=" + filepath.Join(mine, "raw"),
	} {
		req := httptest.NewRequest("GET", target, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		face.ServeHTTP(rec, req)
		want := http.StatusNotFound
		if name == "没有参数" || name == "相对路径" {
			want = http.StatusBadRequest
		}
		if rec.Code != want {
			t.Fatalf("%s 应当 %d，得到 %d %s", name, want, rec.Code, rec.Body.String())
		}
	}
	// A real case, but no case operations on this instance.
	req := httptest.NewRequest("GET", FacePrefix+"case?case="+mine, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	face.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("没有同步能力时应当 503，得到 %d", rec.Code)
	}
}

// flip makes a hex digit into a different one.
func flip(d string) string {
	if d == "0" {
		return "1"
	}
	return "0"
}

// 复现：重新部署的节点要换一枚新令牌才能生成接入文件，而登记里只有摘要；
// 重发后旧令牌立刻失效，新令牌能打开节点面，记录里的其他字段不变。
func TestReissueRotatesTheNodeToken(t *testing.T) {
	reg, err := OpenRegistry(filepath.Join(t.TempDir(), "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	node, first, err := reg.Issue("lab", "203.0.113.5")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Update(node.ID, func(n *Node) *Node { n.Bin = "/opt/zrcin/zrcin"; return n }); err != nil {
		t.Fatal(err)
	}
	second, err := reg.Reissue(node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second == "" || second == first || second == node.Hash {
		t.Fatalf("new token = %q", second)
	}
	if _, ok := reg.Lookup(first); ok {
		t.Fatal("the old token still opens the node face")
	}
	got, ok := reg.Lookup(second)
	if !ok || got.ID != node.ID || got.Name != "lab" || got.Host != "203.0.113.5" || got.Bin != "/opt/zrcin/zrcin" {
		t.Fatalf("reissued record = %+v %v", got, ok)
	}
	reloaded, _ := OpenRegistry(filepath.Join(filepath.Dir(reg.path), "nodes.json"))
	if _, ok := reloaded.Lookup(second); !ok {
		t.Fatal("the new token was not persisted")
	}
	if _, err := reg.Reissue("missing"); err == nil {
		t.Fatal("reissuing a missing node should fail")
	}
}
