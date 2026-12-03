package rules

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// readFile reads a library file by its slash path, for assertions.
func readFile(t *testing.T, s *Store, path string) ([]byte, error) {
	t.Helper()
	return os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(path)))
}

// mustUpload fails the test when the library refuses the upload outright;
// per-entry verdicts are the caller's business.
func mustUpload(t *testing.T, s *Store, opt UploadOptions) *UploadReport {
	t.Helper()
	report, err := s.Upload(opt)
	if err != nil {
		t.Fatalf("Upload(%s) refused: %v", opt.Name, err)
	}
	return report
}

func actionOf(t *testing.T, report *UploadReport, source string) FileReport {
	t.Helper()
	for _, f := range report.Files {
		if f.Source == source {
			return f
		}
	}
	t.Fatalf("no report for %s in %+v", source, report.Files)
	return FileReport{}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	// Map iteration is random; the archive's entry order decides which copy
	// of a shared destination becomes "the first", so sort the names.
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tarGzOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A single yaml lands at its id, an identical re-upload is skipped with the
// reason said, and a copy that only differs in line endings and trailing
// whitespace is still the same rule.
func TestUploadSinglePOCAndItsIdenticalTwins(t *testing.T) {
	s := library(t)
	report := mustUpload(t, s, UploadOptions{Name: "brick.yaml", Data: []byte(pocYAML)})
	first := actionOf(t, report, "brick.yaml")
	if first.Action != ActionImported || first.Target != "pocs/brick-poc.yaml" {
		t.Fatalf("first upload = %+v, want imported at pocs/brick-poc.yaml", first)
	}
	if report.Imported != 1 || report.Conflicts != 0 || len(report.Paths) != 1 {
		t.Fatalf("report = %+v", report)
	}

	report = mustUpload(t, s, UploadOptions{Name: "brick.yaml", Data: []byte(pocYAML)})
	if got := actionOf(t, report, "brick.yaml"); got.Action != ActionSkipped || got.Reason != "内容相同" || got.DuplicateOf != "pocs/brick-poc.yaml" {
		t.Fatalf("identical re-upload = %+v, want skipped 内容相同", got)
	}

	// CRLF line endings and trailing spaces on existing lines do not make a
	// different rule; a new line would.
	variant := strings.ReplaceAll(pocYAML, "\n", "\r\n")
	variant = strings.Replace(variant, "GET\r", "GET   \r", 1)
	report = mustUpload(t, s, UploadOptions{Name: "brick.yaml", Data: []byte(variant)})
	if got := actionOf(t, report, "brick.yaml"); got.Action != ActionSkipped || got.Reason != "内容相同" {
		t.Fatalf("whitespace-only re-upload = %+v, want skipped 内容相同", got)
	}
	if report.Imported != 0 || report.Skipped != 1 {
		t.Fatalf("whitespace re-upload report = %+v", report)
	}
}

// Same id, different bytes: a conflict the operator resolves by re-sending
// with overwrite; nothing is written until then.
func TestUploadConflictStaysUntilOverwrite(t *testing.T) {
	s := library(t)
	if r := mustUpload(t, s, UploadOptions{Name: "a.yaml", Data: []byte(pocYAML)}); r.Imported != 1 {
		t.Fatalf("seed upload = %+v", r)
	}
	report := mustUpload(t, s, UploadOptions{Name: "b.yaml", Data: []byte(pocSameSize)})
	got := actionOf(t, report, "b.yaml")
	if got.Action != ActionConflict || report.Conflicts != 1 || report.Imported != 0 {
		t.Fatalf("conflict report = %+v", report)
	}
	if !strings.Contains(got.Reason, "覆盖") || got.DuplicateOf != "pocs/brick-poc.yaml" {
		t.Fatalf("conflict file = %+v, want 覆盖 hint and duplicate_of", got)
	}
	if _, err := s.Upload(UploadOptions{Name: "b.yaml", Data: []byte(pocSameSize), Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	data, err := readFile(t, s, "pocs/brick-poc.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != pocSameSize {
		t.Fatal("overwrite did not replace the destination bytes")
	}
}

// An archive brings its pocs in, says why it left everything else out, and
// never writes a path it was not asked to.
func TestUploadZipSortsYamlFromTheRest(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{
		"pocs/brick-poc.yaml": strings.ReplaceAll(pocYAML, "brick-poc", "cve-1"),
		"README.md":           "not a rule",
		"bundle.zip":          "PK\x03\x04nested",
	})
	report := mustUpload(t, s, UploadOptions{Name: "bundle.zip", Data: body})
	if report.Imported != 1 {
		t.Fatalf("imported = %d, want 1: %+v", report.Imported, report.Files)
	}
	readme := actionOf(t, report, "README.md")
	if readme.Action != ActionSkipped || !strings.Contains(readme.Reason, "非规则文件") {
		t.Fatalf("README.md = %+v", readme)
	}
	nested := actionOf(t, report, "bundle.zip")
	if nested.Action != ActionSkipped || !strings.Contains(nested.Reason, "嵌套") {
		t.Fatalf("bundle.zip = %+v", nested)
	}
	if _, err := readFile(t, s, "pocs/brick-poc.yaml"); err != nil {
		t.Fatalf("the poc is missing: %v", err)
	}
}

// An archive of fingerprints keeps the fingers/ layout; a top-level directory
// that names no kind is skipped by name, not flattened into a category.
func TestUploadTarGzFingersCarryTheirCategory(t *testing.T) {
	s := library(t)
	body := tarGzOf(t, map[string]string{
		"fingers/web/nginx.yaml": fingerYAML2("nginx-up"),
		"db/mysql.yaml":          fingerYAML2("mysql-up"),
		"a/b/too-deep.yaml":      fingerYAML2("deep"),
	})
	report := mustUpload(t, s, UploadOptions{Name: "fingers.tar.gz", Data: body})
	if report.Imported != 1 || report.Conflicts != 0 {
		t.Fatalf("report = %+v", report)
	}
	unknown := actionOf(t, report, "db/mysql.yaml")
	if unknown.Action != ActionSkipped || !strings.Contains(unknown.Reason, "db") {
		t.Fatalf("unknown directory entry = %+v, want a skip naming the directory", unknown)
	}
	deep := actionOf(t, report, "a/b/too-deep.yaml")
	if deep.Action != ActionSkipped || !strings.Contains(deep.Reason, "a") {
		t.Fatalf("deep entry = %+v, want a skip naming the top-level directory", deep)
	}
	if _, err := readFile(t, s, "fingers/web/nginx.yaml"); err != nil {
		t.Fatalf("fingers/web/nginx.yaml missing: %v", err)
	}
}

// An explicit category from the operator wins over the archive's layout —
// including entries that sit in the archive root.
func TestUploadExplicitCategoryWins(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{"root.yaml": fingerYAML2("rooted")})
	report := mustUpload(t, s, UploadOptions{Name: "f.zip", Data: body, Category: "脚本"})
	if got := actionOf(t, report, "root.yaml"); got.Action != ActionImported || got.Target != "fingers/脚本/root.yaml" {
		t.Fatalf("explicit category = %+v", got)
	}
	bad := mustUpload(t, s, UploadOptions{Name: "bad.zip", Data: zipOf(t, map[string]string{"x.yaml": fingerYAML2("x")}), Category: "a/b"})
	if got := actionOf(t, bad, "x.yaml"); got.Action != ActionFailed || got.Reason == "" {
		t.Fatalf("two-level category = %+v, want a per-entry refusal", got)
	}
}

// A path that walks out of the library refuses the whole archive: there is
// no partial take from a package with an escape in it.
func TestUploadZipSlipRefusesThePackage(t *testing.T) {
	s := library(t)
	body := zipOf(t, map[string]string{"pocs/ok.yaml": pocYAML, "../escape.yaml": "id: evil\n"})
	if _, err := s.Upload(UploadOptions{Name: "evil.zip", Data: body}); err == nil {
		t.Fatal("zip-slip entry must refuse the upload")
	}
	if _, err := readFile(t, s, "pocs/ok.yaml"); err == nil {
		t.Fatal("nothing from a refused package may land")
	}
	if _, err := s.Upload(UploadOptions{Name: "evil.tar.gz", Data: tarGzOf(t, map[string]string{"a/../../escape.yaml": "id: evil\n"})}); err == nil {
		t.Fatal("tar-slip entry must refuse the upload")
	}
}

// A fingerprint list whose name already lives in another instance file
// conflicts on that file, not on its own destination; overwrite replaces
// that whole file, and the report says so.
func TestUploadFingerNameConflictLandsOnTheOwner(t *testing.T) {
	s := library(t)
	owner := "fingers/custom/old.yaml"
	if _, err := s.Put(owner, fingerYAML2("brick-finger"), ""); err != nil {
		t.Fatal(err)
	}
	newer := fingerYAML2("brick-finger") + "- name: extra\n  rule:\n    - regexps:\n        body:\n          - y\n"
	report := mustUpload(t, s, UploadOptions{Name: "new.yaml", Data: []byte(newer)})
	got := actionOf(t, report, "new.yaml")
	if got.Action != ActionConflict || got.DuplicateOf != owner {
		t.Fatalf("finger name conflict = %+v, want a conflict naming %s", got, owner)
	}
	if _, err := s.Upload(UploadOptions{Name: "new.yaml", Data: []byte(newer), Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	data, err := readFile(t, s, owner)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != newer {
		t.Fatalf("overwrite did not replace the owner file %s", owner)
	}
	if _, err := readFile(t, s, "fingers/custom/new.yaml"); err == nil {
		t.Fatal("the upload must not also land at its own destination")
	}
}

// The same name spread over several instance files cannot be resolved by an
// overwrite: which file would lose its other fingerprints is not the
// operator's guess to make.
func TestUploadFingerNameSpreadRefusesOverwrite(t *testing.T) {
	s := library(t)
	for _, dest := range []string{"fingers/custom/a.yaml", "fingers/custom/b.yaml"} {
		if _, err := s.Put(dest, fingerYAML2("brick-finger"), ""); err != nil {
			t.Fatal(err)
		}
	}
	report := mustUpload(t, s, UploadOptions{Name: "c.yaml", Data: []byte(fingerYAML2("brick-finger")), Overwrite: true})
	got := actionOf(t, report, "c.yaml")
	if got.Action != ActionConflict || !strings.Contains(got.Reason, "多个实例文件") {
		t.Fatalf("spread fingers = %+v, want a conflict refusing overwrite", got)
	}
	if report.Imported != 0 {
		t.Fatalf("report = %+v", report)
	}
}

// One package carrying the same destination twice: identical bytes keep the
// first and skip the rest; different bytes turn the whole group into a
// conflict and nothing lands.
func TestUploadPackageCollapsesSharedDestinations(t *testing.T) {
	s := library(t)
	sameTwice := zipOf(t, map[string]string{"a.yaml": pocYAML, "b.yaml": pocYAML})
	report := mustUpload(t, s, UploadOptions{Name: "same.zip", Data: sameTwice})
	if report.Imported != 1 || report.Skipped != 1 {
		t.Fatalf("identical pair = %+v", report.Files)
	}
	dup := actionOf(t, report, "b.yaml")
	if dup.Action != ActionSkipped || dup.DuplicateOf != "a.yaml" || !strings.Contains(dup.Reason, "包内") {
		t.Fatalf("second copy = %+v", dup)
	}

	// One package carrying the same id twice with different bodies: the
	// destination is shared, the whole group conflicts, nothing lands.
	twinned := zipOf(t, map[string]string{"a.yaml": pocYAML, "b.yaml": pocSameSize})
	report = mustUpload(t, s, UploadOptions{Name: "diff.zip", Data: twinned})
	if report.Conflicts != 2 || report.Imported != 0 || len(report.Paths) != 0 {
		t.Fatalf("different pair = %+v", report.Files)
	}
	for _, source := range []string{"a.yaml", "b.yaml"} {
		if got := actionOf(t, report, source); got.Action != ActionConflict {
			t.Fatalf("%s = %+v, want conflict", source, got)
		}
	}
	stored, err := readFile(t, s, "pocs/brick-poc.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != pocYAML {
		t.Fatal("a conflicted group overwrote the file already in the library")
	}
}

// An upload that covers a built-in rule says so in its report, the same way
// the list does.
func TestUploadReportsTheBuiltinItCovers(t *testing.T) {
	s := library(t)
	report := mustUpload(t, s, UploadOptions{Name: "cover.yaml", Data: []byte(strings.Replace(pocYAML, "brick-poc", "builtin-poc", 1))})
	if got := actionOf(t, report, "cover.yaml"); !got.TargetBuiltin || got.Action != ActionImported {
		t.Fatalf("covers builtin = %+v", got)
	}
}

// The size limits fail fast with a reason naming the limit, and the limits
// are the archive's decompressed total, not its compressed size.
func TestUploadRefusesOversizedBodies(t *testing.T) {
	oldYAML, oldZip, oldTotal := MaxSingleFileSize, MaxArchiveSize, MaxDecompressedSize
	t.Cleanup(func() { MaxSingleFileSize, MaxArchiveSize, MaxDecompressedSize = oldYAML, oldZip, oldTotal })

	s := library(t)
	MaxSingleFileSize = int64(len(pocYAML)) - 1
	if _, err := s.Upload(UploadOptions{Name: "big.yaml", Data: []byte(pocYAML)}); err == nil || !strings.Contains(err.Error(), "大小限制") {
		t.Fatalf("oversized yaml = %v, want a size refusal", err)
	}

	MaxSingleFileSize, MaxArchiveSize, MaxDecompressedSize = oldYAML, oldZip, int64(len(pocYAML))-1
	body := zipOf(t, map[string]string{"a.yaml": pocYAML})
	if _, err := s.Upload(UploadOptions{Name: "big.zip", Data: body}); err == nil || !strings.Contains(err.Error(), "解压") {
		t.Fatalf("decompressed total = %v, want the decompression refusal", err)
	}

	MaxDecompressedSize = oldTotal
	MaxArchiveSize = 1 // smaller than the zip itself
	if _, err := s.Upload(UploadOptions{Name: "big.zip", Data: body}); err == nil || !strings.Contains(err.Error(), "大小限制") {
		t.Fatalf("oversized archive = %v, want a size refusal", err)
	}
	MaxArchiveSize = oldZip

	// A gzip bomb: the compressed body is tiny, what it unpacks to is not.
	MaxDecompressedSize = 64
	if _, err := s.Upload(UploadOptions{Name: "bomb.tar.gz", Data: tarGzOf(t, map[string]string{"a.yaml": strings.Repeat("x", 4096)})}); err == nil {
		t.Fatal("a decompression bomb must be refused")
	}
}

// Not a rule file and not an archive: the refusal names what the library
// takes instead of guessing a category.
func TestUploadRefusesUnknownKinds(t *testing.T) {
	s := library(t)
	if _, err := s.Upload(UploadOptions{Name: "photo.jpg", Data: []byte("\xff\xd8\xff\xe0not a rule")}); err == nil {
		t.Fatal("a jpg must be refused")
	}
	if _, err := s.Upload(UploadOptions{Name: "empty.yaml", Data: nil}); err == nil {
		t.Fatal("an empty body must be refused")
	}
	report := mustUpload(t, s, UploadOptions{Name: "notes.txt", Data: []byte("hello")})
	if got := actionOf(t, report, "notes.txt"); got.Action != ActionFailed || got.Reason == "" {
		t.Fatalf("a bare .txt with no kind = %+v, want a per-entry refusal, not a guessed kind", got)
	}
}
