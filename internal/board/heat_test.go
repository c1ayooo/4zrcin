package board

// 4z: 产品自己的热度模块测试（heat.go）。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func heatFixtureNow() time.Time {
	return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
}

func heatIndexFor(t *testing.T, now time.Time, facts ...model.Fact) *heatIndex {
	t.Helper()
	byID := make(map[string]model.Fact, len(facts))
	for _, f := range facts {
		byID[f.ID] = f
	}
	return &heatIndex{now: now, facts: byID, evidence: map[string]model.Evidence{}}
}

// 2026-12-14，操作员报告：会话页共享现场的「③ 热事实 · 供料」一直是空的，① 待领活
// 的热度全是 0.00。原因是内核升级时这个模块没有带过来：View 没有 hot_facts、
// FrontierItem 没有 heat，那一块读什么都是空的，与账本里有多少事实无关。这里锁住
// 接线本身：读 board 就带供料清单与方向热度，执行者的会话读不到清单，指挥官轮次
// 拿回清单。
func TestBoardCarriesHotFacts(t *testing.T) {
	now := time.Now()
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_free", Kind: "vuln", Title: strings.Repeat("长", 300), CreatedAt: now.Add(-time.Minute)},
			{ID: "f_used", Kind: "host", Title: "10.0.0.1", CreatedAt: now},
		},
		Intents: []model.Intent{{ID: "in_a", Title: "work", Status: model.StatusPending, FromFactIDs: []string{"f_used"}, CreatedAt: now}},
	}
	v := BuildFromDB(db, 20)
	if len(v.HotFacts) != 2 || v.HotFacts[0].ID != "f_free" || !v.HotFacts[0].Unconsumed {
		t.Fatalf("hot facts = %+v, want f_free (unconsumed) first", v.HotFacts)
	}
	if used := v.HotFacts[1]; used.ID != "f_used" || used.Consumers != 1 || used.Unconsumed || used.Kind != "host" {
		t.Fatalf("consumed hot fact = %+v", used)
	}
	if len(v.Frontier) != 1 || v.Frontier[0].Heat == nil || v.Frontier[0].Heat.Score <= 0 || len(v.Frontier[0].Heat.Why) == 0 {
		t.Fatalf("frontier row carries no heat: %+v", v.Frontier)
	}
	// The console reads the API board as JSON: the field must be on the wire.
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"hot_facts":[`) || !strings.Contains(string(raw), `"heat":{`) {
		t.Fatalf("board JSON lacks hot_facts/heat: %s", raw)
	}

	// An executor reads the ledger itself: a ranked shortlist would read as a
	// work queue. The commander is who the supply is for, with clipped titles.
	if session := ForSession(v); session.HotFacts != nil {
		t.Fatalf("session board carries hot facts: %+v", session.HotFacts)
	}
	prompt := ForPrompt(v)
	if len(prompt.HotFacts) != 2 || len([]rune(prompt.HotFacts[0].Title)) != PromptSummaryRunes+1 {
		t.Fatalf("prompt hot facts = %+v", prompt.HotFacts)
	}
	// Clipping the prompt copy must not clip the console's.
	if len([]rune(v.HotFacts[0].Title)) != 300 {
		t.Fatalf("console hot-fact title was clipped: %d runes", len([]rune(v.HotFacts[0].Title)))
	}
}

// A fact's attention must fall with age; otherwise the oldest observation in
// the ledger would outrank everything forever.
func TestAttractionDecaysWithAge(t *testing.T) {
	now := heatFixtureNow()
	at := func(age time.Duration) float64 {
		f := model.Fact{ID: "f1", Kind: "host", CreatedAt: now.Add(-age)}
		return heatIndexFor(t, now, f).attraction(f)
	}
	fresh, six, day := at(0), at(6*time.Hour), at(24*time.Hour)
	if !(fresh > six && six > day) {
		t.Fatalf("attraction not decreasing: 0h=%v 6h=%v 24h=%v", fresh, six, day)
	}
	// Host half-life is 6h, so one day is four half-lives: 1/16 of fresh.
	if day > fresh/15 {
		t.Fatalf("24h attraction %v not near 1/16 of fresh %v", day, fresh)
	}
}

// Evidence is the one non-model signal in the ledger: a digest-verifiable
// observation must outrank an uncited one, and a cited-but-unverifiable row
// sits between them.
func TestAttractionWeightsEvidence(t *testing.T) {
	now := heatFixtureNow()
	digest := strings.Repeat("a", 64)
	none := model.Fact{ID: "f_none", Kind: "vuln", CreatedAt: now}
	unverified := model.Fact{ID: "f_un", Kind: "vuln", CreatedAt: now, EvidenceIDs: []string{"e_un"}}
	verified := model.Fact{ID: "f_ok", Kind: "vuln", CreatedAt: now, EvidenceIDs: []string{"e_ok"}}

	h := &heatIndex{
		now:      now,
		facts:    model.FactIndex([]model.Fact{none, unverified, verified}),
		evidence: map[string]model.Evidence{"e_un": {ID: "e_un"}, "e_ok": {ID: "e_ok", Digest: digest}},
	}
	aNone, aUn, aOK := h.attraction(none), h.attraction(unverified), h.attraction(verified)
	if !(aOK > aUn && aUn > aNone) {
		t.Fatalf("evidence not weighted: none=%v unverified=%v verified=%v", aNone, aUn, aOK)
	}
}

// A hypothesis is a lead, not coverage. Newer guesses must not push a
// witnessed observation out of the frontier.
func TestHypothesisSinksBeneathObservation(t *testing.T) {
	now := heatFixtureNow()
	obs := model.Fact{ID: "f_obs", Kind: "vuln", ClaimForm: model.ClaimFormObservation, CreatedAt: now.Add(-time.Hour)}
	hyp := model.Fact{ID: "f_hyp", Kind: "vuln", ClaimForm: model.ClaimFormHypothesis, CreatedAt: now}
	h := heatIndexFor(t, now, obs, hyp)
	if h.attraction(hyp) >= h.attraction(obs) {
		t.Fatalf("hypothesis %v not below observation %v", h.attraction(hyp), h.attraction(obs))
	}
}

// A withdrawn row is audit material: it must never attract work.
func TestWithdrawnFactHasNoAttraction(t *testing.T) {
	now := heatFixtureNow()
	retracted := now.Add(-time.Minute)
	f := model.Fact{ID: "f1", Kind: "vuln", CreatedAt: now, RetractedAt: &retracted}
	if got := heatIndexFor(t, now, f).attraction(f); got != 0 {
		t.Fatalf("withdrawn fact attraction = %v, want 0", got)
	}
}

// A direction whose last run ended without declaring a fact drops for a while,
// but the penalty decays: the direction is not buried permanently.
func TestFailurePenaltyLowersDirectionAndFades(t *testing.T) {
	now := heatFixtureNow()
	ended := now.Add(-6 * time.Hour)
	fact := model.Fact{ID: "f1", Kind: "host", CreatedAt: now.Add(-time.Hour)}
	intent := model.Intent{
		ID: "in_a", Status: model.StatusPending, Title: "retry me",
		FromFactIDs: []string{"f1"}, RunID: "r1",
		CreatedAt: now.Add(-12 * time.Hour),
	}
	failed := store.DB{
		Intents: []model.Intent{intent},
		Facts:   []model.Fact{fact},
		Runs: []model.Run{{
			ID: "r1", IntentID: "in_a", StartedAt: now.Add(-7 * time.Hour),
			EndedAt: &ended, StopReason: "error", DeclaredFacts: 0,
		}},
	}
	facts := model.FactIndex(failed.Facts)
	runs := map[string]model.Run{"r1": failed.Runs[0]}
	hFailed := newHeatIndex(failed, facts, map[string]model.Evidence{}, runs, now)

	clean := failed
	clean.Runs = nil
	hClean := newHeatIndex(clean, facts, map[string]model.Evidence{}, map[string]model.Run{}, now)

	fi := FrontierItem{ID: "in_a", Ready: true, Prerequisites: 1}
	failedHeat, _, _ := hFailed.direction(intent, &fi)
	cleanHeat, _, _ := hClean.direction(intent, &fi)
	if !(failedHeat.Score < cleanHeat.Score) {
		t.Fatalf("failed direction score %v not below clean %v", failedHeat.Score, cleanHeat.Score)
	}
	// 6h at a 2h half-life is three half-lives: 0.8 * 0.5^3 = 0.1.
	if penalty := hFailed.failurePenalty(intent); penalty < 0.09 || penalty > 0.11 {
		t.Fatalf("failure penalty after 6h = %v, want ~0.1", penalty)
	}

	// A run that declared facts is work, not failure: no penalty.
	produced := failed
	produced.Runs = []model.Run{{
		ID: "r1", IntentID: "in_a", StartedAt: now.Add(-7 * time.Hour),
		EndedAt: &ended, StopReason: "error", DeclaredFacts: 1,
	}}
	hProduced := newHeatIndex(produced, facts, map[string]model.Evidence{}, map[string]model.Run{"r1": produced.Runs[0]}, now)
	if got := hProduced.failurePenalty(intent); got != 0 {
		t.Fatalf("penalty for a run with declarations = %v, want 0", got)
	}
}

// 热度的失败惩罚与结束类别共用「有没有产出」这一个判断，不各算一套：失败但账本里
// 落了事实（哪怕只是一条 note）就不惩罚；只有结算记录记为零产出的失败才降。旧行
// （没有结算记录）按声明数回退，行为不变——结算记录是后来才写上运行行的。
func TestFailurePenaltyReadsSettlementOutput(t *testing.T) {
	now := heatFixtureNow()
	ended := now.Add(-time.Hour)
	intent := model.Intent{
		ID: "in_a", Status: model.StatusPending, Title: "retry me", RunID: "r1",
		CreatedAt: now.Add(-2 * time.Hour),
	}
	penalty := func(r model.Run) float64 {
		db := store.DB{Intents: []model.Intent{intent}, Runs: []model.Run{r}}
		h := newHeatIndex(db, model.FactIndex(nil), map[string]model.Evidence{}, map[string]model.Run{"r1": r}, now)
		return h.failurePenalty(intent)
	}
	failed := func(settle *model.SettleRecord, declared int) model.Run {
		return model.Run{
			ID: "r1", IntentID: "in_a", Status: model.RunFailed,
			StartedAt: now.Add(-2 * time.Hour), EndedAt: &ended,
			StopReason: "error", DeclaredFacts: declared, Settle: settle,
		}
	}
	if got := penalty(failed(&model.SettleRecord{Facts: 1}, 0)); got != 0 {
		t.Fatalf("失败但落了 1 条事实，惩罚 = %v，want 0", got)
	}
	if got := penalty(failed(&model.SettleRecord{Notes: 1}, 0)); got != 0 {
		t.Fatalf("失败但只落了一条 note，惩罚 = %v，want 0", got)
	}
	if got := penalty(failed(&model.SettleRecord{}, 0)); got <= 0 {
		t.Fatalf("零产出的失败没有惩罚：%v", got)
	}
	// 旧行没有结算记录：按声明数回退，改动前后的行为不变。
	if got := penalty(failed(nil, 1)); got != 0 {
		t.Fatalf("旧行声明了事实，惩罚 = %v，want 0", got)
	}
	if got := penalty(failed(nil, 0)); got <= 0 {
		t.Fatalf("旧行零声明没有惩罚：%v", got)
	}
}

// The frontier must be ordered before it is cut. Cutting while iterating made
// the order "newest first", so an older direction that new facts woke never
// reached the prompt once `limit` newer rows filled the list.
func TestFrontierSortsBeforeTruncating(t *testing.T) {
	// BuildFromDB reads its own clock: fixture times must be relative to real
	// now, or every fact is months old and decays to zero.
	now := time.Now()
	digest := strings.Repeat("b", 64)
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_hot", Kind: "vuln", ClaimForm: model.ClaimFormObservation, CreatedAt: now.Add(-time.Minute), EvidenceIDs: []string{"e1"}},
			{ID: "f_cold", Kind: "host", CreatedAt: now.Add(-48 * time.Hour)},
		},
		Evidence: []model.Evidence{{ID: "e1", Digest: digest}},
		Intents: []model.Intent{
			{ID: "in_old_hot", Title: "old but woken", Status: model.StatusPending, FromFactIDs: []string{"f_hot"}, CreatedAt: now.Add(-30 * time.Hour)},
			{ID: "in_new_1", Title: "new cold 1", Status: model.StatusPending, FromFactIDs: []string{"f_cold"}, CreatedAt: now.Add(-2 * time.Hour)},
			{ID: "in_new_2", Title: "new cold 2", Status: model.StatusPending, FromFactIDs: []string{"f_cold"}, CreatedAt: now.Add(-time.Hour)},
		},
	}
	v := BuildFromDB(db, 2)
	if len(v.Frontier) != 2 {
		t.Fatalf("frontier rows = %d, want 2", len(v.Frontier))
	}
	if v.Frontier[0].ID != "in_old_hot" {
		t.Fatalf("hottest direction %q is not first: %+v", v.Frontier[0].ID, v.Frontier)
	}
	for _, fi := range v.Frontier {
		if fi.Heat == nil || fi.Heat.Score == 0 {
			t.Fatalf("frontier row %s carries no heat", fi.ID)
		}
	}
	// Equal heat keeps the ledger's newest-first order.
	if v.Frontier[1].ID != "in_new_2" {
		t.Fatalf("tie-break is not newest first: %+v", v.Frontier)
	}
	// Heat orders the list and never admits: a cold direction is still on it
	// when there is room, still ready.
	if !v.Frontier[1].Ready {
		t.Fatalf("cold direction lost its readiness: %+v", v.Frontier[1])
	}
}

// Heat is derived at read time and must stay out of the digest: otherwise the
// passing clock would wake the commander every round.
func TestHeatDoesNotEnterDigest(t *testing.T) {
	now := time.Now()
	mk := func(observed time.Time) store.DB {
		return store.DB{
			Facts: []model.Fact{{ID: "f1", Kind: "host", CreatedAt: observed}},
			Intents: []model.Intent{{
				ID: "in_a", Title: "work", Status: model.StatusPending,
				FromFactIDs: []string{"f1"}, CreatedAt: observed.Add(-time.Hour),
			}},
		}
	}
	fresh := BuildFromDB(mk(now), 20)
	old := BuildFromDB(mk(now.Add(-30*time.Hour)), 20)
	if fresh.Frontier[0].Heat.Score == old.Frontier[0].Heat.Score {
		t.Fatalf("heat did not change with fact age: %v", fresh.Frontier[0].Heat.Score)
	}
	if Digest(fresh) != Digest(old) {
		t.Fatalf("age-only change altered digest: %s vs %s", Digest(fresh), Digest(old))
	}
	if ContentDigest(fresh) != ContentDigest(old) {
		t.Fatalf("age-only change altered content digest: %s vs %s", ContentDigest(fresh), ContentDigest(old))
	}
}

// The hot-fact list is supply, not leads: hypotheses, legacy inferences and
// notes are excluded, and a fact no open direction consumes comes first.
func TestHotFactsSkipLeadsAndListUnconsumedFirst(t *testing.T) {
	now := heatFixtureNow()
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_consumed", Kind: "host", CreatedAt: now.Add(-time.Minute)},
			{ID: "f_free", Kind: "vuln", CreatedAt: now.Add(-2 * time.Hour)},
			{ID: "f_hyp", Kind: "vuln", ClaimForm: model.ClaimFormHypothesis, CreatedAt: now},
			{ID: "f_inferred", Kind: "host", DeclaredConfidence: "inferred", CreatedAt: now},
			{ID: "f_note", Kind: "note", CreatedAt: now},
		},
		Intents: []model.Intent{{
			ID: "in_a", Status: model.StatusPending, FromFactIDs: []string{"f_consumed"}, CreatedAt: now,
		}},
	}
	h := newHeatIndex(db, model.FactIndex(db.Facts), map[string]model.Evidence{}, map[string]model.Run{}, now)
	got := h.hotFacts(10)
	if len(got) != 2 || got[0].ID != "f_free" || got[1].ID != "f_consumed" {
		t.Fatalf("hot facts = %+v, want [f_free f_consumed]", got)
	}
	if !got[0].Unconsumed || got[1].Consumers != 1 {
		t.Fatalf("consumer flags = %+v", got)
	}
	// The list is a digest: the cap cuts it after the order is decided.
	if short := h.hotFacts(1); len(short) != 1 || short[0].ID != "f_free" {
		t.Fatalf("capped hot facts = %+v", short)
	}
}

// New facts on an entity the direction names wake it; a fact that is already
// mounted does not count as news.
func TestWokenByNewFactOnSharedEntity(t *testing.T) {
	now := heatFixtureNow()
	mounted := model.Fact{ID: "f_mounted", Kind: "host", EntityRef: "host:10.0.0.1", CreatedAt: now.Add(-2 * time.Hour)}
	fresh := model.Fact{ID: "f_new", Kind: "service", EntityRef: "host:10.0.0.1", CreatedAt: now.Add(-10 * time.Minute)}
	intent := model.Intent{
		ID: "in_a", Status: model.StatusPending, FromFactIDs: []string{"f_mounted"},
		CreatedAt: now.Add(-time.Hour),
	}
	db := store.DB{Intents: []model.Intent{intent}, Facts: []model.Fact{mounted, fresh}}
	facts := model.FactIndex(db.Facts)
	h := newHeatIndex(db, facts, map[string]model.Evidence{}, map[string]model.Run{}, now)
	woken := h.woken(intent)
	if len(woken) != 1 || woken[0] != "f_new" {
		t.Fatalf("woken = %v, want [f_new]", woken)
	}
}

// Two open directions built on the same fact see each other, so duplicate
// work is visible instead of silent.
func TestSharedPremiseListsSiblingDirection(t *testing.T) {
	now := heatFixtureNow()
	fact := model.Fact{ID: "f1", Kind: "host", CreatedAt: now.Add(-time.Hour)}
	a := model.Intent{ID: "in_a", Status: model.StatusPending, FromFactIDs: []string{"f1"}, CreatedAt: now}
	b := model.Intent{ID: "in_b", Status: model.StatusPending, FromFactIDs: []string{"f1"}, CreatedAt: now}
	db := store.DB{Intents: []model.Intent{a, b}, Facts: []model.Fact{fact}}
	h := newHeatIndex(db, model.FactIndex(db.Facts), map[string]model.Evidence{}, map[string]model.Run{}, now)
	shared := h.shared(a.ID, a.FromFactIDs)
	if len(shared) != 1 || shared[0] != "in_b" {
		t.Fatalf("shared = %v, want [in_b]", shared)
	}
}
