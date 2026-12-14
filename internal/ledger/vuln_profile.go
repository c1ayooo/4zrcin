package ledger

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// VulnProfileReason checks the structural shape of a declared write-up. The
// only two rules are structural: a step names a title (a step the read side
// cannot caption is a step that will not render), and a step's evidence
// citations resolve to this fact's own evidence (a citation that names nothing
// the reader can open is a dangling reference). Content is never judged here —
// no keyword check, no completeness bar: whether the write-up is good enough is
// the writer's and the reviewer's judgment, not the parse layer's.
// resolvable is the set of citations that count as this fact's own evidence:
// declaration paths on the declaration channel, evidence file names on the
// report-eval seed channel. Both entry points run this one rule.
func VulnProfileReason(p *model.VulnDetails, resolvable map[string]bool) string {
	if p == nil {
		return ""
	}
	for i, step := range p.Steps {
		// A whitespace-only title renders as no caption, same as an empty one:
		// the title counts only when it carries content (the report-eval seed
		// gate rejects on this same rule, internal/api/eval_seed.go).
		if strings.TrimSpace(step.Title) == "" {
			return fmt.Sprintf("第 %d 步没有标题", i+1)
		}
		for _, cite := range step.Evidence {
			if !resolvable[cite] {
				return fmt.Sprintf("第 %d 步的证据引用「%s」解析不到本条事实的证据", i+1, cite)
			}
		}
	}
	return ""
}

// resolveCitations turns a resolved declaration file list into the citation
// set VulnProfileReason checks against.
func resolveCitations(evidence []string) map[string]bool {
	resolved := make(map[string]bool, len(evidence))
	for _, e := range evidence {
		resolved[e] = true
	}
	return resolved
}

// cloneProfile deep-copies a declared write-up so the fact never shares slice
// backing with the parse layer's line (the same reason every list field is
// cloned on the way into a fact).
func cloneProfile(in *model.VulnDetails) *model.VulnDetails { return model.CloneProfile(in) }

// CloneProfile is the exported form of cloneProfile. 4z: the backfill landing
// (internal/verifier/backfill.go) writes a parsed write-up into an existing fact
// through store.UpdateFact and must not leave the row sharing slice backing with
// its own parse result; the copy rule stays the one definition above.
func CloneProfile(in *model.VulnDetails) *model.VulnDetails {
	return cloneProfile(in)
}

// sameProfile compares two write-ups by content. Empty and nil slices are the
// same value (the JSON round trip and store detachment normalise one to the
// other), and two parses of the same line yield two distinct pointers — a
// duplicate read must not look like a change because of either.
func sameProfile(a, b *model.VulnDetails) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.DeepEqual(emptylessProfile(a), emptylessProfile(b))
}

// emptylessProfile returns a comparable copy of the write-up with every empty
// slice left nil, so nil and [] compare equal.
func emptylessProfile(in *model.VulnDetails) model.VulnDetails {
	value := cloneProfile(in)
	if value.Assets != nil && len(value.Assets) == 0 {
		value.Assets = nil
	}
	if value.URLs != nil && len(value.URLs) == 0 {
		value.URLs = nil
	}
	if value.Harms != nil && len(value.Harms) == 0 {
		value.Harms = nil
	}
	if value.Fixes != nil && len(value.Fixes) == 0 {
		value.Fixes = nil
	}
	if value.Steps != nil && len(value.Steps) == 0 {
		value.Steps = nil
	}
	for i := range value.Steps {
		if value.Steps[i].Evidence != nil && len(value.Steps[i].Evidence) == 0 {
			value.Steps[i].Evidence = nil
		}
	}
	return *value
}
