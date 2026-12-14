// Upload is the operator's way to hand the library rule files through the
// console. Everything is planned in memory first: every entry gets an
// explicit verdict — imported, skipped with a reason, or a conflict that
// needs the operator's overwrite — and only the files the operator actually
// receives are written, one atomic write each, so the node never sees a
// partial library.
package rules

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// The upload limits: one rule file at 16 MiB, an archive at
// 64 MiB, everything an archive unpacks to 256 MiB, 20000 entries. They are
// variables so tests can shrink them.
var (
	MaxSingleFileSize   int64 = 16 << 20
	MaxArchiveSize      int64 = 64 << 20
	MaxDecompressedSize int64 = 256 << 20
	maxUploadEntries          = 20000
)

var ErrTooLarge = errors.New("文件超过大小限制")

// Actions of a file report.
const (
	ActionImported = "imported"
	ActionSkipped  = "skipped"
	ActionConflict = "conflict"
	ActionFailed   = "failed"
)

// UploadOptions describes one upload: the body, the file name the browser
// reported, the kind a bare file belongs to, an optional fingerprint category,
// and whether the operator chose to overwrite conflicts.
type UploadOptions struct {
	Name      string
	Kind      string
	Category  string
	Overwrite bool
	Data      []byte
}

// FileReport is the verdict for one uploaded entry. DuplicateOf names the
// file it duplicates or conflicts with, inside the package or already in
// the library; TargetBuiltin says whether what it lands on covers a
// built-in rule.
type FileReport struct {
	Source        string `json:"source"`
	Target        string `json:"target,omitempty"`
	Action        string `json:"action"`
	Reason        string `json:"reason,omitempty"`
	TargetBuiltin bool   `json:"covers_builtin,omitempty"`
	DuplicateOf   string `json:"duplicate_of,omitempty"`
}

// UploadReport answers one upload: what the library now holds and why every
// entry ended the way it did. Conflicts counted here are the ones the
// operator resolves by re-sending with overwrite.
type UploadReport struct {
	Imported  int          `json:"imported"`
	Skipped   int          `json:"skipped"`
	Conflicts int          `json:"conflicts"`
	Paths     []string     `json:"paths,omitempty"`
	Errors    []string     `json:"errors,omitempty"`
	Files     []FileReport `json:"files"`
}

type uploadEntry struct {
	name string
	data []byte
	// skip is set instead of data for entries the archive carries but the
	// library does not take (non-rule files, nested archives).
	skip string
}

