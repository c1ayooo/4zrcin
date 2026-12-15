package api

// 卡尔曼支线工单 03：运行完成的意图溯源（读侧——意图读取接口）。
//
// 复现的真实失败：意图由运行完成落 done 后，读它的接口只有一句状态，没有「完成
// 时那次运行落了什么、断言版本是多少」的依据；其中一条依据事后被更正或撤回时，
// 读者也看不出。溯源只在读时算：拿运行行上冻结的结算清单与当前事实行比对，标出
// 之后被更正或撤回的条目；不写回意图行。
//
// 边界：判定完成（settle）路径的回执不变——已声明的完成带自己的回执字段，不带
// 这份溯源；旧运行行没有结算记录，读作缺席，不是「无产出」；执行者的读取不带
// （溯源是指挥官与操作员的核对材料）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// runDoneIntent writes one run-completed direction straight into the ledger:
// facts land with the source run, the run row takes a frozen settlement record,
// and the intent settles through the real mapping — the same order Finish uses.
func runDoneIntent(t *testing.T, s *Server, title string, settle *model.SettleRecord, facts []model.Fact) (model.Intent, model.Run, []model.Fact) {
	t.Helper()
	in, err := s.Store.CreateIntent(model.Intent{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	// 认领把运行指回意图（StartIntentRun 在真实路径上做的那笔写的一部分）。
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	for i := range facts {
		facts[i].SourceRunID = run.ID
		facts[i].IntentID = in.ID
	}
	for i := range facts {
		f, err := s.Store.AddFact(facts[i])
		if err != nil {
			t.Fatal(err)
		}
		facts[i] = f
	}
	ended := time.Now()
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.EndedAt = &ended
		r.ExitReason = "completed"
		r.Settle = settle
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Store.GetIntent(in.ID)
	return got, run, facts
}

func TestIntentReadCarriesDoneProvenance(t *testing.T) {
	s, _ := newBindingServer(t)
	in, run, facts := runDoneIntent(t, s, "运行完成落 done", nil, []model.Fact{
		{Kind: "host", Title: "10.0.0.1", Summary: "内网可达"},
		{Kind: "service", Title: "10.0.0.1:8080", Summary: "Tomcat 可达"},
		{Kind: "note", Title: "被拦", Summary: "80 端口被 WAF 拦"},
	})
	f1, f2, f3 := facts[0], facts[1], facts[2]

	// 冻结清单随后写上（读侧不重放结算，只读运行行上已冻结的记录）。
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Settle = &model.SettleRecord{Facts: 2, Notes: 1, FactClaims: []model.SettledFactClaim{
			{FactID: f1.ID, ClaimVersion: 1}, {FactID: f2.ID, ClaimVersion: 1}, {FactID: f3.ID, ClaimVersion: 1},
		}}
	}); err != nil {
		t.Fatal(err)
	}
	// 结算之后：f2 被更正（v2），f3 被撤回。读时的溯源必须把这两条标出来。
	if _, err := s.Store.UpdateFact(f2.ID, func(f *model.Fact) {
		f.Summary = "更正后的结论"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.WithdrawFact(f3.ID, "operator", "", "复核不成立"); err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET intent: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Intent         json.RawMessage  `json:"intent"`
		DoneProvenance *json.RawMessage `json:"done_provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.DoneProvenance == nil {
		t.Fatalf("意图读取接口没有溯源：%s", rec.Body.String())
	}
	var prov struct {
		IntentID        string `json:"intent_id"`
		RunID           string `json:"run_id"`
		OutcomeCategory string `json:"outcome_category"`
		Facts           []struct {
			FactID       string `json:"fact_id"`
			ClaimVersion uint64 `json:"claim_version"`
		} `json:"facts"`
		Changed []string `json:"changed"`
	}
	if err := json.Unmarshal(*body.DoneProvenance, &prov); err != nil {
		t.Fatalf("溯源形状变了：%v", err)
	}
	if prov.IntentID != in.ID || prov.RunID != run.ID {
		t.Fatalf("溯源指针 = %+v", prov)
	}
	if prov.OutcomeCategory != "completed_with_output" {
		t.Fatalf("结束类别 = %q，want completed_with_output", prov.OutcomeCategory)
	}
	if len(prov.Facts) != 3 || prov.Facts[0].FactID != f1.ID || prov.Facts[0].ClaimVersion != 1 ||
		prov.Facts[2].FactID != f3.ID {
		t.Fatalf("冻结清单 = %+v，want 三条指针、落地顺序", prov.Facts)
	}
	if len(prov.Changed) != 2 || prov.Changed[0] != f2.ID || prov.Changed[1] != f3.ID {
		t.Fatalf("更正/撤回标注 = %v，want [f2 f3]", prov.Changed)
	}

	// 回执字段保持为空：运行完成不替执行者说它接受了什么。
	var intentMap map[string]json.RawMessage
	if err := json.Unmarshal(body.Intent, &intentMap); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"done_declared_by", "done_note", "done_fact_ids", "done_fact_claims", "done_at"} {
		if _, ok := intentMap[field]; ok {
			t.Fatalf("运行完成的意图带回了执字段 %s：%s", field, body.Intent)
		}
	}

	// 列表接口同样带出，按意图 id 索引。
	rec = serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/intents", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET intents: %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		DoneProvenance map[string]json.RawMessage `json:"done_provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if _, ok := list.DoneProvenance[in.ID]; !ok {
		t.Fatalf("意图列表缺 %s 的溯源：%s", in.ID, rec.Body.String())
	}

	// 执行者的读取不带：溯源是指挥官与操作员的核对材料。
	exec := httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID, nil)
	exec = exec.WithContext(WithIdentity(exec.Context(), collab.Identity{
		ProjectID: s.Project.ID, ParticipantID: collab.ParticipantID(in.ID),
		IntentID: in.ID, RunID: run.ID,
	}))
	rec = serveMux(t, s, exec)
	if rec.Code != http.StatusOK {
		t.Fatalf("executor GET intent: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"done_provenance"`) {
		t.Fatalf("执行者的读取带了溯源：%s", rec.Body.String())
	}
}

// 运行完成且没有任何产出：标为「完成但无产出依据」——结算记录是一条全零记录，
// 溯源带 completed_silent；没有事实就没有 facts/changed 键，缺席不是全零列表。
func TestSilentCompletionMarkedNoOutputBasis(t *testing.T) {
	s, _ := newBindingServer(t)
	in, _, _ := runDoneIntent(t, s, "完成但无产出", &model.SettleRecord{Facts: 0, Notes: 0}, nil)

	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET intent: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		DoneProvenance *json.RawMessage `json:"done_provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.DoneProvenance == nil {
		t.Fatalf("无产出的完成没有标注：%s", rec.Body.String())
	}
	var prov struct {
		OutcomeCategory string           `json:"outcome_category"`
		Facts           *json.RawMessage `json:"facts"`
	}
	if err := json.Unmarshal(*body.DoneProvenance, &prov); err != nil {
		t.Fatal(err)
	}
	if prov.OutcomeCategory != "completed_silent" {
		t.Fatalf("标注 = %q，want completed_silent", prov.OutcomeCategory)
	}
	if prov.Facts != nil {
		t.Fatalf("无产出的完成带了事实清单：%s", *prov.Facts)
	}
}

// 由 settle 判定完成的意图：回执行为不变，也不带这份溯源——溯源只属于运行完成
// 那一种落 done；回执的读时标注（done_receipt_changed）照旧工作。
func TestDeclaredCompletionKeepsReceiptWithoutProvenance(t *testing.T) {
	s, _ := newBindingServer(t)
	in, run, facts := runDoneIntent(t, s, "先完成再重开判定", nil, []model.Fact{
		{Kind: "host", Title: "10.0.0.2", Summary: "可达"},
	})
	f := facts[0]
	// 重开到 pending，再走判定完成（settle 路径）：引用 f 的断言 v1。
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusPending
		i.StoppedReason = "换路重判"
	}); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if _, applied, err := s.Store.UpdateIntentIfStopped(in.ID, model.StatusPending, run.ID, "", func(i *model.Intent) {
		i.Status = model.StatusDone
		i.DoneDeclaredBy = model.StopActorCommander
		i.DoneNote = "记录里的结果已够"
		i.DoneFactIDs = []string{f.ID}
		i.DoneAt = &at
		i.DoneFactClaims = map[string]uint64{f.ID: 1}
	}); err != nil || !applied {
		t.Fatalf("判定完成没落上：applied=%v err=%v", applied, err)
	}
	// 结算之后这条依据被更正：回执标注照旧标出。
	if _, err := s.Store.UpdateFact(f.ID, func(x *model.Fact) {
		x.Summary = "更正后的结论"
	}); err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET intent: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Intent         json.RawMessage  `json:"intent"`
		DoneProvenance *json.RawMessage `json:"done_provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.DoneProvenance != nil {
		t.Fatalf("判定完成的意图带了运行溯源：%s", *body.DoneProvenance)
	}
	var got model.Intent
	if err := json.Unmarshal(body.Intent, &got); err != nil {
		t.Fatal(err)
	}
	if got.DoneDeclaredBy != model.StopActorCommander || len(got.DoneFactIDs) != 1 {
		t.Fatalf("回执字段被改写：done_by=%q ids=%v", got.DoneDeclaredBy, got.DoneFactIDs)
	}
	if !got.DoneReceiptStale || len(got.DoneReceiptChanged) != 1 || got.DoneReceiptChanged[0] != f.ID {
		t.Fatalf("判定完成路径的回执标注变了：stale=%v changed=%v", got.DoneReceiptStale, got.DoneReceiptChanged)
	}
}

// 旧运行行没有结算记录：读作缺席——意图行不带溯源键，不会被读成「无产出依据」。
func TestLegacyRunDoneWithoutSettleRecordHasNoProvenance(t *testing.T) {
	s, _ := newBindingServer(t)
	in, run, _ := runDoneIntent(t, s, "旧运行行完成", nil, nil)
	// 把记录拿掉：模拟走过旧版结算的行。
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Settle = nil
	}); err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET intent: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"done_provenance"`) {
		t.Fatalf("旧运行行被读出溯源：%s", rec.Body.String())
	}
}
