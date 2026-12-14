package rules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The library's kinds are its twelve top-level directories, in the order the
// console shows them. Every kind carries the extension, the
// source shape and the layout the console needs, so the frontend never keeps
// a second list.
func TestKindsAreTheTwelveDirectories(t *testing.T) {
	want := []string{
		"fingers", "pocs", "dicts", "spray-rules", "spray-common", "extract",
		"port", "workflows", "zombie-rules", "zombie-common", "proton", "proton-filters",
	}
	specs := Kinds()
	if len(specs) != len(want) {
		t.Fatalf("Kinds() = %d, want %d", len(specs), len(want))
	}
	// The four kinds the library does not take: they are used per invocation
	// and every write path refuses them.
	perCall := map[string]string{
		KindZombieRules:  "zombie --pwdrule/--userrule",
		KindZombieCommon: "zombie --pwdrule/--userrule",
		KindPort:         "gogo --port-config",
		KindWorkflows:    "gogo -w",
	}
	for i, id := range want {
		spec := specs[i]
		if spec.ID != id {
			t.Fatalf("kind %d = %q, want %q", i, spec.ID, id)
		}
		if spec.Label == "" || spec.Format == "" || spec.Layout == "" || spec.Identity == "" {
			t.Fatalf("kind %q is missing console metadata: %+v", id, spec)
		}
		if len(spec.Extensions) == 0 {
			t.Fatalf("kind %q has no extension", id)
		}
		if spec.BuiltinContent != (id == KindFingers || id == KindPOCs) {
			t.Fatalf("kind %q builtin content = %v; only fingerprints and POCs have builtin text", id, spec.BuiltinContent)
		}
		hint, wantPerCall := perCall[id]
		if spec.PerCall != wantPerCall {
			t.Fatalf("kind %q per-call = %v, want %v", id, spec.PerCall, wantPerCall)
		}
		if wantPerCall && !strings.Contains(spec.PerCallHint, hint) {
			t.Fatalf("kind %q per-call hint = %q, want it to name %q", id, spec.PerCallHint, hint)
		}
		if !wantPerCall && spec.PerCallHint != "" {
			t.Fatalf("kind %q carries a per-call hint but enters the library: %q", id, spec.PerCallHint)
		}
	}
	if _, ok := KindByID(KindDicts); !ok {
		t.Fatal("KindByID(dicts) is unknown")
	}
	if _, ok := KindByID("unknown"); ok {
		t.Fatal("KindByID accepted an unknown directory")
	}
	proton, ok := KindByID(KindProton)
	if !ok || strings.Join(proton.Routes, ",") != "keys,spray,spray-proton" {
		t.Fatalf("proton spec = %+v, want the three routes", proton)
	}
}

// Every kind's path layout: fingerprints keep their category level, the other
// kinds are one file deep, and an executioner's entry sits under <dir>/gen/.
func TestCleanPathSpansEveryKind(t *testing.T) {
	valid := []string{
		"fingers/web/a.yaml", "fingers/gen/a.yml",
		"pocs/a.yaml", "pocs/gen/a.yaml",
		"dicts/a.txt", "dicts/gen/a.txt",
		"spray-rules/a.rule", "spray-rules/gen/a.rule",
		"spray-common/a.yaml", "spray-common/gen/a.yaml",
		"extract/a.yaml", "port/a.yaml", "workflows/a.yaml",
		"zombie-rules/a.rule", "zombie-common/a.yaml",
		"proton/keys/a.yaml", "proton/keys/gen/a.yaml",
		// The flat proton path is the legacy layout: readable and deletable.
		"proton/a.yaml",
		"proton-filters/a.yaml",
	}
	for _, path := range valid {
		if got, err := CleanPath(path); err != nil || got != path {
			t.Errorf("CleanPath(%q) = %q, %v; want accepted", path, got, err)
		}
	}
	invalid := []string{
		"", "/dicts/a.txt", "../dicts/a.txt", "unknown/a.yaml",
		"fingers/a.yaml", "pocs/sub/a.yaml", "dicts/sub/a.txt", "dicts/a.txt/b",
		"dicts/a.yaml", "spray-rules/a.txt", "zombie-rules/a.yaml", "pocs/a.txt",
		"dicts/.hidden.txt", "dicts/gen/.hidden.txt", "dicts//a.txt",
		"proton/sub/a.yaml",
	}
	for _, path := range invalid {
		if got, err := CleanPath(path); err == nil {
			t.Errorf("CleanPath(%q) = %q, want rejected", path, got)
		}
	}
}

