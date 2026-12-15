package board

// 4z: 产品自己的热度模块（docs/04-unified-console.md §2）。内核文件里只留字段与一行
// 调用；这里的读法不改任何准入：热度只排序、只解释。

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// HotFactsCap bounds the hot-fact supply list on the board. It is a digest of
// the ledger's most attractive facts, not an inventory; the facts API enumerates.
const HotFactsCap = 10

// Heat is the read-time attention weight of one queued direction. It is derived
// from the facts the direction stands on, the evidence those facts carry, the
// new facts that woke it, and the penalties visible in the ledger (missing
// premises, failed attempts, duplicate work). It is a sort key and an
// explanation, never an admission rule: a low-heat direction stays dispatchable.
type Heat struct {
	Score float64 `json:"score"`
	// Why is the human-readable breakdown. Keep it short: it is transcribed
	// into the commander prompt.
	Why []string `json:"why,omitempty"`
}

// FactHeat is one hot fact plus how many open directions consume it.
type FactHeat struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	Title      string  `json:"title"`
	Score      float64 `json:"score"`
	Consumers  int     `json:"consumers"`
	Unconsumed bool    `json:"unconsumed"`
}

// heatIndex is built once per board read. It holds the maps the heat functions
// query, so computing every pending direction stays linear in the pending set
// plus the facts those directions touch.
type heatIndex struct {
	now        time.Time
	facts      map[string]model.Fact
	evidence   map[string]model.Evidence
	runs       map[string]model.Run
	byEntity   map[string][]model.Fact
	consumers  map[string]int
	premiseUse map[string][]string
}

// heatIndexForDB is the one call a board read makes: it lifts the evidence
// index out of the ledger clone, so BuildFromDB's hook stays a single line.
func heatIndexForDB(db store.DB, facts map[string]model.Fact, runs map[string]model.Run, now time.Time) *heatIndex {
	evidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		evidence[e.ID] = e
	}
	return newHeatIndex(db, facts, evidence, runs, now)
}

func newHeatIndex(db store.DB, facts map[string]model.Fact, evidence map[string]model.Evidence, runs map[string]model.Run, now time.Time) *heatIndex {
	h := &heatIndex{
		now:        now,
		facts:      facts,
		evidence:   evidence,
		runs:       runs,
		byEntity:   make(map[string][]model.Fact, len(facts)/4),
		consumers:  make(map[string]int, len(facts)),
		premiseUse: make(map[string][]string),
	}
	for _, f := range db.Facts {
		if f.Withdrawn() || f.Kind == "note" || f.EntityRef == "" {
			continue
		}
		h.byEntity[f.EntityRef] = append(h.byEntity[f.EntityRef], f)
	}
	// Consumers are open directions that name the fact, reference it, or show
	// interest in its entity. Done/parked directions no longer consume.
	for _, in := range db.Intents {
		if !consumesFacts(in.Status) {
			continue
		}
		seen := make(map[string]bool)
		for _, id := range append(append(append([]string{}, in.FromFactIDs...), in.ContextFactIDs...), in.PinnedFactIDs...) {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			h.consumers[id]++
		}
		for _, ref := range in.InterestEntityRefs {
			for _, f := range h.byEntity[ref] {
				if seen[f.ID] {
					continue
				}
				seen[f.ID] = true
				h.consumers[f.ID]++
			}
		}
	}
	for _, in := range db.Intents {
		if in.Status != model.StatusPending || in.StoppedBy != "" || in.StoppedReason != "" {
			continue
		}
		for _, id := range in.FromFactIDs {
			h.premiseUse[id] = append(h.premiseUse[id], in.ID)
		}
	}
	return h
}

func consumesFacts(status string) bool {
	return status == model.StatusPending || status == model.StatusRunning || status == model.StatusWaiting
}

