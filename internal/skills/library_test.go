package skills

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zipBytes is the test's zip builder: name→content pairs, "dir/" suffix makes a
// directory entry.
func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		if strings.HasSuffix(name, "/") {
			if _, err := w.Create(name); err != nil {
				t.Fatal(err)
			}
			continue
		}
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const skillMD = "---\nname: recon-helper\ndescription: 快速侦察套路\n---\n\n正文。\n"

// 顶层 SKILL.md 的 zip：目录名取 SKILL.md 声明的 name，整个包解到 skills/ 下。
func TestInstallZipAcceptsRootSKILLmd(t *testing.T) {
	dir := t.TempDir()
	entry, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"SKILL.md":        skillMD,
		"assets/run.sh":   "#!/bin/sh\n",
		"assets/refs.md":  "参考\n",
	})), false)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Name != "recon-helper" {
		t.Fatalf("entry name = %q, want the declared name", entry.Name)
	}
	if _, err := os.Stat(filepath.Join(dir, "recon-helper", "SKILL.md")); err != nil {
		t.Fatalf("SKILL.md not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "recon-helper", "assets", "run.sh")); err != nil {
		t.Fatalf("adjacent asset lost: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "recon-helper", "assets", "run.sh")); string(got) != "#!/bin/sh\n" {
		t.Fatalf("asset content = %q", got)
	}
	// Resolve 要能用目录名找到它：意图的 skills 字段按 <dir>/SKILL.md 解析。
	paths, err := Resolve([]string{"recon-helper"}, dir)
	if err != nil || len(paths) != 1 {
		t.Fatalf("Resolve(recon-helper) = %v, %v", paths, err)
	}
}

// 单一顶层目录的 zip 同样接受；目录名仍以声明的 name 为准（引擎按 frontmatter
// 命名装载技能，目录名只是落盘位置）。
func TestInstallZipAcceptsSingleTopDir(t *testing.T) {
	dir := t.TempDir()
	entry, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"pack/SKILL.md":       skillMD,
		"pack/assets/x.md":    "x\n",
	})), false)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Name != "recon-helper" {
		t.Fatalf("entry name = %q", entry.Name)
	}
	if _, err := os.Stat(filepath.Join(dir, "recon-helper", "assets", "x.md")); err != nil {
		t.Fatalf("asset lost: %v", err)
	}
}

// 声明缺 name 时回退到顶层目录名（与引擎 parseSkill 的缺省一致）；顶层布局没有
// 可用的缺省名，如实拒绝。
func TestInstallZipNameFallback(t *testing.T) {
	dir := t.TempDir()
	entry, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"pack/SKILL.md": "---\ndescription: 无名技能\n---\n正文\n",
	})), false)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Name != "pack" {
		t.Fatalf("fallback name = %q, want the top dir", entry.Name)
	}
	if _, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"SKILL.md": "---\ndescription: 无名技能\n---\n正文\n",
	})), false); err == nil {
		t.Fatal("root layout without a declared name was accepted")
	}
}

// 没有 SKILL.md 不是技能包；多顶层目录（无顶层 SKILL.md）同样拒绝——落哪个
// 目录有歧义。
func TestInstallZipRejectsBadShapes(t *testing.T) {
	cases := map[string]map[string]string{
		"empty zip":       map[string]string{},
		"no SKILL.md":     {"README.md": "x\n", "pack/other.md": "y\n"},
		"nested too deep": {"a/b/SKILL.md": skillMD},
		"two top dirs":    {"a/SKILL.md": skillMD, "b/SKILL.md": "---\nname: b\ndescription: x\n---\n"},
	}
	for name, files := range cases {
		dir := t.TempDir()
		if _, err := InstallZip(dir, bytes.NewReader(zipBytes(t, files)), false); err == nil {
			t.Fatalf("%s: accepted", name)
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 0 {
			t.Fatalf("%s: rejected install left %v behind", name, entries)
		}
	}
}

// zip slip：路径逃出目标目录（../、绝对路径、反斜杠）必须拒绝，且不留半成品。
func TestInstallZipRejectsZipSlip(t *testing.T) {
	cases := map[string]map[string]string{
		"parent traversal": {"SKILL.md": skillMD, "../../evil.md": "x\n"},
		"deep traversal":   {"SKILL.md": skillMD, "assets/../../evil.md": "x\n"},
		"absolute":         {"SKILL.md": skillMD, "/etc/evil.md": "x\n"},
		"backslash":        {"SKILL.md": skillMD, `assets\..\..\evil.md`: "x\n"},
	}
	for name, files := range cases {
		dir := t.TempDir()
		if _, err := InstallZip(dir, bytes.NewReader(zipBytes(t, files)), false); err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.md")); err == nil {
			t.Fatalf("%s: escaped the target dir", name)
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 0 {
			t.Fatalf("%s: rejected install left %v behind", name, entries)
		}
	}
}

// 声明的名字要能做目录名：路径分隔符、..、空名都拒绝；内置技能的名字不许覆盖。
func TestInstallZipRejectsUnsafeNames(t *testing.T) {
	cases := map[string]string{
		"path separator": "---\nname: a/b\ndescription: x\n---\n",
		"dot dot":        "---\nname: ..\ndescription: x\n---\n",
		"empty":          "---\nname: '  '\ndescription: x\n---\n",
		"builtin":        "---\nname: commander\ndescription: x\n---\n",
	}
	for name, md := range cases {
		dir := t.TempDir()
		if _, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{"SKILL.md": md})), false); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

