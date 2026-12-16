package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// sideFixture 是旁路提问的测试台：临时账本 + 一个 running 状态的执行 run
// （带 journal），模型是一个可编程的本地假网关（可阻塞、计数、检查请求消息）。
type sideFixture struct {
	s   *Server
	mux *http.ServeMux
	run model.Run

	mu       sync.Mutex
	calls    [][]modelclient.Message
	release  chan struct{} // 关闭才放行模型请求；nil 表示直接放行
	respText string
}

func newSideFixture(t *testing.T, journal string) *sideFixture {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	intent, err := st.CreateIntent(model.Intent{Title: "内网横移", Description: "从跳板机向 10.0.0.0/24 横移"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{IntentID: intent.ID, Kind: "host", Title: "10.0.0.5 存在弱口令", Summary: "admin/admin 可登录"}); err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: intent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if journal != "" {
		dir := filepath.Join(root, "runs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, run.ID+".jsonl"), []byte(journal), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := New(st, nil, root, root)
	// 直连 handler 时 PathValue 取不到路径参数，走真实路由表。
	mux := http.NewServeMux()
	srv.Register(mux)
	f := &sideFixture{s: srv, mux: mux, run: run, respText: "旁路回答"}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []modelclient.Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.calls = append(f.calls, req.Messages)
		release := f.release
		f.mu.Unlock()
		if release != nil {
			<-release
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "fake-model",
			"choices": []map[string]any{{
				"message":       map[string]any{"content": f.respText},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 3, "total_tokens": 14},
		})
	}))
	t.Cleanup(gw.Close)
	client, err := modelclient.NewWithProvider(gw.URL, "k", "fake-model", "openai")
	if err != nil {
		t.Fatal(err)
	}
	f.s.SideModelClient = func() (*modelclient.Client, error) { return client, nil }
	return f
}

func (f *sideFixture) callsCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *sideFixture) post(t *testing.T, question, clientID string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"question": question, "client_request_id": clientID})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/runs/"+f.run.ID+"/side-questions", strings.NewReader(string(body)))
	f.mux.ServeHTTP(rec, req)
	return rec
}

// sideExchange 是 SSE/JSON 里 Exchange 的解码形状。
type sideExchange struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	Sequence int64  `json:"sequence"`
	Usage    struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

func (e sideExchange) running() bool { return e.Status == "running" }

