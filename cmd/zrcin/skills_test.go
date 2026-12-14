package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/skills"
)

func TestPrepareSkillsInstallsOnlyHarnessFacingSkills(t *testing.T) {
	data := t.TempDir()
	dir, err := prepareSkills(data)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(data, "skills") {
		t.Fatalf("skill dir = %q", dir)
	}
	for _, name := range []string{skills.Commander, skills.Collaborate} {
		p := filepath.Join(data, ".cyber", "skills", name, "SKILL.md")
		if info, err := os.Stat(p); err != nil || info.Size() == 0 {
			t.Fatalf("discovery skill %s not installed: %+v, %v", name, info, err)
		}
	}
	// The report outline is role-only: internal/report injects its embedded body
	// into the writing turn. Installing it here would put it in the directory
	// every executor session can discover.
	if _, err := os.Stat(filepath.Join(data, ".cyber", "skills", skills.Report, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("report skill leaked into the discovery directory: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, skills.Report, "SKILL.md")); err != nil || info.Size() == 0 {
		t.Fatalf("embedded report skill was not materialised for injection: %+v, %v", info, err)
	}
}

// A failed install used to be logged and startup continued. The commander
// prompt then began with a /skill:commander that the host could not expand, and the
// harness returns an unknown skill as the literal input, so the whole role
// contract silently disappeared.
func TestPrepareSkillsFailsInsteadOfDroppingTheContract(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, ".cyber"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareSkills(data); err == nil {
		t.Fatal("prepareSkills accepted an unwritable discovery directory")
	}
}
