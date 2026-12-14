package buildinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The identity rename is the one transform every kernel file went through. A
// wrong boundary here would read half the kernel as drifted, so the cases are
// the shapes the tree actually holds — including the two the mechanical rename
// breaks on purpose and the registry then lists (the upstream branch name and
// the wire type URL).

func TestKernelIdentityRenamesLikeTheCopyDid(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"github.com/kksty/saker/cmd/saker", "github.com/c1ayooo/4zrcin/cmd/zrcin"},
		{"$SAKER_AUTH", "$ZRCIN_AUTH"},
		{"SAKER-fixes", "ZRCIN-fixes"},
		{"你是Saker项目的指挥官", "你是4zrcin项目的指挥官"},
		{"Saker at the end", "4zrcin at the end"},
		{"saker/fixes", "zrcin/fixes"},
		{"SakerGate", "ZrcinGate"},
		{"Saker-gate", "Zrcin-gate"},
		{"MySaker", "MyZrcin"},
		{"saker", "zrcin"},
		{"Saker_Project", "Zrcin_Project"},
	} {
		if got := string(kernelIdentity([]byte(tc.in))); got != tc.want {
			t.Errorf("kernelIdentity(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The three wire type URLs are a contract with another process, not a product
// name: the rename would break every stored message.
func TestKernelIdentityKeepsTheWireTypeURLs(t *testing.T) {
	for _, name := range []string{"WorkDir", "RunGoal", "ToolEnv"} {
		in := "type.googleapis.com/saker." + name
		if got := string(kernelIdentity([]byte(in))); got != in {
			t.Errorf("kernelIdentity(%q) = %q, want it unchanged", in, got)
		}
	}
	if got := string(kernelIdentity([]byte("zrcin.WorkDir elsewhere"))); got != "zrcin.WorkDir elsewhere" {
		t.Errorf("a bare type name outside the URL was rewritten: %q", got)
	}
}

// A gofmt difference is not drift, and line endings are not either: the same
// file copied with CRLF and a re-aligned struct literal compares equal.
func TestKernelNormalizeIgnoresFormatAndLineEndings(t *testing.T) {
	up := []byte("package k\n\ntype T struct {\n\tA    int\n\tLong string\n}\n")
	fork := []byte("package k\r\n\r\ntype T struct {\r\n\tA int\r\n\tLong string\r\n}\r\n")
	if got := kernelNormalize("k/t.go", fork); string(got) != string(kernelNormalize("k/t.go", up)) {
		t.Fatalf("formatted copies differ:\n%s\n%s", up, got)
	}
	// A file gofmt cannot parse is compared as it is, never rewritten.
	broken := []byte("package k\n\nfunc (\n")
	if got := kernelNormalize("k/b.go", broken); string(got) != string(broken) {
		t.Fatalf("an unparsable file was changed: %q", got)
	}
}

// The digest moves when either side changes, and it is stable across a
// formatting-only difference.
func TestKernelDigestTracksContentNotFormat(t *testing.T) {
	up := []byte("package k\n")
	hook := []byte("package k\n\nvar X = 1 // 4z\n")
	a := KernelDigest(kernelNormalize("k.go", up), kernelNormalize("k.go", hook))
	crlf := kernelNormalize("k.go", []byte("package k\r\n\r\nvar X = 1 // 4z\r\n"))
	if a != KernelDigest(kernelNormalize("k.go", up), crlf) {
		t.Fatal("line endings moved the digest")
	}
	if a == KernelDigest(up, []byte("package k\n\nvar X = 2 // 4z\n")) {
		t.Fatal("a changed fork copy kept the digest")
	}
	if a == KernelDigest([]byte("package k\n\nvar Y = 0\n"), []byte("package k\n\nvar X = 1 // 4z\n")) {
		t.Fatal("a changed upstream kept the digest")
	}
	if len(a) != kernelDigestLen {
		t.Fatalf("digest %q has %d characters, want %d", a, len(a), kernelDigestLen)
	}
}

// The line diff behind the marker rule: equal inputs answer nothing, edits are
// returned oldest first as maximal runs, and changes close together read as
// one hunk while distant ones stay apart.
func TestDiffKernelLines(t *testing.T) {
	lines := func(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }
	if got := diffKernelLines(lines("a\nb\n"), lines("a\nb\n")); got != nil {
		t.Fatalf("equal lines answered %v", got)
	}
	got := diffKernelLines(lines("a\nb\nc\n"), lines("a\nB\nc\n"))
	if len(got) != 1 || got[0] != (kernelEdit{aFrom: 1, aTo: 2, bFrom: 1, bTo: 2}) {
		t.Fatalf("one replaced line = %+v", got)
	}
	got = diffKernelLines(lines("a\nb\nc\n"), lines("x\ny\na\nb\nc\nz\n"))
	if len(got) != 2 || got[0].aFrom != 0 || got[0].bTo != 2 || got[1].aFrom != 3 || got[1].bTo != 6 {
		t.Fatalf("insertion at both ends = %+v", got)
	}
	got = diffKernelLines(lines("a\nb\nc\nd\ne\n"), lines("a\nX\nc\nd\nY\n"))
	if len(got) != 2 {
		t.Fatalf("two separate edits = %+v", got)
	}
	got = diffKernelLines(lines("a\nb\n"), lines("a\nb\nc\nd\ne\n"))
	if len(got) != 1 || got[0].aFrom != 2 || got[0].bTo != 5 {
		t.Fatalf("pure insertion at the end = %+v", got)
	}
}

// The marker rule: every hunk needs one marked added line. Two edits within
// the gap are one hunk to a reader, so one marker covers both; a pure
// deletion has no added line and is always unmarked.
func TestUnmarkedHunks(t *testing.T) {
	up := []byte("package k\n\nfunc a() {\n\tone()\n\ttwo()\n\tthree()\n\tfour()\n\tfive()\n\tsix()\n\tseven()\n}\n")
	marked := []byte("package k\n\nfunc a() {\n\tone() // 4z\n\ttwo()\n\tthree()\n\tfour()\n\tfive()\n\tsix()\n\tseven() // 4z\n}\n")
	if got := unmarkedHunks(up, marked); len(got) != 0 {
		t.Fatalf("two marked hunks reported: %+v", got)
	}
	// The second edit carries no marker: it is its own hunk (six unchanged
	// lines apart), so it is reported alone.
	half := []byte("package k\n\nfunc a() {\n\tone() // 4z\n\ttwo()\n\tthree()\n\tfour()\n\tfive()\n\tsix()\n\tsevenX()\n}\n")
	got := unmarkedHunks(up, half)
	if len(got) != 1 || got[0].ForkFrom != 9 || got[0].ForkTo != 10 || got[0].Where() != "第 10 行" {
		t.Fatalf("the unmarked hunk = %+v, want fork line 10", got)
	}
	// "4z" without the word "four" on the line: a marker is any 4z on an added
	// line, wherever the edit sits.
	elsewhere := []byte("package k\n\nfunc a() { // 4z\n\tone()\n\ttwo()\n\tthree()\n\tfour()\n\tfive()\n\tsix()\n\tsevenX()\n}\n")
	// The two edits are far apart: the first is marked, the second is not.
	got = unmarkedHunks(up, elsewhere)
	if len(got) != 1 || got[0].ForkFrom != 9 {
		t.Fatalf("only the unmarked edit should be reported: %+v", got)
	}
	deleted := []byte("package k\n\nfunc a() {\n\tone()\n\tseven()\n}\n")
	got = unmarkedHunks(up, deleted)
	if len(got) != 1 || got[0].ForkTo != got[0].ForkFrom {
		t.Fatalf("a pure deletion = %+v, want an empty added range", got)
	}
	if got := unmarkedHunks(up, up); got != nil {
		t.Fatalf("equal files reported hunks: %+v", got)
	}
}

func TestForkHunkWhere(t *testing.T) {
	for _, tc := range []struct {
		h    ForkHunk
		want string
	}{
		{ForkHunk{ForkFrom: 4, ForkTo: 6}, "第 5–6 行"},
		{ForkHunk{ForkFrom: 4, ForkTo: 5}, "第 5 行"},
		{ForkHunk{ForkFrom: 4, ForkTo: 4}, "第 5 行之前"},
	} {
		if got := tc.h.Where(); got != tc.want {
			t.Errorf("Where(%+v) = %q, want %q", tc.h, got, tc.want)
		}
	}
}

func writeForkFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readForkFile(t *testing.T, root, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// registryFor writes a registry that accounts for exactly the files given.
func writeForkRegistry(t *testing.T, root, commit string, hooks map[string]string, absent map[string]string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("upstream kksty/saker " + commit + "\n")
	for path, digest := range hooks {
		b.WriteString("hook " + path + " " + digest + " test hook\n")
	}
	for path, reason := range absent {
		b.WriteString("absent " + path + " " + reason + "\n")
	}
	writeForkFile(t, root, ForkRegistryPath, b.String())
}

func forkProblems(d *ForkDrift) string {
	return strings.Join(d.Problems, "\n")
}

// The miniature kernel file and its hooked copy: one marked change near the
// top, another at the bottom, five unchanged lines apart.
const (
	kUpstream = "package k\n\nconst Name = \"saker\"\n\nfunc Keep() {}\n\n// tail\n"
	kHooked   = "package k\n\nconst Name = \"zrcin\" // 4z\n\nfunc Keep() {}\n\n// tail\nconst Extra = 1 // 4z\n"
)

// forkFixture is a miniature upstream and fork: one file carried unchanged,
// one hooked and marked, one upstream file not carried, one fork-owned file.
type forkFixture struct {
	upstream, fork, commit string
	hookDigest             string
}

func newForkFixture(t *testing.T) forkFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git 不可用，跳过内核漂移检查测试")
	}
	upstream := t.TempDir()
	writeForkFile(t, upstream, "go.mod", "module github.com/kksty/saker\n\ngo 1.26\n")
	writeForkFile(t, upstream, "cmd/saker/main.go", "package main\n\nfunc main() { unchanged() }\n")
	writeForkFile(t, upstream, "internal/k/k.go", kUpstream)
	writeForkFile(t, upstream, "cmd/saker/drop.go", "package main\n\nfunc dropped() {}\n")
	gitRun(t, upstream, "init", "-q")
	gitRun(t, upstream, "add", "-A")
	gitRun(t, upstream, "commit", "-q", "-m", "upstream")
	head, err := gitOutput(upstream, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	f := forkFixture{upstream: upstream, fork: t.TempDir(), commit: strings.TrimSpace(head)}
	writeForkFile(t, f.fork, "go.mod", "module github.com/c1ayooo/4zrcin\n\ngo 1.26\n")
	writeForkFile(t, f.fork, "cmd/zrcin/main.go", "package main\n\nfunc main() { unchanged() }\n")
	writeForkFile(t, f.fork, "internal/k/k.go", kHooked)
	writeForkFile(t, f.fork, "cmd/zrcin/owned.go", "package main\n\nfunc owned() {}\n")
	f.hookDigest = KernelDigest(kernelIdentity([]byte(kUpstream)), kernelNormalize("internal/k/k.go", []byte(kHooked)))
	writeForkRegistry(t, f.fork, f.commit, map[string]string{"internal/k/k.go": f.hookDigest}, map[string]string{"cmd/zrcin/drop.go": "not carried"})
	return f
}

func (f forkFixture) check(t *testing.T) *ForkDrift {
	t.Helper()
	return CheckForkDrift(f.fork, KernelSource{Dir: f.upstream, Found: true})
}

func TestForkRegistryLoadRejectsMalformedLines(t *testing.T) {
	root := t.TempDir()
	if _, err := LoadForkRegistry(root); err == nil {
		t.Fatal("a missing registry loaded")
	}
	writeForkFile(t, root, ForkRegistryPath, strings.Join([]string{
		"# comment",
		"upstream kksty/saker 1682e195ca454441b51456edd5433f978f8e297d",
		"hook internal/k/k.go 0123456789ab the reason has  spaces",
		"absent cmd/zrcin/drop.go not carried",
	}, "\n")+"\n")
	reg, err := LoadForkRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	if reg.Repo != "kksty/saker" || len(reg.Commit) != 40 || reg.Hooks["internal/k/k.go"].Reason != "the reason has  spaces" {
		t.Fatalf("registry = %+v", reg)
	}
	if reg.Absent["cmd/zrcin/drop.go"] != "not carried" {
		t.Fatalf("absent = %q", reg.Absent["cmd/zrcin/drop.go"])
	}
	for name, body := range map[string]string{
		"no digest":        "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nhook x.go\n",
		"short digest":     "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nhook x.go abc reason\n",
		"uppercase hex":    "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nhook x.go 0123456789AB reason\n",
		"no reason":        "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nhook x.go 0123456789ab\n",
		"twice":            "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nhook x.go 0123456789ab one\nhook x.go 0123456789ab two\n",
		"unknown kind":     "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nmaybe x.go 0123456789ab one\n",
		"no upstream":      "hook x.go 0123456789ab one\n",
		"bad commit":       "upstream a/b not-a-commit\nhook x.go 0123456789ab one\n",
		"absent no reason": "upstream a/b 1682e195ca454441b51456edd5433f978f8e297d\nabsent x.go\n",
	} {
		writeForkFile(t, root, ForkRegistryPath, body)
		if _, err := LoadForkRegistry(root); err == nil || !strings.Contains(err.Error(), ForkRegistryPath) {
			t.Errorf("%s: err = %v, want a registry error naming the file", name, err)
		}
	}
}

// The whole check against a miniature upstream: every category is counted,
// and each way the tree and the registry can disagree is named in the result.
func TestCheckForkDriftAccountsForEveryFile(t *testing.T) {
	f := newForkFixture(t)
	d := f.check(t)
	if d.Status != ForkDriftOK {
		t.Fatalf("status = %s: %s", d.Status, forkProblems(d))
	}
	if !d.Comparable || d.Checked != f.commit || d.Files != 4 || d.Identical != 2 || d.Hooks != 1 || d.Absent != 1 || d.ForkOwned != 1 {
		t.Fatalf("counts = %+v", *d)
	}
	if len(d.Entries) != 2 || d.Entries[0].Path != "cmd/zrcin/drop.go" || !d.Entries[0].Absent ||
		d.Entries[1].Path != "internal/k/k.go" || d.Entries[1].Digest != f.hookDigest || d.Entries[1].Reason != "test hook" {
		t.Fatalf("entries = %+v", d.Entries)
	}
	if line := d.Entries[1].RegistryLine(); line != "hook internal/k/k.go "+f.hookDigest+" test hook" {
		t.Fatalf("registry line = %q", line)
	}
	if line := d.Entries[0].RegistryLine(); line != "absent cmd/zrcin/drop.go not carried" {
		t.Fatalf("registry line = %q", line)
	}
	if !strings.Contains(ForkDriftSummary(d), "对照 kksty/saker@"+f.commit[:7]) {
		t.Fatalf("summary = %q", ForkDriftSummary(d))
	}
}

func TestCheckForkDriftNamesEachDisagreement(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, f forkFixture)
		want   string
	}{
		"unregistered change": {
			func(t *testing.T, f forkFixture) {
				writeForkFile(t, f.fork, "cmd/zrcin/main.go", "package main\n\nfunc main() { edited() }\n")
			},
			"cmd/zrcin/main.go：内核文件与上游不同",
		},
		"unmarked hunk": {
			// The bottom change lost both its marker and its old text: more
			// than the gap away from the top marker, it is its own hunk.
			func(t *testing.T, f forkFixture) {
				writeForkFile(t, f.fork, "internal/k/k.go", kUpstream+"var Far = 1\n")
			},
			"internal/k/k.go：第 8 行的改动没有 4z 标记",
		},
		"digest moved": {
			func(t *testing.T, f forkFixture) {
				writeForkFile(t, f.fork, "internal/k/k.go", kUpstream+"const Extra = 2 // 4z\n")
			},
			"internal/k/k.go：钩子内容与登记不一致",
		},
		"back to upstream": {
			func(t *testing.T, f forkFixture) {
				writeForkFile(t, f.fork, "internal/k/k.go", "package k\n\nconst Name = \"zrcin\"\n\nfunc Keep() {}\n\n// tail\n")
			},
			"internal/k/k.go：已与上游一致，删除它的 hook 登记",
		},
		"carried but registered absent": {
			func(t *testing.T, f forkFixture) {
				writeForkFile(t, f.fork, "cmd/zrcin/drop.go", "package main\n\nfunc dropped() {}\n")
			},
			"cmd/zrcin/drop.go：已随带",
		},
		"dropped without registry": {
			func(t *testing.T, f forkFixture) {
				if err := os.Remove(filepath.Join(f.fork, "cmd", "zrcin", "main.go")); err != nil {
					t.Fatal(err)
				}
			},
			"cmd/zrcin/main.go：上游有、本仓库没有，也没有登记为 absent",
		},
		"registry names nothing": {
			func(t *testing.T, f forkFixture) {
				writeForkRegistry(t, f.fork, f.commit,
					map[string]string{"internal/k/k.go": f.hookDigest, "cmd/zrcin/nowhere.go": "0123456789ab"}, map[string]string{"cmd/zrcin/drop.go": "not carried"})
			},
			"cmd/zrcin/nowhere.go：登记了 hook，但上游没有这个文件",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newForkFixture(t)
			tc.change(t, f)
			d := f.check(t)
			if d.Status != ForkDriftMismatch || !strings.Contains(forkProblems(d), tc.want) {
				t.Fatalf("status = %s, problems:\n%s\nwant one containing %q", d.Status, forkProblems(d), tc.want)
			}
			if !strings.Contains(ForkDriftMismatchMessage(d), tc.want) {
				t.Fatalf("the mismatch message drops the problem:\n%s", ForkDriftMismatchMessage(d))
			}
		})
	}
}

