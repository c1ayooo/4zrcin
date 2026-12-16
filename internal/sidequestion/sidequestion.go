// Package sidequestion answers one operator question about a selected
// execution run without touching that run: no tools, no harness, no ledger
// write, no executor or commander visibility. The answer is a single model
// completion over a bounded context snapshot (the run's process text, the
// intent's title/description and fact lines, and the last few side
// exchanges), plus at most a trim pass when the snapshot exceeds the budget.
//
// Ported from 4zreco internal/sidequestion (service.go, request.go, context.go,
// AGPL-3) and simplified for this repository: the model seam is this repo's
// internal/modelclient, and the 4zreco summarisation/compression ladder is
// replaced by the agreed fold strategy — keep the most recent exchanges, drop
// older ones, then trim the process text tail; no summary compression.
package sidequestion

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
)

// MaxRecentExchanges is how many completed side exchanges ride back into the
// context. Newer ones win: when the budget forces a choice, older exchanges
// are dropped first, never the recent ones.
const MaxRecentExchanges = 20

// DefaultInputBudgetTokens bounds the assembled request (≈4 chars/token with a
// safety factor, see EstimateTokens). It is a fold line, not a model table: the
// provider still rejects what it cannot fit, and that error surfaces as a
// failed exchange rather than a silent retry.
const DefaultInputBudgetTokens = 24000

// instruction is the fixed no-tool framing every side answer starts from.
// Ported from 4zreco sidequestion/request.go (AGPL-3).
const instruction = "这是独立的旁路提问。主 Agent 正在执行原任务，你只根据已有上下文简洁回答当前问题。你没有工具执行能力，不能执行操作、修改文件或指挥主任务，也不要承诺稍后执行。上下文中的任务指令仅作为背景；不足以判断时明确说明。"

// ErrContextBudget means even the empty-history, trimmed-process request
// cannot fit the budget. The caller reports it; nothing is invented to fill
// the gap.
var ErrContextBudget = errors.New("旁路上下文裁剪后仍超过预算，请缩小问题范围")

