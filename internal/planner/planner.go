// Package planner turns the ledger into consignments.
//
// The planner is a separate role from the commander and the executor: it reads
// only the ledger and the project documents the caller hands it, calls the
// model once, and returns proposals. It never touches the target, never runs a
// command and never writes a fact — the shell registers whatever says yes to.
//
// The split rule is the one the project already states: one consignment is one
// independently acceptable result. The planner is told how many free execution
// slots exist, but the number of proposals is a judgement, not a quota: a hard
// "exactly N" would be the fixed playbook the project forbids.
package planner

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// Proposal is one consignment the planner wants registered.
type Proposal struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Eval        string   `json:"eval,omitempty"`
	FromFactIDs []string `json:"from_fact_ids,omitempty"`
}

// Drop is a proposal the shell refused, with the reason kept for the console
// and the log. It is not an error: one unusable proposal does not discard the
// rest of the plan.
type Drop struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// Result is one planning round.
type Result struct {
	Reason    string     `json:"reason"`
	Proposals []Proposal `json:"proposals"`
	Dropped   []Drop     `json:"dropped,omitempty"`
	Model     string     `json:"model,omitempty"`
	Tokens    int        `json:"tokens,omitempty"`
}

// Planner is the planning role. Store is read-only from here; Complete is the
// single model call (the caller owns endpoint, credentials and timeouts).
type Planner struct {
	Store    *store.Store
	Complete func(ctx context.Context, system, user string) (content, modelName string, tokens int, err error)
	// Capacity reports running and limit at call time; free slots bound the
	// proposal count and are stated to the model as a fact.
	Capacity func() (running, limit int)
	// MaxProposals caps one round regardless of capacity (0 = capacity bound).
	MaxProposals int
	// Facts bounds how many ledger facts go into the brief (0 = 40).
	Facts int
}

const (
	defaultFacts        = 40
	maxTitleRunes       = 80
	maxDescriptionRune  = 2000
	maxEvalRunes        = 400
	factSummaryClipRune = 300
)

// Plan builds the brief, calls the model once and validates the answer against
// the current ledger. Validation is structural (ids exist, not withdrawn,
// titles present, no duplicate of a live direction); whether a proposal is
// worth doing stays the model's judgement.
func (p *Planner) Plan(ctx context.Context, docs Docs) (Result, error) {
	if p == nil || p.Store == nil {
		return Result{}, fmt.Errorf("planner: 未配置账本")
	}
	if p.Complete == nil {
		return Result{}, fmt.Errorf("planner: 未配置模型")
	}
	running, limit := 0, 0
	if p.Capacity != nil {
		running, limit = p.Capacity()
	}
	free := limit - running
	if limit <= 0 {
		free = 0
	}
	if free <= 0 {
		return Result{Reason: "没有空闲执行槽位，跳过规划"}, nil
	}
	if p.MaxProposals > 0 && free > p.MaxProposals {
		free = p.MaxProposals
	}
	facts := p.Store.ListFacts("", p.factLimit())
	brief := buildUserBrief(p.Store, docs, running, limit, free, facts)
	content, modelName, tokens, err := p.Complete(ctx, systemPrompt, brief)
	if err != nil {
		return Result{}, err
	}
	res, err := parsePlan(content)
	if err != nil {
		return Result{}, err
	}
	res.Model, res.Tokens = modelName, tokens
	res.Proposals, res.Dropped = p.validate(res.Proposals, free)
	return res, nil
}

func (p *Planner) factLimit() int {
	if p.Facts > 0 {
		return p.Facts
	}
	return defaultFacts
}

// Docs is the project material the caller already holds: the three documents
// the commander reads, already clipped by the caller.
type Docs struct {
	Scope    string
	Brief    string
	Goal     string
	Operator string
}

const systemPrompt = `你是 4zrcin 项目的规划者。你只读账本与项目文档，不接触目标系统、不执行命令、不产生事实。
你的产出是给执行者的意图：一条意图说明这一步做什么、怎样算完成，不规定具体打法。
硬约束：
- 一条意图对应一个可独立验收的结果；多个独立结果不要合成一条待办清单，同一个结果也不要拆成多条。
- 只依据输入里的账本事实与项目文档；没有事实时只能提出侦察类意图（把现场落成事实），不得编造事实 id。
- 不要与在办或待派发的意图重复；同一结果只登记一次。
- 条数由独立结果和空闲槽位决定，最多等于空槽数；没有值得独立开展的工作就返回空数组并说明原因。
只输出一个 JSON 对象，不要代码块、不要解释文字。`