// halfLife is the decay period for one fact. A hypothesis is a lead, not an
// observation: it fades in minutes. A generalization stands longer than a
// single observation. Verifiable kinds (credential, vulnerability) stay warm
// long enough for the next worker to pick them up.
func halfLife(f model.Fact) time.Duration {
	switch f.ClaimForm {
	case model.ClaimFormHypothesis:
		return 30 * time.Minute
	case model.ClaimFormGeneralization:
		return 24 * time.Hour
	}
	switch f.Kind {
	case "cred", "vuln", "loot", "artifact":
		return 24 * time.Hour
	case "host", "service", "endpoint":
		return 6 * time.Hour
	}
	return 6 * time.Hour
}

// attraction returns 0–1-ish attention for one fact. Evidence is the only
// non-LLM signal in the ledger, so it is the multiplier that makes a proven
// observation outrank a bare claim.
func (h *heatIndex) attraction(f model.Fact) float64 {
	if f.Withdrawn() {
		return 0
	}
	observed := f.CreatedAt
	if f.ObservedAt != nil {
		observed = *f.ObservedAt
	}
	age := h.now.Sub(observed)
	if age < 0 {
		age = 0
	}
	life := halfLife(f)
	decay := math.Pow(0.5, age.Hours()/life.Hours())

	verified := 0
	for _, id := range f.EvidenceIDs {
		if e, ok := h.evidence[id]; ok && store.EvidenceVerifiable(e) {
			verified++
		}
	}
	unverified := len(f.EvidenceIDs) - verified
	weight := decay * (1 + 0.5*float64(verified) + 0.25*float64(unverified))
	if f.ClaimForm == model.ClaimFormHypothesis {
		weight *= 0.3
	}
	if f.ClaimForm == "" && f.Assumption() {
		// Legacy inference rows carry no claim form; they must not outrank a
		// witnessed observation just because they are newer.
		weight *= 0.6
	}
	return weight
}

func (h *heatIndex) meanAttraction(ids []string) (float64, []model.Fact) {
	if len(ids) == 0 {
		return 0, nil
	}
	sum := 0.0
	used := make([]model.Fact, 0, len(ids))
	for _, id := range ids {
		f, ok := h.facts[id]
		if !ok {
			continue
		}
		sum += h.attraction(f)
		used = append(used, f)
	}
	if len(used) == 0 {
		return 0, nil
	}
	return sum / float64(len(used)), used
}

// direction computes heat for one frontier row and returns the ids that woke
// it and the open directions sharing its premise.
func (h *heatIndex) direction(in model.Intent, fi *FrontierItem) (*Heat, []string, []string) {
	woken := h.woken(in)
	shared := h.shared(in.ID, in.FromFactIDs)

	premise, _ := h.meanAttraction(in.FromFactIDs)
	context, _ := h.meanAttraction(in.ContextFactIDs)

	score := premise + 0.5*context
	why := make([]string, 0, 5)
	if len(in.FromFactIDs) > 0 {
		why = append(why, fmt.Sprintf("挂载 %d 条事实，均值 %.2f", len(in.FromFactIDs), premise))
	} else {
		why = append(why, "无挂载事实（首触）")
	}
	if len(in.ContextFactIDs) > 0 {
		why = append(why, fmt.Sprintf("参考 %d 条事实，均值 %.2f", len(in.ContextFactIDs), context))
	}
	if n := len(woken); n > 0 {
		score += 0.4 * float64(n)
		why = append(why, fmt.Sprintf("被 %d 条新事实唤醒", n))
	}
	if len(fi.Blocked) > 0 {
		score -= 1.0 * float64(len(fi.Blocked))
		why = append(why, fmt.Sprintf("%d 条挂载事实缺失或撤回", len(fi.Blocked)))
	}
	if len(fi.PremiseChanged) > 0 {
		score -= 0.5
		why = append(why, "挂载事实已改版，需重读")
	}
	if len(shared) > 0 {
		score -= 0.6 * math.Min(2, float64(len(shared)))
		why = append(why, fmt.Sprintf("与 %d 条方向共享前提", len(shared)))
	}
	if penalty := h.failurePenalty(in); penalty > 0 {
		score -= penalty
		why = append(why, "上次尝试未产出事实")
	}
	score = math.Round(score*100) / 100
	return &Heat{Score: score, Why: why}, woken, shared
}

