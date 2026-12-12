package api

// Reproduction tests for console drafts whose fact sources are not facts
// (docs/04 §3–4).
//
// Failure being guarded against, seen in the bench ledger: the assistant's
// round input listed intents and no facts, and its contract said a fact source
// could be an intent id. Six of seven assistant-made drafts across three
// projects mounted intent ids as premise facts and were adopted into the
// pending queue with mounts that do not exist. One was dispatched and its run
// failed while preparing input ("premise … is missing"); the others cost the
// commander a round each to park. The intent registration endpoint checks
// premises (unmountableFactRef); the draft and adopt paths did not.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestConsoleRoundRefusesDraftThatMountsANonFact(t *testing.T) {
	// 边界：只有前提挂了不存在事实的那条草案被拒，journal 记一条 warning 指名
	// 是哪条、哪个 id；同一回复里引用真实事实的草案照常落库，意图引用改记进
	// 描述，不进前提。
	// The reply is read when the model is called, after the ledger is seeded:
	// it has to carry the ids the store assigned.
	var reply string
	s, ts, _ := consoleTestServerFunc(t, func() string { return reply })
	src, err := s.Store.CreateIntent(model.Intent{Title: "前一步", Status: model.StatusDone})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := s.Store.AddFact(model.Fact{IntentID: src.ID, Kind: "vuln", Title: "分页参数越权"})
	if err != nil {
		t.Fatal(err)
	}
	reply = marshalModelReply(t, consoleReplySchema{
		Reply: "两条建议。",
		Drafts: []consoleDraftSchema{
			{
				Title:      "被拒的一条",
				Acceptance: []string{"带证据"},
				Sources:    []consoleDraftSource{{Kind: "fact", Ref: src.ID}},
			},
			{
				Title:      "落库的一条",
				Goal:       "复核越权",
				Acceptance: []string{"带证据"},
				Sources: []consoleDraftSource{
					{Kind: "fact", Ref: fact.ID},
					{Kind: "intent", Ref: src.ID},
				},
			},
		},
	})

	runID := postConsoleMessage(t, ts, `{"text":"下一步做什么"}`)
	if run := waitRoundSettled(t, s, runID); run.Status != model.RunDone {
		t.Fatalf("round status = %s; a refused draft is a journal warning, not a failed round", run.Status)
	}

	var kept *model.Intent
	for _, in := range s.Store.ListIntents() {
		if in.ID == src.ID {
			continue
		}
		if kept != nil {
			t.Fatalf("two drafts landed: %+v, %+v", kept, in)
		}
		kept = &in
	}
	if kept == nil {
		t.Fatal("the draft that cites a real fact was not registered")
	}
	if len(kept.FromFactIDs) != 1 || kept.FromFactIDs[0] != fact.ID {
		t.Fatalf("premises = %v; only the real fact mounts", kept.FromFactIDs)
	}
	if !strings.Contains(kept.Description, "来源：intent: "+src.ID) {
		t.Fatalf("description = %q; an intent source is recorded as provenance, not mounted", kept.Description)
	}

	var warning string
	var draftIDs []string
	for _, ev := range journalKinds(t, s, runID) {
		switch ev["kind"] {
		case "warning":
			warning, _ = ev["text"].(string)
		case "console_drafts":
			ids, _ := ev["intent_ids"].([]any)
			for _, id := range ids {
				draftIDs = append(draftIDs, id.(string))
			}
		}
	}
	if !strings.Contains(warning, "草案登记失败：被拒的一条") || !strings.Contains(warning, src.ID) {
		t.Fatalf("warning = %q; it must name the refused draft and the id that is not a fact", warning)
	}
	if len(draftIDs) != 1 || draftIDs[0] != kept.ID {
		t.Fatalf("console_drafts = %v; the refused draft must not be announced", draftIDs)
	}
}

func TestAdoptRefusesDraftWhosePremiseIsNotMountable(t *testing.T) {
	// 失败原因：确认不校验前提。带病草案一路进入待派发队列，要等指挥官派发
	// 时才在准备输入阶段失败。
	// 边界：事实不存在与事实已撤回都拒绝，草案留在待确认；前提完好时照常进入
	// 待派发。store 创建草案时不查前提，所以这里能直接造出带病草案。
	s, ts, _ := consoleTestServer(t, "")
	// 最后一问断言「确认即派发」，派发需要可用的执行器；consoleTestServer 是
	// 只为模型回合搭的最小壳（Exec 为空），这里补一个立即完成的本地执行器。
	s.Exec = nodeExec{}
	t.Cleanup(func() {
		s.CancelAll()
		s.WaitIdle(2 * time.Second)
	})
	missing, err := s.Store.CreateIntent(model.Intent{Title: "前提不存在", Status: model.StatusDraft, FromFactIDs: []string{"in_nofact"}})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "写错的主机"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.WithdrawFact(withdrawn.ID, "op", "", "写错了"); err != nil {
		t.Fatal(err)
	}
	retracted, err := s.Store.CreateIntent(model.Intent{Title: "前提已撤回", Status: model.StatusDraft, FromFactIDs: []string{withdrawn.ID}})
	if err != nil {
		t.Fatal(err)
	}
	live, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "在册的主机"})
	if err != nil {
		t.Fatal(err)
	}
	sound, err := s.Store.CreateIntent(model.Intent{Title: "前提完好", Status: model.StatusDraft, FromFactIDs: []string{live.ID}})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		id, code string
	}{
		{missing.ID, "fact_ref_missing"},
		{retracted.ID, "fact_ref_unusable"},
	} {
		code, status := postAdopt(t, ts, tc.id)
		if status != http.StatusBadRequest || code != tc.code {
			t.Fatalf("adopt %s: status = %d code = %q, want 400 %s", tc.id, status, code, tc.code)
		}
		in, ok := s.Store.GetIntent(tc.id)
		if !ok || in.Status != model.StatusDraft || in.AdoptedAt != nil {
			t.Fatalf("intent after the refused adopt = %+v; it must stay a draft", in)
		}
	}
	if code, status := postAdopt(t, ts, sound.ID); status != http.StatusOK || code != "" {
		t.Fatalf("adopt of a sound draft: status = %d code = %q", status, code)
	}
	// A sound draft is confirmed and dispatched in the same request.
	in, _ := s.Store.GetIntent(sound.ID)
	if in.Status == model.StatusDraft || in.RunID == "" || in.AdoptedAt == nil {
		t.Fatalf("sound draft after adopt = status %s run %q; the confirm must dispatch it", in.Status, in.RunID)
	}
}

