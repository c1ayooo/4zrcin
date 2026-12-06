package api

// Honeypot assessment → ledger note. The node's honeypot brick scores scan
// targets and HTTP responses against its signature library and ships the
// verdict as an event sidecar. The assessment is a lead, not a fact: it says
// "this target looks like a honeypot" and nothing here blocks, reroutes or
// re-grades anything — the model and the operator read it and decide.
//
// One note per signature and target, deduped across the whole project: a scan
// and every captured request against the same target would otherwise append
// one near-identical row per exchange, and a sidecar only carries the
// signatures that matched on that exchange — so the note's identity is the
// dedupe unit itself (target × signature) and the latest observation of that
// pair replaces its text, whichever direction made it. The refresh is the
// store's atomic upsert; the row keeps its original intent and source run,
// and the text names where the latest observation came from. The per-event
// history stays in the run journal, where every sidecar is recorded
// verbatim.

import (
	"fmt"
	"log"
	"net/url"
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

// recordHoneypotHit lands or refreshes one target×signature note. The store
// upsert is atomic and project-wide: two runs first-hitting the same pair
// land one row, and a later hit from another direction refreshes it without
// moving its origin.
func (s *Server) recordHoneypotHit(run *model.Run, runID string, verdict *payloads.HoneypotVerdict, hit payloads.HoneypotHit, name string) {
	title := honeypotNoteTitle(verdict.Target, name)
	summary := fmt.Sprintf("蜜罐特征命中（%.2f）：%s（%s）", hit.Confidence, name, hit.ID)
	doc := honeypotDoc(runID, run.IntentID, verdict, hit, summary)
	if _, _, err := s.Store.UpsertDerivedNote(model.Fact{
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
	}, func(f *model.Fact) {
		f.Summary = summary
		f.Doc = doc
		f.DeclaredConfidence = "observed"
	}); err != nil {
		log.Printf("run %s: 落蜜罐线索失败：%v", runID, err)
	}
}

// honeypotDoc keeps the evidence of the match: which field matched, which
// pattern, which observed value satisfied it, and which run of which intent
// saw it latest (the row's own origin stays with its first observation).
func honeypotDoc(runID, intentID string, verdict *payloads.HoneypotVerdict, hit payloads.HoneypotHit, summary string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "目标：%s（来源 %s）\n", verdict.Target, verdict.Tool)
	fmt.Fprintf(&b, "最新观测：运行 %s（意图 %s）\n", runID, intentID)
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
// exact target ("host:port") and by host. The join is on structured fields
// only (the note's tag and entity ref), never on title text.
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
		for _, key := range honeypotKeys(f.EntityRef) {
			if key.hostPort != "" {
				byTarget[key.hostPort] = view
			}
			if key.host != "" {
				byHost[key.host] = view
			}
		}
	}
	return byTarget, byHost
}

// honeypotKey is one badge lookup key: the exact host:port for a service row
// and the bare host for a host row.
type honeypotKey struct {
	hostPort string
	host     string
}

// honeypotKeys derives the badge lookup keys from one note's structured
// target. A captured flow's target is a full URL — it parses to host and
// port (an explicit port, or the scheme's default), spelled the way
// splitService spells service facts, so the badge joins the host and port
// rows the assets page renders. A scan artifact's target is ip:port as
// written, which keeps its current keys.
func honeypotKeys(entityRef string) []honeypotKey {
	if strings.Contains(entityRef, "://") {
		u, err := url.Parse(entityRef)
		if err != nil || u.Hostname() == "" {
			return nil
		}
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			switch u.Scheme {
			case "https":
				port = "443"
			case "http":
				port = "80"
			default:
				return nil
			}
		}
		return []honeypotKey{{hostPort: host + ":" + port, host: host}}
	}
	if host, _, ok := splitService(entityRef); ok {
		return []honeypotKey{{hostPort: entityRef, host: host}}
	}
	return []honeypotKey{{host: entityRef}}
}
