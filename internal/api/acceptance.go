package api

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// MaxAcceptanceCriteria bounds a manifest so it cannot turn the commander's
// round prompt into a second ledger. It is a shape limit, not a policy about
// how deeply a direction may probe: the operator may still write one member
// per host or one per class, and the number of members never decides progress.
const MaxAcceptanceCriteria = 50

// maxAcceptanceTextRunes bounds one member's criterion text. It is prose the
// board prints back to the decider, not a program; a long field is a runaway
// transcript, so it is rejected at authoring time instead of clipped silently.
const maxAcceptanceTextRunes = 500

// normalizeAcceptance validates and trims an authored manifest. A nil manifest
// is legal (no structured acceptance). Duplicated or empty IDs are rejected:
// an answer must bind to exactly one member, and a stable ID that collides
// silently would make the board's per-member report ambiguous. The zero mode
// becomes "all"; "any" is an existence goal that defines no total.
func normalizeAcceptance(a *model.Acceptance) (*model.Acceptance, error) {
	if a == nil {
		return nil, nil
	}
	if len(a.Criteria) > MaxAcceptanceCriteria {
		return nil, fmt.Errorf("验收清单最多 %d 项，当前 %d 项", MaxAcceptanceCriteria, len(a.Criteria))
	}
	mode := model.AcceptanceMode(strings.TrimSpace(string(a.Mode)))
	if mode == "" {
		mode = model.AcceptanceAll
	}
	if mode != model.AcceptanceAll && mode != model.AcceptanceAny {
		return nil, fmt.Errorf("验收清单 mode 只能是 all 或 any，当前 %q", a.Mode)
	}
	out := &model.Acceptance{Mode: mode, Criteria: make([]model.AcceptanceCriterion, 0, len(a.Criteria))}
	seen := make(map[string]bool, len(a.Criteria))
	for i, c := range a.Criteria {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			return nil, fmt.Errorf("验收清单第 %d 项缺少 id", i+1)
		}
		if seen[id] {
			return nil, fmt.Errorf("验收清单 id 重复：%s", id)
		}
		seen[id] = true
		text := strings.TrimSpace(c.Text)
		if text == "" {
			return nil, fmt.Errorf("验收清单 %s 的标准为空", id)
		}
		if utf8.RuneCountInString(text) > maxAcceptanceTextRunes {
			return nil, fmt.Errorf("验收清单 %s 超过 %d 个字符", id, maxAcceptanceTextRunes)
		}
		out.Criteria = append(out.Criteria, model.AcceptanceCriterion{ID: id, Text: text})
	}
	return out, nil
}

// renderAcceptanceEval turns a manifest into the criterion string the harness
// evaluator receives. It is only used when the author supplied Acceptance but
// no explicit Eval: an explicit Eval always wins, because it is the operator's
// own evaluator text and Acceptance is the ledger-side structure. Rendering is
// deterministic so the archived brief and the run agree on the same criterion.
func renderAcceptanceEval(a *model.Acceptance) string {
	if a == nil || len(a.Criteria) == 0 {
		return ""
	}
	var b strings.Builder
	total := "逐项验收：每项都要有结论，分母是成员数。"
	if a.Mode == model.AcceptanceAny {
		total = "存在性验收：找到即达成，不定义总量。"
	}
	b.WriteString(total)
	for _, c := range a.Criteria {
		b.WriteString("\n- [")
		b.WriteString(c.ID)
		b.WriteString("] ")
		b.WriteString(c.Text)
	}
	return b.String()
}