// A write is checked against its kind's source shape before it reaches the
// node: dictionaries and rule files are non-empty text, the two "common"
// kinds are YAML mappings, the list kinds name every entry, proton needs an
// id, and POC files accept a single template or a list.
func TestPutValidatesEachKind(t *testing.T) {
	cases := []struct {
		path string
		body string
		ok   bool
	}{
		{"dicts/a.txt", "one\ntwo\n", true},
		{"dicts/empty.txt", "\n \n", false},
		{"spray-rules/a.rule", "rule-one\nrule-two\n", true},
		{"spray-rules/empty.rule", "", false},
		{"spray-common/a.yaml", "keyword:\n  - value\n", true},
		{"spray-common/list.yaml", "- one\n- two\n", false},
		{"extract/a.yaml", "- name: my-extract\n", true},
		{"extract/nameless.yaml", "- other: x\n", false},
		{"proton/keys/a.yaml", "id: my-template\ninfo:\n  name: My Template\nfile:\n  - extensions: [all]\n", true},
		{"proton/keys/noid.yaml", "info:\n  name: My Template\n", false},
		{"proton/keys/nofile.yaml", "id: my-template\ninfo:\n  name: My Template\n", false},
		{"proton/flat.yaml", "id: my-template\ninfo:\n  name: My Template\n", false},
		{"proton-filters/a.yaml", "always:\n  - .php\n", true},
		{"pocs/list.yaml", "- id: first\n  info:\n    name: First\n- id: second\n  info:\n    name: Second\n", true},
		{"pocs/noid.yaml", "info:\n  name: no id\n", false},
	}
	for _, tc := range cases {
		_, err := library(t).Put(tc.path, tc.body, "")
		if tc.ok && err != nil {
			t.Errorf("Put(%s) = %v, want accepted", tc.path, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("Put(%s) accepted, want rejected", tc.path)
		}
	}
}

// The four per-call kinds never enter the library: every write path refuses
// them with the per-invocation spelling, while reads and deletes still accept
// a pre-existing file so an old entry can be cleaned up.
func TestPerCallKindsAreRefusedByEveryWritePath(t *testing.T) {
	for _, spec := range Kinds() {
		if !spec.PerCall {
			continue
		}
		t.Run(spec.ID, func(t *testing.T) {
			s := library(t)
			path := spec.ID + "/gen/parity" + spec.primaryExtension()
			body := "anything\n"

			if _, err := s.Put(path, body, ""); !errors.Is(err, ErrPerCall) || !strings.Contains(err.Error(), spec.PerCallHint) {
				t.Fatalf("Put(%s) = %v, want ErrPerCall naming %q", path, err, spec.PerCallHint)
			}
			if _, err := DerivePath(spec.ID, body, "", "parity"); !errors.Is(err, ErrPerCall) {
				t.Fatalf("DerivePath(%s) = %v, want ErrPerCall", spec.ID, err)
			}
			if _, err := s.Promote(path, ""); !errors.Is(err, ErrPerCall) {
				t.Fatalf("Promote(%s) = %v, want ErrPerCall", path, err)
			}
			if _, err := s.Upload(UploadOptions{Name: "parity" + spec.primaryExtension(), Kind: spec.ID, Data: []byte(body)}); !errors.Is(err, ErrPerCall) {
				t.Fatalf("Upload(kind=%s) = %v, want ErrPerCall", spec.ID, err)
			}
			// A container is not a single write: the per-call entry is skipped
			// by name, and the rest of the package is not thrown away.
			archive := zipOf(t, map[string]string{path: body})
			report, err := s.Upload(UploadOptions{Name: "bundle.zip", Data: archive})
			if err != nil {
				t.Fatalf("Upload(archive with %s) = %v, want a per-entry skip", spec.ID, err)
			}
			skipped := actionOf(t, report, path)
			if skipped.Action != ActionSkipped || !strings.Contains(skipped.Reason, spec.PerCallHint) {
				t.Fatalf("Upload(archive with %s) = %+v, want the per-call skip naming %q", spec.ID, skipped, spec.PerCallHint)
			}

			src := filepath.Join(t.TempDir(), "parity"+spec.primaryExtension())
			write(t, src, body)
			if _, err := s.Import(src, spec.ID); !errors.Is(err, ErrPerCall) {
				t.Fatalf("Import(kind=%s) = %v, want ErrPerCall", spec.ID, err)
			}
			dir := filepath.Join(t.TempDir(), spec.ID)
			write(t, filepath.Join(dir, "parity"+spec.primaryExtension()), body)
			res, err := s.Import(dir, "")
			if err != nil {
				t.Fatalf("Import(directory %s) = %v, want a per-entry skip", spec.ID, err)
			}
			if res.Skipped != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], spec.PerCallHint) {
				t.Fatalf("Import(directory %s) = %+v, want the per-call skip naming %q", spec.ID, res, spec.PerCallHint)
			}

			// A file left by an older version stays listed, readable and
			// deletable.
			legacyBody := map[string]string{
				KindPort:         "- name: common\n  range: 1-1024\n",
				KindWorkflows:    "- name: quick\n  steps: []\n",
				KindZombieRules:  "l\n",
				KindZombieCommon: "admin: admin\n",
			}[spec.ID]
			legacy := filepath.Join(s.Dir, filepath.FromSlash(path))
			write(t, legacy, legacyBody)
			rows, matched, err := s.List(ListOptions{Kind: spec.ID})
			if err != nil || matched != 1 || len(rows) != 1 || rows[0].Path != path {
				t.Fatalf("List(%s) = %d rows matched %d err %v, want the legacy file listed", spec.ID, len(rows), matched, err)
			}
			if _, err := s.Content(ContentRef{Origin: OriginGenerated, Path: path}); err != nil {
				t.Fatalf("Content(%s) = %v, want the legacy file readable", path, err)
			}
			if err := s.Delete(path, revision([]byte(legacyBody))); err != nil {
				t.Fatalf("Delete(%s) = %v, want the legacy file removable", path, err)
			}
		})
	}
}

