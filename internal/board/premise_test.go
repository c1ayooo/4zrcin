package board

// 4z: 卡尔曼支线工单 02 的投影测试。前提可靠性标注与翻转清单的读法在
// internal/kalman/premise.go；这里经 board.BuildFromDB 断言 View 与 JSON，
// 在先做法是 coverage_test.go 与 heat_test.go。

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// premFact 是一条落在覆盖格上的否定观察：host:10.0.0.5 的 /admin 端点，
// anonymous 条件，恰好一份原件（可归属）。
func premFact(id, result string, at time.Time) model.Fact {
	observed := at
	return model.Fact{
		ID:           id,
		Kind:         "note",
		EntityRef:    "host:10.0.0.5",
		AppliesTo:    &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:         []string{model.TagAttempt, model.ResultPrefix + result},
		EvidenceIDs:  []string{"e1"},
		ObservedAt:   &observed,
		CreatedAt:    at,
		ClaimVersion: 1, // 真实行由 store.AddFact 盖上第一版
	}
}

func premDB(facts ...model.Fact) store.DB {
	return store.DB{
		Evidence: []model.Evidence{
			{ID: "e1", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}},
		},
		Facts: facts,
	}
}

// 工单 02：读 board 时每条待派发意图的前提带可靠性标注。复现的真实失败：
// docs/ctf-swarm-observations.md 记过一条凌晨的否定事实在几小时后已不成立，
// 规划仍把它当确定前提拒绝补意图——当时没有任何东西把「单次、否定、多久之前」
// 摆到规划那一眼里。边界：标注是既有信号的汇编，不合成分数；单次观察永远
// 不标「已确认」。
func TestPremiseReliabilityAnnotatesSingleNegativeObservation(t *testing.T) {
	now := time.Now()
	seen := now.Add(-8 * time.Hour) // 超过 host 类 6h 半衰期：年龄必须看得见
	db := premDB(premFact("f_denied", "denied", seen))
	db.Intents = []model.Intent{{
		ID: "in_a", Title: "consumer", Status: model.StatusPending,
		FromFactIDs: []string{"f_denied"}, CreatedAt: now.Add(-time.Hour),
	}}

	v := BuildFromDB(db, 20)

	if len(v.Frontier) != 1 {
		t.Fatalf("frontier rows = %d, want 1", len(v.Frontier))
	}
	notes := v.Frontier[0].Premise
	if len(notes) != 1 {
		t.Fatalf("premise notes = %+v, want one", notes)
	}
	n := notes[0]
	if n.Fact != "f_denied" || n.Cell == "" {
		t.Fatalf("note lost the fact pointer or the cell: %+v", n)
	}
	if n.Observations != 1 || n.Consistent {
		t.Fatalf("a single observation must read as 单次, never consistent: %+v", n)
	}
	if !n.Negative {
		t.Fatalf("a denied observation must read as negative: %+v", n)
	}
	if n.AgeSeconds <= 0 {
		t.Fatalf("an 8h-old observation carries no age: %+v", n)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	if !strings.Contains(js, `"premise_reliability"`) {
		t.Fatalf("board JSON lacks premise_reliability: %s", js)
	}
	// 单次观察不合成「已确认」：标注对象自身不得携带确认状态（playbooks 的
	// confirmed 是上游既有的另一个字段，只查标注这一段）。
	i := strings.Index(js, `"premise_reliability"`)
	j := strings.Index(js[i:], "]")
	if strings.Contains(js[i:i+j], "confirm") {
		t.Fatalf("premise note claims a confirmation state: %s", js[i:i+j])
	}
}

// 工单 02：同格出现第二条结果相同的观察，标注改为「多次一致」；谱系断言版本
// 大于 1 时更正计数正确；绑定当前断言版本的核验与复测被列出，只绑定旧版本的
// 不算；实体上有「动作已完成但之后无新事实」的未对账提示。
func TestPremiseReliabilityCountsConsistencyCorrectionsAndVerification(t *testing.T) {
	now := time.Now()
	old := now.Add(-26 * time.Hour)
	f1 := premFact("f_old", "denied", old)
	f1.ClaimVersion = 2 // 谱系上被更正过一次的断言
	f2 := premFact("f_new", "denied", now.Add(-time.Hour))
	db := premDB(f1, f2)
	db.Reviews = []model.Review{
		{ID: "rv_new", FactID: "f_old", ClaimVersion: 2, Verdict: "pass", CreatedAt: now.Add(-2 * time.Hour)},
		{ID: "rv_old", FactID: "f_old", ClaimVersion: 1, Verdict: "pass", CreatedAt: old},
	}
	db.Retests = []model.Retest{
		{ID: "rt_new", FactID: "f_old", AssertionVersion: 2, Status: model.RetestReproduced, StartedAt: now.Add(-3 * time.Hour)},
		{ID: "rt_old", FactID: "f_old", AssertionVersion: 1, Status: model.RetestReproduced, StartedAt: old},
	}
	// 动作已完成，同实体之后没有新事实：未对账。
	db.Actions = []model.ExternalAction{{
		ID: "act1", EntityRef: "host:10.0.0.5", State: model.ActionCompleted,
		Name: "restart", UpdatedAt: now.Add(-30 * time.Minute),
	}}
	db.Intents = []model.Intent{{
		ID: "in_a", Status: model.StatusPending,
		FromFactIDs: []string{"f_old", "f_new"}, CreatedAt: now.Add(-time.Hour),
	}}

	v := BuildFromDB(db, 20)

	byFact := map[string]kalman.PremiseNote{}
	for _, n := range v.Frontier[0].Premise {
		byFact[n.Fact] = n
	}
	got := byFact["f_old"]
	if got.Observations != 2 || !got.Consistent {
		t.Fatalf("second agreeing observation did not make the note 多次一致: %+v", got)
	}
	if got.Corrections != 1 {
		t.Fatalf("claim version 2 must count one correction: %+v", got)
	}
	if len(got.Verifications) != 1 || got.Verifications[0].Verdict != "pass" {
		t.Fatalf("verifications = %+v, want only the one bound to the current version", got.Verifications)
	}
	if len(got.Retests) != 1 || got.Retests[0].Status != model.RetestReproduced {
		t.Fatalf("retests = %+v, want only the one bound to the current version", got.Retests)
	}
	if !got.Unreconciled {
		t.Fatalf("a completed action with no later fact on the entity is not marked: %+v", got)
	}
}

// 工单 02：当前账本的意图全部没有挂载事实、只写了目标实体——标注必须覆盖这一类，
// 取目标实体上带结果标签的观察，只作阅读上下文，不构成挂载（在先做法是热度
// 的 woken_by）。没有结果标签的普通观察不进入标注。
func TestPremiseReliabilityReadsTargetEntityObservationsWithoutMounts(t *testing.T) {
	now := time.Now()
	dead := premFact("f_dead", "blocked", now.Add(-time.Hour))
	db := premDB(dead)
	db.Intents = []model.Intent{{
		ID: "in_a", Status: model.StatusPending,
		InterestEntityRefs: []string{"host:10.0.0.5"}, CreatedAt: now.Add(-2 * time.Hour),
	}}

	v := BuildFromDB(db, 20)

	notes := v.Frontier[0].Premise
	if len(notes) != 1 || notes[0].Fact != "f_dead" || !notes[0].Negative {
		t.Fatalf("target-entity observation note = %+v, want f_dead negative", notes)
	}

	plain := model.Fact{ID: "f_host", Kind: "host", EntityRef: "host:10.0.0.5", Title: "10.0.0.5", CreatedAt: now.Add(-time.Minute)}
	db2 := premDB(plain)
	db2.Intents = db.Intents
	if notes := BuildFromDB(db2, 20).Frontier[0].Premise; len(notes) != 0 {
		t.Fatalf("a resultless observation was annotated: %+v", notes)
	}
}

// 工单 02：同一覆盖格上结果不同的观察进入翻转清单，按观察时间排列（缺观察
// 时间的事实按写入时间），与声明顺序无关；可归属边界沿用 coverage 的口径：
// 多原件事实不产生观察、不触发翻转，假设类不计；清单上限 10 条，与盲区清单同级。
func TestPremiseFlipsOrderedByObservationTime(t *testing.T) {
	now := time.Now()
	denied := premFact("f_denied", "denied", now.Add(-3*time.Hour))
	ok := premFact("f_ok", "success", now.Add(-time.Hour))
	db := premDB(ok, denied) // 声明顺序故意与观察时间相反
	db.Intents = []model.Intent{{
		ID: "in_a", Status: model.StatusPending,
		FromFactIDs: []string{"f_denied", "f_ok"}, CreatedAt: now,
	}}

	v := BuildFromDB(db, 20)

	if len(v.PremiseFlips) != 1 {
		t.Fatalf("premise flips = %+v, want one", v.PremiseFlips)
	}
	flip := v.PremiseFlips[0]
	if flip.Host != "10.0.0.5" || flip.SelectorKind != model.ScopeEndpoint || flip.Selector != "/admin" {
		t.Fatalf("flip names the wrong cell: %+v", flip)
	}
	if len(flip.Results) != 2 ||
		flip.Results[0].Result != "denied" || flip.Results[0].Fact != "f_denied" ||
		flip.Results[1].Result != "success" || flip.Results[1].Fact != "f_ok" {
		t.Fatalf("flip results are not ordered by observation time: %+v", flip.Results)
	}
	if flip.Results[0].ClaimVersion != 1 || flip.Results[1].ClaimVersion != 1 {
		t.Fatalf("flip results lost the assertion versions: %+v", flip.Results)
	}

	// 多原件与假设不产生观察：加入同一格，翻转清单不增长；假设前提没有覆盖格可标。
	hyp := premFact("f_hyp", "success", now)
	hyp.ClaimForm = model.ClaimFormHypothesis
	multi := premFact("f_multi", "success", now.Add(-2*time.Hour))
	multi.EvidenceIDs = []string{"e1", "e2"}
	db.Evidence = append(db.Evidence, model.Evidence{ID: "e2", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}})
	db.Facts = append(db.Facts, hyp, multi)
	db.Intents = []model.Intent{{ID: "in_a", Status: model.StatusPending, FromFactIDs: []string{"f_hyp"}, CreatedAt: now}}

	v2 := BuildFromDB(db, 20)
	if len(v2.PremiseFlips) != 1 || len(v2.PremiseFlips[0].Results) != 2 {
		t.Fatalf("unattributable material created a flip observation: %+v", v2.PremiseFlips)
	}
	var note *kalman.PremiseNote
	for i := range v2.Frontier[0].Premise {
		if v2.Frontier[0].Premise[i].Fact == "f_hyp" {
			note = &v2.Frontier[0].Premise[i]
		}
	}
	if note == nil {
		t.Fatalf("hypothesis premise got no note: %+v", v2.Frontier[0].Premise)
	}
	if note.Cell != "" || note.Observations != 0 {
		t.Fatalf("a hypothesis must not claim a coverage cell: %+v", *note)
	}

	// 上限 10 条；同界内最新的翻转排最前。
	var many store.DB
	many.Evidence = db.Evidence
	for i := 0; i < 12; i++ {
		ep := fmt.Sprintf("/route/%c", rune('a'+i))
		earlier := premFact(fmt.Sprintf("f_d_%02d", i), "denied", now.Add(-time.Duration(48-i)*time.Hour))
		earlier.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: ep}
		later := premFact(fmt.Sprintf("f_s_%02d", i), "success", now.Add(-time.Duration(12-i)*time.Hour))
		later.AppliesTo = earlier.AppliesTo
		many.Facts = append(many.Facts, earlier, later)
	}
	flips := BuildFromDB(many, 20).PremiseFlips
	if len(flips) != kalman.FlipLimit {
		t.Fatalf("flip list = %d rows, want the bound %d", len(flips), kalman.FlipLimit)
	}
	if flips[0].Selector != "/route/l" {
		t.Fatalf("newest flip %q is not first: %+v", flips[0].Selector, flips)
	}
}

