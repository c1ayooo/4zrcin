package rules

import (
	"path/filepath"
	"testing"
)

// The shapes below were produced by a real node run (cyber-harness
// exts/4zrules, brick 3): the state file names the directory kinds, carries
// the source block and line counts, lists no fallback kinds, and the built-in
// dictionaries arrive as a names-and-counts manifest. The shell must list
// that report as it is.
func TestTheBrickReportShapeIsListed(t *testing.T) {
	dir := t.TempDir()
	node := filepath.Join(dir, NodeDir)
	write(t, filepath.Join(node, builtinFingersHTTP), "[]")
	write(t, filepath.Join(node, builtinFingersSocket), "[]")
	write(t, filepath.Join(node, builtinPOCs), "[]")
	write(t, filepath.Join(node, nodeState), `{
  "brick": 3,
  "updated_at": "2026-11-30T20:11:55Z",
  "available": true,
  "pending": false,
  "builtin": {"fingers": 9951, "pocs": 463, "dicts": 14},
  "fallback_kinds": [],
  "files": [
    {"path": "dicts/gen/made.txt", "kind": "dicts", "source": "generated", "state": "applied",
     "generated_by": {"project": "p1", "intent": "in_1", "run": "r_1", "node": "local", "at": "2026-12-01T00:00:00Z"},
     "lines": 3, "parsed": 3, "compiled": 3},
    {"path": "dicts/words.txt", "kind": "dicts", "source": "operator", "state": "applied", "lines": 2, "parsed": 2, "compiled": 2},
    {"path": "fingers/custom/x.yaml", "kind": "fingers", "source": "operator", "state": "applied", "parsed": 1, "compiled": 1}
  ]
}
`)
	write(t, filepath.Join(node, "builtin-dicts.json"), `{"items":[
  {"name":"admin","lines":1002},{"name":"cgi","lines":639},{"name":"common","lines":115},
  {"name":"default","lines":9646},{"name":"dir","lines":5152},{"name":"editor","lines":95},
  {"name":"iis","lines":79},{"name":"java","lines":1665},{"name":"js","lines":153},
  {"name":"k8s","lines":57},{"name":"log","lines":208},{"name":"springboot","lines":306},
  {"name":"swagger","lines":54},{"name":"weblogic","lines":312}]}`)
	write(t, filepath.Join(dir, "dicts", "words.txt"), "alpha\nbeta\n")
	write(t, filepath.Join(dir, "dicts", "gen", "made.txt"), "one\ntwo\nthree\n")
	write(t, filepath.Join(dir, "fingers", "custom", "x.yaml"), "- name: x\n  rule:\n    - regexps:\n        body:\n          - x\n")

	store := New(dir)
	rows, matched, err := store.List(ListOptions{Kind: KindDicts})
	if err != nil {
		t.Fatal(err)
	}
	if matched != 16 || len(rows) != 16 {
		t.Fatalf("dict rows = %d matched %d; want 14 built-in + 2 instance", len(rows), matched)
	}
	if common := byName(rows, "common"); common.Origin != OriginBuiltin || common.Lines != 115 {
		t.Fatalf("built-in dict = %+v", common)
	}
	generated := byPath(rows, "dicts/gen/made.txt")
	if generated.Origin != OriginGenerated || generated.Source != "generated" || generated.Lines != 3 ||
		generated.GeneratedBy == nil || generated.GeneratedBy.Project != "p1" || generated.GeneratedBy.Run != "r_1" {
		t.Fatalf("generated dict row = %+v", generated)
	}
	operator := byPath(rows, "dicts/words.txt")
	if operator.Origin != OriginInstance || operator.Source != "operator" || operator.Lines != 2 || operator.State != "applied" {
		t.Fatalf("operator dict row = %+v", operator)
	}
	meta, err := store.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Builtin[KindDicts] != 14 || len(meta.FallbackKinds) != 0 {
		t.Fatalf("meta = %+v; want 14 built-in dicts and no fallback kinds", meta)
	}

	fingers, _, err := store.List(ListOptions{Kind: KindFingers})
	if err != nil {
		t.Fatal(err)
	}
	if x := byPath(fingers, "fingers/custom/x.yaml"); x.NodeKind != "fingers" || x.Origin != OriginInstance {
		t.Fatalf("finger row = %+v; want the node's directory kind passed through", x)
	}

	state, reported, err := store.Status()
	if err != nil || !reported || state["brick"] != float64(3) {
		t.Fatalf("status = %v reported %v err %v", state, reported, err)
	}
}

// byPath returns the row for an instance path.
func byPath(rows []Rule, path string) Rule {
	for _, row := range rows {
		if row.Path == path {
			return row
		}
	}
	return Rule{}
}
