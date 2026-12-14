package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// graphFile is the executor's read-only snapshot of the ledger. It lives inside
// .zrcin, which never travels in a bundle: it is a working view, not a deliverable.
const graphFile = ".zrcin/graph.json"

// writeGraph writes the snapshot and reports whether the prompt may point at
// it. A failed write is not a failed dispatch — the run still has the brief,
// and the brief must not promise a file that is not there.
func writeGraph(workDir string, db store.DB, scope string, focus ...string) bool {
	return writeGraphFiles(workDir, "", db, scope, focus...) == nil
}

func writeGraphFiles(workDir, prefix string, db store.DB, scope string, focus ...string) error {
	// The graph is a decision surface: an executor reads it and acts. A fact
	// has no verification state, so the surface carries every row that was not
	// withdrawn; the evidence and the current claim are what the reader judges.
	projected := decisionDB(db)
	var g board.Graph
	if len(focus) > 0 {
		g = board.BuildTaskGraph(projected, scope, focus[0])
		// The catalog uses only IDs, versions and states. It must look up
		// those states in the same ledger that supplied the graph.
		g.Context.Manifest = path.Join(prefix, ".zrcin/context.json")
		if err := writeTaskManifest(workDir, prefix, db, focus[0]); err != nil {
			return err
		}
	} else {
		g = board.BuildGraph(projected, scope)
	}
	target := filepath.Join(workDir, filepath.FromSlash(graphFile))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return writeJSONFileAtomic(target, g)
}

// decisionDB keeps every fact that was not withdrawn in the ledger copy a
// decision surface is built from. A withdrawn row is unusable as a premise or a
// finding, so it does not ride a surface the model reads by default; the row
// itself stays readable through the fact API with its retraction history.
func decisionDB(db store.DB) store.DB {
	kept := make([]model.Fact, 0, len(db.Facts))
	for _, f := range db.Facts {
		if f.Withdrawn() {
			continue
		}
		kept = append(kept, f)
	}
	db.Facts = kept
	return db
}

// Premise states in the task manifest. The manifest is a state view, so these
// words are the run's whole answer to "where does this mounted fact stand?":
//
//	recorded        — the record exists in the ledger (a note is recorded too;
//	                   mounting is not an endorsement, and a registered original
//	                   that cannot be opened is a recorded gap, not a refusal —
//	                   dispatch logs dispatch_gap)
//	withdrawn       — taken back by its author or the operator
//	missing         — named as a premise, absent from the ledger
//
// Adding a synonym here (pending, stale, …) breaks the one contract the run
// reads, so extend this list instead of inventing a word at the write site.
const (
	premiseRecorded  = "recorded"
	premiseWithdrawn = "withdrawn"
	premiseMissing   = "missing"
)

func writeTaskManifest(workDir, prefix string, db store.DB, intentID string) error {
	type ref struct {
		ID      string `json:"id"`
		Version uint64 `json:"version"`
		State   string `json:"state"`
		// AppliesTo is the recorded scope of the premise. A reader that mounts
		// this fact must see how narrow the observation was; absent means the
		// writer recorded no scope, not that the host was tested.
		AppliesTo *model.FactScope `json:"applies_to,omitempty"`
	}
	byID := map[string]model.Fact{}
	versions := map[string]uint64{}
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	if db.Memory != nil {
		for _, c := range db.Memory.History {
			if c.Kind == "fact" {
				versions[c.ID] = c.Version
			}
		}
	}
	refs := []ref{}
	for _, in := range db.Intents {
		if in.ID == intentID {
			for _, id := range in.FromFactIDs {
				state := premiseRecorded
				f, ok := byID[id]
				if !ok {
					state = premiseMissing
				} else if f.Withdrawn() {
					state = premiseWithdrawn
				}
				fact := byID[id]
				refs = append(refs, ref{id, versions[id], state, fact.AppliesTo})
			}
		}
	}
	dir := filepath.Join(workDir, ".zrcin", "context")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	pages := []string{}
	for start := 0; start < len(refs); start += 128 {
		end := start + 128
		if end > len(refs) {
			end = len(refs)
		}
		name := fmt.Sprintf("premises-%04d.json", len(pages)+1)
		raw, err := json.Marshal(refs[start:end])
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			return err
		}
		pages = append(pages, path.Join(prefix, ".zrcin/context", name))
	}
	// A later dispatch can need fewer pages than an earlier one; without this
	// sweep the directory keeps higher-numbered pages that the new manifest
	// does not name, and a reader following the old names finds stale premises.
	keep := map[string]bool{}
	for _, rel := range pages {
		keep[filepath.Base(rel)] = true
	}
	if err := pruneStalePages(dir, "premises-*.json", keep); err != nil {
		return err
	}
	manifest := map[string]any{"intent_id": intentID, "prerequisites_total": len(refs), "pages": pages, "graph_query": "/api/graph?root=intent:" + intentID + "&direction=ancestors&depth=0", "fact_query": "/api/facts?intent=" + intentID, "snapshot": true}
	if db.Memory != nil {
		manifest["epoch"] = db.Memory.Epoch
		manifest["seq"] = db.Memory.Seq
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(workDir, ".zrcin", "context.json"), raw, 0600)
}