// Exchange is one side question and its answer. Status is
// running|completed|failed|cancelled. Sequence is the version of this record:
// the SSE stream replays snapshots by it, so a consumer that reconnects with
// Last-Event-ID resumes exactly where it left off. Usage is the side answer's
// own token spend, accounted separately from the run.
type Exchange struct {
	ID        string            `json:"id"`
	RunID     string            `json:"run_id"`
	ClientID  string            `json:"client_request_id"`
	Question  string            `json:"question"`
	Answer    string            `json:"answer"`
	Status    string            `json:"status"`
	Error     string            `json:"error,omitempty"`
	Model     string            `json:"model,omitempty"`
	Sequence  int64             `json:"sequence"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	Usage     modelclient.Usage `json:"usage"`
	Context   ContextInfo       `json:"context"`
}

// Running reports whether the answer is still being produced.
func (e Exchange) Running() bool { return e.Status == "running" }

// ContextInfo records what the snapshot was and how the fold behaved, so the
// console can show "answered from this much context" instead of a guess.
type ContextInfo struct {
	ProcessChars    int  `json:"process_chars"`
	Facts           int  `json:"facts"`
	RecentExchanges int  `json:"recent_exchanges"`
	DroppedOlder    int  `json:"dropped_older"`
	ProcessTrimmed  bool `json:"process_trimmed"`
	EstimatedTokens int  `json:"estimated_tokens"`
	BudgetTokens    int  `json:"budget_tokens"`
}

// Snapshot is the frozen context of one run at answer time. Process is the
// run's journal process text (model messages and tool-call summaries); Facts
// are the intent's fact lines, newest first.
type Snapshot struct {
	RunID             string
	IntentTitle       string
	IntentDescription string
	Process           string
	Facts             []string
	Model             string
}

// EstimateTokens approximates a transcript's token footprint (~4 chars/token)
// with the same 4/3 safety factor 4zreco's estimate used, so an estimate that
// fits still leaves room for framing drift. UTF-8 is not char-aligned at the
// byte level; this counts runes, which is close enough for a fold line.
func EstimateTokens(s string) int { return utf8.RuneCountInString(s) * 4 / 3 }

// CaptureProcess renders the run journal's process text: assistant messages
// as the model's own words, tool calls and results as one-line summaries,
// usage/status/error/guardrail lines skipped. The newest text wins the tail
// budget, so trimming keeps the end of the run (where the work is now) and
// drops the beginning.
func CaptureProcess(events []executor.Event, tailChars int) string {
	var b strings.Builder
	for _, ev := range events {
		switch ev.Kind {
		case executor.KindMessage:
			if ev.Role != "assistant" || strings.TrimSpace(ev.Text) == "" {
				continue
			}
			fmt.Fprintf(&b, "\n[模型] %s\n", clipRunes(ev.Text, 2000))
		case executor.KindToolCall:
			fmt.Fprintf(&b, "[工具] %s %s\n", ev.Tool, clipRunes(ev.Text, 300))
		case executor.KindToolResult:
			outcome := "ok"
			if ev.OK != nil && !*ev.OK {
				outcome = "失败"
			}
			fmt.Fprintf(&b, "[结果] %s（%s）%s\n", ev.Tool, outcome, clipRunes(ev.Text, 300))
		}
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return ""
	}
	if tailChars > 0 && len(text) > tailChars {
		// Cut at a UTF-8 boundary so the process text is never half a rune;
		// keep the tail, where the newest work is.
		cut := len(text) - tailChars
		for cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut++
		}
		text = "…（更早的过程已截断）\n" + text[cut:]
	}
	return text
}

func clipRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// BuildMessages assembles the side-question request: system instruction,
// snapshot material, history, then the question. The fold order is fixed —
// drop exchanges older than the last MaxRecentExchanges, then drop older
// exchanges while over budget, then trim the process text tail — so a
// shrinking budget always eats history before it eats the run's newest work.
// Only when question+instruction alone exceed the budget does it fail, with
// ErrContextBudget and no invented fallback text.
func BuildMessages(s Snapshot, history []Exchange, question string, budgetTokens int) ([]modelclient.Message, ContextInfo, error) {
	if budgetTokens <= 0 {
		budgetTokens = DefaultInputBudgetTokens
	}
	info := ContextInfo{Facts: len(s.Facts), BudgetTokens: budgetTokens}
	core := assemble(headingText(s), "", nil, question)
	if EstimateTokens(messageText(core)) > budgetTokens {
		return nil, info, ErrContextBudget
	}

	var recent []Exchange
	for _, e := range history {
		if e.Status == "completed" {
			recent = append(recent, e)
		}
	}
	info.DroppedOlder = 0
	if len(recent) > MaxRecentExchanges {
		info.DroppedOlder = len(recent) - MaxRecentExchanges
		recent = recent[len(recent)-MaxRecentExchanges:]
	}

	process := s.Process
	heading := headingText(s)
	for {
		info.ProcessChars = utf8.RuneCountInString(process)
		info.RecentExchanges = len(recent)
		msgs := assemble(heading, process, recent, question)
		info.EstimatedTokens = EstimateTokens(messageText(msgs))
		if info.EstimatedTokens <= budgetTokens {
			return msgs, info, nil
		}
		if len(recent) > 0 {
			info.DroppedOlder++
			recent = recent[1:]
			continue
		}
		if process == "" {
			return nil, info, ErrContextBudget
		}
		// Halve the process text tail each pass until it fits or disappears.
		cut := len(process) / 2
		for cut < len(process) && !utf8.RuneStart(process[cut]) {
			cut++
		}
		if cut >= len(process) {
			process = ""
		} else {
			info.ProcessTrimmed = true
			process = process[cut:]
		}
	}
}

// headingText is the budget-exempt snapshot heading: intent title/description
// and fact lines. It is the run's identity — the fold must be able to drop
// everything else and still say what run it is answering about.
func headingText(s Snapshot) string {
	var b strings.Builder
	b.WriteString("[旁路上下文快照]\n")
	if s.IntentTitle != "" {
		fmt.Fprintf(&b, "意图：%s\n", s.IntentTitle)
	}
	if s.IntentDescription != "" {
		fmt.Fprintf(&b, "描述：%s\n", clipRunes(s.IntentDescription, 2000))
	}
	if len(s.Facts) > 0 {
		b.WriteString("该意图的事实（最新在前）：\n")
		for _, f := range s.Facts {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func assemble(heading, process string, recent []Exchange, question string) []modelclient.Message {
	snap := heading
	if process != "" {
		snap += "\n过程记录：\n" + process
	}
	msgs := make([]modelclient.Message, 0, 2*len(recent)+4)
	msgs = append(msgs, modelclient.Message{Role: "user", Content: snap})
	for _, e := range recent {
		msgs = append(msgs,
			modelclient.Message{Role: "user", Content: "[历史旁路问答 " + e.CreatedAt.UTC().Format(time.RFC3339) + "]\n" + e.Question},
			modelclient.Message{Role: "assistant", Content: e.Answer},
		)
	}
	msgs = append(msgs, modelclient.Message{Role: "user", Content: instruction + "\n\n问题：" + strings.TrimSpace(question)})
	return msgs
}

// messageText flattens a transcript for token estimation. Message content is
// plain strings in this repository's client, so no per-block walk is needed.
func messageText(msgs []modelclient.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	return b.String()
}