// 已存在同名技能默认拒绝（409 的语义留在接口层，这里只要求错误明确指出重名）；
// 显式 overwrite 才替换。
func TestInstallZipConflictAndOverwrite(t *testing.T) {
	dir := t.TempDir()
	if _, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"SKILL.md": "---\nname: recon-helper\ndescription: 旧版\n---\n旧\n",
	})), false); err != nil {
		t.Fatal(err)
	}
	_, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"SKILL.md": skillMD,
	})), false)
	if err == nil {
		t.Fatal("duplicate install accepted without overwrite")
	}
	if !strings.Contains(err.Error(), "recon-helper") {
		t.Fatalf("conflict error does not name the skill: %v", err)
	}
	entry, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{
		"SKILL.md": skillMD,
	})), true)
	if err != nil {
		t.Fatalf("overwrite refused: %v", err)
	}
	if entry.Description != "快速侦察套路" {
		t.Fatalf("overwrite kept the old body: %+v", entry)
	}
	// 覆盖不能把旧目录的孤儿文件留在原地：整目录替换。
	if _, err := os.Stat(filepath.Join(dir, "recon-helper", "stale.md")); err == nil {
		t.Fatal("overwrite kept stale files")
	}
}

// 压缩包解压总量有上限（zip 炸弹）：声明尺寸骗不过，边拷贝边计数。
func TestInstallZipRejectsZipBomb(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	big, err := w.Create("payload.md")
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("A"), 4<<20)
	for i := 0; i < 20; i++ { // 80 MiB 解压总量，远超 64 MiB 解压上限
		if _, err := big.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	front, err := w.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := front.Write([]byte(skillMD)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallZip(dir, bytes.NewReader(buf.Bytes()), false); err == nil {
		t.Fatal("zip bomb accepted")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("rejected bomb left %v behind", entries)
	}
}

// List 返回目录名与声明描述（目录名是意图 skills 字段的取值）；无 frontmatter
// 的手工目录与有 SKILL.md 的目录同样可见，没有 SKILL.md 的目录不算技能。
func TestListAndDelete(t *testing.T) {
	dir := t.TempDir()
	if _, err := InstallZip(dir, bytes.NewReader(zipBytes(t, map[string]string{"SKILL.md": skillMD})), false); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(dir); err != nil { // 内置技能进同一目录
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "handmade"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "handmade", "SKILL.md"), []byte("# 手工\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "not-a-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]Entry{}
	for _, entry := range entries {
		names[entry.Name] = entry
	}
	if _, ok := names["recon-helper"]; !ok {
		t.Fatalf("installed skill missing from list: %v", entries)
	}
	if names["recon-helper"].Description != "快速侦察套路" {
		t.Fatalf("description = %q", names["recon-helper"].Description)
	}
	if names["recon-helper"].Builtin {
		t.Fatalf("uploaded skill marked builtin")
	}
	if _, ok := names["handmade"]; !ok {
		t.Fatalf("handmade skill missing from list: %v", entries)
	}
	if names["handmade"].Builtin {
		t.Fatalf("handmade skill marked builtin")
	}
	if _, ok := names["not-a-skill"]; ok {
		t.Fatalf("dir without SKILL.md listed: %v", entries)
	}
	// 内置技能在列表里标出来，界面据此不给删除按钮。
	if builtin := names[Names()[0]]; !builtin.Builtin {
		t.Fatalf("builtin skill %s not marked builtin: %+v", Names()[0], builtin)
	}

	if err := Delete(dir, "recon-helper"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "recon-helper")); !os.IsNotExist(err) {
		t.Fatalf("deleted skill still present: %v", err)
	}
	// 内置技能删不掉：与「随二进制提供、不能覆盖」是同一条规则，删了也会被
	// 下次启动的 Ensure 恢复，放行只会骗操作员。
	builtin := Names()[0]
	if err := Delete(dir, builtin); err == nil {
		t.Fatalf("Delete(%s) accepted", builtin)
	} else if !strings.Contains(err.Error(), "内置技能") {
		t.Fatalf("Delete(%s) error does not name the reason: %v", builtin, err)
	}
	if _, err := os.Stat(filepath.Join(dir, builtin)); err != nil {
		t.Fatalf("builtin skill removed by Delete: %v", err)
	}
	for _, name := range []string{"../escape", "", "a/b", ".", "sub/SKILL.md"} {
		if err := Delete(dir, name); err == nil {
			t.Fatalf("Delete(%q) accepted", name)
		}
	}
	if err := Delete(dir, "handmade"); err != nil {
		t.Fatalf("handmade delete refused: %v", err)
	}
}