// woken lists facts recorded after the direction was created whose entity is
// in the direction's declared interest or is shared with a premise. These are
// the "new information" that should pull the direction back into view.
func (h *heatIndex) woken(in model.Intent) []string {
	mounted := make(map[string]bool, len(in.FromFactIDs)+len(in.ContextFactIDs)+len(in.PinnedFactIDs))
	for _, id := range in.FromFactIDs {
		mounted[id] = true
	}
	for _, id := range in.ContextFactIDs {
		mounted[id] = true
	}
	for _, id := range in.PinnedFactIDs {
		mounted[id] = true
	}
	entities := make(map[string]bool)
	for _, ref := range in.InterestEntityRefs {
		if ref != "" {
			entities[ref] = true
		}
	}
	for _, id := range append(append([]string{}, in.FromFactIDs...), in.ContextFactIDs...) {
		if f, ok := h.facts[id]; ok && f.EntityRef != "" {
			entities[f.EntityRef] = true
		}
	}
	type candidate struct {
		id    string
		score float64
	}
	seen := make(map[string]bool)
	var candidates []candidate
	for ref := range entities {
		for _, f := range h.byEntity[ref] {
			if mounted[f.ID] || seen[f.ID] {
				continue
			}
			if !f.CreatedAt.After(in.CreatedAt) {
				continue
			}
			seen[f.ID] = true
			candidates = append(candidates, candidate{id: f.ID, score: h.attraction(f)})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].score > candidates[j].score })
	if len(candidates) > 3 {
		candidates = candidates[:3]
	}
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.id)
	}
	return out
}

func (h *heatIndex) shared(id string, from []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, fid := range from {
		for _, other := range h.premiseUse[fid] {
			if other == id || seen[other] {
				continue
			}
			seen[other] = true
			out = append(out, other)
		}
	}
	sort.Strings(out)
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// failurePenalty fades with a two-hour half-life: a direction that just failed
// without producing a fact drops, but it does not stay buried forever.
//
// 「有没有产出」与结束类别共用 kalman.HasOutput 这一个判断：失败但账本里落了事实
// （note 也算）不惩罚。旧行（没有结算记录）在 HasOutput 里按声明数回退，行为不变。
func (h *heatIndex) failurePenalty(in model.Intent) float64 {
	r, ok := h.runs[in.RunID]
	if !ok || kalman.HasOutput(r) {
		return 0
	}
	switch r.StopReason {
	case "", "completed":
		return 0
	}
	end := r.StartedAt
	if r.EndedAt != nil {
		end = *r.EndedAt
	}
	age := h.now.Sub(end)
	if age < 0 {
		age = 0
	}
	return 0.8 * math.Pow(0.5, age.Hours()/2)
}

// hotFacts returns the most attractive facts, unconsumed first. It is a supply
// signal for the next round's planning, not a queue.
func (h *heatIndex) hotFacts(limit int) []FactHeat {
	out := make([]FactHeat, 0, limit)
	for _, f := range h.facts {
		// A hypothesis or a legacy inference is a lead, not supply: it must not
		// fill the hot-fact list even when it is fresh.
		if f.Withdrawn() || f.Kind == "note" || f.ClaimForm == model.ClaimFormHypothesis || f.Assumption() {
			continue
		}
		score := h.attraction(f)
		if score <= 0 {
			continue
		}
		out = append(out, FactHeat{
			ID: f.ID, Kind: f.Kind, Title: f.Title,
			Score:      math.Round(score*100) / 100,
			Consumers:  h.consumers[f.ID],
			Unconsumed: h.consumers[f.ID] == 0,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Unconsumed != out[j].Unconsumed {
			return out[i].Unconsumed
		}
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func promptHotFacts(items []FactHeat, n int) []FactHeat {
	if len(items) == 0 {
		return nil
	}
	out := make([]FactHeat, len(items))
	copy(out, items)
	for i := range out {
		out[i].Title = promptClip(out[i].Title, PromptSummaryRunes)
	}
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}
