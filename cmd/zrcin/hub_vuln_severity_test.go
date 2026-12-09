package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/vulnlib"
)

// The library outlives the project, so the entry must carry the fact's grade at
// write time; after a delete there is no ledger left to copy it from.
func TestRecordVulnCarriesSeverityIntoTheLibrary(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}
	h := &hub{vulns: lib}
	h.recordVuln(p, nil, model.Fact{
		ID: "f_1", Kind: "vuln", Title: "越权读订单",
		Severity: model.SeverityCritical,
	}, nil)
	entries := lib.List("p_1", "", 10)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if got := entries[0].Severity; got != model.SeverityCritical {
		t.Fatalf("entry severity = %q, want %q", got, model.SeverityCritical)
	}
}

// A step citation names the declared evidence path ("raw/resp.txt"); the library
// copy lives under its own layout. The mirror carries the explicit mapping, so
// the detail sheet resolves a citation into a previewable file instead of
// matching by name.
func TestRecordVulnMapsStepCitationsToLibraryCopies(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	caseDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(caseDir, "in_9", "raw"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(caseDir, "in_9", "raw", "resp.txt")
	if err := os.WriteFile(src, []byte("HTTP/1.1 200 OK"), 0o644); err != nil {
		t.Fatal(err)
	}
	preserved, err := evidence.Preserve(caseDir, src)
	if err != nil {
		t.Fatal(err)
	}
	// SourceURI is the case-relative origin the ledger records at admission.
	ev, err := st.AddEvidence(model.Evidence{
		RunID: "r_1", IntentID: "in_9", Name: "resp.txt", Size: preserved.Size,
		URI: preserved.URI, Digest: preserved.Digest, SourceURI: "in_9/raw/resp.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  caseDir,
		Store:    st,
	}
	h := &hub{vulns: lib}
	// uris 是调用点(store hook)从 fact.EvidenceIDs 解析出的保全对象 URI;
	// backfill 的同款拼法在 vuln_library_test.go。
	h.recordVuln(p, nil, model.Fact{
		ID: "f_1", Kind: "vuln", Title: "越权读订单", IntentID: "in_9",
		EvidenceIDs: []string{ev.ID},
		Profile: &model.VulnDetails{
			VulnType: "越权",
			Steps:    []model.VulnStep{{Title: "步骤", Evidence: []string{"raw/resp.txt"}}},
		},
	}, []string{preserved.URI})
	entries := lib.List("p_1", "", 10)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	bySource := entries[0].EvidenceBySource
	if bySource == nil || bySource["raw/resp.txt"] == "" {
		t.Fatalf("the step citation does not resolve to a library copy: %+v", bySource)
	}
	if !strings.HasPrefix(bySource["raw/resp.txt"], vulnlib.EvidenceDir+"/") {
		t.Fatalf("the mapping must point into the library: %q", bySource["raw/resp.txt"])
	}
	if _, ok := lib.EvidencePath(bySource["raw/resp.txt"]); !ok {
		t.Fatalf("the mapped copy does not exist on disk: %q", bySource["raw/resp.txt"])
	}
}
