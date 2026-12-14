// Package rules owns the instance's rule library (docs/rules.md): the files
// under <data>/rules that the node watches, the node's report of what it runs
// next to them, and the merged list the console shows. The library has twelve
// kinds, one top-level directory each; an instance rule covers
// the built-in one with the same identity, and whether a rule is in effect is
// the node's word, read from its report and never assumed here.
package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Origins of a row: what the node started with, an operator's instance file,
// or an entry the executioner generated under <kind>/gen/.
const (
	OriginBuiltin   = "builtin"
	OriginInstance  = "instance"
	OriginGenerated = "generated"
)

// DirName is the library's directory under the data directory. The scan node
// is told the same path and reads it when it starts.
const DirName = "rules"

// NodeDir is where the node writes back (docs/rules.md). The console reads it
// and never writes it.
const NodeDir = ".node"

// sidecarSuffix names the source sidecar of a generated rule. It is not a
// rule: the list, counts and content endpoints never treat it as one.
const sidecarSuffix = ".json"

// The files the node writes into NodeDir. The fingerprint and POC lists keep
// their two-layer shape; every other kind reports one names-and-counts
// manifest, named builtin-<kind>.json.
const (
	builtinFingersHTTP   = "builtin-fingers-http.json"
	builtinFingersSocket = "builtin-fingers-socket.json"
	builtinPOCs          = "builtin-pocs.yaml"
	nodeState            = "state.json"
)

// provenanceFile is the shell's own record of promotions, kept next to the
// rules so a generated entry's source block survives the move.
const provenanceFile = ".provenance.json"