// A carried file registered as absent is the mirror of a dropped one: the
// registry says it is gone while the tree still holds it.
func TestCheckForkDriftRefusesACarriedFileRegisteredAbsent(t *testing.T) {
	f := newForkFixture(t)
	writeForkFile(t, f.fork, "cmd/zrcin/drop.go", "package main\n\nfunc dropped() {}\n")
	d := f.check(t)
	if d.Status != ForkDriftMismatch || !strings.Contains(forkProblems(d), "cmd/zrcin/drop.go：已随带") {
		t.Fatalf("status = %s, problems:\n%s", d.Status, forkProblems(d))
	}
}

// The baseline has to be the pinned commit and nothing else: another commit or
// a locally modified upstream file would silently move every digest.
func TestCheckForkDriftRequiresThePinnedCleanCheckout(t *testing.T) {
	f := newForkFixture(t)
	writeForkFile(t, f.upstream, "cmd/saker/main.go", "package main\n\nfunc main() { localEdit() }\n")
	d := f.check(t)
	if d.Status != ForkDriftMismatch || d.Comparable || !strings.Contains(forkProblems(d), "本地改动") {
		t.Fatalf("a dirty upstream = %s: %s", d.Status, forkProblems(d))
	}
	// The built frontend of an upstream checkout is never compared.
	writeForkFile(t, f.upstream, "cmd/saker/main.go", "package main\n\nfunc main() { unchanged() }\n")
	writeForkFile(t, f.upstream, "internal/web/static/index.html", "<html>rebuilt</html>\n")
	if d := f.check(t); d.Status != ForkDriftOK {
		t.Fatalf("a rebuilt upstream frontend = %s: %s", d.Status, forkProblems(d))
	}
	writeForkFile(t, f.upstream, "cmd/saker/next.go", "package main\n")
	gitRun(t, f.upstream, "add", "-A")
	gitRun(t, f.upstream, "commit", "-q", "-m", "next")
	d = f.check(t)
	if d.Status != ForkDriftMismatch || d.Comparable || !strings.Contains(forkProblems(d), "登记钉的是") {
		t.Fatalf("another commit = %s: %s", d.Status, forkProblems(d))
	}
}