// Upload takes one rule file or an archive of them into the library. An
// archive's top-level directory names its kind; a bare file uses the kind the
// console named. Two copies of a rule are the same when their normalized
// bytes are; the same identity with different bytes is a conflict only the
// operator's overwrite resolves. Nothing touches the library until the whole
// plan is explicit.
func (s *Store) Upload(opt UploadOptions) (*UploadReport, error) {
	if s.Dir == "" {
		return nil, ErrNotConfigured
	}
	// A bare file with an explicit per-call kind is one direct write and is
	// refused whole. An archive is a container: its entries follow the same
	// per-entry policy as a directory import, even when the query named a kind.
	if spec, ok := KindByID(strings.TrimSpace(opt.Kind)); ok && spec.PerCall &&
		!hasGzipMagic(opt.Data) && !hasZipMagic(opt.Data) {
		return nil, perCallError(spec)
	}
	entries, err := unpack(opt)
	if err != nil {
		return nil, err
	}
	if err := s.refresh(); err != nil {
		return nil, err
	}
	report := &UploadReport{}

	// Pass one: classify every entry and collapse what lands on the same
	// destination inside this package. A destination shared by entries with
	// identical bytes is one file; with different bytes every entry involved
	// becomes a conflict and nothing lands there.
	type planned struct {
		dest     string
		source   string
		data     []byte
		hash     string
		involved []int // report indexes that share this destination
		same     bool  // all involved entries carry the same bytes
	}
	// A source sidecar rides along with its rule: resolve the rule entries'
	// destinations first, so a sidecar can find the base wherever it lands.
	ruleDests := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.skip != "" || isSidecarPath(e.name) {
			continue
		}
		if dest, err := classifyUpload(e.name, e.data, opt.Category, opt.Kind); err == nil {
			ruleDests[e.name] = dest
		}
	}
	plans := map[string]*planned{}
	order := []*planned{}
	for _, e := range entries {
		if e.skip != "" {
			report.add(FileReport{Source: e.name, Action: ActionSkipped, Reason: e.skip})
			continue
		}
		var dest string
		if isSidecarPath(e.name) {
			baseDest, ok := ruleDests[strings.TrimSuffix(e.name, sidecarSuffix)]
			if !ok {
				report.add(FileReport{Source: e.name, Action: ActionSkipped, Reason: "来源 sidecar 找不到同包的规则文件"})
				continue
			}
			dest = baseDest + sidecarSuffix
		} else {
			var err error
			dest, err = classifyUpload(e.name, e.data, opt.Category, opt.Kind)
			if err != nil {
				// A container is a batch of entries, not one write: a per-call
				// entry is skipped by name and the rest of the package still
				// lands. The same policy applies to a directory import.
				action := ActionFailed
				if errors.Is(err, ErrUnknownDir) || errors.Is(err, ErrPerCall) {
					action = ActionSkipped
				}
				report.add(FileReport{Source: e.name, Action: action, Reason: err.Error()})
				continue
			}
		}
		hash := normalizedRevision(e.data)
		if p, ok := plans[dest]; ok {
			if p.hash != hash {
				p.same = false
			}
			p.involved = append(p.involved, report.add(FileReport{Source: e.name, Target: dest,
				Action: ActionSkipped, Reason: "与包内 " + p.source + " 目标位置相同", DuplicateOf: p.source}))
			continue
		}
		p := &planned{dest: dest, source: e.name, data: e.data, hash: hash,
			involved: []int{report.add(FileReport{Source: e.name, Target: dest, Action: ActionImported})}, same: true}
		plans[dest] = p
		order = append(order, p)
	}

	// Pass two: each surviving destination meets the library, on the bytes
	// it actually holds.
	for _, p := range order {
		first := &report.Files[p.involved[0]]
		if !p.same {
			for _, i := range p.involved {
				report.Files[i].Action = ActionConflict
				report.Files[i].Reason = "包内有多个不同内容的文件落同一位置：" + p.dest
			}
			continue
		}
		landing, why, err := s.uploadOwner(p.dest, p.data, p.hash)
		if err != nil {
			*first = FileReport{Source: p.source, Target: p.dest, Action: ActionFailed, Reason: err.Error()}
			continue
		}
		switch {
		case landing == landingSpread:
			// Same identity spread over several files: no overwrite can
			// resolve it, because which file loses its other rules is not
			// the operator's guess to make.
			first.Action = ActionConflict
			first.Reason = why
		case landing == landingSame:
			first.Action = ActionSkipped
			first.Reason = "内容相同"
			first.DuplicateOf = p.dest
		case landing == landingConflict:
			first.Action = ActionConflict
			first.Reason = why
			first.DuplicateOf = p.dest
			if !opt.Overwrite {
				break
			}
			if err := s.uploadWrite(p.dest, p.data); err != nil {
				*first = FileReport{Source: p.source, Target: p.dest, Action: ActionFailed, Reason: err.Error()}
				break
			}
			first.Action = ActionImported
			first.Reason = "已按覆盖写入 " + p.dest
			report.Paths = append(report.Paths, p.dest)
		case landing == "":
			if err := s.uploadWrite(p.dest, p.data); err != nil {
				*first = FileReport{Source: p.source, Target: p.dest, Action: ActionFailed, Reason: err.Error()}
				break
			}
			first.Action = ActionImported
			report.Paths = append(report.Paths, p.dest)
		default:
			// The identity already lives in the file `landing` elsewhere:
			// replacing it replaces that whole file, rule and all.
			if !opt.Overwrite {
				first.Action = ActionConflict
				first.Reason = "同" + identityWord(landing) + "的规则已存在于 " + landing + "：" + why
				first.DuplicateOf = landing
				break
			}
			if err := s.uploadWrite(landing, p.data); err != nil {
				*first = FileReport{Source: p.source, Target: landing, Action: ActionFailed, Reason: err.Error()}
				break
			}
			first.Action = ActionImported
			first.Target = landing
			first.Reason = "已覆盖 " + landing + "（整个文件被替换，其中其他条目不再单独存在）"
			report.Paths = append(report.Paths, landing)
		}
		if first.Action == ActionImported || first.Action == ActionSkipped {
			first.TargetBuiltin = s.coversBuiltin(p.dest, p.data)
		}
	}

	for _, f := range report.Files {
		switch f.Action {
		case ActionImported:
			report.Imported++
		case ActionSkipped:
			report.Skipped++
		case ActionConflict:
			report.Conflicts++
		case ActionFailed:
			report.Errors = append(report.Errors, f.Source+"："+f.Reason)
		}
	}
	if report.Imported > 0 {
		s.changed()
	}
	return report, nil
}

