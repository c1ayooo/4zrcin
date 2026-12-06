package api

// Honeypot assessment → ledger note. The node's honeypot brick scores scan
// targets and HTTP responses against its signature library and ships the
// verdict as an event sidecar. The assessment is a lead, not a fact: it says
// "this target looks like a honeypot" and nothing here blocks, reroutes or
// re-grades anything — the model and the operator read it and decide.
//
// One note per signature and target, refreshed: a scan and every captured
// request against the same target would otherwise append one near-identical
// row per exchange, and a sidecar only carries the signatures that matched on
// that exchange — so the note's identity is the dedupe unit itself (target ×
// signature) and the latest observation of that pair replaces its text. The
// per-event history stays in the run journal, where every sidecar is recorded
// verbatim.

import (
	"fmt"
	"log"
	"strings"

	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// honeypotTag marks the derived notes the assets page reads for its badge.
const honeypotTag = "honeypot"

func honeypotNoteTitle(target, name string) string {
	return "蜜罐命中：" + target + "（" + name + "）"
}

// noteHoneypotHit records one assessment's hits under the run's direction.
// Failures are logged, never fatal: the note is an operator convenience beside
// the journal, which already carries every sidecar verbatim.
func (s *Server) noteHoneypotHit(runID string, verdict *payloads.HoneypotVerdict) {
	if verdict == nil || s.Store == nil {
		return
	}
	run, ok := s.Store.GetRun(runID)
	if !ok {
		return
	}
	for _, hit := range verdict.Hits {
		name := hit.Name
		if name == "" {
			name = hit.ID
		}
		s.recordHoneypotHit(&run, runID, verdict, hit, name)
	}
}

// recordHoneypotHit lands or refreshes one target×signature note.
func (s *Server) recordHoneypotHit(run *model.Run, runID string, verdict *payloads.HoneypotVerdict, hit payloads.HoneypotHit, name string) {
	title := honeypotNoteTitle(verdict.Target, name)
	summary := fmt.Sprintf("蜜罐特征命中（%.2f）：%s（%s）", hit.Confidence, name, hit.ID)
	doc := honeypotDoc(runID, verdict, hit, summary)
	if existing, ok := s.Store.FindDerivedFact(run.IntentID, "note", title); ok {
		_, err := s.Store.UpdateFact(existing.ID, func(f *model.Fact) {
			f.SourceRunID = runID
			f.Summary = summary
			f.Doc = doc
			f.DeclaredConfidence = "observed"
		})
		if err != nil {
			log.Printf("run %s: 刷新蜜罐线索失败：%v", runID, err)
		}
		return
	}
	if _, err := s.Store.AddFact(model.Fact{
		IntentID:           run.IntentID,
		SourceRunID:        runID,
		Kind:               "note",
		Title:              title,
		Summary:            summary,
		Doc:                doc,
		DeclaredConfidence: "observed",
		Origin:             model.OriginDerived,
		EntityRef:          verdict.Target,
		Tags:               []string{honeypotTag},
	}); err != nil {
		log.Printf("run %s: 落蜜罐线索失败：%v", runID, err)
	}
}

// honeypotDoc keeps the evidence of the match: which field matched, which
// pattern, which observed value satisfied it, and which run saw it.
func honeypotDoc(runID string, verdict *payloads.HoneypotVerdict, hit payloads.HoneypotHit, summary string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "目标：%s（来源 %s）\n", verdict.Target, verdict.Tool)
	fmt.Fprintf(&b, "来源运行：%s\n", runID)
	fmt.Fprintf(&b, "\n%s", summary)
	for _, m := range hit.Matches {
		if m.Value != "" {
			fmt.Fprintf(&b, "\n  - %s 命中 %q，观察到 %q", m.Field, m.Pattern, m.Value)
		} else {
			fmt.Fprintf(&b, "\n  - %s 命中 %q", m.Field, m.Pattern)
		}
	}
	return b.String()
}

// honeypotView is one target's badge on the assets page: the note's own
// summary verbatim (signature name, id and confidence), never re-derived here.
type honeypotView struct {
	Target  string `json:"target"`
	NoteID  string `json:"note_id,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// honeypotHits maps the ledger's honeypot notes into badge views keyed by
// exact target ("ip:port") and by host. The join is on structured fields only
// (the note's tag and entity ref), never on title text.
func (s *Server) honeypotHits() (byTarget, byHost map[string]honeypotView) {
	byTarget = map[string]honeypotView{}
	byHost = map[string]honeypotView{}
	for _, f := range s.Store.ListFacts("", 0) {
		if f.Unusable() || f.Kind != "note" || f.EntityRef == "" {
			continue
		}
		marked := false
		for _, tag := range f.Tags {
			if tag == honeypotTag {
				marked = true
				break
			}
		}
		if !marked {
			continue
		}
		view := honeypotView{Target: f.EntityRef, NoteID: f.ID, Summary: f.Summary}
		byTarget[f.EntityRef] = view
		if host, _, ok := splitService(f.EntityRef); ok {
			byHost[host] = view
		} else {
			byHost[f.EntityRef] = view
		}
	}
	return byTarget, byHost
}
