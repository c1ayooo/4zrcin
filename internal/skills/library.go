package skills

// 技能库的实例级管理面：意图的 skills 字段
// 按目录名从 <数据目录>/skills/<名字>/SKILL.md 解析（Resolve），这里的安装、
// 列表与删除围绕同一个目录约定。技能每次派发重新解析，没有热加载问题。
//
// 安装收 zip 压缩包：SKILL.md 在顶层，或在单一顶层目录下；目录名取 SKILL.md
// frontmatter 声明的 name（与引擎 agent/skills 的装载语义一致：声明缺 name 时
// 回退顶层目录名）。已存在同名默认拒绝，显式 overwrite 才整目录替换；内置技能
// 的名字不许覆盖——它们由二进制提供、启动时由 Ensure 重写。

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	harnessskills "github.com/chainreactors/cyber/agent/skills"
)

// MaxZipBytes bounds one uploaded archive, at the same magnitude as the
// console's single-attachment cap (internal/api/uploads.go).
const MaxZipBytes = 8 << 20

// MaxUnpackedBytes bounds the decompressed total: an archive is small, its
// contents need not be (zip bomb). Same magnitude as the uploads total cap.
const MaxUnpackedBytes = 64 << 20

// Entry is one skill as the console lists it. Name is the directory name —
// the value an intent's skills field resolves against. Builtin marks the
// binary-shipped skills: they cannot be overwritten or deleted (a deleted
// builtin is restored by the next control-plane start, so offering the button
// would lie to the operator).
type Entry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Builtin     bool   `json:"builtin"`
}

// isBuiltinName is the single builtin-name check, shared by the install and
// delete refusals. The list is what the binary ships (Names), never a second
// hand-written one.
func isBuiltinName(name string) bool {
	for _, builtin := range Names() {
		if builtin == name {
			return true
		}
	}
	return false
}