// dictLibrary is a library whose node reported one built-in dictionary and
// applied the operator's and the executioner's files, each with the contract's
// new state fields.
func dictLibrary(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	node := filepath.Join(dir, NodeDir)
	write(t, filepath.Join(node, builtinFingersHTTP), "[]")
	write(t, filepath.Join(node, builtinFingersSocket), "[]")
	write(t, filepath.Join(node, builtinPOCs), "[]")
	write(t, filepath.Join(node, "builtin-dicts.json"), `{"items":[{"name":"common","lines":10},{"name":"passwords","lines":20}]}`)
	write(t, filepath.Join(node, nodeState), `{"brick":3,"available":true,"fallback_kinds":["dicts"],"builtin":{"dicts":2},"files":[
		{"path":"dicts/words.txt","kind":"dicts","source":"operator","state":"applied","lines":3},
		{"path":"dicts/gen/custom.txt","kind":"dicts","source":"generated","generated_by":{"project":"p1","intent":"in_1","run":"r_1","node":"local","at":"2026-12-01T00:00:00Z"},"state":"applied","lines":2}]}`)
	write(t, filepath.Join(dir, "dicts", "words.txt"), "one\ntwo\nthree\n")
	write(t, filepath.Join(dir, "dicts", "gen", "custom.txt"), "alpha\nbeta\n")
	return New(dir), dir
}