// waitForStatus 轮询直到该 run 的旁路记录离开 running（goroutine 异步落状态）。
func (f *sideFixture) waitForStatus(t *testing.T) sideExchange {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID+"/side-questions", nil))
		var out struct {
			Items []sideExchange `json:"items"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &out) == nil && len(out.Items) > 0 && !out.Items[0].running() {
			return out.Items[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("旁路提问 5 秒内未落定")
	return sideExchange{}
}

const sideJournal = `{"v":1,"kind":"message","role":"assistant","text":"已拿到跳板机权限"}
{"v":1,"kind":"tool_call","tool":"nmap","text":"10.0.0.0/24"}
{"v":1,"kind":"tool_result","tool":"nmap","ok":true,"text":"5 hosts up"}
{"v":1,"kind":"usage","tokens":100}
`

// 复现：同一 client_request_id 重发（网络重试）不得起第二次回答——幂等返回
// 同一条记录，模型只被调用一次。若不幂等，重试会对同一问题重复计费并产生
// 两条旁路记录。
func TestSideQuestionIdempotent(t *testing.T) {
	f := newSideFixture(t, sideJournal)
	r1 := f.post(t, "现在进展如何", "cid-1")
	if r1.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", r1.Code, r1.Body.String())
	}
	r2 := f.post(t, "现在进展如何", "cid-1")
	if r2.Code != http.StatusAccepted {
		t.Fatalf("retry = %d %s", r2.Code, r2.Body.String())
	}
	var a, b sideExchange
	_ = json.Unmarshal(r1.Body.Bytes(), &a)
	_ = json.Unmarshal(r2.Body.Bytes(), &b)
	if a.ID == "" || a.ID != b.ID {
		t.Fatalf("幂等重试返回了不同记录：%s vs %s", a.ID, b.ID)
	}
	final := f.waitForStatus(t)
	if final.Status != "completed" || final.Answer != "旁路回答" {
		t.Fatalf("final = %+v", final)
	}
	if f.callsCount() != 1 {
		t.Fatalf("模型被调用了 %d 次，want 1", f.callsCount())
	}
	// 用量单独记账：usage 落在旁路记录上，不进 run。
	if final.Usage.TotalTokens != 14 {
		t.Fatalf("usage = %+v", final.Usage)
	}
	if run, _ := f.s.Store.GetRun(f.run.ID); run.Usage.TotalTokens != 0 {
		t.Fatalf("旁路用量漏进了 run：%+v", run.Usage)
	}
}

// 复现：忙的 run 也能旁路——旁路与执行轮互不阻塞，也互不写同一份状态。
// run 停在 running，旁路照常起回答并完成。
func TestSideQuestionWorksWhileRunBusy(t *testing.T) {
	f := newSideFixture(t, sideJournal)
	if run, _ := f.s.Store.GetRun(f.run.ID); run.Status != model.StatusRunning {
		t.Fatalf("前置失败：run 状态 %s，want running", run.Status)
	}
	if rec := f.post(t, "扫描到几台主机", "cid-busy"); rec.Code != http.StatusAccepted {
		t.Fatalf("post = %d %s", rec.Code, rec.Body.String())
	}
	final := f.waitForStatus(t)
	if final.Status != "completed" {
		t.Fatalf("final = %+v", final)
	}
	// 上下文快照带了 journal 过程与意图材料：模型消息里应能看到。
	f.mu.Lock()
	msgs := f.calls[0]
	f.mu.Unlock()
	joined := ""
	for _, m := range msgs {
		joined += m.Content + "\n"
	}
	for _, want := range []string{"内网横移", "10.0.0.5 存在弱口令", "5 hosts up", "没有工具执行能力"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("旁路上下文缺 %q", want)
		}
	}
	// 无工具执行：请求消息里只允许 user/assistant 角色，没有工具块。
	for _, m := range msgs {
		if m.Role != "user" && m.Role != "assistant" {
			t.Fatalf("旁路消息带非对话角色 %q", m.Role)
		}
	}
}

// 复现：取消后不得写完整回答——非流式调用被取消时，模型文本随错误一起丢弃，
// 记录落为 cancelled 且 Answer 为空；否则半截回答会冒充完整回复。
func TestSideQuestionCancelDropsAnswer(t *testing.T) {
	f := newSideFixture(t, sideJournal)
	release := make(chan struct{})
	f.mu.Lock()
	f.release = release
	f.mu.Unlock()

	rec := f.post(t, "长时间的问题", "cid-cancel")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post = %d %s", rec.Code, rec.Body.String())
	}
	var started sideExchange
	_ = json.Unmarshal(rec.Body.Bytes(), &started)

	// 等模型请求真的发出（calls 计数出现），再取消。
	deadline := time.Now().Add(5 * time.Second)
	for f.callsCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	crec := httptest.NewRecorder()
	f.mux.ServeHTTP(crec, httptest.NewRequest(http.MethodPost, "/api/runs/"+f.run.ID+"/side-questions/"+started.ID+"/cancel", nil))
	if crec.Code != http.StatusOK {
		t.Fatalf("cancel = %d %s", crec.Code, crec.Body.String())
	}
	close(release) // 假网关随后返回，但 ctx 已取消：文本必须被丢弃

	final := f.waitForStatus(t)
	if final.Status != "cancelled" {
		t.Fatalf("status = %s (%s)", final.Status, final.Error)
	}
	if final.Answer != "" {
		t.Fatalf("取消后仍写了回答 %q", final.Answer)
	}
}

// 复现：SSE 按 sequence 回放（replay+live）；带 Last-Event-ID 续传时不重发
// 已收过的快照。终态记录重连仍能拿到完整历史。
func TestSideQuestionEventsReplay(t *testing.T) {
	f := newSideFixture(t, sideJournal)
	rec := f.post(t, "问题", "cid-sse")
	var started sideExchange
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	f.waitForStatus(t)

	fetch := func(lastEventID string) string {
		req := httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID+"/side-questions/"+started.ID+"/events", nil)
		if lastEventID != "" {
			req.Header.Set("Last-Event-ID", lastEventID)
		}
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	full := fetch("")
	if !strings.Contains(full, "event: snapshot") || !strings.Contains(full, `"status":"completed"`) || !strings.Contains(full, `"total_tokens":14`) {
		t.Fatalf("full stream = %s", full)
	}
	lastSeq := ""
	for _, line := range strings.Split(full, "\n") {
		if strings.HasPrefix(line, "id: ") {
			lastSeq = strings.TrimPrefix(line, "id: ")
		}
	}
	resumed := fetch(lastSeq)
	if strings.Contains(resumed, "event: snapshot") {
		t.Fatalf("Last-Event-ID 续传重发了已收快照：%s", resumed)
	}
}

// 复现：无法读取的 journal 行是错误不是静默跳过——版本不对时回答失败并写明
// 原因，不能带着残缺上下文给模型一个看似完整的现场。
func TestSideQuestionRefusesForeignJournalVersion(t *testing.T) {
	f := newSideFixture(t, `{"kind":"message","role":"assistant","text":"旧格式"}`)
	rec := f.post(t, "问题", "cid-version")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post = %d %s", rec.Code, rec.Body.String())
	}
	final := f.waitForStatus(t)
	if final.Status != "failed" || !strings.Contains(final.Error, "版本") {
		t.Fatalf("final = %+v", final)
	}
}
