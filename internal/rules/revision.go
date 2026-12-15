package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RevisionFile is the control plane's mark inside the library: the revision
// its engine-facing content is at. The engines' reload (cyber-harness, local
// patch 46) reads it before it swaps a new generation in, so a node never
// loads a revision it was only told about. It is written last, after the
// rules, and atomically.
const RevisionFile = ".revision"

// Revision is the content fingerprint of what the engines load: every file
// under fingers/ and pocs/, by path and content. The other kinds of the
// library are read by tools as files and are not part of it. Two libraries
// with the same engine-facing content have the same revision, whatever
// their file times.
func (s *Store) Revision() (string, error) {
	if s == nil || s.Dir == "" {
		return "", ErrNotConfigured
	}
	return libraryRevision(s.Dir)
}

func libraryRevision(dir string) (string, error) {
	type entry struct{ name, sum string }
	var entries []entry
	for _, kind := range []string{KindFingers, KindPOCs} {
		root := filepath.Join(dir, kind)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil:
				return err
			case d.IsDir() || strings.HasPrefix(d.Name(), ".") || !isYAML(d.Name()):
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			entries = append(entries, entry{filepath.ToSlash(rel), hex.EncodeToString(sum[:])})
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("计算规则库版本：%w", err)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	agg := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(agg, "%s\x00%s\n", e.name, e.sum)
	}
	return hex.EncodeToString(agg.Sum(nil))[:16], nil
}

// SetOnChange registers the callback every successful library write runs
// once the revision mark is up to date: the rule pusher listens, to send
// the new revision to the nodes. A nil callback is a no-op.
func (s *Store) SetOnChange(fn func(revision string)) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// changed brings the revision mark up to date after a write and runs the
// change callback outside the store lock, so the callback is free to read
// the library (the pusher does).
func (s *Store) changed() {
	rev, err := s.markRevision()
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn == nil {
		return
	}
	if err != nil {
		log.Printf("rules: 规则已写入，但版本标记没有更新：%v", err)
		return
	}
	fn(rev)
}

// markRevision writes the revision file when the library's revision differs
// from what it says, and returns the revision.
func (s *Store) markRevision() (string, error) {
	rev, err := libraryRevision(s.Dir)
	if err != nil {
		return "", err
	}
	if cur, err := os.ReadFile(filepath.Join(s.Dir, RevisionFile)); err == nil && strings.TrimSpace(string(cur)) == rev {
		return rev, nil
	}
	if err := writeFileAtomic(filepath.Join(s.Dir, RevisionFile), []byte(rev+"\n")); err != nil {
		return rev, fmt.Errorf("写 %s：%w", RevisionFile, err)
	}
	s.invalidate()
	return rev, nil
}
