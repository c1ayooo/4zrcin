package api

// 4z: 工单 04 的任务书读面测试。「本意图历史」每行带结束类别与产出；「派生自
// 这些事实」每行带前提可靠性标注，且只标本意图挂载的前提。断言读者能看到的
// 提示词文本（在先做法是 prompt_attempt_test.go 与金标准测试）。

import (
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func kalmanPromptDB() store.DB {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	scoped := func(id, ep, result string, at time.Time) model.Fact {
		return model.Fact{
			ID:           id,
			Kind:         "note",
			EntityRef:    "host:10.0.0.5",
			AppliesTo:    &model.FactScope{Kind: model.ScopeEndpoint, Value: ep},
			Tags:         []string{model.TagAttempt, model.ResultPrefix + result},
			EvidenceIDs:  []string{"e1"},
			ObservedAt:   &at,
			CreatedAt:    at,
			ClaimVersion: 1,
		}
	}
	denied := scoped("f_denied", "/admin", "denied", base.Add(-2*time.Hour))
	denied.ClaimVersion = 2 // 谱系上被更正过一次的断言
	okOld := scoped("f_ok_old", "/api", "success", base.Add(-3*time.Hour))
	okNew := scoped("f_ok", "/api", "success", base.Add(-time.Hour))
	multi := scoped("f_multi", "/ftp", "success", base.Add(-time.Hour))
	multi.EvidenceIDs = []string{"e1", "e2"} // 多原件：不可归属，标注不出格
	return store.DB{
		Intents: []model.Intent{{
			ID:          "in_a",
			Title:       "再试 10.0.0.5",
			Description: "换条路。",
			RunID:       "r2",
			Attempts:    2,
			Status:      model.StatusPending,
			FromFactIDs: []string{"f_denied", "f_ok", "f_multi"},
		}},
		Evidence: []model.Evidence{
			{ID: "e1", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}},
			{ID: "e2", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}},
		},
		Facts: []model.Fact{denied, okOld, okNew, multi},
		Runs: []model.Run{
			{ID: "r1", IntentID: "in_a", Status: model.RunDone, StartedAt: base.Add(-26 * time.Hour)}, // 旧行：没有结算记录
			{ID: "r2", IntentID: "in_a", Status: model.RunFailed, StartedAt: base.Add(-2 * time.Hour),
				Settle: &model.SettleRecord{Facts: 2, Notes: 1}},
		},
	}
}

// 工单 04：本意图历史的每一行带结束类别与产出（来自运行行上冻结的结算记录），
// 续跑与重试的执行者不用重复已做过的探测；没有结算记录的旧行只保持历史原样，
// 不拼「结束类别 空：事实 0 条」。
func TestDispatchBriefHistoryRowsCarryOutcomeCategoryAndOutput(t *testing.T) {
	db := kalmanPromptDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "## 本意图历史") {
		t.Fatalf("dispatch brief lost the own-history section:\n%s", p)
	}
	// 类别名渲染成中文短语（kalman.CategoryLabel 唯一映射），句子读起来是一句
	// 中文；JSON 里的 outcome_category 保持标识符不变。
	if !strings.Contains(p, "结束类别 失败但有产出：事实 2 条、线索 1 条") {
		t.Fatalf("history row lost the category and the output:\n%s", p)
	}
	// 旧行：没有记录是缺席，不是全零。
	for _, line := range strings.Split(p, "\n") {
		if strings.Contains(line, "`r1`") && strings.Contains(line, "结束类别") {
			t.Fatalf("legacy row carries a derived category: %s", line)
		}
	}
}

// 工单 04：派生事实行带可靠性标注——单次观察不标「已确认」，否定结论、更正
// 次数、同格一致的观察次数都写短；不可归属的材料（多原件）不推断出格，没有
// 标注可写就不写。
func TestDispatchBriefSourceFactRowsCarryReliabilityNotes(t *testing.T) {
	db := kalmanPromptDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "前提可靠性：覆盖格单次观察 · 否定结论 · 更正 1 次") {
		t.Fatalf("single negative observation lost its reliability note:\n%s", p)
	}
	if !strings.Contains(p, "前提可靠性：覆盖格 2 次观察一致") {
		t.Fatalf("consistent pair lost its reliability note:\n%s", p)
	}
	if n := strings.Count(p, "前提可靠性："); n != 2 {
		t.Fatalf("reliability notes = %d, want exactly the two attributable mounts (multi-original stays out):\n%s", n, p)
	}
	// 单次观察永远不标「已确认」：标注行自身不得携带确认状态。
	for _, line := range strings.Split(p, "\n") {
		if strings.Contains(line, "前提可靠性：") && strings.Contains(line, "已确认") {
			t.Fatalf("a reliability note claims a confirmation state: %s", line)
		}
	}
}
