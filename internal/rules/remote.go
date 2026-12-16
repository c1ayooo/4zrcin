// The rule library's surface for the remote rule source (docs/rules.md): the
// same parsing the console's own import uses, a read of the instance layer,
// and one validated batch write. The source package owns the GitHub side and
// the ownership bookkeeping; this file owns the files.
package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// ParseFile reads one instance file's content at path and returns its rows.
// The path names the kind (fingers/ or pocs/) and is validated like any other
// instance path; the rows are the same ones the console lists. It is the
// validation the remote source uses, so a synced file is held to exactly the
// rules an uploaded one is.
func ParseFile(path string, data []byte) ([]Rule, error) {
	clean, err := CleanPath(path)
	if err != nil {
		return nil, err
	}
	return parseInstance(clean, data)
}

// InstanceFiles returns the parsed rows of the instance layer, handwritten
// and synced files alike. A file that does not parse is still a row named by
// its path, so a broken file is never invisible to the caller deciding what it
// may overwrite.
func (s *Store) InstanceFiles() ([]Rule, error) {
	if err := s.refresh(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Rule(nil), s.instance...), nil
}

// ApplyRemote writes and removes instance files as one batch. Every path is
// checked before anything is touched, and the new contents are staged in a
// temporary directory beside the library, then renamed into place one file at
// a time. Content validation belongs to the caller (ParseFile); a path the
// library cannot hold fails before any file is written, and a reader sees each
// file old or new, never half written.
func (s *Store) ApplyRemote(writes map[string][]byte, removes []string) error {
	if s.Dir == "" {
		return ErrNotConfigured
	}
	paths := make([]string, 0, len(writes))
	for path := range writes {
		clean, err := CleanPath(path)
		if err != nil {
			return err
		}
		if clean != path {
			return fmt.Errorf("规则路径未归一化：%s", path)
		}
		paths = append(paths, path)
	}
	for _, path := range removes {
		clean, err := CleanPath(path)
		if err != nil {
			return err
		}
		if clean != path {
			return fmt.Errorf("规则路径未归一化：%s", path)
		}
	}
	sort.Strings(paths)
	sort.Strings(removes)

	stage, err := os.MkdirTemp(filepath.Dir(s.Dir), ".rules-apply-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, path := range paths {
		full := filepath.Join(stage, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, writes[path], 0o644); err != nil {
			return err
		}
	}
	for _, path := range paths {
		target := filepath.Join(s.Dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		var prev time.Time
		if info, err := os.Stat(target); err == nil {
			prev = info.ModTime()
		}
		if err := os.Rename(filepath.Join(stage, filepath.FromSlash(path)), target); err != nil {
			// A staging directory and the library live under the same data
			// directory, so rename is normally atomic; the fallback covers a
			// deployment that put them on different filesystems.
			if err := writeFileAtomic(target, writes[path]); err != nil {
				return err
			}
		}
		moveForward(target, prev)
	}
	for _, path := range removes {
		err := os.Remove(filepath.Join(s.Dir, filepath.FromSlash(path)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	// A synced batch is a library write like any other: the revision mark
	// follows it and the pusher hears of the new revision.
	s.changed()
	return nil
}
