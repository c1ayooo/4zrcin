package api

import "github.com/c1ayooo/4zrcin/internal/skills"

// stageRunSkills copies the run's selected skills, plus the discoverable
// collaborate skill, into the case and returns relative paths. The executor's
// file tools resolve relative paths inside the session workspace; a control
// plane path outside it is not readable, and relying on a shell to open the
// contract is not a contract. Collaborate is optional, so a missing copy is
// ignored here; an installed one is staged on every run and pointed at by the
// collaboration section.
func stageRunSkills(workDir, skillsDir string, selected []string) ([]string, error) {
	paths := make([]string, 0, len(selected)+1)
	// Stage collaborate first so its copy keeps the fixed name the collaboration
	// section points at, even if a selected skill has the same directory name.
	if skillsDir != "" {
		if p, err := skills.Resolve([]string{skills.Collaborate}, skillsDir); err == nil {
			paths = append(paths, p...)
		}
	}
	paths = append(paths, selected...)
	return skills.Stage(workDir, paths)
}