var (
	ErrNotFound       = errors.New("规则不存在")
	ErrRevision       = errors.New("这条规则已被别处修改，请刷新后重试")
	ErrNotConfigured  = errors.New("规则库未配置")
	ErrBuiltinContent = errors.New("该种类的内置内容只列名字与条数，没有正文")
	ErrUnknownDir     = errors.New("未识别的种类目录")
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Rule is one row of the console's list.
type Rule struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
	// Path is the instance file, relative to the library directory.
	Path   string `json:"path,omitempty"`
	Origin string `json:"origin"`
	// Source is the node's word about who wrote the file: operator or
	// generated. It is empty when the node has not reported the file.
	Source string `json:"source,omitempty"`
	// GeneratedBy is the executioner's provenance block, passed through from
	// the node's state file; after a promotion it is kept as history.
	GeneratedBy *GeneratedBy `json:"generated_by,omitempty"`
	// Promoted marks a file that used to live under <kind>/gen/.
	Promoted bool `json:"promoted,omitempty"`
	// Covers is true when an instance rule takes the place of a built-in one
	// with the same identity.
	Covers bool `json:"covers_builtin,omitempty"`
	// Fingers are the fingerprints a POC names in its finger field.
	Fingers []string `json:"fingers,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	// CVEs are the templates' info.classification.cve-id values, normalized
	// (upper case, comma-split, deduplicated). Fingerprints have none. The
	// list and content readers carry them, and the console shows them in the
	// rule detail.
	CVEs     []string `json:"cves,omitempty"`
	Severity string   `json:"severity,omitempty"`
	Protocol string   `json:"protocol,omitempty"`
	// Lines is the entry count: for dictionaries and rule files, the number
	// of non-empty lines; for mapping kinds, one per key; for a built-in
	// manifest item, the count the node reported.
	Lines int `json:"lines,omitempty"`
	// NodeKind is the raw kind value from the node's state file, passed
	// through as written (older bricks write poc/finger).
	NodeKind string `json:"node_kind,omitempty"`
	// State and Reason are the node's report for an instance file; empty
	// until the node reports.
	State    string `json:"state,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Revision string `json:"revision,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// GeneratedBy is the source block of an executioner's entry.
type GeneratedBy struct {
	Project string `json:"project,omitempty"`
	Intent  string `json:"intent,omitempty"`
	Run     string `json:"run,omitempty"`
	Node    string `json:"node,omitempty"`
	At      string `json:"at,omitempty"`
}

// Promotion is the answer to an explicit promote action.
type Promotion struct {
	From        string       `json:"from"`
	To          string       `json:"to"`
	GeneratedBy *GeneratedBy `json:"generated_by,omitempty"`
}

// Meta is the list response's per-library context: which kinds' built-ins
// came from the library's embedded fallback, and the built-in counts the node
// reported. A kind absent from Builtin has no manifest and is shown as "not
// reported", never as zero.
type Meta struct {
	FallbackKinds []string       `json:"fallback_kinds"`
	Builtin       map[string]int `json:"builtin"`
}

// ListOptions filters and pages the list. Query matches name, id, path and
// tags, case-insensitively.
type ListOptions struct {
	Kind   string
	Origin string
	Query  string
	Offset int
	Limit  int
}

// NodeFile is one record of the node's state file. The fields after State are
// the contract's additions; older bricks simply leave them empty.
type NodeFile struct {
	Path        string       `json:"path"`
	Kind        string       `json:"kind"`
	Source      string       `json:"source,omitempty"`
	State       string       `json:"state"`
	Reason      string       `json:"reason,omitempty"`
	GeneratedBy *GeneratedBy `json:"generated_by,omitempty"`
	Lines       int          `json:"lines,omitempty"`
	Parsed      int          `json:"parsed,omitempty"`
	Compiled    int          `json:"compiled,omitempty"`
}

// nodeReport is the parsed state file: the per-file records plus the
// library-wide fallback list.
type nodeReport struct {
	Files         map[string]NodeFile
	FallbackKinds []string
}

// ImportResult reports what one import did. Skipped entries carry a reason:
// silently dropping a file is how a rule library rots.
type ImportResult struct {
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Paths    []string `json:"paths,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

// ContentRef names the rule to read: an instance file by path, a built-in by
// kind and name (a fingerprint's name, a POC's id).
type ContentRef struct {
	Kind   string
	Origin string
	Path   string
	Name   string
}

type pocDoc struct {
	ID      string   `yaml:"id"`
	Fingers []string `yaml:"finger"`
	// File is the proton template's file requests. The proton parser refuses
	// a template without one, so the shell validates the same shape.
	File []any `yaml:"file"`
	Info struct {
		Name           string `yaml:"name"`
		Severity       string `yaml:"severity"`
		Tags           any    `yaml:"tags"`
		Classification struct {
			// CVEID is nuclei's info.classification.cve-id. It is written as
			// one string, a comma-separated string, or a list, so it decodes
			// as any and is normalized by normalizeCVEs.
			CVEID any `yaml:"cve-id"`
		} `yaml:"classification"`
	} `yaml:"info"`
}

type fingerDoc struct {
	Name     string    `yaml:"name"`
	Protocol string    `yaml:"protocol"`
	Tags     []string  `yaml:"tag"`
	Rule     yaml.Node `yaml:"rule"`
}

// Store is the rule library of one instance: its directory, the node's report
// next to it, and the parsed rows in between.
//
// The list is read on every console open and merges thousands of built-in
// rows with the instance's files, so it is parsed once per directory state
// and rebuilt only when a file's name, size or modification time changed.
type Store struct {
	Dir string

	mu           sync.Mutex
	sig          string
	builtin      []Rule
	instance     []Rule
	states       map[string]NodeFile
	fallback     []string
	builtinHave  map[string]bool
	builtinCount map[string]int
	builtinIdent map[string]map[string]bool
	promotions   map[string]promotionRecord
	// onChange runs after a write that changed the library; the node sync
	// registers it to push the new snapshot. It is called outside the lock.
	onChange func()
	// tombMu serialises the control plane's deleted-generated-path list,
	// stored outside the mirrored directory.
	tombMu sync.Mutex
	// provMu covers the whole .provenance.json read-modify-write: two
	// concurrent promotions must append, not each overwrite the other.
	provMu sync.Mutex
}

func New(dir string) *Store { return &Store{Dir: dir} }

// SetOnChange registers the callback every successful library write runs
// after it invalidates the cached signature. A nil callback is a no-op.
func (s *Store) SetOnChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// changed runs the write callback outside the store lock, so the callback is
// free to read the directory (the sync snapshot does).
func (s *Store) changed() {
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// List returns one page of the merged library and how many rows the filter
// keeps before paging.
func (s *Store) List(opt ListOptions) ([]Rule, int, error) {
	if err := s.refresh(); err != nil {
		return nil, 0, err
	}
	s.mu.Lock()
	rows := s.merge()
	s.mu.Unlock()

	needle := strings.ToLower(strings.TrimSpace(opt.Query))
	matched := make([]Rule, 0, len(rows))
	for _, row := range rows {
		if opt.Kind != "" && row.Kind != opt.Kind {
			continue
		}
		if opt.Origin != "" && row.Origin != opt.Origin {
			continue
		}
		if needle != "" && !matches(row, needle) {
			continue
		}
		matched = append(matched, row)
	}
	if opt.Offset < 0 {
		opt.Offset = 0
	}
	if opt.Offset > len(matched) {
		opt.Offset = len(matched)
	}
	page := matched[opt.Offset:]
	if opt.Limit > 0 && len(page) > opt.Limit {
		page = page[:opt.Limit]
	}
	return append([]Rule(nil), page...), len(matched), nil
}

// Meta returns the library-wide context for the list response.
func (s *Store) Meta() (Meta, error) {
	if err := s.refresh(); err != nil {
		return Meta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta := Meta{FallbackKinds: append([]string{}, s.fallback...), Builtin: map[string]int{}}
	for kind, present := range s.builtinHave {
		if present {
			meta.Builtin[kind] = s.builtinCount[kind]
		}
	}
	return meta, nil
}

// Content returns the rule's text. A built-in fingerprint is rendered as the
// YAML list the node would load, so "save as instance rule" round-trips. The
// other kinds only report names and counts, so their built-in text is 404
// with a reason instead of an empty page.
func (s *Store) Content(ref ContentRef) (string, error) {
	if err := s.refresh(); err != nil {
		return "", err
	}
	switch ref.Origin {
	case OriginInstance, OriginGenerated:
		path, err := CleanPath(ref.Path)
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(path)))
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNotFound
		}
		return string(data), err
	case OriginBuiltin:
		return s.builtinContent(ref)
	}
	return "", ErrNotFound
}

// Put writes an instance file. expectRevision is the revision the caller
// read; it must be the file's current revision, and empty for a new file.
// The file is replaced whole and its modification time moves forward, so the
// node never sees a partial write and never misses a same-size rewrite.
func (s *Store) Put(path, content, expectRevision string) ([]Rule, error) {
	if s.Dir == "" {
		return nil, ErrNotConfigured
	}
	path, err := CleanPath(path)
	if err != nil {
		return nil, err
	}
	if err := perCallPath(path); err != nil {
		return nil, err
	}
	if err := protonWritePath(path); err != nil {
		return nil, err
	}
	if int64(len(content)) > MaxSingleFileSize {
		return nil, fmt.Errorf("%w：单个规则文件最大 %d MiB", ErrTooLarge, MaxSingleFileSize>>20)
	}
	rows, err := parseInstance(path, []byte(content))
	if err != nil {
		return nil, err
	}
	if err := s.refresh(); err != nil {
		return nil, err
	}
	full := filepath.Join(s.Dir, filepath.FromSlash(path))
	current, exists, err := revisionOf(full)
	if err != nil {
		return nil, err
	}
	switch {
	case exists && expectRevision != current:
		return nil, ErrRevision
	case !exists && expectRevision != "":
		return nil, ErrNotFound
	}
	var prev time.Time
	if info, err := os.Stat(full); err == nil {
		prev = info.ModTime()
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(full, []byte(content)); err != nil {
		return nil, err
	}
	moveForward(full, prev)
	if err := s.clearTombstone(path); err != nil {
		return nil, fmt.Errorf("规则已写入，但清理删除墓碑失败：%w", err)
	}
	s.invalidate()
	s.changed()
	// The write answers with its rows, so they say what they took the place
	// of, the same way the merged list does.
	s.mu.Lock()
	for i := range rows {
		rows[i].Covers = s.coversRow(rows[i])
	}
	s.mu.Unlock()
	return rows, nil
}

// Delete removes an instance file. The revision must be the file's current
// one, so a console working from a stale list cannot delete a rewritten rule.
func (s *Store) Delete(path, expectRevision string) error {
	if s.Dir == "" {
		return ErrNotConfigured
	}
	path, err := CleanPath(path)
	if err != nil {
		return err
	}
	full := filepath.Join(s.Dir, filepath.FromSlash(path))
	current, exists, err := revisionOf(full)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	if expectRevision == "" || expectRevision != current {
		return ErrRevision
	}
	if err := os.Remove(full); err != nil {
		return err
	}
	// The source sidecar belongs to the rule; deleting one deletes the other.
	_ = os.Remove(full + sidecarSuffix)
	if err := s.recordTombstone(path); err != nil {
		return fmt.Errorf("规则已删除，但记录删除墓碑失败：%w", err)
	}
	s.invalidate()
	s.changed()
	return nil
}

// Promote moves an executioner's entry out of <kind>/gen/ into the operator's
// layout. The revision is the ordinary stale-console guard, the target must
// not already hold different bytes, and the source block stays in the list as
// history.
func (s *Store) Promote(path, expectRevision string) (Promotion, error) {
	if s.Dir == "" {
		return Promotion{}, ErrNotConfigured
	}
	path, err := CleanPath(path)
	if err != nil {
		return Promotion{}, err
	}
	if err := perCallPath(path); err != nil {
		return Promotion{}, err
	}
	if err := protonWritePath(path); err != nil {
		return Promotion{}, err
	}
	if !generatedPath(path) {
		return Promotion{}, errors.New("只有 <种类>/gen/ 下的条目可以转正")
	}
	if err := s.refresh(); err != nil {
		return Promotion{}, err
	}
	full := filepath.Join(s.Dir, filepath.FromSlash(path))
	current, exists, err := revisionOf(full)
	if err != nil {
		return Promotion{}, err
	}
	if !exists {
		return Promotion{}, ErrNotFound
	}
	if expectRevision == "" || expectRevision != current {
		return Promotion{}, ErrRevision
	}
	spec, _ := kindSpecOf(path)
	base := filepath.Base(path)
	target := spec.ID + "/" + base
	if spec.ID == KindFingers {
		target = "fingers/custom/" + base
	}
	if spec.ID == KindProton {
		target = "proton/" + protonRouteOf(path) + "/" + base
	}
	s.mu.Lock()
	state, reported := s.states[path]
	s.mu.Unlock()
	var generatedBy *GeneratedBy
	if reported {
		generatedBy = state.GeneratedBy
	}
	if generatedBy == nil {
		// The brick copies the sidecar into the state; a promotion before the
		// next report still keeps the history by reading it here.
		if data, readErr := os.ReadFile(full + sidecarSuffix); readErr == nil {
			var source GeneratedBy
			if json.Unmarshal(data, &source) == nil {
				generatedBy = &source
			}
		}
	}
	targetFull := filepath.Join(s.Dir, filepath.FromSlash(target))
	stored, err := os.ReadFile(targetFull)
	switch {
	case err == nil:
		currentBytes, readErr := os.ReadFile(full)
		if readErr != nil {
			return Promotion{}, readErr
		}
		if normalizedRevision(stored) != normalizedRevision(currentBytes) {
			return Promotion{}, fmt.Errorf("%w：转正目标 %s 已有内容不同的规则", ErrRevision, target)
		}
		if err := os.Remove(full); err != nil {
			return Promotion{}, err
		}
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(targetFull), 0o755); err != nil {
			return Promotion{}, err
		}
		if err := os.Rename(full, targetFull); err != nil {
			return Promotion{}, err
		}
	default:
		return Promotion{}, err
	}
	if err := s.recordPromotion(path, target, generatedBy); err != nil {
		return Promotion{From: path, To: target, GeneratedBy: generatedBy},
			fmt.Errorf("已移动到 %s，但来源记录写入失败：%w", target, err)
	}
	// The provenance now lives in .provenance.json; the sidecar stays behind
	// instead of following the rule into the operator layout.
	_ = os.Remove(full + sidecarSuffix)
	if err := s.recordTombstone(path); err != nil {
		return Promotion{From: path, To: target, GeneratedBy: generatedBy},
			fmt.Errorf("已移动到 %s，但记录删除墓碑失败：%w", target, err)
	}
	s.invalidate()
	s.changed()
	return Promotion{From: path, To: target, GeneratedBy: generatedBy}, nil
}

// Import copies rule files into the library. A path whose first directory
// names a kind keeps its layout; a bare file is placed by the given kind, or
// by the legacy content detection when no kind was named.
func (s *Store) Import(src, kind string) (ImportResult, error) {
	var res ImportResult
	if s.Dir == "" {
		return res, ErrNotConfigured
	}
	info, err := os.Stat(src)
	if err != nil {
		// A named per-call kind is refused even when the path is missing: the
		// operator's explicit kind is the reason, not the file's existence.
		if spec, ok := KindByID(strings.TrimSpace(kind)); ok && spec.PerCall {
			return res, perCallError(spec)
		}
		return res, err
	}
	if !info.IsDir() {
		// A single named file is one direct write: a per-call kind is refused
		// whole. A directory is a container and follows the per-entry policy.
		if spec, ok := KindByID(strings.TrimSpace(kind)); ok && spec.PerCall {
			return res, perCallError(spec)
		}
		s.importOne(src, "", kind, &res)
		if res.Imported > 0 {
			s.changed()
		}
		return res, nil
	}
	// A directory whose own name is a per-call kind is a container of per-call
	// files: every entry is skipped by name, not refused as one write.
	sourcePerCall := ""
	if spec, ok := KindByID(filepath.Base(filepath.Clean(src))); ok && spec.PerCall {
		sourcePerCall = perCallError(spec).Error()
	}
	err = filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		if !isRuleName(entry.Name()) && !isSidecarPath(entry.Name()) {
			return nil
		}
		rel, relErr := filepath.Rel(src, path)
		if relErr != nil {
			return nil
		}
		if sourcePerCall != "" {
			res.skip(path, sourcePerCall)
			return nil
		}
		s.importOne(path, filepath.ToSlash(rel), kind, &res)
		return nil
	})
	if err == nil && res.Imported > 0 {
		s.changed()
	}
	return res, err
}

// Status returns the node's state file as it was written, and whether the
// node reported at all. A node that is down or predates the brick leaves no
// file, and the console says so instead of showing a guess.
func (s *Store) Status() (map[string]any, bool, error) {
	if s.Dir == "" {
		return nil, false, ErrNotConfigured
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, NodeDir, nodeState))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, false, fmt.Errorf("节点状态文件无法解析：%w", err)
	}
	return state, true, nil
}

func (s *Store) importOne(src, rel, kind string, res *ImportResult) {
	if isSidecarPath(rel) || (rel == "" && isSidecarPath(filepath.Base(src))) {
		s.importSidecar(src, rel, kind, res)
		return
	}
	data, err := os.ReadFile(src)
	if err != nil {
		res.skip(src, err.Error())
		return
	}
	if int64(len(data)) > MaxSingleFileSize {
		res.skip(src, fmt.Sprintf("%v：单个规则文件最大 %d MiB", ErrTooLarge, MaxSingleFileSize>>20))
		return
	}
	dest, err := importTarget(rel, filepath.Base(src), data, kind)
	if err != nil {
		res.skip(src, err.Error())
		return
	}
	s.writeImported(src, dest, data, res)
}

// importSidecar brings a generated rule's source sidecar along with the rule.
// The base rule is read to learn where the rule lands (its id for a POC, its
// category for a fingerprint); a sidecar without its rule is skipped by name.
func (s *Store) importSidecar(src, rel, kind string, res *ImportResult) {
	baseSrc := strings.TrimSuffix(src, sidecarSuffix)
	baseData, err := os.ReadFile(baseSrc)
	if err != nil {
		res.skip(src, "来源 sidecar 找不到对应的规则文件")
		return
	}
	if int64(len(baseData)) > MaxSingleFileSize {
		res.skip(src, fmt.Sprintf("%v：单个规则文件最大 %d MiB", ErrTooLarge, MaxSingleFileSize>>20))
		return
	}
	baseRel := strings.TrimSuffix(rel, sidecarSuffix)
	dest, err := importTarget(baseRel, filepath.Base(baseSrc), baseData, kind)
	if err != nil {
		res.skip(src, err.Error())
		return
	}
	data, err := os.ReadFile(src)
	if err != nil {
		res.skip(src, err.Error())
		return
	}
	s.writeImported(src, dest+sidecarSuffix, data, res)
}

// writeImported lands one imported file whole, moving its modification time
// forward so the node's size-plus-time signature sees a same-size replacement.
func (s *Store) writeImported(src, dest string, data []byte, res *ImportResult) {
	// The layout-preserving import branch skips DerivePath's structural check,
	// so the write runs the same parse Put runs. A source sidecar is not a rule.
	if !isSidecarPath(dest) {
		if err := protonWritePath(dest); err != nil {
			res.skip(src, err.Error())
			return
		}
		if _, err := parseInstance(dest, data); err != nil {
			res.skip(src, err.Error())
			return
		}
	}
	if err := s.refresh(); err != nil {
		res.skip(src, err.Error())
		return
	}
	full := filepath.Join(s.Dir, filepath.FromSlash(dest))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		res.skip(src, err.Error())
		return
	}
	var prev time.Time
	if info, err := os.Stat(full); err == nil {
		prev = info.ModTime()
	}
	if err := writeFileAtomic(full, data); err != nil {
		res.skip(src, err.Error())
		return
	}
	moveForward(full, prev)
	res.Imported++
	res.Paths = append(res.Paths, dest)
}

// isSidecarPath reports whether a path is the source sidecar of a rule (the
// file name ends in .json and the part before it is a rule file).
func isSidecarPath(path string) bool {
	base := strings.TrimSuffix(path, sidecarSuffix)
	return base != path && isRuleName(filepath.Base(base))
}

func (res *ImportResult) skip(src, reason string) {
	res.Skipped++
	res.Errors = append(res.Errors, filepath.Base(src)+"："+reason)
}

// importTarget says where an imported file belongs. A path that is already a
// valid instance layout keeps it; anything else is recognized by content, so
// a rules-repository checkout (fingers/http/<category>/, neutron/) imports
// the way it always did. A bare file first leans on the kind the operator
// named. Only a file that is neither a kind layout nor a recognizable rule is
// skipped, and the reason names the directory.
func importTarget(rel, base string, data []byte, kind string) (string, error) {
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "./")
	if kind != "" && pathDir(rel) == "" {
		return DerivePath(kind, string(data), "", fileStem(base))
	}
	if rel != "" {
		if err := perCallPath(rel); err != nil {
			return "", err
		}
		if err := protonWritePath(rel); err != nil {
			return "", err
		}
		if dest, err := CleanPath(rel); err == nil {
			return dest, nil
		}
	}
	dest, err := classify(base, data, importCategory(rel))
	if err == nil {
		return dest, nil
	}
	if dir := pathDir(rel); dir != "" {
		return "", fmt.Errorf("%w：%s（内容也不是可识别的指纹或 POC）", ErrUnknownDir, strings.SplitN(dir, "/", 2)[0])
	}
	return "", err
}

// importCategory is the fingerprint category of a source path: the directory
// just above the file, after dropping a leading fingers/ and the rules
// repository's protocol level (fingers/http/<category>/).
func importCategory(rel string) string {
	dir := pathDir(rel)
	if dir == "" {
		return ""
	}
	dir = strings.TrimPrefix(dir, KindFingers+"/")
	parts := strings.Split(dir, "/")
	category := strings.TrimSpace(parts[len(parts)-1])
	if category == "." {
		return ""
	}
	return category
}

// classify says where an imported file belongs when no kind was named.
func classify(name string, data []byte, category string) (string, error) {
	if docs, err := parseTemplateDocs(data); err == nil {
		if row, err := pocRow(Rule{Kind: KindPOCs}, docs[0]); err == nil && row.ID != "" {
			return CleanPath("pocs/" + row.ID + ".yaml")
		}
	}
	fingers, err := parseFingers(data)
	if err != nil || len(fingers) == 0 {
		return "", errors.New("既不是带 id 的 POC，也不是指纹列表")
	}
	for _, finger := range fingers {
		if finger.Name == "" || finger.Rule.Kind == 0 {
			return "", errors.New("既不是带 id 的 POC，也不是指纹列表")
		}
	}
	if category = strings.TrimSpace(category); category == "" {
		category = "custom"
	}
	return CleanPath("fingers/" + filepath.ToSlash(category) + "/" + filepath.Base(name))
}

func pathDir(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

// refresh rebuilds the parsed rows when a file under the directory changed.
func (s *Store) refresh() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Dir == "" {
		return ErrNotConfigured
	}
	sig, err := signature(s.Dir)
	if err != nil {
		return err
	}
	if sig == s.sig {
		return nil
	}
	builtin, have, counts, err := readBuiltins(filepath.Join(s.Dir, NodeDir))
	if err != nil {
		return err
	}
	report, err := readNodeState(filepath.Join(s.Dir, NodeDir, nodeState))
	if err != nil {
		return err
	}
	instance, err := readInstance(s.Dir)
	if err != nil {
		return err
	}
	promotions, err := readPromotions(filepath.Join(s.Dir, provenanceFile))
	if err != nil {
		return err
	}
	s.sig, s.builtin, s.instance, s.states = sig, builtin, instance, report.Files
	s.fallback, s.builtinHave, s.builtinCount, s.promotions = report.FallbackKinds, have, counts, promotions
	s.builtinIdent = map[string]map[string]bool{}
	for _, row := range builtin {
		if !kindCoversBuiltins(row.Kind) {
			continue
		}
		if s.builtinIdent[row.Kind] == nil {
			s.builtinIdent[row.Kind] = map[string]bool{}
		}
		if identity := identityOf(row); identity != "" {
			s.builtinIdent[row.Kind][identity] = true
		}
	}
	return nil
}

func (s *Store) invalidate() {
	s.mu.Lock()
	s.sig = ""
	s.mu.Unlock()
}

// coversRow is true when an instance row takes a built-in row's place.
func (s *Store) coversRow(row Rule) bool {
	if !kindCoversBuiltins(row.Kind) {
		return false
	}
	identity := identityOf(row)
	return identity != "" && s.builtinIdent[row.Kind][identity]
}

// merge joins the layers for the console. An instance rule covers the
// built-in one with the same identity. A state record for a file that is gone
// is still a row, so the operator sees what the node last said about it.
func (s *Store) merge() []Rule {
	rows := make([]Rule, 0, len(s.instance)+len(s.builtin)+len(s.states))
	covered := map[string]map[string]bool{}
	listed := make(map[string]bool, len(s.instance))
	for _, row := range s.instance {
		listed[row.Path] = true
		row = s.applyReport(row)
		if s.coversRow(row) {
			row.Covers = true
			if covered[row.Kind] == nil {
				covered[row.Kind] = map[string]bool{}
			}
			covered[row.Kind][identityOf(row)] = true
		}
		if record, ok := s.promotions[row.Path]; ok {
			row.Promoted = true
			if row.GeneratedBy == nil {
				row.GeneratedBy = record.GeneratedBy
			}
		}
		rows = append(rows, row)
	}
	for path := range s.states {
		if listed[path] {
			continue
		}
		spec, ok := kindSpecOf(path)
		if !ok {
			continue
		}
		row := Rule{Kind: spec.ID, Name: filepath.Base(path), Path: path, Origin: originOf(path)}
		row = s.applyReport(row)
		if record, ok := s.promotions[path]; ok {
			row.Promoted = true
			if row.GeneratedBy == nil {
				row.GeneratedBy = record.GeneratedBy
			}
		}
		rows = append(rows, row)
	}
	for _, row := range s.builtin {
		if kind := row.Kind; covered[kind][identityOf(row)] && kindCoversBuiltins(kind) {
			continue
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
	})
	return rows
}

// applyReport copies the node's word about an instance file onto its row.
func (s *Store) applyReport(row Rule) Rule {
	state, ok := s.states[row.Path]
	if !ok {
		return row
	}
	row.State, row.Reason, row.NodeKind = state.State, state.Reason, state.Kind
	if state.Source != "" {
		row.Source = state.Source
	}
	if state.GeneratedBy != nil {
		row.GeneratedBy = state.GeneratedBy
	}
	if state.Lines > 0 {
		row.Lines = state.Lines
	}
	return row
}

func (s *Store) builtinContent(ref ContentRef) (string, error) {
	if ref.Kind != "" && ref.Kind != KindFingers && ref.Kind != KindPOCs {
		if _, ok := KindByID(ref.Kind); ok {
			return "", ErrBuiltinContent
		}
	}
	node := filepath.Join(s.Dir, NodeDir)
	if ref.Kind == KindPOCs {
		data, err := os.ReadFile(filepath.Join(node, builtinPOCs))
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNotFound
		}
		if err != nil {
			return "", err
		}
		var document yaml.Node
		if err := yaml.Unmarshal(data, &document); err != nil {
			return "", fmt.Errorf("解析 %s: %w", builtinPOCs, err)
		}
		for _, item := range templateNodes(&document) {
			var doc pocDoc
			if err := item.Decode(&doc); err != nil {
				continue
			}
			if doc.ID == ref.Name {
				out, err := yaml.Marshal(item)
				return string(out), err
			}
		}
		return "", ErrNotFound
	}
	for _, name := range []string{builtinFingersHTTP, builtinFingersSocket} {
		data, err := os.ReadFile(filepath.Join(node, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		var fingers []map[string]any
		if len(data) == 0 || json.Unmarshal(data, &fingers) != nil {
			continue
		}
		for _, finger := range fingers {
			if finger["name"] == ref.Name {
				// The SDK's JSON spells the embedded attributes as a field
				// name. An empty one is noise to the operator and to the node
				// that reads a saved copy back.
				if empty, ok := finger["Attributes"].(map[string]any); ok && len(empty) == 0 {
					delete(finger, "Attributes")
				}
				out, err := yaml.Marshal([]any{finger})
				return string(out), err
			}
		}
	}
	return "", ErrNotFound
}

// templateNodes lists the top-level items of a template list, or the single
// mapping itself.
func templateNodes(document *yaml.Node) []*yaml.Node {
	if len(document.Content) == 0 {
		return nil
	}
	root := document.Content[0]
	if root.Kind == yaml.SequenceNode {
		return root.Content
	}
	return []*yaml.Node{root}
}

// CleanPath validates an instance file's path: local, under one of the twelve
// kind directories, with that kind's extension and a name every platform
// accepts. Fingerprints keep their category level; every kind may put an
// executioner's entry under <kind>/gen/.
func CleanPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsLocal(filepath.FromSlash(path)) {
		return "", errors.New("路径无效：必须是规则目录内的相对路径")
	}
	slash := filepath.ToSlash(filepath.FromSlash(path))
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	if slash != cleaned {
		return "", errors.New("路径里有冗余的分隔符或 . 段")
	}
	path = cleaned
	spec, ok := kindSpecOf(path)
	if !ok {
		return "", errors.New("路径必须以规则种类目录开头：" + strings.Join(kindIDs(), "、"))
	}
	parts := strings.Split(path, "/")
	if !instanceLayout(path, spec) {
		if spec.ID == KindFingers {
			return "", errors.New("指纹文件放在 fingers/<分类>/ 或 fingers/gen/ 目录下")
		}
		if spec.ID == KindProton {
			return "", protonRouteError()
		}
		return "", errors.New("规则文件直接放在 <种类>/ 目录下，执行者生成的放 <种类>/gen/")
	}
	if !spec.acceptsExtension(path) {
		return "", fmt.Errorf("该种类的扩展名必须是 %s", strings.Join(spec.Extensions, " / "))
	}
	for _, segment := range parts {
		if strings.HasPrefix(segment, ".") || strings.ContainsAny(segment, `<>:"|?*`) || strings.TrimSpace(segment) != segment {
			return "", errors.New("路径里有不能用的名称：" + segment)
		}
	}
	return path, nil
}