// List returns the installable skills under dir: subdirectories with a
// SKILL.md, by directory name, sorted.
func List(dir string) ([]Entry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, err
	}
	out := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name(), "SKILL.md"))
		if err != nil {
			continue
		}
		out = append(out, Entry{Name: entry.Name(), Description: skillDescription(string(raw)), Builtin: isBuiltinName(entry.Name())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// skillDescription is the frontmatter description, or "" when the file has
// none. It does not fail on a hand-made SKILL.md: the engine tolerates those
// too.
func skillDescription(raw string) string {
	fm, _ := harnessskills.ParseFrontmatter(raw)
	return strings.TrimSpace(fm.Description)
}

// InstallZip unpacks one archive into dir and returns the installed entry.
//
// Layout: SKILL.md at the archive root, or inside a single top-level directory
// (stray siblings make the target ambiguous and are refused). The install
// directory name is the declared frontmatter name; without one, a single-dir
// layout falls back to that directory's name (the engine's own default). The
// install is staged in a sibling temp directory and renamed into place, so a
// rejected or failed upload never leaves a partial skill behind.
func InstallZip(dir string, r io.Reader, overwrite bool) (Entry, error) {
	archive, err := readArchive(r)
	if err != nil {
		return Entry{}, err
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return Entry{}, fmt.Errorf("不是有效的 zip 压缩包：%w", err)
	}
	prefix, err := skillPrefix(reader)
	if err != nil {
		return Entry{}, err
	}
	md, err := readZipFile(reader, prefix+"SKILL.md")
	if err != nil {
		return Entry{}, err
	}
	frontmatter, _ := harnessskills.ParseFrontmatter(string(md))
	name := strings.TrimSpace(frontmatter.Name)
	if name == "" {
		if prefix == "" {
			return Entry{}, fmt.Errorf("SKILL.md 没有声明 name，顶层布局没有可用的缺省名")
		}
		name = strings.TrimSuffix(prefix, "/")
	}
	if err := validateInstallName(name); err != nil {
		return Entry{}, err
	}
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); err == nil {
		if !overwrite {
			return Entry{}, fmt.Errorf("已存在同名技能 %s；要覆盖请显式要求（overwrite）", name)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Entry{}, err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Entry{}, err
	}
	staging, err := os.MkdirTemp(dir, ".incoming-")
	if err != nil {
		return Entry{}, err
	}
	defer os.RemoveAll(staging)
	total, err := extract(reader, prefix, staging)
	if err != nil {
		return Entry{}, err
	}
	if total > MaxUnpackedBytes {
		return Entry{}, fmt.Errorf("解压总量超过上限 %d 字节", MaxUnpackedBytes)
	}
	if overwrite {
		if err := os.RemoveAll(target); err != nil {
			return Entry{}, err
		}
	}
	if err := os.Rename(staging, target); err != nil {
		return Entry{}, err
	}
	return Entry{Name: name, Description: strings.TrimSpace(frontmatter.Description)}, nil
}

// readArchive reads the upload with its size cap, before any zip parsing.
func readArchive(r io.Reader) ([]byte, error) {
	archive, err := io.ReadAll(io.LimitReader(r, MaxZipBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取上传内容失败：%w", err)
	}
	if len(archive) > MaxZipBytes {
		return nil, fmt.Errorf("压缩包超过 %d MiB 上限", MaxZipBytes>>20)
	}
	if len(archive) == 0 {
		return nil, fmt.Errorf("压缩包为空")
	}
	return archive, nil
}

// skillPrefix decides where SKILL.md must live: "" (root) or the one top-level
// directory's name with a trailing slash. Anything else is ambiguous and the
// install is refused rather than guessed.
func skillPrefix(reader *zip.Reader) (string, error) {
	if findEntry(reader, "SKILL.md") != nil {
		return "", nil
	}
	top := ""
	for _, file := range reader.File {
		raw := strings.ReplaceAll(file.Name, "\\", "/")
		name := path.Clean(raw)
		if name == "." || name == ".." || name == "/" {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimSuffix(raw, "/"), "/")
		if first == "" {
			// A top-level entry. A directory entry contributes its name to the
			// single-dir check; a stray file makes the package ambiguous.
			if !strings.HasSuffix(raw, "/") {
				return "", fmt.Errorf("压缩包顶层有散落文件 %s，且没有顶层 SKILL.md", name)
			}
		}
		if top == "" {
			top = first
		} else if first != top {
			return "", fmt.Errorf("压缩包有多个顶层目录（%s、%s），没有顶层 SKILL.md 时落点有歧义", top, first)
		}
	}
	if top == "" {
		return "", fmt.Errorf("压缩包里没有 SKILL.md")
	}
	return top + "/", nil
}

// zipEntryName normalizes one archive entry: backslashes are separators (some
// Windows archivers emit them), Clean removes doubled slashes and dot
// segments.
func zipEntryName(file *zip.File) string {
	return path.Clean(strings.ReplaceAll(file.Name, "\\", "/"))
}

func findEntry(reader *zip.Reader, name string) *zip.File {
	for _, file := range reader.File {
		if zipEntryName(file) == name && file.FileInfo().Mode().IsRegular() {
			return file
		}
	}
	return nil
}

// extract writes the SKILL.md and everything beside it under prefix into dst,
// refusing any entry that would leave dst. It returns the decompressed total,
// checked against MaxUnpackedBytes before a byte is written.
func extract(reader *zip.Reader, prefix, dst string) (int64, error) {
	topDir := strings.TrimSuffix(prefix, "/")
	var total int64
	for _, file := range reader.File {
		name := zipEntryName(file)
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		rel := strings.TrimPrefix(name, prefix)
		if rel == "" || name == topDir {
			continue // the top directory entry itself
		}
		if strings.HasPrefix(name, "/") || isDrivePath(name) {
			return total, fmt.Errorf("压缩包条目 %s 是绝对路径", file.Name)
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if !subdirOf(dst, target) {
			return total, fmt.Errorf("压缩包条目 %s 逃出目标目录", file.Name)
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return total, err
			}
			continue
		}
		if !file.FileInfo().Mode().IsRegular() {
			return total, fmt.Errorf("压缩包条目 %s 不是普通文件（链接与设备一律拒绝）", file.Name)
		}
		data, err := readZipFile(reader, name)
		if err != nil {
			return total, err
		}
		total += int64(len(data))
		if total > MaxUnpackedBytes {
			return total, fmt.Errorf("解压总量超过上限 %d 字节", MaxUnpackedBytes)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return total, err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return total, err
		}
	}
	return total, nil
}

// isDrivePath matches Windows drive-letter roots ("C:/...") that Clean keeps.
func isDrivePath(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	return (name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')
}

// readZipFile reads one regular entry by its cleaned name.
func readZipFile(reader *zip.Reader, name string) ([]byte, error) {
	file := findEntry(reader, name)
	if file == nil {
		return nil, fmt.Errorf("压缩包里没有 %s", name)
	}
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	data, err := io.ReadAll(io.LimitReader(src, MaxUnpackedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取压缩包条目 %s 失败：%w", name, err)
	}
	if len(data) > MaxUnpackedBytes {
		return nil, fmt.Errorf("压缩包条目 %s 超过解压上限", name)
	}
	return data, nil
}

// validateInstallName keeps the declared name a single, safe path element and
// out of the binary-shipped skills' namespace.
func validateInstallName(name string) error {
	if name == "" || name != strings.TrimSpace(name) {
		return fmt.Errorf("SKILL.md 声明的 name 为空或带空白")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("SKILL.md 声明的 name %q 不能做目录名", name)
	}
	if isBuiltinName(name) {
		return fmt.Errorf("%s 是内置技能，随二进制提供，不能覆盖", name)
	}
	return nil
}

// Delete removes one skill directory by name. The name is a single path
// element by contract; anything else is refused before it can point outside
// the library. A builtin skill is refused: it ships with the binary and the
// next start would restore it anyway, so a delete that "works" would be a lie.
func Delete(dir, name string) error {
	if name == "" || name != strings.TrimSpace(name) || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("技能名 %q 不合法", name)
	}
	if isBuiltinName(name) {
		return fmt.Errorf("%s 是内置技能，随二进制提供，不能删除；控制面每次启动都会恢复它", name)
	}
	target := filepath.Join(dir, name)
	if !subdirOf(dir, target) {
		return fmt.Errorf("技能名 %q 逃出技能库", name)
	}
	if _, err := os.Stat(filepath.Join(target, "SKILL.md")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("没有这个技能：%s", name)
		}
		return err
	}
	return os.RemoveAll(target)
}

// subdirOf reports whether target stays strictly inside root.
func subdirOf(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "."
}
