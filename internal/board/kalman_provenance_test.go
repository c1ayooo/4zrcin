package board

// 卡尔曼支线工单 03：指挥官 board 上的运行完成溯源与「完成但无产出依据」标注。
//
// 复现的真实失败：一个由运行完成落 done 的方向，在 board 上只剩标题——指挥官
// 看不到它当时立在哪几条事实、什么断言版本上，也看不出其中一条之后被更正或
// 撤回；运行完成却没有任何产出的方向，与有产出的混在一起。溯源是读时投影
// （internal/kalman），board 只是带出它的地方之一。
//
// 边界：判定完成（settle）的方向不带这份溯源（它有自己的回执）；执行者的 board
// 不带（ForSession 剥掉，指挥官轮次 ForPrompt 拿回，与热事实同一待遇）；溯源
// 与序列、热度一样不进决策摘要——它是核对材料，不该因为一次更正多唤醒指挥官。

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func provenanceFixture(now time.Time, doneStatus string, doneDeclared bool, settle *model.SettleRecord) store.DB {
	in := model.Intent{
		ID: "in_done", Title: "打内网入口", Status: doneStatus, RunID: "r_1",
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	if doneDeclared {
		in.DoneDeclaredBy = model.StopActorCommander
	}
	facts := []model.Fact{
		{ID: "f_stand", Kind: "host", Title: "10.0.0.1", ClaimVersion: 1, SourceRunID: "r_1", CreatedAt: now.Add(-2 * time.Hour)},
		// 结算之后被更正：当前断言 v2，冻结清单里还是 v1。
		{ID: "f_moved", Kind: "service", Title: "10.0.0.1:8080", ClaimVersion: 2, SourceRunID: "r_1", CreatedAt: now.Add(-2 * time.Hour)},
		// 结算之后被撤回：版本没变，撤回标记变了。
		{ID: "f_retracted", Kind: "note", Title: "被拦", ClaimVersion: 1, SourceRunID: "r_1", CreatedAt: now.Add(-2 * time.Hour),
			RetractedAt: &now, RetractedClaimVersion: 1},
	}
	run := model.Run{ID: "r_1", IntentID: "in_done", Status: model.RunDone, Settle: settle, StartedAt: now.Add(-2 * time.Hour)}
	return store.DB{Intents: []model.Intent{in}, Facts: facts, Runs: []model.Run{run}}
}

// 指挥官的 board 带运行完成方向的溯源：冻结清单原样带出，之后被更正或撤回的
// 条目标在 changed；判定完成的方向不出现。
func TestBoardCarriesDoneProvenanceForRunClosedDirections(t *testing.T) {
	now := time.Now()
	db := provenanceFixture(now, model.StatusDone, false, &model.SettleRecord{
		Facts: 2, Notes: 1,
		FactClaims: []model.SettledFactClaim{
			{FactID: "f_stand", ClaimVersion: 1},
			{FactID: "f_moved", ClaimVersion: 1},
			{FactID: "f_retracted", ClaimVersion: 1},
		},
	})
	v := BuildFromDB(db, 20)
	if len(v.DoneProvenance) != 1 {
		t.Fatalf("board 溯源 = %+v，want 恰好一条", v.DoneProvenance)
	}
	p := v.DoneProvenance[0]
	if p.IntentID != "in_done" || p.RunID != "r_1" {
		t.Fatalf("溯源指针 = %+v", p)
	}
	if p.OutcomeCategory != "completed_with_output" {
		t.Fatalf("结束类别 = %q，want completed_with_output", p.OutcomeCategory)
	}
	if len(p.Facts) != 3 || p.Facts[1].FactID != "f_moved" || p.Facts[1].ClaimVersion != 1 {
		t.Fatalf("冻结清单 = %+v，want 结算当时的指针", p.Facts)
	}
	if len(p.Changed) != 2 || p.Changed[0] != "f_moved" || p.Changed[1] != "f_retracted" {
		t.Fatalf("更正/撤回标注 = %v，want [f_moved f_retracted]", p.Changed)
	}

	// 判定完成的方向：有自己的回执，不进这份清单。
	declared := provenanceFixture(now, model.StatusDone, true, &model.SettleRecord{
		Facts: 2, Notes: 1,
		FactClaims: []model.SettledFactClaim{{FactID: "f_stand", ClaimVersion: 1}},
	})
	if v2 := BuildFromDB(declared, 20); len(v2.DoneProvenance) != 0 {
		t.Fatalf("判定完成的方向进了溯源：%+v", v2.DoneProvenance)
	}
}

// 运行完成且没有任何产出：board 标为「完成但无产出依据」——类别 completed_silent，
// 冻结清单缺席；旧运行行（没有结算记录）不标注，缺席不是「无产出」。
func TestBoardMarksSilentCompletionAndLegacyAbsence(t *testing.T) {
	now := time.Now()
	silent := provenanceFixture(now, model.StatusDone, false, &model.SettleRecord{Facts: 0, Notes: 0})
	v := BuildFromDB(silent, 20)
	if len(v.DoneProvenance) != 1 {
		t.Fatalf("无产出的完成缺标注：%+v", v.DoneProvenance)
	}
	if v.DoneProvenance[0].OutcomeCategory != "completed_silent" {
		t.Fatalf("标注 = %q，want completed_silent", v.DoneProvenance[0].OutcomeCategory)
	}
	if len(v.DoneProvenance[0].Facts) != 0 || len(v.DoneProvenance[0].Changed) != 0 {
		t.Fatalf("无产出的完成带了清单：%+v", v.DoneProvenance[0])
	}

	legacy := provenanceFixture(now, model.StatusDone, false, nil)
	if v2 := BuildFromDB(legacy, 20); len(v2.DoneProvenance) != 0 {
		t.Fatalf("旧运行行被读成溯源：%+v", v2.DoneProvenance)
	}
}

// 可见范围与摘要边界：执行者的 board 不带溯源；指挥官轮次拿回；溯源不进决策
// 摘要——它是核对材料，更正一条完成依据不该因此多唤醒指挥官。
func TestDoneProvenanceVisibilityAndDigest(t *testing.T) {
	now := time.Now()
	db := provenanceFixture(now, model.StatusDone, false, &model.SettleRecord{
		Facts: 2, Notes: 1,
		FactClaims: []model.SettledFactClaim{
			{FactID: "f_stand", ClaimVersion: 1},
			{FactID: "f_moved", ClaimVersion: 1},
			{FactID: "f_retracted", ClaimVersion: 1},
		},
	})
	v := BuildFromDB(db, 20)

	session := ForSession(v)
	if len(session.DoneProvenance) != 0 {
		t.Fatalf("执行者的 board 带了溯源：%+v", session.DoneProvenance)
	}
	prompt := ForPrompt(v)
	if len(prompt.DoneProvenance) != 1 {
		t.Fatalf("指挥官轮次丢了溯源：%+v", prompt.DoneProvenance)
	}

	// 溯源的有无不改变决策摘要：同一份现场，摘要想回答的是「有没有新东西要
	// 处理」，不是「依据变没变」（后者由 Revision 承担，见 digest.go 的 D79）。
	stripped := v
	stripped.DoneProvenance = nil
	if Digest(v) != Digest(stripped) {
		t.Fatal("溯源进了决策摘要")
	}
}
