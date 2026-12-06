package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A nodes.json that does not name shared_case keeps the historical reading:
// the case directory is shared. The declaration itself travels through the
// console's node list (NodeInfo), and a spelled-out true reads the same.
func TestSharedCaseDefaultsToSharedAndTravelsToNodeInfo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.json")
	body := `{
	  "default": "lab",
	  "nodes": [
	    {"id": "lab", "aop": "http://10.0.0.5:18766", "token": "t", "agent": "gpu"},
	    {"id": "remote", "aop": "http://10.0.0.9:18766", "token": "t", "agent": "w1",
	     "shared_case": false}
	  ]
	}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	lab, _ := r.Spec("lab")
	if !lab.SharesCase() {
		t.Fatal("an undeclared node must read as shared")
	}
	remote, _ := r.Spec("remote")
	if remote.SharesCase() {
		t.Fatal("shared_case=false must read as not shared")
	}
	byID := map[string]bool{}
	for _, info := range r.Infos() {
		if info.ID == "remote" {
			byID["declared"] = info.SharedCase != nil && !*info.SharedCase
		}
		if info.ID == "lab" {
			byID["default"] = info.SharedCase == nil
		}
	}
	if !byID["declared"] || !byID["default"] {
		t.Fatalf("node infos lost the declaration: %+v", byID)
	}
}

// An audit node is a one-shot process on the control plane's own machine:
// declaring it non-shared is a contradiction and is refused with the reason,
// not silently treated as shared.
func TestAuditNodeCannotDeclareSeparateCase(t *testing.T) {
	falsy := false
	_, err := New([]Spec{{ID: "audit", Audit: true, Bin: "b", SharedCase: &falsy}}, "")
	if err == nil || !strings.Contains(err.Error(), "shared_case=false") {
		t.Fatalf("err = %v, want the audit contradiction refusal", err)
	}
	if _, err := New([]Spec{{ID: "audit", Audit: true, Bin: "b"}}, ""); err != nil {
		t.Fatalf("undeclared audit node refused: %v", err)
	}
}