// instanceLayout is the one path layout the library lists and the console
// operations accept: <kind>/<file>, or <kind>/gen/ at any depth (the brick's
// generated area). Fingers keep their category layer. A path that does not
// match is skipped by the list and refused by content/delete/promote alike.
func instanceLayout(path string, spec KindSpec) bool {
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return false
	}
	if spec.ID == KindFingers {
		if len(parts) == 3 && parts[1] != "gen" {
			return true
		}
		return len(parts) >= 3 && parts[1] == "gen"
	}
	if spec.ID == KindProton {
		// The legacy flat proton/<file> and proton/gen/... stay readable so
		// an old file can be inspected and deleted; writes refuse them.
		if len(parts) == 2 || parts[1] == "gen" {
			return true
		}
		if !protonRouteValid(parts[1]) {
			return false
		}
		return len(parts) == 3 || (len(parts) >= 4 && parts[2] == "gen")
	}
	return len(parts) == 2 || (len(parts) >= 3 && parts[1] == "gen")
}

// kindIDs is the folder list for refusal messages.
func kindIDs() []string {
	ids := make([]string, 0, len(kindSpecs))
	for _, spec := range kindSpecs {
		ids = append(ids, spec.ID)
	}
	return ids
}

func parseFingers(data []byte) ([]fingerDoc, error) {
	var fingers []fingerDoc
	if err := yaml.Unmarshal(data, &fingers); err != nil {
		return nil, fmt.Errorf("不是合法的指纹列表：%v", err)
	}
	return fingers, nil
}