// Where an upload's identity decision lands.
const (
	landingSame     = "\x00same"
	landingConflict = "\x00conflict"
	landingSpread   = "\x00spread"
)

// uploadOwner decides where an uploaded file goes and what stands in its
// way. When the destination path exists, its bytes decide; when it does
// not, the identity may still live in instance files elsewhere, and landing
// there means replacing whole files. Returns the landing path, a human reason
// for a conflict, and the landingSame / landingConflict markers.
func (s *Store) uploadOwner(dest string, data []byte, hash string) (string, string, error) {
	exists, err := pathExists(s.fullPath(dest))
	if err != nil {
		return "", "", err
	}
	if exists {
		// The stored bytes, not a cached short revision, face the upload's
		// normalized hash.
		stored, err := os.ReadFile(s.fullPath(dest))
		if err != nil {
			return "", "", err
		}
		if normalizedRevision(stored) == hash {
			return landingSame, "内容相同", nil
		}
		return landingConflict, "已存在同" + identityWord(dest) + "但内容不同的规则，需要勾选覆盖", nil
	}
	owners := s.identityOwners(dest, data)
	switch len(owners) {
	case 0:
		return "", "", nil
	case 1:
		stored, err := os.ReadFile(s.fullPath(owners[0]))
		if err != nil {
			return "", "", err
		}
		if normalizedRevision(stored) == hash {
			return owners[0], "内容相同", nil
		}
		return owners[0], "内容不同", nil
	default:
		return landingSpread, "同" + identityWord(owners[0]) + "的规则分布在多个实例文件（" + strings.Join(owners, "、") + "），覆盖会替换哪个文件无法确定", nil
	}
}

func identityWord(path string) string {
	spec, ok := kindSpecOf(path)
	if !ok {
		return "身份"
	}
	if spec.Identity == identityID {
		return "id"
	}
	return "名"
}

// identityOwners lists the instance files that already hold the uploaded
// file's identities: a POC by id, a fingerprint list by any of its names, a
// dictionary by its file name, a mapping kind by any of its keys.
func (s *Store) identityOwners(dest string, data []byte) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := parseInstance(dest, data)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var owners []string
	for _, row := range rows {
		identity := identityOf(row)
		if identity == "" {
			continue
		}
		for _, inst := range s.instance {
			if inst.Kind != row.Kind || inst.Path == dest || seen[inst.Path] {
				continue
			}
			if identityOf(inst) == identity {
				seen[inst.Path] = true
				owners = append(owners, inst.Path)
			}
		}
	}
	return owners
}

func (s *Store) coversBuiltin(dest string, data []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := parseInstance(dest, data)
	if err != nil {
		return false
	}
	for _, row := range rows {
		if s.coversRow(row) {
			return true
		}
	}
	return false
}