func TestCheckForkDriftSkipsAndFailsEarly(t *testing.T) {
	f := newForkFixture(t)
	d := CheckForkDrift(f.fork, KernelSource{Dir: filepath.Join(f.fork, "nowhere"), Found: false})
	if d.Status != ForkDriftSkipped || d.Reason == "" || !strings.Contains(ForkDriftSummary(d), "skip") {
		t.Fatalf("a missing checkout = %+v", *d)
	}
	if d := CheckForkDrift(f.fork, KernelSource{Dir: filepath.Join(t.TempDir(), "not-git"), Found: true}); d.Status != ForkDriftMismatch || len(d.Problems) == 0 {
		t.Fatalf("a checkout without git = %+v", *d)
	}
	empty := t.TempDir()
	d = CheckForkDrift(empty, KernelSource{Dir: f.upstream, Found: true})
	if d.Status != ForkDriftMismatch || !strings.Contains(forkProblems(d), ForkRegistryPath) {
		t.Fatalf("a repository without a registry = %+v", *d)
	}
}

// The lookup follows the same order as the harness source: the flag, the
// environment, the in-repo directory, the sibling.
func TestResolveKernelSourceLookupOrder(t *testing.T) {
	f := newForkFixture(t)
	root := t.TempDir()
	t.Setenv("KERNEL_UPSTREAM_DIR", "")
	if got := ResolveKernelSource(root, f.upstream); !got.Found || got.Origin != "flag -upstream-dir" {
		t.Fatalf("flag = %+v", got)
	}
	t.Setenv("KERNEL_UPSTREAM_DIR", f.upstream)
	if got := ResolveKernelSource(root, ""); !got.Found || got.Origin != "environment KERNEL_UPSTREAM_DIR" {
		t.Fatalf("environment = %+v", got)
	}
	t.Setenv("KERNEL_UPSTREAM_DIR", "")
	// A directory with a go.mod that is not the kernel's is not taken for it.
	writeForkFile(t, root, ".build/upstream-src/go.mod", "module example.test/other\n")
	if got := ResolveKernelSource(root, ""); got.Found {
		t.Fatalf("a foreign module resolved as the kernel: %+v", got)
	}
	// The kernel's module line is what makes a directory the upstream.
	writeForkFile(t, root, ".build/upstream-src/go.mod", "module "+kernelModule+"\n")
	if got := ResolveKernelSource(root, ""); !got.Found || got.Origin != "default .build/upstream-src" {
		t.Fatalf("the kernel module in the scratch directory = %+v", got)
	}
	hint := KernelCheckoutHint(root, &ForkRegistry{Repo: "kksty/saker", Commit: f.commit})
	if !strings.Contains(hint, "kksty/saker@"+f.commit[:7]) || !strings.Contains(hint, "git clone https://github.com/kksty/saker.git") {
		t.Fatalf("hint = %q", hint)
	}
}

// The real registry against the real checkout, when one is at hand. It is the
// same check the gate runs, so a developer with the upstream beside the
// repository gets the registry verified by an ordinary test run.
func TestForkDriftOfThisRepository(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(ForkRegistryPath))); err != nil {
		t.Skip("no registry beside the package")
	}
	source := ResolveKernelSource(root, "")
	if !source.Found {
		t.Skip("没有上游内核检出：go run ./cmd/zrcin-gate -check-fork-drift 查看如何取得")
	}
	d := CheckForkDrift(root, source)
	if d.Status != ForkDriftOK {
		t.Fatalf("%s", ForkDriftMismatchMessage(d))
	}
}