// readInstance lists the instance files of every kind. A file that does not
// parse is still a row, named by its file, so a hand-edited rule never
// disappears.
func readInstance(dir string) ([]Rule, error) {
	var rows []Rule
	for _, spec := range kindSpecs {
		root := filepath.Join(dir, spec.ID)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil:
				return err
			case entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !spec.acceptsExtension(entry.Name()):
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !instanceLayout(rel, spec) {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				// One unreadable file (permission, broken symlink) is one row
				// the console can report, not a failed library.
				rows = append(rows, Rule{Kind: spec.ID, Name: filepath.Base(rel), Path: rel,
					Origin: originOf(rel), State: "failed", Reason: "读取失败：" + err.Error()})
				return nil
			}
			parsed, err := parseInstance(rel, data)
			if err != nil {
				parsed = []Rule{{Kind: spec.ID, Name: filepath.Base(rel), Path: rel, Origin: originOf(rel),
					Size: int64(len(data)), Revision: revision(data)}}
			}
			rows = append(rows, parsed...)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// builtinItem is one entry of a names-and-counts manifest.
type builtinItem struct {
	Name  string `json:"name"`
	ID    string `json:"id,omitempty"`
	Lines int    `json:"lines"`
}

// readBuiltins lists the rules the node started with, from the copies it
// wrote next to the instance files. It also says which kinds reported a
// manifest at all and how many entries each holds: a missing manifest is
// "not reported", not zero.
func readBuiltins(dir string) ([]Rule, map[string]bool, map[string]int, error) {
	var rows []Rule
	have := map[string]bool{}
	counts := map[string]int{}
	for _, name := range []string{builtinFingersHTTP, builtinFingersSocket} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		have[KindFingers] = true
		var fingers []struct {
			Name     string   `json:"name"`
			Protocol string   `json:"protocol"`
			Tags     []string `json:"tag"`
		}
		if err := json.Unmarshal(data, &fingers); err != nil {
			return nil, nil, nil, fmt.Errorf("解析 %s: %w", name, err)
		}
		for _, finger := range fingers {
			rows = append(rows, Rule{Kind: KindFingers, Name: finger.Name, Protocol: finger.Protocol, Tags: finger.Tags, Origin: OriginBuiltin})
			counts[KindFingers]++
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, builtinPOCs))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, nil, nil, err
	default:
		have[KindPOCs] = true
		var document yaml.Node
		if err := yaml.Unmarshal(data, &document); err != nil {
			return nil, nil, nil, fmt.Errorf("解析 %s: %w", builtinPOCs, err)
		}
		for _, item := range templateNodes(&document) {
			var doc pocDoc
			if err := item.Decode(&doc); err != nil {
				continue
			}
			name := doc.Info.Name
			if name == "" {
				name = doc.ID
			}
			rows = append(rows, Rule{Kind: KindPOCs, Name: name, ID: doc.ID, Severity: doc.Info.Severity, Tags: splitTags(doc.Info.Tags), CVEs: normalizeCVEs(doc.Info.Classification.CVEID), Fingers: doc.Fingers, Origin: OriginBuiltin})
			counts[KindPOCs]++
		}
	}
	for _, spec := range kindSpecs {
		if spec.ID == KindFingers || spec.ID == KindPOCs {
			continue
		}
		name := "builtin-" + spec.ID + ".json"
		data, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		var manifest struct {
			Items []builtinItem `json:"items"`
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, nil, nil, fmt.Errorf("解析 %s: %w", name, err)
		}
		have[spec.ID] = true
		for _, item := range manifest.Items {
			ruleName := item.Name
			if ruleName == "" {
				ruleName = item.ID
			}
			rows = append(rows, Rule{Kind: spec.ID, Name: ruleName, ID: item.ID, Lines: item.Lines, Origin: OriginBuiltin})
			counts[spec.ID]++
		}
	}
	return rows, have, counts, nil
}