// uploadWrite lands one file the way the rest of the library does: atomic,
// its mtime moved forward when the clock did not advance, cache dropped so
// the next list sees it and the node re-reads it.
func (s *Store) uploadWrite(dest string, data []byte) error {
	// The archive's layout path skips DerivePath's structural check, so the
	// write is the last place the same parse Put runs can still refuse it. A
	// source sidecar is not a rule and is not parsed.
	if !isSidecarPath(dest) {
		if err := protonWritePath(dest); err != nil {
			return err
		}
		if _, err := parseInstance(dest, data); err != nil {
			return err
		}
	}
	full := filepath.Join(s.Dir, filepath.FromSlash(dest))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	var prev time.Time
	if info, err := os.Stat(full); err == nil {
		prev = info.ModTime()
	}
	if err := writeFileAtomic(full, data); err != nil {
		return err
	}
	moveForward(full, prev)
	if err := s.clearTombstone(dest); err != nil {
		return err
	}
	s.invalidate()
	return nil
}

func (s *Store) fullPath(dest string) string {
	return filepath.Join(s.Dir, filepath.FromSlash(dest))
}

func pathExists(full string) (bool, error) {
	_, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (r *UploadReport) add(f FileReport) int {
	r.Files = append(r.Files, f)
	return len(r.Files) - 1
}

// classifyUpload names where one uploaded entry belongs. A top-level
// directory names the kind; a bare file uses the kind the console named, or
// the legacy content detection. A directory that names no kind is skipped by
// name — ErrUnknownDir — never guessed into a kind. Inside fingers/, a
// leading category level is dropped into the kind's own category slot.
func classifyUpload(name string, data []byte, category, kind string) (string, error) {
	clean := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"), "./")
	base := path.Base(clean)
	dir := path.Dir(clean)
	if dir != "." && dir != "" {
		first := strings.SplitN(dir, "/", 2)[0]
		if _, ok := KindByID(first); !ok {
			return "", fmt.Errorf("%w：%s", ErrUnknownDir, first)
		}
		dest := strings.TrimSuffix(dir, "/") + "/" + base
		if first == KindFingers && strings.Count(dest, "/") == 1 {
			// fingers/<file> has no category level yet.
			dest = "fingers/" + defaultCategory(category) + "/" + base
		}
		dest, err := CleanPath(dest)
		if err != nil {
			return "", err
		}
		if err := perCallPath(dest); err != nil {
			return "", err
		}
		if err := protonWritePath(dest); err != nil {
			return "", err
		}
		return dest, nil
	}
	if strings.TrimSpace(kind) != "" {
		return DerivePath(kind, string(data), category, fileStem(base))
	}
	return classify(base, data, category)
}

func defaultCategory(category string) string {
	if category = strings.TrimSpace(category); category != "" {
		return category
	}
	return "custom"
}

// normalizedRevision hashes what a rule says, not how it was written: line
// endings and trailing whitespace do not make two copies of a rule
// different.
func normalizedRevision(data []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// unpack splits an upload body into entries. The kind is read from the
// bytes, not the name: gzip magic means tar.gz, a zip signature means zip,
// and anything else must itself be one rule file. Size limits fail fast
// with a reason before anything is read.
func unpack(opt UploadOptions) ([]uploadEntry, error) {
	data := opt.Data
	switch {
	case hasGzipMagic(data):
		if int64(len(data)) > MaxArchiveSize {
			return nil, fmt.Errorf("%w：压缩包最大 %d MiB", ErrTooLarge, MaxArchiveSize>>20)
		}
		return untargz(data)
	case hasZipMagic(data):
		if int64(len(data)) > MaxArchiveSize {
			return nil, fmt.Errorf("%w：压缩包最大 %d MiB", ErrTooLarge, MaxArchiveSize>>20)
		}
		return unzip(data)
	default:
		if int64(len(data)) > MaxSingleFileSize {
			return nil, fmt.Errorf("%w：单个规则文件最大 %d MiB", ErrTooLarge, MaxSingleFileSize>>20)
		}
		if isSidecarPath(opt.Name) {
			return []uploadEntry{{name: opt.Name, skip: "来源 sidecar 不能单独上传，随规则一起上传"}}, nil
		}
		if !isRuleName(opt.Name) {
			return nil, errors.New("不支持的文件类型：请上传 .yaml / .yml / .txt / .rule / .zip / .tar.gz")
		}
		if len(data) == 0 {
			return nil, errors.New("文件是空的")
		}
		return []uploadEntry{{name: opt.Name, data: data}}, nil
	}
}

func hasGzipMagic(data []byte) bool {
	return len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b
}

func hasZipMagic(data []byte) bool {
	return len(data) >= 4 && (string(data[:4]) == "PK\x03\x04" || string(data[:4]) == "PK\x05\x06")
}

// unzip walks a zip archive. Beyond the entry count and the decompressed
// total the upload is refused outright — the operator asked for one
// package, not a truncation of it. Non-rule entries and nested archives are
// skipped with a reason; a path that would escape the library is refused
// outright.
func unzip(data []byte) ([]uploadEntry, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("不是合法的 zip：%v", err)
	}
	if len(reader.File) > maxUploadEntries {
		return nil, fmt.Errorf("压缩包含 %d 个条目，最多接受 %d 个", len(reader.File), maxUploadEntries)
	}
	var total int64
	var entries []uploadEntry
	for _, f := range reader.File {
		if f.Mode().IsDir() {
			continue
		}
		if total+int64(f.UncompressedSize64) > MaxDecompressedSize {
			return nil, fmt.Errorf("%w：解压后最大 %d MiB", ErrTooLarge, MaxDecompressedSize>>20)
		}
		if err := checkEntryPath(f.Name); err != nil {
			return nil, err
		}
		if isArchiveName(f.Name) {
			entries = append(entries, uploadEntry{name: f.Name, skip: "跳过嵌套压缩包，请单独上传"})
			continue
		}
		if !isRuleName(f.Name) && !isSidecarPath(f.Name) {
			entries = append(entries, uploadEntry{name: f.Name, skip: "跳过非规则文件"})
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("读取 %s：%v", f.Name, err)
		}
		total += int64(len(body))
		entries = append(entries, uploadEntry{name: f.Name, data: body})
	}
	return entries, nil
}

func untargz(data []byte) ([]uploadEntry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("不是合法的 gzip：%v", err)
	}
	defer gz.Close()
	tarReader := tar.NewReader(io.LimitReader(gz, MaxDecompressedSize))
	var entries []uploadEntry
	for {
		hdr, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			// A truncated decompression also surfaces here; the limit
			// reader makes an oversized archive indistinguishable from a
			// broken one, and both are refused with a reason.
			return nil, fmt.Errorf("不是合法的 tar.gz（或超过解压上限 %d MiB）：%v", MaxDecompressedSize>>20, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if err := checkEntryPath(hdr.Name); err != nil {
			return nil, err
		}
		if isArchiveName(hdr.Name) {
			entries = append(entries, uploadEntry{name: hdr.Name, skip: "跳过嵌套压缩包，请单独上传"})
			continue
		}
		if !isRuleName(hdr.Name) && !isSidecarPath(hdr.Name) {
			entries = append(entries, uploadEntry{name: hdr.Name, skip: "跳过非规则文件"})
			continue
		}
		body, err := io.ReadAll(tarReader)
		if err != nil {
			return nil, fmt.Errorf("读取 %s：%v", hdr.Name, err)
		}
		entries = append(entries, uploadEntry{name: hdr.Name, data: body})
		if len(entries) > maxUploadEntries {
			return nil, fmt.Errorf("压缩包含超过 %d 个条目", maxUploadEntries)
		}
	}
	return entries, nil
}

// checkEntryPath refuses anything that would not stay inside the library:
// a parent walk, an absolute path, a backslash, a dotfile.
func checkEntryPath(name string) error {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") ||
		strings.Contains(name, "\x00") {
		return fmt.Errorf("压缩包内有非法路径：%q", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." || (strings.HasPrefix(segment, ".") && segment != ".") {
			return fmt.Errorf("压缩包内有非法路径：%q", name)
		}
	}
	return nil
}

func isArchiveName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".zip") || strings.HasSuffix(lower, ".tar") ||
		strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") ||
		strings.HasSuffix(lower, ".gz")
}
