package rules

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/chainreactors/cyber/aop/payloads"
)

// SnapshotFile is one file of the instance library as the node sync sends it:
// a slash path relative to the library directory plus its bytes.
type SnapshotFile struct {
	Path string
	Data []byte
	// Revision is the library's content revision at snapshot time. The
	// pending landing compares it with the current file: only a file the
	// operator has not touched since the snapshot may be overwritten by a
	// remote node.
	Revision string
}

// Snapshot returns the library digest and every file under the directory
// except ".node/" (the node's own report). The digest is the one both sides
// compute (payloads.RulesDigest), so a pushed node can prove it settled on the
// same bytes.
//
// The control plane's library is the mirror's source: sidecars and
// .provenance.json travel too, because the digest covers every regular file
// under the directory. The size limits are the library's own (16 MiB per file,
// 64 MiB in total); exceeding them is an error, never a truncated push.
func (s *Store) Snapshot() (string, []SnapshotFile, error) {
	if s.Dir == "" {
		return "", nil, ErrNotConfigured
	}
	files := map[string][]byte{}
	var total int64
	err := filepath.WalkDir(s.Dir, func(current string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.Dir, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == NodeDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > MaxSingleFileSize {
			return errors.New("规则文件超过 16 MiB：" + rel)
		}
		total += info.Size()
		if total > MaxArchiveSize {
			return errors.New("规则库超过 64 MiB，无法同步到节点")
		}
		data, err := os.ReadFile(current)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", nil, err
	}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	out := make([]SnapshotFile, 0, len(paths))
	for _, path := range paths {
		out = append(out, SnapshotFile{Path: path, Data: files[path], Revision: revision(files[path])})
	}
	return payloads.RulesDigest(files), out, nil
}
