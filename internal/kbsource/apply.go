// Turning one GitHub tarball into the knowledge library's remote layer. The
// mapping is deliberately narrow: only entries/<id>.json (or a root-level
// <id>.json) is a knowledge entry; everything else in the repository — README,
// scripts, nested folders — is left alone. Every mapped file is parsed with
// the library's own ParseEntry, so a synced entry is held to exactly the rules
// an operator-published one is.
package kbsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/kb"
)

const (
	// maxArchiveEntries and maxUnpackedBytes bound one tarball. A knowledge
	// repo is a few hundred small JSON files; the limits leave room without
	// letting a wrong URL or a hostile repo exhaust memory or inodes.
	maxArchiveEntries = 20000
	maxUnpackedBytes  = 256 << 20
)

// target is one knowledge entry the tarball maps into the remote layer.
type target struct {
	Path string // canonical <id>.json
	ID   string
	Data []byte // canonical JSON, the exact bytes written to disk
}

type archiveEntry struct {
	name string
	data []byte
}

// MapArchive unpacks a tarball and maps it to remote-layer entries. It is used
// by both the runtime source and the build-time fetch so the two modes apply
// one mapping and one validator. It fails the whole batch on the first file
// the library would reject: a partial knowledge set is worse than none.
func MapArchive(archive []byte) ([]target, error) {
	entries, err := unpackTarball(archive)
	if err != nil {
		return nil, err
	}
	byDest := map[string]target{}
	for _, entry := range entries {
		tgt, ok, err := mapEntry(entry.name, entry.data)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if prev, exists := byDest[tgt.Path]; exists {
			if !bytes.Equal(prev.Data, tgt.Data) {
				return nil, fmt.Errorf("知识包内多个文件映射到同一条目 %s", tgt.Path)
			}
			continue
		}
		byDest[tgt.Path] = tgt
	}
	out := make([]target, 0, len(byDest))
	for _, tgt := range byDest {
		out = append(out, tgt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// mapEntry says where one repository file belongs. ok=false means the file is
// outside the knowledge layout and is not the sync's business.
func mapEntry(name string, data []byte) (tgt target, ok bool, err error) {
	if !isJSON(name) {
		return target{}, false, nil
	}
	// The source layout is a flat entries/ directory; a root-level JSON is
	// accepted too for repositories that keep entries at the top level.
	rel := name
	if strings.HasPrefix(name, "entries/") {
		rel = strings.TrimPrefix(name, "entries/")
	}
	if rel == "" || strings.Contains(rel, "/") || strings.HasPrefix(rel, ".") {
		return target{}, false, nil
	}
	e, err := kb.ParseEntry(data)
	if err != nil {
		return target{}, false, fmt.Errorf("知识文件不合法：%s：%v", name, err)
	}
	// Canonicalize so the manifest hash matches the exact bytes on disk and a
	// reformat upstream does not look like a content change.
	body, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return target{}, false, err
	}
	body = append(body, '\n')
	return target{Path: e.ID + ".json", ID: e.ID, Data: body}, true, nil
}

// unpackTarball reads the gzip'd tar into memory, bounded in entries and
// bytes. GitHub prefixes every entry with <owner>-<repo>-<sha>/; that one
// segment is stripped. A path that could escape the library is refused.
func unpackTarball(archive []byte) ([]archiveEntry, error) {
	if len(archive) < 2 || archive[0] != 0x1f || archive[1] != 0x8b {
		return nil, errors.New("知识包不是合法的 tar.gz")
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("知识包不是合法的 tar.gz：%v", err)
	}
	defer gz.Close()
	reader := tar.NewReader(io.LimitReader(gz, maxUnpackedBytes+1))
	var entries []archiveEntry
	var total int64
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("知识包不是合法的 tar.gz：%v", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		raw := strings.TrimPrefix(header.Name, "./")
		for _, segment := range strings.Split(raw, "/") {
			if segment == ".." || strings.Contains(segment, "\\") {
				return nil, fmt.Errorf("知识包内有非法路径：%q", header.Name)
			}
		}
		clean := path.Clean(raw)
		if clean == "." || path.IsAbs(clean) {
			continue
		}
		parts := strings.SplitN(clean, "/", 2)
		if len(parts) != 2 {
			continue // strip the GitHub <owner>-<repo>-<sha>/ prefix
		}
		rel := parts[1]
		if !isJSON(rel) || hasHiddenSegment(rel) {
			continue
		}
		if len(entries) >= maxArchiveEntries {
			return nil, fmt.Errorf("知识包条目超过 %d 个", maxArchiveEntries)
		}
		body, err := io.ReadAll(io.LimitReader(reader, maxUnpackedBytes-total+1))
		if err != nil {
			return nil, fmt.Errorf("读取知识包内的 %s 失败：%v", rel, err)
		}
		total += int64(len(body))
		if total > maxUnpackedBytes {
			return nil, fmt.Errorf("知识包解压后超过 %d MiB 上限", maxUnpackedBytes>>20)
		}
		entries = append(entries, archiveEntry{name: rel, data: body})
	}
	return entries, nil
}

func isJSON(name string) bool {
	return strings.EqualFold(path.Ext(name), ".json")
}

func hasHiddenSegment(name string) bool {
	for _, segment := range strings.Split(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}

// applyPlan is what one sync would change. It is built before anything is
// written, so a drift or a validation failure cannot leave half a batch.
type applyPlan struct {
	writes   map[string][]byte
	removes  []string
	final    []File
	added    int
	updated  int
	deleted  int
	skipped  int
	released int
	skips    []Skip
}

// planApply decides, file by file, what the library may take. The remote layer
// is sync-owned, so two rules govern it: a file the sync owns but was edited on
// disk is released back to the operator rather than overwritten, and a target
// whose path already holds a hand-placed file is skipped and named. Instance
// publications and tombstones in the entries layer are never a conflict — they
// win by id at load time by design.
func planApply(lib *kb.Library, state State, targets []target, releaseMissing bool) (*applyPlan, error) {
	remote := lib.RemoteDirPath()
	owned := make(map[string]File, len(state.Files))
	for _, file := range state.Files {
		owned[file.Path] = file
	}
	targetSet := make(map[string]target, len(targets))
	for _, tgt := range targets {
		targetSet[tgt.Path] = tgt
	}

	diskHash := map[string]string{}
	diskExists := map[string]bool{}
	for p := range owned {
		data, err := os.ReadFile(filepath.Join(remote, filepath.FromSlash(p)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		diskExists[p] = true
		diskHash[p] = contentHash(data)
	}

	plan := &applyPlan{writes: map[string][]byte{}}
	deleting := map[string]bool{}
	for p, file := range owned {
		if _, still := targetSet[p]; still {
			continue
		}
		if releaseMissing {
			// The source repository changed: old files are no longer this
			// source's to delete. Leave them as ordinary remote-layer files.
			if diskExists[p] {
				plan.released++
				plan.skip(p, "知识源仓库已更换，保留原条目")
			}
			continue
		}
		if !diskExists[p] {
			deleting[p] = true
			continue
		}
		if diskHash[p] != file.SHA256 {
			// Someone edited a synced file on disk: it is theirs now. Release
			// it instead of deleting it, and never touch it again.
			plan.skip(p, "操作员改过这个文件，保留不覆盖")
			continue
		}
		deleting[p] = true
		plan.deleted++
		plan.removes = append(plan.removes, p)
	}

	for _, tgt := range targets {
		if file, isOwned := owned[tgt.Path]; isOwned {
			if !diskExists[tgt.Path] {
				plan.add(tgt)
				continue
			}
			if diskHash[tgt.Path] != file.SHA256 {
				plan.skip(tgt.Path, "操作员改过这个文件，跳过不覆盖")
				continue
			}
			if contentHash(tgt.Data) == file.SHA256 {
				plan.keep(tgt.Path, file.SHA256)
				continue
			}
			plan.update(tgt)
			continue
		}
		// Not ours: an existing file at the destination was hand-placed.
		if exists, err := pathExists(filepath.Join(remote, filepath.FromSlash(tgt.Path))); err != nil {
			return nil, err
		} else if exists {
			plan.skip(tgt.Path, "目标位置已有手写条目，跳过")
			continue
		}
		plan.add(tgt)
	}

	sort.Slice(plan.final, func(i, j int) bool { return plan.final[i].Path < plan.final[j].Path })
	sort.Strings(plan.removes)
	sort.Slice(plan.skips, func(i, j int) bool { return plan.skips[i].Path < plan.skips[j].Path })
	return plan, nil
}

func (p *applyPlan) add(tgt target) {
	p.writes[tgt.Path] = tgt.Data
	p.added++
	p.keep(tgt.Path, contentHash(tgt.Data))
}

func (p *applyPlan) update(tgt target) {
	p.writes[tgt.Path] = tgt.Data
	p.updated++
	p.keep(tgt.Path, contentHash(tgt.Data))
}

func (p *applyPlan) keep(pth, hash string) {
	p.final = append(p.final, File{Path: pth, SHA256: hash})
}

func (p *applyPlan) skip(pth, reason string) {
	p.skipped++
	p.skips = append(p.skips, Skip{Path: pth, Reason: reason})
}

func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pathExists(full string) (bool, error) {
	_, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
