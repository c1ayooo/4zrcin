// Turning one GitHub tarball into the instance's rule layout. The mapping is
// deliberately narrow: fingers/<分类>/*.yaml becomes fingers/<分类>/*.yaml and
// neutron/**/*.yml becomes pocs/<id>.yaml; everything else in the repository
// is not an instance rule and is left alone. Every mapped file is parsed with
// the library's own validator (internal/rules), so a synced file is held to
// exactly the rules the console's import holds an uploaded one to.
package rulesource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/rules"
)

const (
	// maxArchiveEntries and maxUnpackedBytes bound one tarball. The public
	// templates tree is about ten thousand small files; the limits leave room
	// without letting a wrong URL or a hostile repo exhaust memory or inodes.
	maxArchiveEntries = 20000
	maxUnpackedBytes  = 256 << 20
)

// targetFile is one rule file the tarball maps into the library.
type targetFile struct {
	Path string
	// Source is the repository path, for error and skip messages.
	Source string
	Data   []byte
	Rows   []rules.Rule
}

type archiveEntry struct {
	name string
	data []byte
}

// mapTree unpacks the tarball and maps it to instance paths. It fails the
// whole batch on the first file the library would reject: a partial rule set
// is worse than none, because the node would run a tree nobody validated.
func mapTree(archive []byte) ([]targetFile, error) {
	entries, err := unpackTarball(archive)
	if err != nil {
		return nil, err
	}
	byDest := map[string]targetFile{}
	for _, entry := range entries {
		dest, rows, ok, err := mapEntry(entry.name, entry.data)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if prev, exists := byDest[dest]; exists {
			if !bytes.Equal(prev.Data, entry.data) {
				return nil, fmt.Errorf("规则包内多个文件落同一位置：%s（%s、%s）", dest, prev.Source, entry.name)
			}
			continue
		}
		byDest[dest] = targetFile{Path: dest, Source: entry.name, Data: entry.data, Rows: rows}
	}
	files := make([]targetFile, 0, len(byDest))
	for _, file := range byDest {
		files = append(files, file)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	// Duplicate identities across files are the upstream repository's own data
	// (an aggregate file repeats entries its split files also hold, and the
	// engine's built-in set carries the same duplicates). The node resolves a
	// name by applying files in order, so the sync does not reject them here.
	// Conflicts with files outside this batch are decided in planApply.
	return files, nil
}

// mapEntry says where one repository file belongs. ok=false means the file is
// outside the two rule locations and is not the sync's business.
func mapEntry(name string, data []byte) (dest string, rows []rules.Rule, ok bool, err error) {
	if !isYAML(name) {
		return "", nil, false, nil
	}
	switch {
	case strings.HasPrefix(name, "fingers/"):
		segments := strings.Split(name, "/")
		if len(segments) > 3 {
			// The instance layout has one category level. The templates
			// repository keeps a second level as split artifacts of the
			// aggregate file beside them (`supply.yaml` and `supply/*.yaml`);
			// those entries are already in the aggregate, so the split files
			// are not mapped.
			return "", nil, false, nil
		}
		if len(segments) != 3 || segments[1] == "" || strings.HasPrefix(segments[1], ".") {
			return "", nil, false, fmt.Errorf("规则包里的指纹路径不符合 fingers/<分类>/<文件>：%s", name)
		}
		dest, err := rules.CleanPath(name)
		if err != nil {
			return "", nil, false, fmt.Errorf("规则包里的指纹路径不可用：%s：%v", name, err)
		}
		rows, err := rules.ParseFile(dest, data)
		if err != nil {
			return "", nil, false, fmt.Errorf("规则文件不合法：%s：%v", name, err)
		}
		return dest, rows, true, nil
	case strings.HasPrefix(name, "neutron/"):
		dest, err := rules.DerivePath("", string(data), "", "")
		if err != nil || !strings.HasPrefix(dest, "pocs/") {
			return "", nil, false, fmt.Errorf("规则文件不合法：%s：不是带合法 id 的 POC 模板", name)
		}
		rows, err := rules.ParseFile(dest, data)
		if err != nil {
			return "", nil, false, fmt.Errorf("规则文件不合法：%s：%v", name, err)
		}
		return dest, rows, true, nil
	default:
		return "", nil, false, nil
	}
}

// unpackTarball reads the gzip'd tar into memory, bounded in entries and
// bytes. GitHub prefixes every entry with <owner>-<repo>-<sha>/; that one
// segment is stripped. A path that could escape the library is refused.
func unpackTarball(archive []byte) ([]archiveEntry, error) {
	if len(archive) < 2 || archive[0] != 0x1f || archive[1] != 0x8b {
		return nil, errors.New("规则包不是合法的 tar.gz")
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("规则包不是合法的 tar.gz：%v", err)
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
			return nil, fmt.Errorf("规则包不是合法的 tar.gz：%v", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		raw := strings.TrimPrefix(header.Name, "./")
		for _, segment := range strings.Split(raw, "/") {
			if segment == ".." || strings.Contains(segment, "\\") {
				return nil, fmt.Errorf("规则包内有非法路径：%q", header.Name)
			}
		}
		clean := path.Clean(raw)
		if clean == "." || path.IsAbs(clean) {
			continue
		}
		parts := strings.SplitN(clean, "/", 2)
		if len(parts) != 2 {
			continue
		}
		rel := parts[1]
		if !isYAML(rel) || hasHiddenSegment(rel) {
			continue
		}
		if len(entries) >= maxArchiveEntries {
			return nil, fmt.Errorf("规则包条目超过 %d 个", maxArchiveEntries)
		}
		body, err := io.ReadAll(io.LimitReader(reader, maxUnpackedBytes-total+1))
		if err != nil {
			return nil, fmt.Errorf("读取规则包内的 %s 失败：%v", rel, err)
		}
		total += int64(len(body))
		if total > maxUnpackedBytes {
			return nil, fmt.Errorf("规则包解压后超过 %d MiB 上限", maxUnpackedBytes>>20)
		}
		entries = append(entries, archiveEntry{name: rel, data: body})
	}
	return entries, nil
}

func isYAML(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".yaml", ".yml":
		return true
	}
	return false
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
// written, so a conflict or a validation failure cannot leave half a batch.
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

// planApply decides, file by file, what the library may take. Three rules
// govern it: a file the operator wrote is never overwritten or deleted; a
// synced file the operator edited is released back to them; a target whose
// identity already lives in another instance file is skipped and named.
func planApply(lib *rules.Store, state State, targets []targetFile, releaseMissing bool) (*applyPlan, error) {
	rows, err := lib.InstanceFiles()
	if err != nil {
		return nil, fmt.Errorf("读取实例规则失败：%w", err)
	}
	owned := make(map[string]File, len(state.Files))
	for _, file := range state.Files {
		owned[file.Path] = file
	}
	targetSet := make(map[string]targetFile, len(targets))
	for _, target := range targets {
		targetSet[target.Path] = target
	}

	diskHash := map[string]string{}
	diskExists := map[string]bool{}
	for path := range owned {
		data, err := os.ReadFile(filepath.Join(lib.Dir, filepath.FromSlash(path)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		diskExists[path] = true
		diskHash[path] = contentHash(data)
	}

	plan := &applyPlan{writes: map[string][]byte{}}
	deleting := map[string]bool{}
	for path, file := range owned {
		if _, still := targetSet[path]; still {
			continue
		}
		if releaseMissing {
			// The source repository changed: the old files are no longer this
			// source's to delete. They stay as ordinary instance files.
			if diskExists[path] {
				plan.released++
				plan.skip(path, "规则源仓库已更换，保留为普通实例文件")
			}
			continue
		}
		if !diskExists[path] {
			deleting[path] = true
			continue
		}
		if diskHash[path] != file.SHA256 {
			// The operator edited a synced file: it is theirs now. Release it
			// instead of deleting it, and never touch it again.
			plan.skip(path, "操作员改过这个文件，保留为手写规则")
			continue
		}
		deleting[path] = true
		plan.deleted++
		plan.removes = append(plan.removes, path)
	}

	fingerOwners, pocOwners := identityOwners(rows, deleting)

	for _, target := range targets {
		if file, isOwned := owned[target.Path]; isOwned {
			if !diskExists[target.Path] {
				plan.add(target)
				continue
			}
			if diskHash[target.Path] != file.SHA256 {
				plan.skip(target.Path, "操作员改过这个文件，跳过不覆盖")
				continue
			}
			if owner, word, identity := identityConflict(target, targetSet, fingerOwners, pocOwners); owner != "" {
				// Keep ownership: the file itself was not edited, so once the
				// conflicting handwritten file is gone a later pass can update
				// it again. Dropping it from the manifest would make it look
				// handwritten forever.
				plan.skip(target.Path, fmt.Sprintf("与实例文件 %s 里的%s %q 同名，跳过", owner, word, identity))
				plan.keep(target.Path, file.SHA256, kindOf(target))
				continue
			}
			if contentHash(target.Data) == file.SHA256 {
				plan.keep(target.Path, file.SHA256, kindOf(target))
				continue
			}
			plan.update(target)
			continue
		}
		// Not ours: an existing file at the destination is the operator's.
		if exists, err := pathExists(filepath.Join(lib.Dir, filepath.FromSlash(target.Path))); err != nil {
			return nil, err
		} else if exists {
			plan.skip(target.Path, "目标位置已有手写规则文件，跳过")
			continue
		}
		if owner, word, identity := identityConflict(target, targetSet, fingerOwners, pocOwners); owner != "" {
			plan.skip(target.Path, fmt.Sprintf("与实例文件 %s 里的%s %q 同名，跳过", owner, word, identity))
			continue
		}
		plan.add(target)
	}

	sort.Slice(plan.final, func(i, j int) bool { return plan.final[i].Path < plan.final[j].Path })
	sort.Strings(plan.removes)
	sort.Slice(plan.skips, func(i, j int) bool { return plan.skips[i].Path < plan.skips[j].Path })
	return plan, nil
}

func (p *applyPlan) add(target targetFile) {
	p.writes[target.Path] = target.Data
	p.added++
	p.keep(target.Path, contentHash(target.Data), kindOf(target))
}

func (p *applyPlan) update(target targetFile) {
	p.writes[target.Path] = target.Data
	p.updated++
	p.keep(target.Path, contentHash(target.Data), kindOf(target))
}

func (p *applyPlan) keep(path, hash, kind string) {
	p.final = append(p.final, File{Path: path, Kind: kind, SHA256: hash})
}

func (p *applyPlan) skip(path, reason string) {
	p.skipped++
	p.skips = append(p.skips, Skip{Path: path, Reason: reason})
}

// identityOwners maps every identity on disk to the files that hold it. Files
// this sync is about to delete are left out: an upstream rename must not look
// like a collision with the file it replaces.
func identityOwners(rows []rules.Rule, deleting map[string]bool) (fingers, pocs map[string][]string) {
	fingers, pocs = map[string][]string{}, map[string][]string{}
	for _, row := range rows {
		if deleting[row.Path] {
			continue
		}
		switch row.Kind {
		case rules.KindFingers:
			if row.Name != "" {
				fingers[row.Name] = append(fingers[row.Name], row.Path)
			}
		case rules.KindPOCs:
			if row.ID != "" {
				pocs[row.ID] = append(pocs[row.ID], row.Path)
			}
		}
	}
	return fingers, pocs
}

// identityConflict finds another instance file holding one of the target's
// identities. The target itself and the other files of this same batch are
// excluded: the repository may repeat a name across its own files, and those
// duplicates are applied together (the node resolves them in apply order).
// Anything else — a handwritten file, an older synced file outside this batch
// — is the conflict the operator is told about.
func identityConflict(target targetFile, targets map[string]targetFile, fingers, pocs map[string][]string) (owner, word, identity string) {
	for _, row := range target.Rows {
		var owners []string
		if row.Kind == rules.KindFingers {
			word, identity = "指纹", row.Name
			owners = fingers[row.Name]
		} else {
			word, identity = "POC id", row.ID
			owners = pocs[row.ID]
		}
		for _, path := range owners {
			if path == target.Path {
				continue
			}
			if _, inBatch := targets[path]; inBatch {
				continue
			}
			return path, word, identity
		}
	}
	return "", "", ""
}

func kindOf(target targetFile) string {
	if len(target.Rows) > 0 {
		return target.Rows[0].Kind
	}
	return ""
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
