// The knowledge library's surface for the remote GitHub source: a validated
// batch write into the sync-owned remote layer. The source package owns the
// GitHub side and the ownership bookkeeping; this file owns the files.
package kb

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// RemoteDir is the layer the GitHub knowledge source owns under <data>/kb: the
// sync rewrites it. An entry there shadows a built-in one with the same id and
// is shadowed by an operator publication. Open reads it between the two.
const RemoteDir = "remote"

// OriginRemote marks an entry synced from the GitHub knowledge source into
// <data>/kb/remote. It is refreshed by the source, not by publication.
const OriginRemote = "remote"

// ParseEntry validates one remote/builtin knowledge JSON file against the
// same rules a candidate must pass. It is the KB counterpart of rules.ParseFile:
// the GitHub source and the build-time fetch use it so a synced entry is held
// to exactly the standard an operator-published one is. Promotion and Deleted
// are instance metadata and may not arrive from a source file.
func ParseEntry(data []byte) (Entry, error) {
	var e Entry
	if err := json.Unmarshal(data, &e); err != nil {
		return Entry{}, fmt.Errorf("知识 JSON 无法解析：%v", err)
	}
	if e.Promotion != "" {
		return Entry{}, fmt.Errorf("来源文件不能携带实例发布标记 promotion")
	}
	if err := validateEntry(e); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// RemoteDirPath is where the synced layer lives for this library. It sits
// beside the instance entries layer, not inside it, so a publication or a
// tombstone never collides with a synced file.
func (l *Library) RemoteDirPath() string {
	if l == nil {
		return ""
	}
	return filepath.Join(filepath.Dir(l.dir), RemoteDir)
}

// ApplyRemote writes and removes remote-layer entries as one batch. Every path
// is a normalized <id>.json checked before anything is touched, and every body
// is validated with ParseEntry; the new contents are staged in a sibling temp
// directory and renamed into place one file at a time. After the writes the
// shared snapshot is replaced from disk, so queries and the next case copy see
// the synced set without a restart. Instance publications and tombstones are
// never written here: they win by id at load time and stay untouched.
func (l *Library) ApplyRemote(writes map[string][]byte, removes []string) error {
	if l == nil || l.dir == "" {
		return fmt.Errorf("知识库未配置")
	}
	paths := make([]string, 0, len(writes))
	for path, body := range writes {
		id, err := remotePathID(path)
		if err != nil {
			return err
		}
		e, err := ParseEntry(body)
		if err != nil {
			return fmt.Errorf("%s：%v", path, err)
		}
		if e.ID != id {
			return fmt.Errorf("%s：文件名的 id 与正文 %q 不一致", path, e.ID)
		}
		paths = append(paths, path)
	}
	for _, path := range removes {
		if _, err := remotePathID(path); err != nil {
			return err
		}
	}
	sort.Strings(paths)
	sort.Strings(removes)

	remote := l.RemoteDirPath()
	stage, err := os.MkdirTemp(filepath.Dir(remote), ".kb-remote-apply-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, path := range paths {
		full := filepath.Join(stage, path)
		if err := os.WriteFile(full, writes[path], 0o644); err != nil {
			return err
		}
	}

	l.editMu.Lock()
	defer l.editMu.Unlock()
	for _, path := range paths {
		target := filepath.Join(remote, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		var prev time.Time
		if info, err := os.Stat(target); err == nil {
			prev = info.ModTime()
		}
		if err := os.Rename(filepath.Join(stage, path), target); err != nil {
			if err := writeJSONAtomicRaw(target, writes[path]); err != nil {
				return err
			}
		}
		moveFileForward(target, prev)
	}
	for _, path := range removes {
		if err := os.Remove(filepath.Join(remote, path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	next, err := open(filepath.Dir(l.dir), false)
	if err != nil {
		return err
	}
	l.replaceAll(next)
	return nil
}

// remotePathID accepts only a flat <id>.json name and returns the id. A nested
// path or a hidden/absolute name is refused: the remote layer is keyed by id,
// not by a directory tree.
func remotePathID(path string) (string, error) {
	if path == "" || filepath.Base(path) != path || filepath.IsAbs(path) {
		return "", fmt.Errorf("非法的知识路径：%q", path)
	}
	if filepath.Ext(path) != ".json" {
		return "", fmt.Errorf("知识路径必须是 .json：%q", path)
	}
	id := path[:len(path)-len(".json")]
	if !validID(id) {
		return "", fmt.Errorf("无效知识 ID：%q", id)
	}
	return id, nil
}

// writeJSONAtomicRaw is the cross-filesystem fallback of writeJSONAtomic for
// already-serialized bytes (no re-marshalling of a parsed entry).
func writeJSONAtomicRaw(path string, data []byte) error {
	if cur, err := os.ReadFile(path); err == nil && string(cur) == string(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".kb-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// moveFileForward keeps a same-size overwrite observable to watchers that key
// on mtime, mirroring the rule library's moveForward helper.
func moveFileForward(path string, prev time.Time) {
	if prev.IsZero() {
		return
	}
	if info, err := os.Stat(path); err == nil && !info.ModTime().After(prev) {
		when := prev.Add(time.Second)
		_ = os.Chtimes(path, when, when)
	}
}