// The list tells an executioner's generated file from the operator's, passes
// the node's source block through, and says which kinds came from the
// library's embedded fallback. A built-in manifest that was never written is
// reported as absent, never as zero.
func TestListShowsGeneratedAndFallbackWithoutInventingZero(t *testing.T) {
	s, _ := dictLibrary(t)
	rows, matched, err := s.List(ListOptions{Kind: KindDicts})
	if err != nil || matched != 4 || len(rows) != 4 {
		t.Fatalf("dict rows = %d matched %d err %v, want 4 (2 built-in, 1 operator, 1 generated)", len(rows), matched, err)
	}
	var operator, generated Rule
	for _, row := range rows {
		switch row.Path {
		case "dicts/words.txt":
			operator = row
		case "dicts/gen/custom.txt":
			generated = row
		}
	}
	if operator.Origin != OriginInstance || operator.Source != "operator" || operator.Lines != 3 || operator.State != "applied" {
		t.Fatalf("operator dict = %+v", operator)
	}
	if generated.Origin != OriginGenerated || generated.Source != "generated" || generated.Lines != 2 {
		t.Fatalf("generated dict = %+v", generated)
	}
	if generated.GeneratedBy == nil || generated.GeneratedBy.Project != "p1" || generated.GeneratedBy.Intent != "in_1" ||
		generated.GeneratedBy.Run != "r_1" || generated.GeneratedBy.Node != "local" || generated.GeneratedBy.At == "" {
		t.Fatalf("generated_by = %+v", generated.GeneratedBy)
	}
	if generated.NodeKind != "dicts" {
		t.Fatalf("node kind = %q, want the node's own value passed through", generated.NodeKind)
	}
	builtin := byName(rows, "common")
	if builtin.Origin != OriginBuiltin || builtin.Lines != 10 {
		t.Fatalf("built-in dict = %+v", builtin)
	}
	meta, err := s.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.FallbackKinds) != 1 || meta.FallbackKinds[0] != KindDicts {
		t.Fatalf("fallback kinds = %v", meta.FallbackKinds)
	}
	if meta.Builtin[KindDicts] != 2 {
		t.Fatalf("builtin counts = %v, want dicts:2", meta.Builtin)
	}

	// A kind with no manifest is absent from the counts; the console shows
	// "not reported" instead of a zero it would have made up.
	missing := library(t)
	meta, err = missing.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := meta.Builtin[KindDicts]; ok {
		t.Fatalf("builtin counts = %v, want no dicts entry without a manifest", meta.Builtin)
	}
	if meta.Builtin[KindFingers] != 2 || meta.Builtin[KindPOCs] != 1 {
		t.Fatalf("builtin counts = %v, want the reported fingerprints and POCs", meta.Builtin)
	}
}

// Promotion is the explicit move from <dir>/gen/ to the operator's layout:
// the revision guards against a stale console, the source block survives as
// history, and a target that already holds different bytes is a conflict.
func TestPromoteMovesAGeneratedRuleAndKeepsItsSourceBlock(t *testing.T) {
	s, _ := dictLibrary(t)
	rev := revision([]byte("alpha\nbeta\n"))
	if got, err := s.Promote("dicts/words.txt", rev); err == nil {
		t.Fatalf("promoting an operator file = %+v, want refused", got)
	}
	promotion, err := s.Promote("dicts/gen/custom.txt", "stale")
	if !errors.Is(err, ErrRevision) {
		t.Fatalf("stale revision = %v, want ErrRevision", err)
	}
	promotion, err = s.Promote("dicts/gen/custom.txt", rev)
	if err != nil {
		t.Fatal(err)
	}
	if promotion.From != "dicts/gen/custom.txt" || promotion.To != "dicts/custom.txt" {
		t.Fatalf("promotion = %+v", promotion)
	}
	if promotion.GeneratedBy == nil || promotion.GeneratedBy.Run != "r_1" {
		t.Fatalf("promotion source block = %+v", promotion.GeneratedBy)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "dicts", "gen", "custom.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the generated file is still there: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(s.Dir, "dicts", "custom.txt")); err != nil || string(data) != "alpha\nbeta\n" {
		t.Fatalf("promoted file = %q, %v", data, err)
	}
	rows, _, err := s.List(ListOptions{Kind: KindDicts})
	if err != nil {
		t.Fatal(err)
	}
	promoted := byName(rows, "custom")
	if promoted.Origin != OriginInstance || !promoted.Promoted || promoted.GeneratedBy == nil || promoted.GeneratedBy.Intent != "in_1" {
		t.Fatalf("promoted row = %+v, want an operator rule keeping its source history", promoted)
	}

	// A file already at the target with different bytes is a conflict.
	write(t, filepath.Join(s.Dir, "dicts", "gen", "taken.txt"), "new\n")
	write(t, filepath.Join(s.Dir, "dicts", "taken.txt"), "old\n")
	if _, err := s.Promote("dicts/gen/taken.txt", revision([]byte("new\n"))); !errors.Is(err, ErrRevision) {
		t.Fatalf("promoting onto a different file = %v, want ErrRevision", err)
	}
}

