package rules

import (
	"os"
	"path/filepath"
	"testing"
)

// The report and manifests in testdata/brick4 were written by a real node run
// of cyber-harness exts/4zrules (brick 4): the state file names the directory
// kinds, carries the source block and line counts, lists no fallback kinds and
// an empty handoffs map, and the five new kinds arrive as names-and-counts
// manifests. The shell must list that report as it is.
func TestTheBrick4SprayFamilyReportIsListed(t *testing.T) {
	dir := t.TempDir()
	node := filepath.Join(dir, NodeDir)
	for _, name := range []string{
		"state.json", "builtin-dicts.json",
		"builtin-spray-rules.json", "builtin-spray-common.json", "builtin-extract.json",
		"builtin-proton.json", "builtin-proton-filters.json",
	} {
		data, err := os.ReadFile(filepath.Join("testdata", "brick4", name))
		if err != nil {
			t.Fatalf("testdata %s: %v", name, err)
		}
		write(t, filepath.Join(node, name), string(data))
	}
	write(t, filepath.Join(dir, "dicts", "a.txt"), "one\ntwo\n")
	write(t, filepath.Join(dir, "extract", "a.yaml"), "- name: ex\n  regexps:\n    - ex-[0-9]+\n")
	write(t, filepath.Join(dir, "fingers", "custom", "a.yaml"), "- name: a-finger\n  rule:\n    - regexps:\n        body:\n          - a-marker\n")
	write(t, filepath.Join(dir, "pocs", "a.yaml"), "- id: a-poc\n  info:\n    name: A POC\n    severity: info\n")
	write(t, filepath.Join(dir, "proton-filters", "directories.yaml"), "skip:\n  - hotdir\n")
	write(t, filepath.Join(dir, "proton-filters", "extensions.yaml"), "always:\n  - .hotx\n")
	write(t, filepath.Join(dir, "proton", "keys", "k.yaml"), protonTestDoc("k-template", "K Template"))
	write(t, filepath.Join(dir, "proton", "keys", "gen", "kg.yaml"), protonTestDoc("kg-template", "KG Template"))
	write(t, filepath.Join(dir, "proton", "keys", "gen", "kg.yaml.json"),
		`{"project":"p1","intent":"in_1","run":"r_1","node":"local","at":"2026-12-01T00:00:00Z"}`)
	write(t, filepath.Join(dir, "proton", "spray", "s.yaml"), protonTestDoc("s-template", "S Template"))
	write(t, filepath.Join(dir, "proton", "spray-proton", "sp.yaml"), protonTestDoc("sp-template", "SP Template"))
	write(t, filepath.Join(dir, "spray-common", "a.yaml"), "kw:\n  - one\n")
	write(t, filepath.Join(dir, "spray-rules", "a.rule"), "$h\n")
	write(t, filepath.Join(dir, "spray-rules", "gen", "g.rule"), "$x\n")
	write(t, filepath.Join(dir, "spray-rules", "gen", "g.rule.json"),
		`{"project":"p1","intent":"in_1","run":"r_1","node":"local","at":"2026-12-01T00:00:00Z"}`)

	store := New(dir)
	cases := []struct {
		kind    string
		matched int
	}{
		{KindSprayRules, 5},
		{KindSprayCommon, 10},
		{KindExtract, 19},
		{KindProton, 243},
		{KindProtonFilters, 142},
	}
	for _, test := range cases {
		rows, matched, err := store.List(ListOptions{Kind: test.kind})
		if err != nil {
			t.Fatalf("list %s: %v", test.kind, err)
		}
		if matched != test.matched || len(rows) != test.matched {
			t.Fatalf("%s rows = %d matched %d; want %d", test.kind, len(rows), matched, test.matched)
		}
	}

	rules, _, err := store.List(ListOptions{Kind: KindSprayRules})
	if err != nil {
		t.Fatal(err)
	}
	if builtin := byName(rules, "authbypass"); builtin.Origin != OriginBuiltin || builtin.Lines != 54 {
		t.Fatalf("built-in spray rule = %+v", builtin)
	}
	if instance := byPath(rules, "spray-rules/a.rule"); instance.Origin != OriginInstance || instance.Lines != 1 {
		t.Fatalf("operator spray rule = %+v", instance)
	}
	generated := byPath(rules, "spray-rules/gen/g.rule")
	if generated.Origin != OriginGenerated || generated.Source != "generated" ||
		generated.GeneratedBy == nil || generated.GeneratedBy.Project != "p1" || generated.State != "applied" {
		t.Fatalf("generated spray rule = %+v", generated)
	}

	common, _, err := store.List(ListOptions{Kind: KindSprayCommon})
	if err != nil {
		t.Fatal(err)
	}
	if row := byName(common, "kw"); row.Origin != OriginInstance || row.Lines != 1 {
		t.Fatalf("operator keyword = %+v", row)
	}
	if row := byName(common, "bak_ext"); row.Origin != OriginBuiltin || row.Lines != 9 {
		t.Fatalf("built-in keyword = %+v", row)
	}

	extract, _, err := store.List(ListOptions{Kind: KindExtract})
	if err != nil {
		t.Fatal(err)
	}
	if row := byName(extract, "ex"); row.Origin != OriginInstance || row.Kind != KindExtract {
		t.Fatalf("operator extract = %+v", row)
	}

	proton, _, err := store.List(ListOptions{Kind: KindProton})
	if err != nil {
		t.Fatal(err)
	}
	key := byPath(proton, "proton/keys/k.yaml")
	if key.Kind != KindProton || key.ID != "k-template" || key.NodeKind != "proton" || key.Origin != OriginInstance {
		t.Fatalf("proton keys row = %+v", key)
	}
	if generated := byPath(proton, "proton/keys/gen/kg.yaml"); generated.Origin != OriginGenerated || generated.ID != "kg-template" || generated.State != "applied" {
		t.Fatalf("generated proton row = %+v", generated)
	}
	if row := byName(proton, "adafruit-key"); row.Origin != OriginBuiltin {
		t.Fatalf("built-in proton row = %+v", row)
	}

	filters, _, err := store.List(ListOptions{Kind: KindProtonFilters})
	if err != nil {
		t.Fatal(err)
	}
	if row := byPath(filters, "proton-filters/extensions.yaml"); row.Origin != OriginInstance || row.Name != "extensions" {
		t.Fatalf("proton filter row = %+v", row)
	}
	if row := byName(filters, ".png"); row.Origin != OriginBuiltin {
		t.Fatalf("built-in filter row = %+v", row)
	}

	meta, err := store.Meta()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		KindDicts: 14, KindSprayRules: 3, KindSprayCommon: 9, KindExtract: 18,
		KindProton: 239, KindProtonFilters: 140,
	}
	for kind, count := range want {
		if meta.Builtin[kind] != count {
			t.Fatalf("builtin[%s] = %d, want %d (%+v)", kind, meta.Builtin[kind], count, meta.Builtin)
		}
	}
	if len(meta.FallbackKinds) != 0 {
		t.Fatalf("fallback kinds = %v; the engine compiles these resources", meta.FallbackKinds)
	}

	state, reported, err := store.Status()
	if err != nil || !reported {
		t.Fatalf("status = %v reported %v err %v", state, reported, err)
	}
	if state["brick"] != float64(4) {
		t.Fatalf("brick = %v, want 4", state["brick"])
	}
	handoffs, ok := state["handoffs"].(map[string]any)
	if !ok || len(handoffs) != 0 {
		t.Fatalf("handoffs = %#v; want an empty map", state["handoffs"])
	}
}

func protonTestDoc(id, name string) string {
	return "id: " + id + "\ninfo:\n  name: " + name + "\n  severity: info\n" +
		"file:\n  - extensions:\n      - all\n    matchers:\n      - type: word\n        words:\n          - marker\n"
}
