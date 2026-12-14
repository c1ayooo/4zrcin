package rules

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Tombstones are the control plane's record of generated files it deleted.
// The node-side mirror keeps unknown "gen/" files (a remote node's freshly
// generated rule that has not returned yet), so deletion needs an explicit
// list. The file lives next to the rules directory, never inside it: the
// directory itself is mirrored and would carry the tombstone to the node.
const tombstoneFile = "rules-tombstones.json"

func (s *Store) tombstonePath() string {
	return filepath.Join(filepath.Dir(s.Dir), tombstoneFile)
}

// Tombstones returns the deleted generated paths in sorted order.
func (s *Store) Tombstones() ([]string, error) {
	if s.Dir == "" {
		return nil, ErrNotConfigured
	}
	s.tombMu.Lock()
	defer s.tombMu.Unlock()
	paths, err := s.readTombstonesLocked()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	sort.Strings(out)
	return out, nil
}

// Removed is the node sync's view of Tombstones: the generated paths the
// control plane deleted and nodes must drop.
func (s *Store) Removed() ([]string, error) { return s.Tombstones() }

// recordTombstone remembers a deleted generated file. A tombstone for a path
// that no longer exists is harmless; the node ignores it.
func (s *Store) recordTombstone(path string) error {
	if !generatedPath(path) {
		return nil
	}
	return s.updateTombstones(func(paths map[string]bool) { paths[path] = true })
}

// clearTombstone forgets a path that is being written again.
func (s *Store) clearTombstone(path string) error {
	return s.updateTombstones(func(paths map[string]bool) { delete(paths, path) })
}

func (s *Store) updateTombstones(change func(map[string]bool)) error {
	if s.Dir == "" {
		return ErrNotConfigured
	}
	s.tombMu.Lock()
	defer s.tombMu.Unlock()
	paths, err := s.readTombstonesLocked()
	if err != nil {
		return err
	}
	change(paths)
	names := make([]string, 0, len(paths))
	for path := range paths {
		names = append(names, path)
	}
	sort.Strings(names)
	data, err := json.Marshal(struct {
		Paths []string `json:"paths"`
	}{Paths: names})
	if err != nil {
		return err
	}
	return writeFileAtomic(s.tombstonePath(), append(data, '\n'))
}

func (s *Store) readTombstonesLocked() (map[string]bool, error) {
	paths := map[string]bool{}
	data, err := os.ReadFile(s.tombstonePath())
	if errors.Is(err, fs.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, err
	}
	var stored struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}
	for _, path := range stored.Paths {
		if generatedPath(path) {
			paths[path] = true
		}
	}
	return paths, nil
}
