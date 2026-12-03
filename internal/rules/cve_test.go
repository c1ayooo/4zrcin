package rules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeRuleFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeCVEIDAcceptsTheThreeSpellings(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  []string
	}{
		{"single", "cve-2021-44228", []string{"CVE-2021-44228"}},
		{"comma separated", "CVE-2021-44228, cve-2021-45046 ,, CVE-2021-44228", []string{"CVE-2021-44228", "CVE-2021-45046"}},
		{"list", []any{"cve-2022-1", "CVE-2022-2", "CVE-2022-1", " "}, []string{"CVE-2022-1", "CVE-2022-2"}},
		{"absent", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeCVEs(tc.value); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("normalizeCVEs(%v) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestParseFileReadsClassificationCVEs(t *testing.T) {
	content := `id: cve-poc
info:
  name: CVE POC
  severity: high
  classification:
    cve-id:
      - cve-2021-1234
      - CVE-2021-5678
finger:
  - web
`
	rows, err := ParseFile("pocs/cve-poc.yaml", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0].CVEs, []string{"CVE-2021-1234", "CVE-2021-5678"}) {
		t.Fatalf("rows = %+v", rows)
	}

	plain := `id: plain
info:
  name: Plain
`
	rows, err = ParseFile("pocs/plain.yaml", []byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(rows[0].CVEs) != 0 {
		t.Fatalf("a rule without classification must have no CVEs: %+v", rows)
	}
}

func TestListAndContentCarryCVEs(t *testing.T) {
	dir := t.TempDir()
	writeRuleFile(t, dir, ".node/builtin-pocs.yaml", `- id: builtin-cve
  info:
    name: Builtin CVE
    classification:
      cve-id: cve-2020-1111
  finger: [web]
`)
	writeRuleFile(t, dir, "pocs/instance-cve.yaml", `id: instance-cve
info:
  name: Instance CVE
  classification:
    cve-id: CVE-2021-2222,CVE-2021-3333
finger: [web]
`)
	writeRuleFile(t, dir, "fingers/web/a.yaml", `- name: web-finger
  rule:
    - regexps:
        body:
          - marker
`)

	store := New(dir)
	rows, _, err := store.List(ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	for _, row := range rows {
		if row.Kind == KindPOCs {
			found[row.ID] = row.CVEs
		} else if len(row.CVEs) != 0 {
			t.Fatalf("fingerprint %q carries CVEs: %v", row.Name, row.CVEs)
		}
	}
	if !reflect.DeepEqual(found["builtin-cve"], []string{"CVE-2020-1111"}) {
		t.Fatalf("builtin CVEs = %v", found["builtin-cve"])
	}
	if !reflect.DeepEqual(found["instance-cve"], []string{"CVE-2021-2222", "CVE-2021-3333"}) {
		t.Fatalf("instance CVEs = %v", found["instance-cve"])
	}

	content, err := store.Content(ContentRef{Kind: KindPOCs, Origin: OriginBuiltin, Name: "builtin-cve"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "cve-2020-1111") {
		t.Fatalf("builtin content lost the classification: %s", content)
	}
}