// 工单 02：可见范围——执行者的 board 不带标注与翻转清单（排过序的清单会被读成
// 任务队列，在先做法是热事实清单）；操作员与指挥官轮次拿到，且投影不改动
// 控制台的视图。
func TestPremiseProjectionStaysOutOfExecutorSessions(t *testing.T) {
	now := time.Now()
	denied := premFact("f_denied", "denied", now.Add(-2*time.Hour))
	ok := premFact("f_ok", "success", now.Add(-time.Hour))
	db := premDB(denied, ok)
	db.Intents = []model.Intent{{
		ID: "in_a", Status: model.StatusPending,
		FromFactIDs: []string{"f_denied"}, CreatedAt: now,
	}}

	v := BuildFromDB(db, 20)
	if len(v.PremiseFlips) == 0 || len(v.Frontier) == 0 || len(v.Frontier[0].Premise) == 0 {
		t.Fatalf("fixture built no premise projection: flips=%+v frontier=%+v", v.PremiseFlips, v.Frontier)
	}

	session := ForSession(v)
	if session.PremiseFlips != nil {
		t.Fatalf("session board carries the flip list: %+v", session.PremiseFlips)
	}
	if len(session.Frontier) != len(v.Frontier) {
		t.Fatalf("session lost the frontier rows: %+v", session.Frontier)
	}
	for _, fi := range session.Frontier {
		if fi.Premise != nil {
			t.Fatalf("session frontier carries premise notes: %+v", fi.Premise)
		}
	}
	// 会话投影先拷贝再剥：控制台自己的视图一行不动。
	if len(v.Frontier[0].Premise) == 0 || v.PremiseFlips == nil {
		t.Fatal("ForSession mutated the console view")
	}

	prompt := ForPrompt(v)
	if len(prompt.PremiseFlips) != len(v.PremiseFlips) {
		t.Fatalf("prompt lost the flip list")
	}
	if len(prompt.Frontier[0].Premise) != len(v.Frontier[0].Premise) {
		t.Fatalf("prompt lost the premise notes")
	}
	if len(v.Frontier[0].Premise) == 0 || len(v.PremiseFlips) == 0 {
		t.Fatal("ForPrompt mutated the console view")
	}
}

