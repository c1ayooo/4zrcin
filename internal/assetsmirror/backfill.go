package assetsmirror

import (
	"log"
	"os"
	"path/filepath"
	"time"

	assetstore "github.com/c1ayooo/4zassets/store"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// LibraryPath is where a project's asset library lives: <项目目录>/assets/
// assets.db, same level as the ledger — the library belongs to the project
// (docs/assets.md), so deleting the project directory takes it with it.
func LibraryPath(projectDir string) string {
	return filepath.Join(projectDir, "assets", "assets.db")
}

// OpenLibrary opens (creating if absent) the library at LibraryPath. The bool
// reports a fresh creation — the caller's cue to run the first backfill.
func OpenLibrary(projectDir string) (*Service, bool, error) {
	path := LibraryPath(projectDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	_, statErr := os.Stat(path)
	fresh := os.IsNotExist(statErr)
	store, err := assetstore.Open(path)
	if err != nil {
		return nil, false, err
	}
	return &Service{Store: store}, fresh, nil
}

// needsBackfill reports whether a backfill still owes a run: the marker is
// written only after a whole backfill (or rebuild, which refills) finished, so
// "assets present, marker missing" can only be a half-written index left by a
// crashed pass — it must be resumed, and the idempotent Mirror upserts make
// the rerun harmless. Only an explicit rebuild's own marker (or any marker at
// all) stops it.
func needsBackfill(svc *Service) bool {
	if svc == nil || svc.Store == nil {
		return false
	}
	if _, ok, err := svc.Store.GetMeta("backfill_done"); err != nil || ok {
		return false
	}
	return true
}

// NeedsBackfill is the exported check the hub makes when attaching a project.
func NeedsBackfill(svc *Service) bool { return needsBackfill(svc) }

// Backfill mirrors one ledger's host and service facts into the service's
// library and writes the done marker into that same store. The ledger is
// read-only here — the library is derived data, so a full re-run loses
// nothing. The returned count only covers facts that actually mirrored:
// unparseable titles and mirror failures don't count (the same口径 as the
// page meta).
func (s *Service) Backfill(projectID string, st *store.Store) int {
	if s == nil || s.Store == nil {
		return 0
	}
	facts := 0
	for _, f := range st.ListFacts("", 0) {
		if f.Kind != "host" && f.Kind != "service" {
			continue
		}
		uris := make([]string, 0, len(f.EvidenceIDs))
		for _, id := range f.EvidenceIDs {
			if e, ok := st.EvidenceByID(id); ok {
				uris = append(uris, e.URI)
			}
		}
		if s.MirrorFact(projectID, f, uris) {
			facts++
		}
	}
	// The marker is the crash-safety of the backfill: written only here, a
	// failed write means the next start re-runs the idempotent pass.
	if err := s.Store.SetMeta("backfill_done", time.Now().UTC().Format(time.RFC3339)); err != nil {
		log.Printf("assets: 回填标记写入失败：%v（下次启动会重跑幂等回填）", err)
	}
	return facts
}