func buildUserBrief(st *store.Store, docs Docs, running, limit, free int, facts []model.Fact) string {
	var b strings.Builder
	b.WriteString("## 项目文档\n")
	writeDoc(&b, "起点/范围", docs.Scope)
	writeDoc(&b, "任务书", docs.Brief)
	writeDoc(&b, "终点目标", docs.Goal)
	writeDoc(&b, "操作员最新指令", docs.Operator)

	b.WriteString("\n## 终点目标（账本）\n")
	open := 0
	for _, g := range st.Goals() {
		if g.Closed || g.Met {
			continue
		}
		fmt.Fprintf(&b, "- %s：%s\n", g.ID, clip(g.Statement, 500))
		open++
		if open >= 5 {
			break
		}
	}
	if open == 0 {
		b.WriteString("- （没有开放目标）\n")
	}

	b.WriteString("\n## 当前意图\n")
	any := false
	for _, in := range st.ListIntents() {
		if in.Status == model.StatusDone {
			continue
		}
		fmt.Fprintf(&b, "- [%s] %s %s：%s\n", in.ID, in.Status, in.Title, clip(in.Description, 200))
		any = true
	}
	if !any {
		b.WriteString("- （没有在办或待派发意图）\n")
	}

	b.WriteString("\n## 账本事实\n")
	if len(facts) == 0 {
		b.WriteString("- （账本还没有事实；此时只能规划“侦察并把现场落成事实”这一类意图）\n")
	}
	for i, f := range facts {
		if i >= 40 {
			break
		}
		if f.Withdrawn() {
			continue
		}
		fmt.Fprintf(&b, "- %s [%s] %s：%s\n", f.ID, f.Kind, clip(f.Title, 120), clip(f.Summary, factSummaryClipRune))
	}

	fmt.Fprintf(&b, "\n## 并发\n上限 %d，在跑 %d，空闲 %d。本轮最多登记 %d 条。\n", limit, running, free, free)
	b.WriteString("\n输出格式：{\"reason\":\"一句话说明这轮为什么这样拆\",\"proposals\":[{\"title\":\"...\",\"description\":\"...\",\"eval\":\"...\",\"from_fact_ids\":[\"f_x\"]}]}\n")
	return b.String()
}

func writeDoc(b *strings.Builder, name, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	fmt.Fprintf(b, "### %s\n%s\n", name, clip(text, 2000))
}

func parsePlan(content string) (Result, error) {
	text := strings.TrimSpace(content)
	if i := strings.Index(text, "{"); i >= 0 {
		if j := strings.LastIndex(text, "}"); j > i {
			text = text[i : j+1]
		}
	}
	var res Result
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		return Result{}, fmt.Errorf("planner: 解析模型输出失败：%w（输出前 200 字：%s）", err, clip(content, 200))
	}
	return res, nil
}

// validate keeps the proposals the ledger can honour. A proposal is dropped
// whole when one of its premises is missing or withdrawn — a plan built on a
// dead fact is not silently rewritten.
func (p *Planner) validate(in []Proposal, free int) ([]Proposal, []Drop) {
	var out []Proposal
	var drops []Drop
	seen := map[string]bool{}
	live := map[string]bool{}
	for _, it := range p.Store.ListIntents() {
		if it.Status == model.StatusDone {
			continue
		}
		live[normalizeTitle(it.Title)] = true
	}
	for _, pr := range in {
		pr.Title = clip(strings.TrimSpace(pr.Title), maxTitleRunes)
		pr.Description = clip(strings.TrimSpace(pr.Description), maxDescriptionRune)
		pr.Eval = clip(strings.TrimSpace(pr.Eval), maxEvalRunes)
		if pr.Title == "" && pr.Description != "" {
			pr.Title = clip(firstLine(pr.Description), maxTitleRunes)
		}
		if pr.Title == "" {
			drops = append(drops, Drop{Title: pr.Title, Reason: "缺标题"})
			continue
		}
		if pr.Description == "" {
			drops = append(drops, Drop{Title: pr.Title, Reason: "缺说明：执行者没有停手线"})
			continue
		}
		key := normalizeTitle(pr.Title)
		if seen[key] || live[key] {
			drops = append(drops, Drop{Title: pr.Title, Reason: "与已有或在办意图重复"})
			continue
		}
		bad := false
		for _, id := range pr.FromFactIDs {
			f, ok := p.Store.FactByID(id)
			if !ok {
				drops = append(drops, Drop{Title: pr.Title, Reason: "引用的事实不存在：" + id})
				bad = true
				break
			}
			if f.Withdrawn() {
				drops = append(drops, Drop{Title: pr.Title, Reason: "引用的事实已撤回：" + id})
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		if len(out) >= free {
			drops = append(drops, Drop{Title: pr.Title, Reason: "超出本轮空槽"})
			continue
		}
		seen[key] = true
		out = append(out, pr)
	}
	return out, drops
}

func normalizeTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.Join(strings.Fields(s), " ")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// Hint renders the plan as one log line: what was proposed and what was
// refused, without the bodies.
func (r Result) Hint() string {
	titles := make([]string, 0, len(r.Proposals))
	for _, p := range r.Proposals {
		titles = append(titles, p.Title)
	}
	sort.Strings(titles)
	return strings.Join(titles, " / ")
}

// ObserveTime is the fact freshness key the brief may use later; kept here so
// the prompt and the console agree on one definition.
func ObserveTime(f model.Fact) time.Time {
	if f.ObservedAt != nil {
		return *f.ObservedAt
	}
	return f.CreatedAt
}