// 工单 02：时钟流逝不改变决策摘要。标注里的年龄是读时量；摘要若带上它，
// 指挥官会随时间流逝被无谓唤醒（在先做法 TestHeatDoesNotEnterDigest）。
func TestPremiseAgeDoesNotEnterDigest(t *testing.T) {
	now := time.Now()
	mk := func(observed time.Time) store.DB {
		db := premDB(premFact("f_denied", "denied", observed))
		db.Intents = []model.Intent{{
			ID: "in_a", Status: model.StatusPending,
			FromFactIDs: []string{"f_denied"}, CreatedAt: observed.Add(-time.Hour),
		}}
		return db
	}
	fresh := BuildFromDB(mk(now), 20)
	stale := BuildFromDB(mk(now.Add(-48*time.Hour)), 20)
	if fresh.Frontier[0].Premise[0].AgeSeconds == stale.Frontier[0].Premise[0].AgeSeconds {
		t.Fatalf("age did not move between reads: %d", fresh.Frontier[0].Premise[0].AgeSeconds)
	}
	if Digest(fresh) != Digest(stale) {
		t.Fatalf("an age-only change altered the decision digest")
	}
	if ContentDigest(fresh) != ContentDigest(stale) {
		t.Fatalf("an age-only change altered the content digest")
	}
}

