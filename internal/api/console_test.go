package api

// Reproduction tests for the console assistant round and attachment uploads
// (docs/04 M1/M2/M4).
//
// Failures being guarded against: (1) an assistant round that dispatched or
// mutated the ledger beyond draft intents — the model only suggests, adopting
// is the operator's separate call; (2) drafts without acceptance criteria or
// provenance being silently accepted; (3) an attachment path pointing outside
// the case root being read into a prompt; (4) uploads silently landing in a
// directory the project export does not carry; (5) the round faking
// incremental output by slicing a finished reply — the model streams over
// SSE and the journal's deltas must be written per chunk, before the final
// message event.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func consoleTestServer(t *testing.T, modelReply string) (*Server, *httptest.Server, string) {
	t.Helper()
	return consoleTestServerFunc(t, func() string { return modelReply })
}

// consoleTestServerFunc is consoleTestServer with the reply evaluated when the
// model is called, so a test can seed the ledger first and put the ids in the
// reply.
func consoleTestServerFunc(t *testing.T, modelReply func() string) (*Server, *httptest.Server, string) {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	s := New(st, nil, dataDir, caseRoot)
	// A fake OpenAI-compatible endpoint that streams the reply over SSE in a
	// few chunks, like a real provider does (docs/04 M4).
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		runes := []rune(modelReply())
		const chunks = 3
		size := (len(runes) + chunks - 1) / chunks
		for start := 0; start < len(runes); start += size {
			end := start + size
			if end > len(runes) {
				end = len(runes)
			}
			frame, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": map[string]any{"content": string(runes[start:end])}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", frame)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	t.Cleanup(modelSrv.Close)
	s.ModelClient = func() (*modelclient.Client, error) {
		return modelclient.NewWithProvider(modelSrv.URL, "k", "m", "openai")
	}
	mux := http.NewServeMux()
	s.Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, ts, caseRoot
}

