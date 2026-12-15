package nodesync

import (
	"errors"
	"path"
	"path/filepath"
	"strings"
)

// What moves between the control plane and a node, by case-relative path.
//
// The rule: under .zrcin only what the executor itself writes may come up —
// its worker note and its declarations; at the case root everything is the
// executor's work and may come up. Everything else under .zrcin is the
// control plane's (inputs, skills, knowledge, login material, the run
// identity, media, briefs) and goes down only. A few paths belong to other
// channels or to this side alone and never move.
//
// The run identity (.zrcin/identity.json, .zrcin/auth) stays here on purpose:
// the session's environment carries its values, so the node's executor never
// needs the files, and a per-run token has no business on another disk.

// nodeFiles are the only files under .zrcin a node may send up.
var nodeFiles = map[string]bool{
	".zrcin/worker-note.md": true,
	".zrcin/facts.jsonl":    true,
}

// closedDirs belong to other channels and never move.
var closedDirs = []string{".ops/", ".shells/", ".native/"}

// keptFiles are the control plane's own files under a case: not sent down,
// not taken from the node.
var keptFiles = map[string]bool{
	".zrcin/identity.json":    true,
	".zrcin/auth":             true,
	".zrcin/aop-session.json": true,
	".zrcin/facts.offset":     true,
}

// keptDirs are the control plane's own directories under a case.
var keptDirs = []string{".zrcin/briefs/", ".zrcin/media/"}

// Limits on one upload: a single file and one flush as a whole. Going over
// is reported as an error with the file named, never a dropped file.
// Variables so tests can lower them.
var (
	MaxFileBytes  int64 = 64 << 20
	MaxFlushBytes int64 = 256 << 20
)

// Direction says which way a case-relative path may move.
type Direction int

const (
	// Neither: the path does not move.
	Neither Direction = iota
	// Down: control plane to node only.
	Down
	// Up: node to control plane only.
	Up
)

// DirectionOf says which way rel moves. A path that is not a valid
// case-relative path does not move.
func DirectionOf(rel string) Direction {
	if ValidateRel(rel) != nil {
		return Neither
	}
	// A directory is named without its trailing slash when the walk asks
	// about it, so the prefix is tested both ways.
	for _, dir := range closedDirs {
		if strings.HasPrefix(rel, dir) || rel+"/" == dir {
			return Neither
		}
	}
	if keptFiles[rel] {
		return Neither
	}
	for _, dir := range keptDirs {
		if strings.HasPrefix(rel, dir) || rel+"/" == dir {
			return Neither
		}
	}
	if strings.HasPrefix(rel, ".zrcin/") {
		if nodeFiles[rel] {
			return Up
		}
		return Down
	}
	return Up
}

// ValidateRel checks that rel is a case-relative path: forward slashes,
// cleaned, inside the case, no empty or special segment.
func ValidateRel(rel string) error {
	switch {
	case rel == "" || rel == ".":
		return errors.New("路径为空")
	case strings.ContainsAny(rel, "\x00\\"):
		return errors.New("路径里有不能用的字符")
	case strings.HasPrefix(rel, "/"):
		return errors.New("路径不能是绝对路径")
	case path.Clean(rel) != rel:
		return errors.New("路径没有规范化")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return errors.New("路径不能逃出案例目录")
		}
	}
	return nil
}

// CaseRel is abs as a path relative to the case directory. The case
// directory itself and anything outside it are refused: a node names one
// case at a time, and nothing it says may reach another case or the cases
// root.
func CaseRel(caseDir, abs string) (string, error) {
	rel, err := filepath.Rel(caseDir, abs)
	if err != nil {
		return "", err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("路径不在本轮案例目录内")
	}
	rel = filepath.ToSlash(rel)
	if err := ValidateRel(rel); err != nil {
		return "", err
	}
	return rel, nil
}
