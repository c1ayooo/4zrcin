package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A sidecar is the generated file's source record, not a rule: the list and
// its counts never show it, and a hand-edited state file cannot turn it into a
// row.
func TestASidecarIsNotAListedRule(t *testing.T) {
	s := library(t)
	write(t, filepath.Join(s.Dir, "dicts", "words.txt"), "alpha\nbeta\n")
	write(t, filepath.Join(s.Dir, "dicts", "words.txt.json"), `{"project":"p1"}`)
	write(t, filepath.Join(s.Dir, NodeDir, nodeState), `{"brick":3,"available":true,"files":[
		{"path":"dicts/words.txt","kind":"dicts","source":"operator","state":"applied","lines":2},
		{"path":"dicts/words.txt.json","kind":"dicts","source":"generated","state":"applied","lines":1}]}`)

	rows, matched, err := s.List(ListOptions{Kind: KindDicts})
	if err != nil {
		t.Fatal(err)
	}
	if matched != 1 || len(rows) != 1 {
		t.Fatalf("dict rows = %d matched %d; want only the rule", len(rows), matched)
	}
	if strings.HasSuffix(rows[0].Path, ".json") {
		t.Fatalf("the sidecar became a rule row: %+v", rows[0])
	}
}

func TestDeleteRemovesTheSidecar(t *testing.T) {
	s := library(t)
	rows, err := s.Put("dicts/words.txt", "alpha\n", "")
	if err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(s.Dir, "dicts", "words.txt.json")
	write(t, sidecar, `{"project":"p1"}`)
	if err := s.Delete("dicts/words.txt", rows[0].Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "dicts", "words.txt")); !os.IsNotExist(err) {
		t.Fatalf("the rule is still there: %v", err)
	}
	if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
		t.Fatalf("the sidecar is still there: %v", err)
	}
}

// Promotion records the source block in the library's provenance and leaves
// the sidecar behind; it must not follow the rule into the operator layout.
func TestPromoteUsesAndRemovesTheSidecar(t *testing.T) {
	s := library(t)
	write(t, filepath.Join(s.Dir, "dicts", "gen", "made.txt"), "one\ntwo\n")
	write(t, filepath.Join(s.Dir, "dicts", "gen", "made.txt.json"),
		`{"project":"p1","intent":"in_1","run":"r_1","node":"local","at":"2026-12-01T00:00:00Z"}`)
	promotion, err := s.Promote("dicts/gen/made.txt", revision([]byte("one\ntwo\n")))
	if err != nil {
		t.Fatal(err)
	}
	if promotion.GeneratedBy == nil || promotion.GeneratedBy.Project != "p1" || promotion.GeneratedBy.Run != "r_1" {
		t.Fatalf("promotion source = %+v; want the sidecar's block", promotion.GeneratedBy)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "dicts", "gen", "made.txt.json")); !os.IsNotExist(err) {
		t.Fatalf("the sidecar followed the promotion: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "dicts", "made.txt.json")); !os.IsNotExist(err) {
		t.Fatalf("a sidecar landed in the operator layout: %v", err)
	}
	rows, _, err := s.List(ListOptions{Kind: KindDicts})
	if err != nil {
		t.Fatal(err)
	}
	promoted := byName(rows, "made")
	if !promoted.Promoted || promoted.GeneratedBy == nil || promoted.GeneratedBy.Project != "p1" {
		t.Fatalf("promoted row = %+v; want the source history", promoted)
	}
	// The provenance file itself carries the block.
	data, err := os.ReadFile(filepath.Join(s.Dir, provenanceFile))
	if err != nil {
		t.Fatal(err)
	}
	var provenance struct {
		Promotions []struct {
			GeneratedBy struct {
				Project string `json:"project"`
			} `json:"generated_by"`
		} `json:"promotions"`
	}
	if err := json.Unmarshal(data, &provenance); err != nil {
		t.Fatal(err)
	}
	if len(provenance.Promotions) != 1 || provenance.Promotions[0].GeneratedBy.Project != "p1" {
		t.Fatalf("provenance = %+v", provenance)
	}
}

func TestUploadCarriesASidecarWithItsRule(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{
		"dicts/gen/x.txt":      "alpha\n",
		"dicts/gen/x.txt.json": `{"project":"p1"}`,
	})
	report := mustUpload(t, s, UploadOptions{Name: "bundle.zip", Data: body})
	if report.Imported != 2 || report.Skipped != 0 {
		t.Fatalf("upload report = %+v; want the rule and its sidecar", report.Files)
	}
	if data, err := readFile(t, s, "dicts/gen/x.txt"); err != nil || string(data) != "alpha\n" {
		t.Fatalf("rule = %q, %v", data, err)
	}
	if data, err := readFile(t, s, "dicts/gen/x.txt.json"); err != nil || string(data) != `{"project":"p1"}` {
		t.Fatalf("sidecar = %q, %v", data, err)
	}
}

func TestUploadSkipsALoneSidecar(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{"dicts/gen/x.txt.json": `{"project":"p1"}`})
	report := mustUpload(t, s, UploadOptions{Name: "bundle.zip", Data: body})
	if report.Imported != 0 || report.Skipped != 1 {
		t.Fatalf("archive sidecar report = %+v", report.Files)
	}
	if got := actionOf(t, report, "dicts/gen/x.txt.json"); got.Action != ActionSkipped || !strings.Contains(got.Reason, "找不到") {
		t.Fatalf("archive sidecar = %+v; want a named skip", got)
	}
	// A single sidecar is a per-entry skip, not a refusal.
	single := mustUpload(t, s, UploadOptions{Name: "x.txt.json", Data: []byte(`{"project":"p1"}`)})
	if single.Imported != 0 || single.Skipped != 1 {
		t.Fatalf("single sidecar report = %+v", single.Files)
	}
	if got := actionOf(t, single, "x.txt.json"); !strings.Contains(got.Reason, "不能单独上传") {
		t.Fatalf("single sidecar = %+v", got)
	}
}

func TestImportCarriesASidecarWithItsRule(t *testing.T) {
	s := library(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "fingers", "http", "web", "a.yaml"), fingerYAML2("repo-finger"))
	write(t, filepath.Join(src, "fingers", "http", "web", "a.yaml.json"), `{"project":"p1"}`)
	res, err := s.Import(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.Skipped != 0 {
		t.Fatalf("import = %+v; want the rule and its sidecar", res)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "fingers", "web", "a.yaml")); err != nil {
		t.Fatalf("rule missing: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(s.Dir, "fingers", "web", "a.yaml.json")); err != nil || string(data) != `{"project":"p1"}` {
		t.Fatalf("sidecar = %q, %v", data, err)
	}
}

func TestImportSkipsALoneSidecar(t *testing.T) {
	s := library(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "fingers", "http", "web", "a.yaml.json"), `{"project":"p1"}`)
	res, err := s.Import(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 0 || res.Skipped != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "找不到") {
		t.Fatalf("import = %+v; want a named skip", res)
	}
}