func marshalModelReply(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// postConsoleMessage sends one operator message and returns the accepted run
// id. Since M4 the endpoint answers 202 with the run id while the round is
// still streaming.
func postConsoleMessage(t *testing.T, ts *httptest.Server, body string) string {
	t.Helper()
	req, _ := http.NewRequest("POST", ts.URL+"/api/console/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("console message status = %d, want 202 (the round is detached)", resp.StatusCode)
	}
	var out struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.RunID == "" {
		t.Fatal("202 without run_id")
	}
	return out.RunID
}

// waitRoundSettled polls the run row until the detached round is done or
// failed, so the tests read the journal after the writer closed.
func waitRoundSettled(t *testing.T, s *Server, runID string) model.Run {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		run, ok := s.Store.GetRun(runID)
		if ok && (run.Status == model.RunDone || run.Status == model.RunFailed) {
			return run
		}
		if time.Now().After(deadline) {
			status := ""
			if ok {
				status = run.Status
			}
			t.Fatalf("console round %s did not settle, status=%q", runID, status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// journalKinds reads the run journal and returns every event kind in order
// with its raw line, for assertions about what streamed and in which order.
func journalKinds(t *testing.T, s *Server, runID string) []map[string]any {
	t.Helper()
	lines, _, err := readRunEventsFrom(s.DataDir, runID, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(lines))
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l.raw), &m); err != nil {
			t.Fatalf("journal line %d is not JSON: %v", l.position, err)
		}
		out = append(out, m)
	}
	return out
}

func TestUploadsLandInsideCasesAndReportCaseRootRelativePaths(t *testing.T) {
	_, ts, caseRoot := consoleTestServer(t, "")
	body := &strings.Builder{}
	body.WriteString("--BOUNDARY\r\n")
	body.WriteString("Content-Disposition: form-data; name=\"files\"; filename=\"scan 结果.txt\"\r\n")
	body.WriteString("Content-Type: text/plain\r\n\r\n")
	body.WriteString("hello evidence\r\n")
	body.WriteString("--BOUNDARY--\r\n")

	req, _ := http.NewRequest("POST", ts.URL+"/api/uploads", strings.NewReader(body.String()))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=BOUNDARY")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload status = %d, want 201", resp.StatusCode)
	}
	var out struct {
		Files []uploadedFile `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 1 {
		t.Fatalf("files = %d, want 1", len(out.Files))
	}
	f := out.Files[0]
	if !strings.HasPrefix(f.Path, "_console/uploads/") || strings.Contains(f.Path, "\\") {
		t.Fatalf("path = %q, want a case-root relative forward-slash path under _console/uploads", f.Path)
	}
	abs := filepath.Join(caseRoot, filepath.FromSlash(f.Path))
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("uploaded file not readable at %s: %v", abs, err)
	}
	if !strings.Contains(string(data), "hello evidence") {
		t.Fatalf("uploaded content = %q", data)
	}
	// The sanitized name must not keep the spaces of the original.
	if strings.ContainsAny(filepath.Base(f.Path), " ") {
		t.Fatalf("uploaded name kept unsafe characters: %s", f.Path)
	}
}

func TestUploadRefusesOversizeFile(t *testing.T) {
	_, ts, _ := consoleTestServer(t, "")
	big := strings.Repeat("x", (8<<20)+1)
	body := &strings.Builder{}
	body.WriteString("--BOUNDARY\r\n")
	body.WriteString("Content-Disposition: form-data; name=\"files\"; filename=\"big.bin\"\r\n\r\n")
	body.WriteString(big)
	body.WriteString("\r\n--BOUNDARY--\r\n")
	req, _ := http.NewRequest("POST", ts.URL+"/api/uploads", strings.NewReader(body.String()))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=BOUNDARY")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize upload status = %d, want 413", resp.StatusCode)
	}
}

func TestConsoleMessageCreatesDraftsButNeverDispatches(t *testing.T) {
	reply := `{"reply":"建议先做最小验证。","drafts":[{"title":"B：接口滥用面核查","goal":"验证分页参数","acceptance":["每条结论带证据"],"sources":[{"kind":"doc","ref":"约束"}]}]}`
	s, ts, _ := consoleTestServer(t, reply)

	runID := postConsoleMessage(t, ts, `{"text":"下一步做什么？","idempotency_key":"k1"}`)
	run := waitRoundSettled(t, s, runID)
	if run.Status != model.RunDone || run.Purpose != "console" {
		t.Fatalf("round run = %+v", run)
	}
	// The reply and the draft live in the ledger, not the 202 response.
	events := journalKinds(t, s, runID)
	var replyText string
	var draftIntentID string
	for _, ev := range events {
		if ev["kind"] == "message" {
			replyText, _ = ev["text"].(string)
		}
		if ev["kind"] == "console_drafts" {
			if ids, ok := ev["intent_ids"].([]any); ok && len(ids) > 0 {
				draftIntentID, _ = ids[0].(string)
			}
		}
	}
	if replyText != "建议先做最小验证。" {
		t.Fatalf("reply = %q", replyText)
	}
	if draftIntentID == "" {
		t.Fatal("the round created no draft intent")
	}
	in, ok := s.Store.GetIntent(draftIntentID)
	if !ok || in.Status != model.StatusDraft || in.RunID != "" {
		t.Fatalf("draft intent = %+v; the suggestion is not dispatchable work", in)
	}
}

func TestConsoleMessageDropsUnstructuredDraftsButKeepsReply(t *testing.T) {
	// Prose instead of the JSON contract: the reply survives, no draft is
	// invented, and the journal records a warning instead of failing silently.
	s, ts, _ := consoleTestServer(t, "我看可以直接验收意图 A。")
	runID := postConsoleMessage(t, ts, `{"text":"进展如何"}`)
	waitRoundSettled(t, s, runID)

	var replyText, warning string
	for _, ev := range journalKinds(t, s, runID) {
		switch ev["kind"] {
		case "message":
			replyText, _ = ev["text"].(string)
		case "warning":
			warning, _ = ev["text"].(string)
		}
	}
	if replyText != "我看可以直接验收意图 A。" {
		t.Fatalf("reply=%q; prose must degrade to a plain reply", replyText)
	}
	if warning == "" {
		t.Fatal("unstructured output recorded no warning")
	}
	if intents := s.Store.ListIntents(); len(intents) != 0 {
		t.Fatalf("drafts were created from prose output: %+v", intents)
	}
}

func TestConsoleMessageKeepsReplyAndDraftsAfterFullWidthSeparator(t *testing.T) {
	// The model put U+FF0C between "reply" and "drafts". The round must keep
	// the assistant's words, register the draft it wrote, and leave a warning
	// that says the JSON was repaired — not show the raw JSON as the reply.
	reply := `{"reply":"先看 80/443，再定。"，"drafts":[{"title":"补一条最小验证","goal":"验证 443","acceptance":["带原始报文"],"sources":[{"kind":"doc","ref":"约束"}]}]}`
	s, ts, _ := consoleTestServer(t, reply)
	runID := postConsoleMessage(t, ts, `{"text":"下一步做什么"}`)
	waitRoundSettled(t, s, runID)

	var replyText, warning string
	created := 0
	for _, ev := range journalKinds(t, s, runID) {
		switch ev["kind"] {
		case "message":
			replyText, _ = ev["text"].(string)
		case "warning":
			warning, _ = ev["text"].(string)
		case "console_drafts":
			if ids, ok := ev["intent_ids"].([]any); ok {
				created = len(ids)
			}
		}
	}
	if replyText != "先看 80/443，再定。" {
		t.Fatalf("reply = %q; the raw JSON must not replace the reply", replyText)
	}
	if !strings.Contains(warning, "全角结构标点") {
		t.Fatalf("warning = %q; the repair must stay visible", warning)
	}
	if created != 1 {
		t.Fatalf("created drafts = %d, want 1", created)
	}
}

func TestConsoleMessageRefusesAttachmentOutsideCaseRoot(t *testing.T) {
	_, ts, _ := consoleTestServer(t, `{"reply":"ok"}`)
	req, _ := http.NewRequest("POST", ts.URL+"/api/console/messages", strings.NewReader(
		`{"text":"看这个","attachments":[{"path":"../../etc/passwd"}]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("escaped attachment status = %d, want 400", resp.StatusCode)
	}
}

