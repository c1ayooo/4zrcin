package decider

// 4z: 工单 04 的注意力原因测试。失败运行落了产出时，下一轮的注意力原因要写明
// 产出概况（事实数、否定观察数、覆盖观察的新格/一致/翻转计数），指挥官不必再
// 拉运行详情去还原「白跑还是已有结果」（规格用户故事 14）。接线在决策轮这一侧
// （账本包不能引用产品包），断言的是轮次输入里读者看到的那份文本。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// attentionFact 是一条落在覆盖格上的观察：host:10.0.0.5 的 /admin 端点，
// anonymous 条件，恰好一份原件。
func attentionFact(result string, at time.Time, evidenceID, runID string) model.Fact {
	return model.Fact{
		Kind:        "note",
		EntityRef:   "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:        []string{model.TagAttempt, model.ResultPrefix + result},
		EvidenceIDs: []string{evidenceID},
		SourceRunID: runID,
		CreatedAt:   at,
		ObservedAt:  &at,
	}
}

func TestAttentionReasonCarriesFailedRunOutputProfile(t *testing.T) {
	st := newStore(t)
	base := time.Now()
	// 早一次否定观察（上一次探测留下的），让这次失败运行的 success 落在翻转上。
	prev, err := st.AddRun(model.Run{IntentID: "", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(prev.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{Name: "probe.txt", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(attentionFact("denied", base.Add(-3*time.Hour), ev.ID, prev.ID)); err != nil {
		t.Fatal(err)
	}

	in, err := st.CreateIntent(model.Intent{Title: "上一轮失败的方向"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	// 这次失败运行：一条 success（同格翻转）、一条 denied（别的格，新格且否定）、
	// 一条无结果标签的普通事实（不进分类）；结算记录冻结产出。夹具按
	// kalman_runs_test.go 的先例直接写运行行上的记录。
	if _, err := st.AddFact(attentionFact("success", base.Add(-time.Hour), ev.ID, run.ID)); err != nil {
		t.Fatal(err)
	}
	other := attentionFact("denied", base.Add(-45*time.Minute), ev.ID, run.ID)
	other.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/other"}
	if _, err := st.AddFact(other); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.5", SourceRunID: run.ID, CreatedAt: base.Add(-30 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.ExitReason = "harness 报告这一轮失败"
		ended := base
		r.EndedAt = &ended
		r.Settle = &model.SettleRecord{Facts: 3}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunFailed); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	r.ModelName, r.Debounce, r.Heartbeat = "fixture", time.Millisecond, time.Hour
	var prompt string
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		prompt = p
		return RoundResult{}, nil
	}
	d := r.Run(context.Background(), "fact", false)
	if d == nil {
		t.Fatalf("the round was refused; activity=%+v", r.Status().Activity)
	}
	found := false
	for _, a := range d.Attention {
		if a.IntentID == in.ID {
			for _, want := range []string{"事实 3 条", "否定观察 1 条", "新格 1", "一致 0", "翻转 1"} {
				if !strings.Contains(a.Detail, want) {
					t.Fatalf("attention detail %q lacks %q", a.Detail, want)
				}
			}
			if !strings.Contains(a.Detail, "失败原因") {
				t.Fatalf("the output profile displaced the failure reason: %q", a.Detail)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("the round's attention lost the failed intent: %+v", d.Attention)
	}
	if !strings.Contains(prompt, "产出概况") {
		t.Fatalf("the round prompt lost the output profile:\n%s", prompt)
	}
}

// 一批注意力原因只建一次读时索引（审查要点 12 的注意力侧）：同一批里几条失败
// 意图的原因都要补上各自的产出概况，且概况与逐条各建索引时一致。复现的真实
// 失败：每个指挥官轮次把失败原因逐条送进轮次输入，逐条各建一遍整本账本的
// 覆盖与前提索引，意图一多读取成本按条数翻倍。
func TestFailedRunOutputBuiltOncePerBatch(t *testing.T) {
	st := newStore(t)
	base := time.Now()
	ev, err := st.AddEvidence(model.Evidence{Name: "probe.txt", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i, title := range []string{"失败的方向一", "失败的方向二"} {
		in, err := st.CreateIntent(model.Intent{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
		if err != nil {
			t.Fatal(err)
		}
		f := attentionFact("denied", base.Add(-time.Hour), ev.ID, run.ID)
		f.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/p" + title}
		if _, err := st.AddFact(f); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = model.RunFailed
			ended := base
			r.EndedAt = &ended
			r.Settle = &model.SettleRecord{Facts: 1 + i}
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunFailed); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, in.ID)
	}

	batch := st.CommanderAttention()
	db := st.Snapshot()
	out := withFailedRunOutput(db, batch)
	byIntent := map[string]string{}
	for _, r := range out.Reasons {
		if r.IntentID != "" {
			byIntent[r.IntentID] = r.Detail
		}
	}
	for i, id := range ids {
		detail, ok := byIntent[id]
		if !ok {
			t.Fatalf("intent %s lost its attention reason", id)
		}
		want := "事实 " + string(rune('1'+i)) + " 条"
		if !strings.Contains(detail, want) || !strings.Contains(detail, "产出概况") {
			t.Fatalf("attention detail for %s lacks %q: %s", id, want, detail)
		}
	}
}
