package api

// 旁路提问接口测试（sidequestion.go）。每条守住一个行为：200 往返（问题与
// 历史进转发体、记录追加、剩余递减）、各错误码、预算扣减与 0 关闭、记录
// 追加与重读。
import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/ws"
	pb "github.com/chainreactors/cyber/aop"
	sidequestion "github.com/chainreactors/cyber/exts/4zsidequestion"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// sideQuestionHub answers the side-question namespace like the node does and
// records the last ask, so a test can pin what the shell forwarded.
type sideQuestionHub struct {
	t *testing.T

	mu   sync.Mutex
	deny *pb.ProtocolError
	// hang 非 nil：收到 ask 后不回复，阻塞到通道关闭——丙-4 的挂住节点。
	hang     chan struct{}
	lastAsk  *sidequestion.AskRequest
	sessions []string
}

func (h *sideQuestionHub) handler(w http.ResponseWriter, r *http.Request) {
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	defer conn.Close()
	for {
		raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var env pb.Envelope
		if proto.Unmarshal(raw, &env) != nil || env.Payload == nil {
			continue
		}
		var msg sidequestion.ProtocolMessage
		if env.Payload.UnmarshalTo(&msg) != nil {
			continue
		}
		ask := msg.GetAsk()
		if ask == nil {
			continue
		}
		h.mu.Lock()
		h.lastAsk = ask
		deny := h.deny
		hang := h.hang
		h.sessions = append(h.sessions, ask.GetSessionId())
		h.mu.Unlock()
		if hang != nil {
			// 丙-4：挂住的节点——不回复，直到测试放行。
			<-hang
			return
		}
		if deny != nil {
			h.reply(conn, env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{ProtocolError: deny}})
			continue
		}
		h.reply(conn, env.Id, &sidequestion.ProtocolMessage{Message: &sidequestion.ProtocolMessage_Answer{Answer: &sidequestion.Answer{
			Text: "回答文本", OmittedToolResults: 1, InputTokens: 10, OutputTokens: 2, TotalTokens: 12,
		}}})
	}
}

func (h *sideQuestionHub) reply(conn *ws.Conn, replyTo string, msg proto.Message) {
	h.t.Helper()
	payload, err := anypb.New(msg)
	if err != nil {
		h.t.Errorf("side question reply payload: %v", err)
		return
	}
	raw, err := proto.Marshal(&pb.Envelope{Id: "reply", ReplyTo: replyTo, Payload: payload})
	if err != nil {
		h.t.Errorf("side question reply envelope: %v", err)
		return
	}
	_ = conn.WriteBinary(raw)
}

func (h *sideQuestionHub) lastRequest() *sidequestion.AskRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastAsk
}