func readNodeState(path string) (nodeReport, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nodeReport{Files: map[string]NodeFile{}}, nil
	}
	if err != nil {
		return nodeReport{}, err
	}
	var state struct {
		Files         []NodeFile `json:"files"`
		FallbackKinds []string   `json:"fallback_kinds"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return nodeReport{}, fmt.Errorf("节点状态文件无法解析：%w", err)
	}
	files := make(map[string]NodeFile, len(state.Files))
	for _, file := range state.Files {
		// A sidecar is not a rule; a hand-edited state file cannot make it one.
		if isSidecarPath(file.Path) {
			continue
		}
		files[file.Path] = file
	}
	return nodeReport{Files: files, FallbackKinds: state.FallbackKinds}, nil
}

// promotionRecord is one promotion kept as the generated entry's history.
type promotionRecord struct {
	From        string       `json:"from"`
	To          string       `json:"to"`
	GeneratedBy *GeneratedBy `json:"generated_by,omitempty"`
	At          string       `json:"at"`
}

func readPromotions(path string) (map[string]promotionRecord, error) {
	out := map[string]promotionRecord{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Promotions []promotionRecord `json:"promotions"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", provenanceFile, err)
	}
	for _, record := range file.Promotions {
		out[record.To] = record
	}
	return out, nil
}

