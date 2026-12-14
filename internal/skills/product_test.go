package skills

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A product skill is resolved by its directory name, so the frontmatter must
// declare the same one; and the product set must stay out of the kernel's.
func TestProductSkillsAreNamedByTheirDirectory(t *testing.T) {
	names := ProductNames()
	if len(names) == 0 {
		t.Fatal("the product ships no skill")
	}
	kernel := map[string]bool{}
	for _, name := range Names() {
		kernel[name] = true
	}
	for _, name := range names {
		if kernel[name] {
			t.Fatalf("product skill %s collides with a kernel skill", name)
		}
		raw, err := productAssets.ReadFile("product-assets/" + name + "/SKILL.md")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if fm, _ := parseFrontmatter(string(raw)); fm.Name != name || fm.Description == "" {
			t.Fatalf("%s: frontmatter name/description = %q / %q", name, fm.Name, fm.Description)
		}
		if !IsBuiltinName(name) {
			t.Fatalf("product skill %s is not reported as builtin", name)
		}
	}
}

// Same rule as Ensure: an unchanged file keeps its mtime, and a kernel skill is
// not this function's to write.
func TestEnsureProductRewritesOnlyOnChange(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureProduct(dir); err != nil {
		t.Fatal(err)
	}
	before := map[string]time.Time{}
	for _, name := range ProductNames() {
		info, err := os.Stat(filepath.Join(dir, name, "SKILL.md"))
		if err != nil {
			t.Fatalf("%s not on disk: %v", name, err)
		}
		before[name] = info.ModTime()
	}
	product := map[string]bool{}
	for _, name := range ProductNames() {
		product[name] = true
	}
	kernel := map[string]bool{}
	for _, name := range Names() {
		kernel[name] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !product[e.Name()] || kernel[e.Name()] {
			t.Fatalf("EnsureProduct wrote %s, which is not a product skill", e.Name())
		}
	}
	if err := EnsureProduct(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range ProductNames() {
		info, err := os.Stat(filepath.Join(dir, name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(before[name]) {
			t.Fatalf("unchanged skill %s was rewritten", name)
		}
	}
}