func TestConsoleRoundPromptListsFactsTheAssistantCanCite(t *testing.T) {
	// 失败原因：账本摘要只有意图，助手的输出契约却要求给来源；它手里只有
	// 意图 id，就把意图 id 标成 fact。
	// 边界：摘要列最新若干条事实（id、类型、标题、来源意图），已撤回的标注；
	// 被 @ 引用的意图把它登记的事实一并列出，不受新近上限限制。
	s, _, _ := consoleTestServer(t, "")
	cited, err := s.Store.CreateIntent(model.Intent{Title: "被引用的前一步", Status: model.StatusDone})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	oldFact, err := s.Store.AddFact(model.Fact{IntentID: cited.ID, Kind: "vuln", Title: "早期的一条结论", CreatedAt: base})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := s.Store.AddFact(model.Fact{IntentID: cited.ID, Kind: "note", Title: "后来撤回的观察", CreatedAt: base})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.WithdrawFact(withdrawn.ID, "op", "", "复测不成立"); err != nil {
		t.Fatal(err)
	}
	var newest string
	for i := 0; i < consoleDigestFacts; i++ {
		f, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "较新的主机", CreatedAt: base.Add(time.Duration(i+1) * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		newest = f.ID
	}

	prompt := s.consoleRoundPrompt("接着 @"+cited.ID+" 做什么", "")
	if !strings.Contains(prompt, "\n- "+newest+"（host）较新的主机") {
		t.Fatalf("digest lacks the newest fact:\n%s", prompt)
	}
	// the bounded digest holds consoleDigestFacts lines; the cited intent's two
	// facts ride once more in its own section
	if got := strings.Count(prompt, "\n- f_"); got != consoleDigestFacts+2 {
		t.Fatalf("digest lists %d fact lines, want %d", got, consoleDigestFacts+2)
	}
	if !strings.Contains(prompt, "\n- "+withdrawn.ID+"（note，已撤回）") {
		t.Fatalf("a withdrawn fact must be marked so it is not cited as a premise:\n%s", prompt)
	}
	citedSection := prompt[strings.Index(prompt, "## 操作员引用的意图"):strings.Index(prompt, "## 操作员消息")]
	if !strings.Contains(citedSection, oldFact.ID) || !strings.Contains(citedSection, "早期的一条结论") {
		t.Fatalf("the cited intent's facts must reach the model even when they fall outside the digest:\n%s", citedSection)
	}
}

// postAdopt presses the confirm button and returns the structured error code
// with the HTTP status.
func postAdopt(t *testing.T, ts *httptest.Server, id string) (code string, status int) {
	t.Helper()
	resp, err := ts.Client().Post(ts.URL+"/api/intents/"+id+"/adopt", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("adopt %s: decode response: %v (status %d)", id, err, resp.StatusCode)
	}
	return out.Code, resp.StatusCode
}

func TestConsoleDigestShowsTheAssistantsParkedSuggestionsAndWhy(t *testing.T) {
	// 失败原因：助手看不到自己上一版建议被否的原因（摘要在 2026-12-11 前只写
	// 上次停止原因），于是把同一个「该由指挥官裁决」的问题又提成意图；操作员
	// 确认、指挥官再否，白花两边的钱。
	// 边界：停放理由按摘要宽度裁剪；助手建议的行带来源标记；非助手意图不加。
	s, _, _ := consoleTestServer(t, "")
	own, err := s.Store.CreateIntent(model.Intent{
		Title: "裁定某意图是停是开", Status: model.StatusPending,
		CreatedBy: "operator_assistant",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(own.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "裁决已由指挥官作出并落面；本意图要求的裁决记录已由控制面承载，无需执行者再跑一轮"
	}); err != nil {
		t.Fatal(err)
	}
	other, err := s.Store.CreateIntent(model.Intent{Title: "别人登记的", Status: model.StatusPending})
	if err != nil {
		t.Fatal(err)
	}
	prompt := s.consoleRoundPrompt("下一步", "")
	line := ""
	for _, l := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(l, "- "+own.ID) {
			line = l
		}
	}
	if !strings.Contains(line, "｜助手建议") || !strings.Contains(line, "｜停放：裁决已由指挥官作出") {
		t.Fatalf("digest line = %q; the assistant must see its own rejected suggestion and why", line)
	}
	for _, l := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(l, "- "+other.ID) && strings.Contains(l, "助手建议") {
			t.Fatalf("非助手意图被标成助手建议：%q", l)
		}
	}
}