// sideQuestionServer is a project with one live run on sess-1 whose node is
// the fake hub (the jev fixture shape), plus a quota the test controls.
func sideQuestionServer(t *testing.T, hub *sideQuestionHub, quota int) *Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(hub.handler))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, &guardrailExec{endpoint: srv.URL}, dir, filepath.Join(dir, "cases"))
	s.SideQuestionQuota = func() int { return quota }
	in, err := st.CreateIntent(model.Intent{Title: "旁路提问测试"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning, SessionID: "sess-1", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return s
}

func sideQuestionPost(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/sessions/sess-1/side-question", strings.NewReader(body))
	request.SetPathValue("id", "sess-1")
	recorder := httptest.NewRecorder()
	s.sideQuestionAsk(recorder, request)
	return recorder
}

// TestSideQuestionAskRoundTrip pins the happy path: the ask forwards with the
// question and the replayed history, the answer rides back with usage, the
// record is appended, and the remaining count decreases.
func TestSideQuestionAskRoundTrip(t *testing.T) {
	hub := &sideQuestionHub{t: t}
	s := sideQuestionServer(t, hub, 5)
	if err := s.appendSideQuestionRecord("run-0", &SideQuestionRecord{Question: "早前的问题", Answer: "早前的回答"}); err != nil {
		t.Fatal(err)
	}
	// The pre-seeded record belongs to a different run, so the quota sees none.
	recorder := sideQuestionPost(t, s, `{"question":"现在进展如何"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	ask := hub.lastRequest()
	if ask == nil || ask.GetQuestion() != "现在进展如何" || ask.GetSessionId() != "sess-1" {
		t.Fatalf("forwarded ask = %+v", ask)
	}
	if len(ask.GetHistory()) != 0 {
		t.Fatalf("another run's history leaked: %+v", ask.GetHistory())
	}
	var payload sideQuestionAskResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Text != "回答文本" || payload.OmittedToolResults != 1 || payload.TotalTokens != 12 || payload.Remaining != 4 {
		t.Fatalf("payload = %+v", payload)
	}
	records := s.readSideQuestionRecords(runIDForSession(t, s, "sess-1"))
	if len(records) != 1 || records[0].Version != 1 || records[0].Question != "现在进展如何" || records[0].Answer != "回答文本" {
		t.Fatalf("records = %+v", records)
	}

	// A second ask replays the first exchange as history.
	if recorder := sideQuestionPost(t, s, `{"question":"再问一句"}`); recorder.Code != http.StatusOK {
		t.Fatalf("second ask status = %d", recorder.Code)
	}
	ask = hub.lastRequest()
	if len(ask.GetHistory()) != 1 || ask.GetHistory()[0].GetQuestion() != "现在进展如何" {
		t.Fatalf("history not replayed: %+v", ask.GetHistory())
	}
}

func runIDForSession(t *testing.T, s *Server, sessionID string) string {
	t.Helper()
	run, ok := s.runForSession(sessionID)
	if !ok {
		t.Fatal("fixture run missing")
	}
	return run.ID
}

// TestSideQuestionHistoryLimitReplaysRecent pins the replay cap: only the
// most recent exchanges travel to the engine, oldest first.
func TestSideQuestionHistoryLimitReplaysRecent(t *testing.T) {
	hub := &sideQuestionHub{t: t}
	s := sideQuestionServer(t, hub, 50)
	runID := runIDForSession(t, s, "sess-1")
	for i := 0; i < sideQuestionHistoryLimit+3; i++ {
		if err := s.appendSideQuestionRecord(runID, &SideQuestionRecord{
			Question: fmtQuestion(i), Answer: "答",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if recorder := sideQuestionPost(t, s, `{"question":"最后一句"}`); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	ask := hub.lastRequest()
	if len(ask.GetHistory()) != sideQuestionHistoryLimit {
		t.Fatalf("history = %d want %d", len(ask.GetHistory()), sideQuestionHistoryLimit)
	}
	if ask.GetHistory()[0].GetQuestion() != fmtQuestion(3) {
		t.Fatalf("oldest replayed = %q want %q", ask.GetHistory()[0].GetQuestion(), fmtQuestion(3))
	}
}

func fmtQuestion(i int) string { return "问题" + string(rune('a'+i)) }

// TestSideQuestionTimeoutReleasesTheRunLock 丙-4 复现：节点挂住时，完成上限
// 必须在时限内把这次提问收掉（500、文案说明是超时），并释放 per-run 锁——
// 若锁被超时请求占死，下一次提问拿不到结果，测试在 2s 处失败。
func TestSideQuestionTimeoutReleasesTheRunLock(t *testing.T) {
	hub := &sideQuestionHub{t: t, hang: make(chan struct{})}
	s := sideQuestionServer(t, hub, 10)
	s.SideQuestionTimeout = 60 * time.Millisecond

	rec := sideQuestionPost(t, s, `{"question":"挂住的问题"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%s, want 500", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "超时") {
		t.Fatalf("body = %s, want the timeout copy", rec.Body.String())
	}

	// 放行挂住的节点，再问一次：锁必须已经释放。
	hub.mu.Lock()
	close(hub.hang)
	hub.hang = nil
	hub.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- sideQuestionPost(t, s, `{"question":"下一次提问"}`) }()
	select {
	case rec := <-done:
		if rec.Code != http.StatusOK {
			t.Fatalf("second ask status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第二次提问没有完成：per-run 锁被超时的第一次请求占死")
	}
}

// TestSideQuestionVersionSurvivesTornAndSwallowedLines 丙-3 复现：崩溃恢复后的
// 记录文件可能带着一条撕行（无换行尾）和被胶住的残行（完整行、非法 JSON——
// 它吞掉了当时的版本号，行数已经数不到它）。version 必须取已读记录里的最大
// 版本号加一，不是行数加一：这里已读记录只有版本 2，按行数算下一条会复用 2
// （与文件里已有的版本 2 撞车，前端列表的 key 也撞），按最大版本号算才是 3。
func TestSideQuestionVersionSurvivesTornAndSwallowedLines(t *testing.T) {
	s := sideQuestionServer(t, &sideQuestionHub{t: t}, 10)
	runID := runIDForSession(t, s, "sess-1")
	if err := os.MkdirAll(s.sideQuestionRecordsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "" +
		`{"version":2,"quest{"version":2,"at":"2026-12-09T00:00:00Z","question":"第二条","answer":"答"}` + "\n" + // 胶住的残行：完整行、非法 JSON
		`{"version":2,"at":"2026-12-09T00:00:00Z","question":"第二条","answer":"答"}` + "\n" + // 恢复后写成的完整记录
		`{"version":2,"quest` // 又一次崩溃留下的撕行（无换行尾）
	if err := os.WriteFile(s.sideQuestionRecordsPath(runID), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	record := SideQuestionRecord{Question: "第三条", Answer: "答"}
	if err := s.appendSideQuestionRecord(runID, &record); err != nil {
		t.Fatal(err)
	}
	if record.Version != 3 {
		t.Fatalf("version = %d, want 3（2 是被残行吞掉的版本号，按行数算会复用它）", record.Version)
	}
	records := s.readSideQuestionRecords(runID)
	seen := map[int]bool{}
	for _, prior := range records {
		if seen[prior.Version] {
			t.Fatalf("duplicate version %d in %v", prior.Version, records)
		}
		seen[prior.Version] = true
	}
	if len(records) != 2 || records[1].Question != "第三条" {
		t.Fatalf("records = %+v, want the recovered v2 plus the new v3", records)
	}
}

// TestSideQuestionBudgetAndClose pins the quota rules: the count decrements
// per answer, exhaustion is 429 with remaining 0, and a zero quota closes the
// endpoint before any model call.
func TestSideQuestionBudgetAndClose(t *testing.T) {
	hub := &sideQuestionHub{t: t}
	s := sideQuestionServer(t, hub, 1)
	if recorder := sideQuestionPost(t, s, `{"question":"唯一一次"}`); recorder.Code != http.StatusOK {
		t.Fatalf("first ask status = %d", recorder.Code)
	}
	recorder := sideQuestionPost(t, s, `{"question":"第二次"}`)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("exhausted status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Error     string `json:"error"`
		Remaining int    `json:"remaining"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Remaining != 0 || payload.Error == "" {
		t.Fatalf("payload = %+v", payload)
	}
	if hub.lastRequest().GetQuestion() != "唯一一次" {
		t.Fatal("the refused ask reached the node")
	}

	closed := &sideQuestionHub{t: t}
	s0 := sideQuestionServer(t, closed, 0)
	recorder = sideQuestionPost(t, s0, `{"question":"关着还问"}`)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("closed status = %d", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "已关闭") == false {
		t.Fatalf("closed reason missing: %s", recorder.Body.String())
	}
	if closed.lastRequest() != nil {
		t.Fatal("closed endpoint reached the node")
	}
	list := httptest.NewRequest(http.MethodGet, "/api/sessions/sess-1/side-questions", nil)
	list.SetPathValue("id", "sess-1")
	listRecorder := httptest.NewRecorder()
	s0.sideQuestionList(listRecorder, list)
	var listing sideQuestionListResponse
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if listing.Remaining != 0 || listing.Quota != 0 {
		t.Fatalf("closed listing = %+v", listing)
	}
}

// TestSideQuestionStatuses pins 400/403/404/409/413/422/429/500: the node's
// structured SIDE_QUESTION_* codes map onto statuses (sideq-s2), each reason
// travels verbatim.
func TestSideQuestionStatuses(t *testing.T) {
	t.Run("empty question is 400", func(t *testing.T) {
		s := sideQuestionServer(t, &sideQuestionHub{t: t}, 5)
		if recorder := sideQuestionPost(t, s, `{"question":"  "}`); recorder.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", recorder.Code)
		}
	})
	t.Run("unknown session is 404", func(t *testing.T) {
		s := sideQuestionServer(t, &sideQuestionHub{t: t}, 5)
		request := httptest.NewRequest(http.MethodPost, "/api/sessions/sess-x/side-question", strings.NewReader(`{"question":"在吗"}`))
		request.SetPathValue("id", "sess-x")
		recorder := httptest.NewRecorder()
		s.sideQuestionAsk(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("status = %d", recorder.Code)
		}
	})
	t.Run("harness session is 403", func(t *testing.T) {
		s := sideQuestionServer(t, &sideQuestionHub{t: t}, 5)
		request := httptest.NewRequest(http.MethodPost, "/api/sessions/sess-1/side-question", strings.NewReader(`{"question":"在吗"}`))
		request.SetPathValue("id", "sess-1")
		// 参与者身份走 identityOf；这里直接挂 agent surface 标记，同一判定的另一半。
		request = request.WithContext(WithAgentSurface(request.Context()))
		recorder := httptest.NewRecorder()
		s.sideQuestionAsk(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("status = %d", recorder.Code)
		}
	})
	// 上下文超预算是 413 不是 429：不是次数问题，前端据状态码区分——429 才
	// 是次数耗尽；413 显示原因、保留输入、不动剩余次数。类别由 code 表达
	// （SIDE_QUESTION_BUDGET），不再匹配文案。
	t.Run("engine budget error is 413 with the node's reason", func(t *testing.T) {
		hub := &sideQuestionHub{t: t, deny: &pb.ProtocolError{Code: "SIDE_QUESTION_BUDGET", Message: "旁路上下文压缩后仍超过模型预算，请缩小问题范围"}}
		s := sideQuestionServer(t, hub, 5)
		recorder := sideQuestionPost(t, s, `{"question":"很宽的问题"}`)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
		}
		if !strings.Contains(recorder.Body.String(), "旁路上下文压缩后仍超过模型预算") {
			t.Fatalf("engine reason not passed through: %s", recorder.Body.String())
		}
	})
	// 输出上限（finish reason=length）是 422：重试同样截断，前端提示缩小问题。
	t.Run("output limit is 422", func(t *testing.T) {
		hub := &sideQuestionHub{t: t, deny: &pb.ProtocolError{Code: "SIDE_QUESTION_OUTPUT_LIMIT", Message: "旁路回答达到输出上限，可能不完整；请缩小问题后重试"}}
		s := sideQuestionServer(t, hub, 5)
		recorder := sideQuestionPost(t, s, `{"question":"要长回答的问题"}`)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
		}
	})
	t.Run("provider-less session is 409", func(t *testing.T) {
		hub := &sideQuestionHub{t: t, deny: &pb.ProtocolError{Code: "SIDE_QUESTION_NO_PROVIDER", Message: `no model provider on this session (session "sess-1")`}}
		s := sideQuestionServer(t, hub, 5)
		recorder := sideQuestionPost(t, s, `{"question":"在吗"}`)
		if recorder.Code != http.StatusConflict {
			t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
		}
	})
	// 节点不认识该会话现在是 404——以前宿主把 code 抹平成 FAILED，这里落到 500。
	t.Run("node-side unknown session is 404", func(t *testing.T) {
		hub := &sideQuestionHub{t: t, deny: &pb.ProtocolError{Code: "SIDE_QUESTION_NOT_FOUND", Message: "session is not open on this node"}}
		s := sideQuestionServer(t, hub, 5)
		recorder := sideQuestionPost(t, s, `{"question":"在吗"}`)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
		}
	})
	// 其余类别（含 FAILED）500 带前缀：completion 失败不再因文案碰巧含
	// provider 而变 409。
	t.Run("generic failure is 500 with the prefix", func(t *testing.T) {
		hub := &sideQuestionHub{t: t, deny: &pb.ProtocolError{Code: "SIDE_QUESTION_FAILED", Message: "side question completion: provider 炸了"}}
		s := sideQuestionServer(t, hub, 5)
		recorder := sideQuestionPost(t, s, `{"question":"在吗"}`)
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
		}
		if !strings.Contains(recorder.Body.String(), "旁路提问失败：") {
			t.Fatalf("prefix missing: %s", recorder.Body.String())
		}
	})
	t.Run("record append and reread keep order", func(t *testing.T) {
		hub := &sideQuestionHub{t: t}
		s := sideQuestionServer(t, hub, 5)
		runID := runIDForSession(t, s, "sess-1")
		for i := 0; i < 3; i++ {
			if err := s.appendSideQuestionRecord(runID, &SideQuestionRecord{Question: fmtQuestion(i), Answer: "答"}); err != nil {
				t.Fatal(err)
			}
		}
		records := s.readSideQuestionRecords(runID)
		if len(records) != 3 || records[0].Version != 1 || records[2].Version != 3 || records[2].Question != fmtQuestion(2) {
			t.Fatalf("records = %+v", records)
		}
		list := httptest.NewRequest(http.MethodGet, "/api/sessions/sess-1/side-questions", nil)
		list.SetPathValue("id", "sess-1")
		listRecorder := httptest.NewRecorder()
		s.sideQuestionList(listRecorder, list)
		var listing sideQuestionListResponse
		if err := json.Unmarshal(listRecorder.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		if len(listing.Items) != 3 || listing.Remaining != 2 || listing.Quota != 5 {
			t.Fatalf("listing = %+v", listing)
		}
	})
}

// U1 的复现：配额 2、已用 1 时两个并发请求——读计数与追加原本不在同一临界
// 区，两个请求都能读到 1、都放行、都追加，预算被突破且 version 重复。修复
// 后同一 run 的提问串行化：恰一个 200、一个 429，记录恰好 2 条且 version
// 是 1、2 各一条。
func TestSideQuestionConcurrentAskRespectsBudget(t *testing.T) {
	s := sideQuestionServer(t, &sideQuestionHub{t: t}, 2)
	// 预灌必须落在会话对应的真实 run 文件上：ask 的计数读的就是那一份。
	if err := s.appendSideQuestionRecord(runIDForSession(t, s, "sess-1"), &SideQuestionRecord{Question: "第一条", Answer: "答"}); err != nil {
		t.Fatal(err)
	}

	const workers = 2
	results := make(chan int, workers)
	for i := 0; i < workers; i++ {
		go func() {
			rec := sideQuestionPost(t, s, `{"question":"并发提问"}`)
			results <- rec.Code
		}()
	}
	codes := map[int]int{}
	for i := 0; i < workers; i++ {
		codes[<-results]++
	}
	if codes[http.StatusOK] != 1 || codes[http.StatusTooManyRequests] != 1 {
		t.Fatalf("codes = %v, want exactly one 200 and one 429", codes)
	}
	records := s.readSideQuestionRecords(runIDForSession(t, s, "sess-1"))
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2", len(records))
	}
	seen := map[int]bool{}
	for _, r := range records {
		if seen[r.Version] {
			t.Fatalf("duplicate version %d: %+v", r.Version, records)
		}
		seen[r.Version] = true
	}
}

// U2 的复现：复核者凭据（auth 门的 reviewer 标记）对本项目会话发起旁路
// 提问、读问答记录都要 403——复核角色的边界是只读原件，看不到既有复核
// 推理（评审 U2）。
func TestSideQuestionRejectsReviewer(t *testing.T) {
	s := sideQuestionServer(t, &sideQuestionHub{t: t}, 10)
	reviewer := WithReviewerSurface(context.Background())

	ask := httptest.NewRequest(http.MethodPost, "/api/sessions/sess-1/side-question", strings.NewReader(`{"question":"复核者的问题"}`))
	ask.SetPathValue("id", "sess-1")
	rec := httptest.NewRecorder()
	s.sideQuestionAsk(rec, ask.WithContext(reviewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reviewer ask = %d %s, want 403", rec.Code, rec.Body.String())
	}

	list := httptest.NewRequest(http.MethodGet, "/api/sessions/sess-1/side-questions", nil)
	list.SetPathValue("id", "sess-1")
	rec = httptest.NewRecorder()
	s.sideQuestionList(rec, list.WithContext(reviewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reviewer list = %d %s, want 403", rec.Code, rec.Body.String())
	}
}

// classifySideQuestionError 的表驱动（sideq-s2）：节点拒绝经 decodeReply 变成
// *aop.Refusal，按 code 分支，函数里没有任何文案匹配。非拒绝的普通错误
// （连接断开、超时）→ 500 带前缀。
func TestClassifySideQuestionError(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		status int
	}{
		{"not found is 404", "SIDE_QUESTION_NOT_FOUND", http.StatusNotFound},
		// 丙-1：缺 ask 的防御分支与宿主 REST 面一致（外壳自构请求不可达，
		// 但一旦到达就必须是 400，不是 500）。
		{"invalid argument is 400", "INVALID_ARGUMENT", http.StatusBadRequest},
		{"budget is 413", "SIDE_QUESTION_BUDGET", http.StatusRequestEntityTooLarge},
		{"output limit is 422", "SIDE_QUESTION_OUTPUT_LIMIT", http.StatusUnprocessableEntity},
		{"no provider is 409", "SIDE_QUESTION_NO_PROVIDER", http.StatusConflict},
		{"failed is 500", "SIDE_QUESTION_FAILED", http.StatusInternalServerError},
		{"unknown upstream code is 500", "SIDE_QUESTION_WHATEVER", http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := &aop.Refusal{Code: tc.code, Message: "节点的原文"}
			status, message := classifySideQuestionError(err)
			if status != tc.status {
				t.Fatalf("%s: status = %d want %d", tc.code, status, tc.status)
			}
			// 节点的原文照旧原样带出（decodeReply 的整段文本）。
			if !strings.Contains(message, "节点的原文") {
				t.Fatalf("%s: message = %q", tc.code, message)
			}
		})
	}
	t.Run("a plain error is 500 with the prefix", func(t *testing.T) {
		status, message := classifySideQuestionError(errors.New("aop: 连接已断开"))
		if status != http.StatusInternalServerError || !strings.HasPrefix(message, "旁路提问失败：") {
			t.Fatalf("plain error = %d %q", status, message)
		}
	})
}