func (s *Store) recordPromotion(from, to string, generatedBy *GeneratedBy) error {
	s.provMu.Lock()
	defer s.provMu.Unlock()
	path := filepath.Join(s.Dir, provenanceFile)
	current, err := readPromotions(path)
	if err != nil {
		return err
	}
	file := struct {
		Promotions []promotionRecord `json:"promotions"`
	}{}
	for _, record := range current {
		file.Promotions = append(file.Promotions, record)
	}
	file.Promotions = append(file.Promotions, promotionRecord{
		From: from, To: to, GeneratedBy: generatedBy, At: time.Now().UTC().Format(time.RFC3339),
	})
	sort.SliceStable(file.Promotions, func(i, j int) bool { return file.Promotions[i].At < file.Promotions[j].At })
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

// signature lists every file under the directory with its size and
// modification time.
func signature(dir string) (string, error) {
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				// A concurrent atomic write renamed its temp file away between
				// WalkDir's read and this stat; it is not a library failure.
				return nil
			}
			return err
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return b.String(), err
}

func revisionOf(path string) (string, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return revision(data), true, nil
}

func revision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func isYAML(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml":
		return true
	}
	return false
}

func matches(rule Rule, needle string) bool {
	return strings.Contains(strings.ToLower(rule.Name), needle) ||
		strings.Contains(strings.ToLower(rule.ID), needle) ||
		strings.Contains(strings.ToLower(rule.Path), needle) ||
		strings.Contains(strings.ToLower(strings.Join(rule.Tags, " ")), needle)
}

