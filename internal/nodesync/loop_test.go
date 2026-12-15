package nodesync

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// loop is one control plane (its case) and one node (its workspace) joined
// by a real node face over loopback. Nothing is shared: the two directories
// are all each side has.
type loop struct {
	t        *testing.T
	cpCases  string // the control plane's cases root
	cpCase   string // one case on the control plane
	nodeRoot string // the node's workspace; the case lands at the same path suffix
	face     *Face
	reg      *Registry
	coord    *Coordinator
	server   *httptest.Server
	client   *Client
	agent    *Agent
	nodeID   string // as the executor names it
	stopNode context.CancelFunc
}

func newLoop(t *testing.T) *loop {
	t.Helper()
	l := &loop{t: t}
	l.cpCases = filepath.Join(t.TempDir(), "cases")
	l.cpCase = filepath.Join(l.cpCases, "in_1")
	l.nodeRoot = t.TempDir()
	for _, d := range []string{".zrcin/skills/x", ".zrcin/inputs/in_1/.zrcin", ".zrcin/kb/entries", ".zrcin/access", ".zrcin/briefs", ".zrcin/media", ".ops/tasks"} {
		if err := os.MkdirAll(filepath.Join(l.cpCase, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	l.reg, _ = OpenRegistry("")
	node, token, err := l.reg.Issue("lab", "203.0.113.10")
	if err != nil {
		t.Fatal(err)
	}
	l.nodeID = "scan_" + node.ID
	l.face = &Face{Registry: l.reg, Queue: NewQueue(), Sync: &CaseSync{},
		Locate: func(dir string) (string, bool) { return "p1", dir == l.cpCase }, Logf: t.Logf}
	l.server = httptest.NewServer(l.face)
	t.Cleanup(l.server.Close)
	l.client = &Client{Base: l.server.URL, Token: token, HTTP: l.server.Client()}
	l.agent = NewAgent(l.client, t.Logf)
	// Both sides share one filesystem here; the node keeps the cases under
	// its own root, at the same relative place.
	l.agent.Local = map[string]string{l.cpCases: l.nodeRoot}
	l.coord = NewCoordinator(l.reg, l.face.Queue)
	l.coord.AckWait = 5 * time.Second
	l.coord.Logf = t.Logf
	return l
}

// startNode runs the node's command loop until the test ends.
func (l *loop) startNode() {
	ctx, cancel := context.WithCancel(context.Background())
	l.stopNode = cancel
	go func() {
		for ctx.Err() == nil {
			cmd, ok, err := l.client.Next(ctx, 20*time.Second)
			if err != nil {
				if ctx.Err() == nil {
					l.t.Logf("node: next: %v", err)
					time.Sleep(20 * time.Millisecond)
				}
				continue
			}
			if !ok {
				continue
			}
			ack := l.agent.Handle(ctx, cmd)
			l.t.Logf("node: %s %s -> ok=%v %s", cmd.Kind, filepath.Base(cmd.Case), ack.OK, ack.Error)
			if err := l.client.Ack(ctx, ack); err != nil {
				l.t.Logf("node: ack: %v", err)
			}
		}
	}()
	l.t.Cleanup(cancel)
}

// nodeCase is where the case lives on the node.
func (l *loop) nodeCase() string { return filepath.Join(l.nodeRoot, "in_1") }

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// A run on a deployed node, from the control plane's side: the node is
// given the case, does its work, and what it wrote is back before anything
// reads it.
func TestRunOnADeployedNodeMovesTheCaseBothWays(t *testing.T) {
	l := newLoop(t)
	l.startNode()
	// What the control plane wrote for the run.
	put(t, filepath.Join(l.cpCase, ".zrcin/skills/x/SKILL.md"), "skill")
	put(t, filepath.Join(l.cpCase, ".zrcin/inputs/in_1/graph.json"), `{"graph":1}`)
	put(t, filepath.Join(l.cpCase, ".zrcin/kb/entries/a.json"), `{"id":"a","title":"A"}`)
	put(t, filepath.Join(l.cpCase, ".zrcin/access/index.json"), `{"index":1}`)
	put(t, filepath.Join(l.cpCase, ".zrcin/run-input.json"), `{"state":"ready"}`)
	// What stays here.
	put(t, filepath.Join(l.cpCase, ".zrcin/identity.json"), `{"secret":1}`)
	put(t, filepath.Join(l.cpCase, ".zrcin/auth"), "Bearer run-token")
	put(t, filepath.Join(l.cpCase, ".zrcin/facts.offset"), "0")
	put(t, filepath.Join(l.cpCase, ".zrcin/briefs/r_1.md"), "brief")
	put(t, filepath.Join(l.cpCase, ".zrcin/media/x.png"), "png")
	put(t, filepath.Join(l.cpCase, ".ops/tasks/t.json"), "ticket")

	if !l.coord.Deployed(l.nodeID) || l.coord.Deployed("local") || l.coord.Deployed("scan_nobody") {
		t.Fatal("只有已部署的节点走文件同步")
	}
	if err := l.coord.Prepare(context.Background(), l.nodeID, l.cpCase); err != nil {
		t.Fatalf("准备：%v", err)
	}
	nc := l.nodeCase()
	for _, rel := range []string{".zrcin/skills/x/SKILL.md", ".zrcin/inputs/in_1/graph.json", ".zrcin/kb/entries/a.json", ".zrcin/access/index.json", ".zrcin/run-input.json"} {
		if _, ok := read(t, filepath.Join(nc, rel)); !ok {
			t.Errorf("节点上缺少 %s", rel)
		}
	}
	for _, rel := range []string{".zrcin/identity.json", ".zrcin/auth", ".zrcin/facts.offset", ".zrcin/briefs/r_1.md", ".zrcin/media/x.png", ".ops/tasks/t.json"} {
		if _, ok := read(t, filepath.Join(nc, rel)); ok {
			t.Errorf("节点上不该有 %s", rel)
		}
	}

	// The run on the node: evidence at the case root, its note, its
	// declarations — and, to see it refused, an attempt on a file the
	// control plane owns.
	put(t, filepath.Join(nc, "raw/proof.txt"), "GET /login 200")
	put(t, filepath.Join(nc, ".zrcin/worker-note.md"), "found the login page")
	put(t, filepath.Join(nc, ".zrcin/facts.jsonl"), `{"kind":"clue"}`+"\n")
	put(t, filepath.Join(nc, ".zrcin/access/index.json"), `{"index":"rewritten"}`)
	put(t, filepath.Join(nc, ".zrcin/run-input.json"), `{"state":"rewritten"}`)

	if err := l.coord.Flush(context.Background(), l.nodeID, l.cpCase); err != nil {
		t.Fatalf("回推：%v", err)
	}
	for rel, want := range map[string]string{
		"raw/proof.txt":            "GET /login 200",
		".zrcin/worker-note.md":    "found the login page",
		".zrcin/facts.jsonl":       `{"kind":"clue"}` + "\n",
		".zrcin/access/index.json": `{"index":1}`,
		".zrcin/run-input.json":    `{"state":"ready"}`,
		".zrcin/identity.json":     `{"secret":1}`,
		".zrcin/auth":              "Bearer run-token",
	} {
		if got, _ := read(t, filepath.Join(l.cpCase, rel)); got != want {
			t.Errorf("控制面上的 %s = %q，想要 %q", rel, got, want)
		}
	}

	// Nothing changed: a flush sends nothing. One named path: only that.
	up, err := l.agent.flush(context.Background(), l.cpCase, nil)
	if err != nil || up.Files != 0 {
		t.Fatalf("没有变化时不该再传：%+v %v", up, err)
	}
	put(t, filepath.Join(nc, "raw/second.txt"), "second")
	put(t, filepath.Join(nc, "raw/third.txt"), "third")
	up, err = l.agent.flush(context.Background(), l.cpCase, []string{"raw/second.txt"})
	if err != nil || up.Files != 1 {
		t.Fatalf("只该传点名的那一个：%+v %v", up, err)
	}
	if _, ok := read(t, filepath.Join(l.cpCase, "raw/second.txt")); !ok {
		t.Error("点名的文件没有到控制面")
	}
	if _, ok := read(t, filepath.Join(l.cpCase, "raw/third.txt")); ok {
		t.Error("没点名的文件不该被传")
	}
	// A path asked for that the node does not have is named in the error.
	if err := l.coord.Flush(context.Background(), l.nodeID, l.cpCase, "raw/absent.txt"); err == nil || !strings.Contains(err.Error(), "raw/absent.txt") {
		t.Fatalf("缺的文件应当被点名：%v", err)
	}

	// The file the named flush left behind goes with a full one.
	if up, err := l.agent.flush(context.Background(), l.cpCase, nil); err != nil || up.Files != 1 {
		t.Fatalf("没点名的那一个应当在整次回推里到控制面：%+v %v", up, err)
	}
	if _, ok := read(t, filepath.Join(l.cpCase, "raw/third.txt")); !ok {
		t.Error("整次回推没有带上它")
	}
	// The control plane changes an input; the next prepare brings it over.
	put(t, filepath.Join(l.cpCase, ".zrcin/inputs/in_1/graph.json"), `{"graph":2}`)
	if err := l.coord.Prepare(context.Background(), l.nodeID, l.cpCase); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(t, filepath.Join(nc, ".zrcin/inputs/in_1/graph.json")); got != `{"graph":2}` {
		t.Fatalf("节点上的输入没有更新：%q", got)
	}
	// The node's own earlier work survives a prepare.
	if _, ok := read(t, filepath.Join(nc, "raw/proof.txt")); !ok {
		t.Error("节点上自己的产出不该被准备覆盖掉")
	}
	// After a prepare the down-going files count as sent: a flush sends nothing.
	if up, err := l.agent.flush(context.Background(), l.cpCase, nil); err != nil || up.Files != 0 {
		t.Fatalf("准备之后不该把控制面的文件传回去：%+v %v", up, err)
	}
}

// A node that is deployed but not answering fails the prepare with that
// reason; a case that is not this instance's fails with the face's.
func TestCoordinatorReportsWhyAPrepareFailed(t *testing.T) {
	l := newLoop(t)
	l.coord.AckWait = 150 * time.Millisecond
	err := l.coord.Prepare(context.Background(), l.nodeID, l.cpCase)
	if !errors.Is(err, ErrNodeAway) {
		t.Fatalf("节点没在取命令应当报不在线：%v", err)
	}
	if err := l.coord.Prepare(context.Background(), "local", l.cpCase); !errors.Is(err, ErrNoRecord) {
		t.Fatalf("没部署的节点应当报没有记录：%v", err)
	}
	l.startNode()
	other := filepath.Join(l.cpCases, "in_other")
	if err := l.coord.Prepare(context.Background(), l.nodeID, other); !errors.Is(err, ErrNodeFailed) || !strings.Contains(err.Error(), "不是这个实例的案例目录") {
		t.Fatalf("别的目录应当被拒绝并带回原因：%v", err)
	}
}

// 复现：上传按请求体原样收，节点就能把文件写进控制面自己的文件里（身份、凭据、
// 声明游标），或者逃出案例目录。每一段的路径都要过同一套规则，违者整段拒绝并点名。
func TestUploadRefusesPathsTheNodeMayNotWrite(t *testing.T) {
	l := newLoop(t)
	_, token, _ := l.reg.Issue("lab", "")
	put(t, filepath.Join(l.cpCase, ".zrcin/identity.json"), `{"secret":1}`)
	put(t, filepath.Join(l.cpCases, "neighbour.txt"), "neighbour")
	client := &Client{Base: l.server.URL, Token: token, HTTP: l.server.Client()}
	upload := func(rels ...string) *http.Response {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		for _, rel := range rels {
			part, _ := mw.CreatePart(map[string][]string{
				"Content-Disposition": {`form-data; name="file"; filename="x"`},
				"X-Zrcin-Path":        {rel},
			})
			part.Write([]byte("from the node"))
		}
		mw.Close()
		req, _ := http.NewRequest(http.MethodPost, l.server.URL+FacePrefix+"case/files?case="+urlQuery(l.cpCase), &body)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := client.client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	for name, rel := range map[string]string{
		"运行身份": ".zrcin/identity.json",
		"凭据":   ".zrcin/auth",
		"声明游标": ".zrcin/facts.offset",
		"任务书":  ".zrcin/briefs/r_2.md",
		"命令票":  ".ops/tasks/t.json",
		"上行文件": ".zrcin/skills/x/SKILL.md",
		"逃出案例": "../neighbour.txt",
		"绝对路径": "/etc/passwd",
	} {
		if resp := upload(rel); resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s：%s 应当 422，得到 %d", name, rel, resp.StatusCode)
		}
	}
	if got, _ := read(t, filepath.Join(l.cpCase, ".zrcin/identity.json")); got != `{"secret":1}` {
		t.Errorf("运行身份被改写：%q", got)
	}
	if got, ok := read(t, filepath.Join(l.cpCases, "neighbour.txt")); !ok || got != "neighbour" {
		t.Errorf("案例之外的文件被动了：%q %v", got, ok)
	}
	// A good file among them is stored, up to the bad one.
	if resp := upload("raw/ok.txt"); resp.StatusCode != http.StatusOK {
		t.Errorf("合法文件应当收下，得到 %d", resp.StatusCode)
	}
	if _, ok := read(t, filepath.Join(l.cpCase, "raw/ok.txt")); !ok {
		t.Error("合法文件没有落盘")
	}
}

// Going over a limit is an error with the file named, on both sides; the
// file is not silently dropped and not silently truncated.
func TestLimitsAreReportedNotDropped(t *testing.T) {
	oldFile, oldFlush := MaxFileBytes, MaxFlushBytes
	MaxFileBytes, MaxFlushBytes = 1<<10, 4<<10
	t.Cleanup(func() { MaxFileBytes, MaxFlushBytes = oldFile, oldFlush })
	l := newLoop(t)
	l.startNode()
	big := strings.Repeat("x", 2048)
	put(t, filepath.Join(l.nodeCase(), "raw/big.txt"), big)
	up, err := l.agent.flush(context.Background(), l.cpCase, nil)
	if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "raw/big.txt") || up.Files != 0 {
		t.Fatalf("超限文件应当在节点一侧被点名拒绝：%+v %v", up, err)
	}
	if _, ok := read(t, filepath.Join(l.cpCase, "raw/big.txt")); ok {
		t.Fatal("超限的文件不该到控制面")
	}

	// Straight at the face: a body over the limit of one upload.
	_, token, _ := l.reg.Issue("lab", "")
	client := &Client{Base: l.server.URL, Token: token, HTTP: l.server.Client()}
	_, err = client.Upload(context.Background(), l.cpCase, []UpFile{{Rel: "raw/a.txt", Path: filepath.Join(l.nodeCase(), "raw/big.txt")}})
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "413") {
		t.Fatalf("控制面应当以 413 拒绝并在错误里说明：%v", err)
	}
}

// The archive is taken only as regular files with case-relative paths.
func TestExtractRefusesWhatIsNotAPlainFileInside(t *testing.T) {
	build := func(name string, typeflag byte) []byte {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: typeflag, Size: 3, Mode: 0o644})
		tw.Write([]byte("abc"))
		tw.Close()
		gz.Close()
		return buf.Bytes()
	}
	dir := t.TempDir()
	absOutside := filepath.Join(t.TempDir(), "out.txt")
	for name, body := range map[string][]byte{
		"逃出目录": build("../out.txt", tar.TypeReg),
		"绝对路径": build(absOutside, tar.TypeReg),
		"符号链接": build("link.txt", tar.TypeSymlink),
	} {
		if _, err := Extract(dir, bytes.NewReader(body)); err == nil {
			t.Errorf("%s 应当被拒绝", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "out.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Error("逃出目录的文件被写了出来")
	}
	if _, err := os.Stat(absOutside); !errors.Is(err, os.ErrNotExist) {
		t.Error("绝对路径的文件被写了出来")
	}
	n, err := Extract(dir, bytes.NewReader(build("raw/ok.txt", tar.TypeReg)))
	if err != nil || n != 1 {
		t.Fatalf("普通文件应当被解出：%d %v", n, err)
	}
	if got, _ := read(t, filepath.Join(dir, "raw/ok.txt")); got != "abc" {
		t.Fatalf("内容不对：%q", got)
	}
}
