package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A layout-preserving upload or import is a write like any other: the shell's
// structural validation must run before the bytes land. A fingerprint list
// without a name is the sample Put already refuses; the archive and directory
// paths used to skip parseInstance and let it in.
const namelessFingerYAML = "- rule:\n    - regexps:\n        body:\n          - marker\n"

// shellUploadVerdict runs one sample through the archive path: a top-level
// kind directory keeps the layout, so this is the path that used to bypass
// parseInstance.
func shellUploadVerdict(t *testing.T, path, body string) bool {
	t.Helper()
	store := New(t.TempDir())
	report := mustUpload(t, store, UploadOptions{Name: "bundle.zip", Data: zipOf(t, map[string]string{path: body})})
	return actionOf(t, report, path).Action == ActionImported
}

// shellImportVerdict runs the same sample through the directory path, whose
// layout-preserving branch used to bypass parseInstance too.
func shellImportVerdict(t *testing.T, path, body string) bool {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, filepath.FromSlash(path)), body)
	store := New(t.TempDir())
	res, err := store.Import(src, "")
	if err != nil {
		t.Fatalf("import %s: %v", path, err)
	}
	return res.Imported == 1
}

func TestANamelessFingerprintIsRefusedOnUploadAndImport(t *testing.T) {
	t.Run("upload", func(t *testing.T) {
		s := library(t)
		body := zipOf(t, map[string]string{"fingers/custom/parity.yaml": namelessFingerYAML})
		report := mustUpload(t, s, UploadOptions{Name: "bundle.zip", Data: body})
		got := actionOf(t, report, "fingers/custom/parity.yaml")
		if got.Action != ActionFailed || !strings.Contains(got.Reason, "缺少 name") {
			t.Fatalf("upload verdict = %+v, want the structural refusal naming the missing name", got)
		}
		if _, err := readFile(t, s, "fingers/custom/parity.yaml"); !os.IsNotExist(err) {
			t.Fatalf("the nameless fingerprint landed: %v", err)
		}
	})

	t.Run("import", func(t *testing.T) {
		s := library(t)
		src := t.TempDir()
		write(t, filepath.Join(src, "fingers", "custom", "parity.yaml"), namelessFingerYAML)
		res, err := s.Import(src, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Imported != 0 || res.Skipped != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "缺少 name") {
			t.Fatalf("import = %+v, want the structural skip naming the missing name", res)
		}
		if _, err := readFile(t, s, "fingers/custom/parity.yaml"); !os.IsNotExist(err) {
			t.Fatalf("the nameless fingerprint landed: %v", err)
		}
	})
}

// A mixed container keeps its valid entries and skips the per-call ones by
// name. The skip is in the per-file report, so the operator sees exactly what
// did not land; one per-call entry must not throw the whole package away.
func TestMixedArchiveSkipsPerCallEntries(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{
		"pocs/ok.yaml": strings.ReplaceAll(pocYAML, "brick-poc", "mixed-poc"),
		"port/x.yaml":  "- name: common\n  range: 1-1024\n",
		"dicts/ok.txt": "alpha\nbeta\n",
	})
	report := mustUpload(t, s, UploadOptions{Name: "bundle.zip", Data: body})
	if report.Imported != 2 {
		t.Fatalf("imported = %d, want the POC and the dictionary: %+v", report.Imported, report.Files)
	}
	skipped := actionOf(t, report, "port/x.yaml")
	if skipped.Action != ActionSkipped || !strings.Contains(skipped.Reason, "按次") || !strings.Contains(skipped.Reason, "gogo --port-config") {
		t.Fatalf("per-call entry = %+v, want an explicit skip naming the per-call spelling", skipped)
	}
	if _, err := readFile(t, s, "port/x.yaml"); !os.IsNotExist(err) {
		t.Fatalf("the per-call entry landed: %v", err)
	}
	if _, err := readFile(t, s, "pocs/ok.yaml"); err != nil {
		t.Fatalf("the valid POC did not land: %v", err)
	}

	// The same package with an explicit per-call kind is still a container:
	// the named kind only affects root-level bare entries, not the whole batch.
	fresh := library(t)
	named, err := fresh.Upload(UploadOptions{Name: "bundle.zip", Kind: KindPort, Data: body})
	if err != nil {
		t.Fatalf("a container with a named per-call kind = %v, want per-entry handling", err)
	}
	if named.Imported != 2 || actionOf(t, named, "port/x.yaml").Action != ActionSkipped {
		t.Fatalf("named container = %+v, want the valid entries imported and the per-call one skipped", named)
	}
}

func TestMixedDirectorySkipsPerCallEntries(t *testing.T) {
	s := library(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "pocs", "ok.yaml"), strings.ReplaceAll(pocYAML, "brick-poc", "mixed-dir-poc"))
	write(t, filepath.Join(src, "port", "x.yaml"), "- name: common\n  range: 1-1024\n")
	res, err := s.Import(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 1 || res.Skipped != 1 {
		t.Fatalf("import = %+v, want the POC imported and the per-call file skipped", res)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "按次") || !strings.Contains(res.Errors[0], "gogo --port-config") {
		t.Fatalf("skipped reasons = %v, want the per-call spelling", res.Errors)
	}
	if _, err := readFile(t, s, "port/x.yaml"); !os.IsNotExist(err) {
		t.Fatalf("the per-call entry landed: %v", err)
	}
	if _, err := readFile(t, s, "pocs/ok.yaml"); err != nil {
		t.Fatalf("the valid POC did not land: %v", err)
	}
}
