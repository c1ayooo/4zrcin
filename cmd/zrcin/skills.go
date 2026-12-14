package main

import (
	"fmt"
	"path/filepath"

	"github.com/c1ayooo/4zrcin/internal/skills"
)

// prepareSkills materialises the embedded skills and installs the ones the
// harness must expand or list by name. The report outline is not installed: it
// is injected into the report turn by internal/report, because every session on
// the host shares the discovery directory and executors have no use for it. A
// failure is returned instead of logged: the commander prompt starts with
// /skill:commander, and the harness expands an unknown skill to the literal
// command, so continuing would silently drop the whole role contract.
func prepareSkills(data string) (string, error) {
	skillDir := filepath.Join(data, "skills")
	if _, err := skills.Ensure(skillDir); err != nil {
		return "", fmt.Errorf("skills: %w", err)
	}
	if err := skills.EnsureProduct(skillDir); err != nil { // 4z: the product's engagement skills
		return "", fmt.Errorf("skills: %w", err)
	}
	discovery := filepath.Join(data, ".cyber", "skills")
	for _, name := range []string{skills.Commander, skills.Collaborate} {
		if _, err := skills.Install(name, discovery); err != nil {
			return "", fmt.Errorf("%s skill: %w", name, err)
		}
	}
	return skillDir, nil
}
