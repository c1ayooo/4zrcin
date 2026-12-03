package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Importing a rules-repository checkout is a documented operator flow: its
// directories are not the instance kinds — POCs live under neutron/,
// fingerprints under fingers/http/<category>/.
// Recognition is by content there; "not a kind directory" alone must not
// drop a file whose content is a fingerprint or a POC.
func TestImportRecognizesARulesRepoCheckoutByContent(t *testing.T) {
	s := library(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "fingers", "http", "web", "nginx.yaml"), fingerYAML2("repo-finger"))
	write(t, filepath.Join(src, "neutron", "repo-poc.yaml"), pocAny("repo-poc", "Repo POC"))
	write(t, filepath.Join(src, "spray", "dict", "words.txt"), "one\ntwo\n")
	write(t, filepath.Join(src, "README.md"), "not a rule")

	res, err := s.Import(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.Skipped != 1 {
		t.Fatalf("import = %+v; want 2 imported (fingerprint + POC) and 1 skipped (the dictionary)", res)
	}
	// The fingerprint lands in a valid instance layout: fingers/<category>/,
	// with the protocol level of the source dropped.
	if _, err := os.Stat(filepath.Join(s.Dir, "fingers", "web", "nginx.yaml")); err != nil {
		t.Fatalf("the repository fingerprint was not imported: %v", err)
	}
	// The POC is recognized by its content even though neutron/ is no kind.
	if _, err := os.Stat(filepath.Join(s.Dir, "pocs", "repo-poc.yaml")); err != nil {
		t.Fatalf("the repository POC was not imported: %v", err)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "words.txt") {
		t.Fatalf("skipped reasons = %v; want the dictionary named", res.Errors)
	}
}