// 提示词侧给每条待派发方向的前提标注设上限（热事实先例：控制台留全量，提示词
// 截断）。复现的真实失败：前沿 20 行 × 每行 8 条带嵌套核验/复测的标注，最坏情
// 况把已经是成本大头的指挥官轮次输入明显抬高（编排者要点 3）。边界：截断只动
// 轮次输入——控制台的视图保持全量、输入视图不被改写、决策摘要与内容摘要不变
// （标注本来就不进摘要，这条断言钉住它不被将来改进来）。
func TestForPromptClipsPremiseNotes(t *testing.T) {
	notes := make([]kalman.PremiseNote, kalman.NoteLimit+2)
	for i := range notes {
		notes[i] = kalman.PremiseNote{Fact: fmt.Sprintf("f_%02d", i), Observations: 1}
	}
	v := View{
		Frontier: []FrontierItem{{
			ID:      "in_1",
			Title:   "挂了很多前提的方向",
			Ready:   true,
			Premise: notes,
		}},
	}
	digestBefore, contentBefore := Digest(v), ContentDigest(v)

	got := ForPrompt(v)

	if len(got.Frontier[0].Premise) != PromptPremiseLimit {
		t.Fatalf("prompt premise rows = %d, want %d", len(got.Frontier[0].Premise), PromptPremiseLimit)
	}
	// 保留的是挂载顺序里的前几条（意图的 FromFactIDs 顺序），不是另外排序。
	for i, n := range got.Frontier[0].Premise {
		if n.Fact != notes[i].Fact {
			t.Fatalf("prompt premise[%d] = %s, want %s (mount order)", i, n.Fact, notes[i].Fact)
		}
	}
	if len(v.Frontier[0].Premise) != len(notes) {
		t.Fatal("ForPrompt mutated the console view")
	}
	if got := Digest(got); got != digestBefore {
		t.Fatalf("decision digest moved with premise notes: %s -> %s", digestBefore, got)
	}
	if got := ContentDigest(got); got != contentBefore {
		t.Fatalf("content digest moved with premise notes: %s -> %s", contentBefore, got)
	}
}