// Uploads are sorted by their top-level directory — the kind names — and a
// directory that names no kind is skipped by name, never guessed into a kind.
func TestUploadSortsByTopLevelDirectory(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{
		"dicts/words.txt":     "one\ntwo\n",
		"pocs/my-poc.yaml":    strings.ReplaceAll(pocYAML, "brick-poc", "zip-poc"),
		"spray-rules/a.rule":  "rule\n",
		"services/ssh/x.yaml": "name: not-a-known-directory\n",
		"README.md":           "not a rule",
	})
	report := mustUpload(t, s, UploadOptions{Name: "bundle.zip", Data: body})
	if report.Imported != 3 {
		t.Fatalf("imported = %d, want 3: %+v", report.Imported, report.Files)
	}
	unknown := actionOf(t, report, "services/ssh/x.yaml")
	if unknown.Action != ActionSkipped || !strings.Contains(unknown.Reason, "services") {
		t.Fatalf("unknown directory entry = %+v, want a skip naming the directory", unknown)
	}
	readme := actionOf(t, report, "README.md")
	if readme.Action != ActionSkipped || !strings.Contains(readme.Reason, "非规则文件") {
		t.Fatalf("README.md = %+v", readme)
	}
	for _, dest := range []string{"dicts/words.txt", "pocs/my-poc.yaml", "spray-rules/a.rule"} {
		if _, err := readFile(t, s, dest); err != nil {
			t.Fatalf("%s missing: %v", dest, err)
		}
	}
}

// A bare single-file upload has no directory to read the kind from; the
// console names it and the file lands in that kind's top-level directory.
func TestUploadSingleFileUsesTheNamedKind(t *testing.T) {
	s := library(t)
	report := mustUpload(t, s, UploadOptions{Name: "words.txt", Kind: KindDicts, Data: []byte("alpha\nbeta\n")})
	got := actionOf(t, report, "words.txt")
	if got.Action != ActionImported || got.Target != "dicts/words.txt" {
		t.Fatalf("dict upload = %+v, want imported at dicts/words.txt", got)
	}
	bad := mustUpload(t, s, UploadOptions{Name: "a.yaml", Kind: KindSprayCommon, Data: []byte("- one\n- two\n")})
	if got := actionOf(t, bad, "a.yaml"); got.Action != ActionFailed || got.Reason == "" {
		t.Fatalf("list uploaded as a mapping kind = %+v, want the kind's shape refusal", got)
	}
}

// The single-file limit is 16 MiB: the boundary is accepted and one
// byte over is refused before anything is written.
func TestUploadAcceptsSixteenMiBAndRefusesOneByteMore(t *testing.T) {
	s := library(t)
	body := strings.Repeat("x", 16<<20)
	report := mustUpload(t, s, UploadOptions{Name: "big.txt", Kind: KindDicts, Data: []byte(body)})
	if got := actionOf(t, report, "big.txt"); got.Action != ActionImported {
		t.Fatalf("16 MiB dictionary = %+v, want accepted at the limit", got)
	}
	if _, err := s.Upload(UploadOptions{Name: "big.txt", Kind: KindDicts, Data: []byte(body + "x")}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("16 MiB + 1 = %v, want ErrTooLarge", err)
	}
}

// New kinds' built-in text is not offered: the manifest carries names and
// counts, so a content request explains why it is 404 rather than pretending
// the rule is missing.
func TestNewKindBuiltinContentIsNotProvided(t *testing.T) {
	s := library(t)
	if _, err := s.Content(ContentRef{Kind: KindDicts, Origin: OriginBuiltin, Name: "common"}); !errors.Is(err, ErrBuiltinContent) {
		t.Fatalf("built-in dict content = %v, want ErrBuiltinContent", err)
	}
}