// splitTags reads a POC's tags, which nuclei writes either as a comma
// separated string or as a list.
func splitTags(value any) []string {
	var raw []string
	switch typed := value.(type) {
	case string:
		raw = strings.Split(typed, ",")
	case []any:
		for _, item := range typed {
			if text, ok := item.(string); ok {
				raw = append(raw, text)
			}
		}
	}
	var tags []string
	for _, tag := range raw {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

func moveForward(path string, prev time.Time) {
	info, err := os.Stat(path)
	if err != nil || info.ModTime().After(prev) {
		return
	}
	_ = os.Chtimes(path, prev.Add(time.Second), prev.Add(time.Second))
}

// writeFileAtomic replaces a file whole: the node reads the old content or
// the new one, never a partial write.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// slug turns a name into a file name every platform accepts; a name with
// nothing usable in it falls back to its digest.
func slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "rule-" + revision([]byte(name))
	}
	return b.String()
}

// AdoptLegacyPOCs brings the POC library this package replaced into the rule
// library, once: only when the library has no POC of its own and the old
// directory has files. The old files stay where they were; nothing is moved
// or rewritten behind the operator's back.
func AdoptLegacyPOCs(old, dir string) (int, error) {
	entries, err := os.ReadDir(old)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && isYAML(entry.Name()) && !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return 0, nil
	}
	dest := filepath.Join(dir, KindPOCs)
	taken, err := os.ReadDir(dest)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if len(taken) > 0 {
		return 0, nil
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	copied := 0
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(old, name))
		if err != nil {
			return copied, err
		}
		if err := writeFileAtomic(filepath.Join(dest, name), data); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

// normalizeCVEs reads info.classification.cve-id, which nuclei and neutron
// write as one string, a comma-separated string, or a list. Every token is
// trimmed and upper-cased; duplicates and empty items are dropped. The
// vulnerability index keys on these values, so normalization happens once,
// here, rather than in each reader.
func normalizeCVEs(value any) []string {
	var raw []string
	switch typed := value.(type) {
	case string:
		raw = strings.Split(typed, ",")
	case []any:
		for _, item := range typed {
			if text, ok := item.(string); ok {
				raw = append(raw, strings.Split(text, ",")...)
			}
		}
	case []string:
		raw = typed
	}
	seen := make(map[string]bool, len(raw))
	var cves []string
	for _, item := range raw {
		item = strings.ToUpper(strings.TrimSpace(item))
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		cves = append(cves, item)
	}
	return cves
}