func TestConsoleRoundStreamsReplyAsDeltasBeforeFinalMessage(t *testing.T) {
	// M4 reproduction: the fake provider streams in three SSE chunks; the
	// journal must record one message_delta per visible chunk and the deltas
	// must all precede the final message event, concatenating to exactly the
	// reply. A round that slices a finished reply (the old fake streaming)
	// would also pass this, but a round that only writes the full message
	// never does.
	reply := `{"reply":"第一条判断；第二条判断；第三条判断。","drafts":[]}`
	s, ts, _ := consoleTestServer(t, reply)
	runID := postConsoleMessage(t, ts, `{"text":"说说判断"}`)
	waitRoundSettled(t, s, runID)

	events := journalKinds(t, s, runID)
	var deltas []string
	messageAt, deltasBefore := -1, 0
	for i, ev := range events {
		switch ev["kind"] {
		case "message_delta":
			if messageAt < 0 {
				deltasBefore++
			}
			text, _ := ev["text"].(string)
			deltas = append(deltas, text)
		case "message":
			messageAt = i
		}
	}
	if messageAt < 0 {
		t.Fatal("round journal has no final message event")
	}
	if len(deltas) < 2 || deltasBefore != len(deltas) {
		t.Fatalf("deltas=%d (before message=%d); the reply must stream in several chunks, all before the final message", len(deltas), deltasBefore)
	}
	var streamed strings.Builder
	for _, d := range deltas {
		streamed.WriteString(d)
	}
	// Deltas carry the decoded reply, so they concatenate to exactly the
	// reply the final message consolidates.
	if streamed.String() != "第一条判断；第二条判断；第三条判断。" {
		t.Fatalf("streamed deltas %q do not concatenate to the decoded reply", streamed.String())
	}
}

func TestConsoleRoundPromptExpandsIntentMentions(t *testing.T) {
	// The composer's @ citation must reach the model: a cited intent's full
	// text rides in the round input (the ledger digest only carries titles),
	// and a cited id the ledger does not know is said to be missing instead
	// of being silently ignored or guessed at.
	s, _, _ := consoleTestServer(t, `{"reply":"ok"}`)
	in, err := s.Store.CreateIntent(model.Intent{Title: "核查上传面", Description: "分页参数越权与上传点核查", Status: model.StatusPending})
	if err != nil {
		t.Fatal(err)
	}
	prompt := s.consoleRoundPrompt(fmt.Sprintf("先看 @%s 再说；@in_nonexistent 不存在。", in.ID), "")
	if !strings.Contains(prompt, "@"+in.ID) || !strings.Contains(prompt, "分页参数越权与上传点核查") {
		t.Fatalf("prompt missing the cited intent body:\n%s", prompt)
	}
	if !strings.Contains(prompt, "不存在：@in_nonexistent") {
		t.Fatalf("unknown citation not reported:\n%s", prompt)
	}
}

func TestReplyStreamScannerDecodesEscapesAcrossChunks(t *testing.T) {
	// The reply value arrives split mid-escape and mid-surrogate; the scanner
	// must hand out decoded text whose concatenation is exactly the decoded
	// reply, without leaking JSON escapes or replacement characters.
	raw := `{"drafts":[],"reply":"换\n行与😀结尾"}`
	rs := newReplyStreamScanner()
	var got strings.Builder
	// Feed in awkward 5-byte slices so escapes and the surrogate pair split.
	for start := 0; start < len(raw); start += 5 {
		end := start + 5
		if end > len(raw) {
			end = len(raw)
		}
		got.WriteString(rs.feed(raw[start:end]))
	}
	want := "换\n行与😀结尾"
	if got.String() != want {
		t.Fatalf("streamed reply = %q, want %q", got.String(), want)
	}
}
