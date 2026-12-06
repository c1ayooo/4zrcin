package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// seedCaseForTests lays out the case files a dispatch writes before Exec.Run.
func seedCaseForTests(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".zrcin/identity.json", `{"api_base":"http://x","project_id":"p1","intent_id":"in_1"}`)
	write(".zrcin/auth", "Authorization: Bearer tok\n")
	write(".zrcin/run-input.json", `{"run_id":"r1","state":"ready"}`)
	write(".zrcin/inputs/r1/.zrcin/graph.json", `{"nodes":[]}`)
	write(".zrcin/inputs/r1/.zrcin/context.json", `{"facts":[]}`)
	write(".zrcin/inputs/r1/.zrcin/focus.json", `{"pages":[".zrcin/inputs/r1/.zrcin/focus/page-1.json"]}`)
	write(".zrcin/inputs/r1/.zrcin/focus/page-1.json", `{"facts":[]}`)
	write(".zrcin/briefs/r1.md", "任务书")
	write(".zrcin/access/index.json", `[]`)
	write(".zrcin/skills/collaborate/SKILL.md", "# collaborate")
	write(".zrcin/facts.jsonl", "")
	write(".zrcin/worker-note.md", "上一轮的笔记")
	write(".zrcin/kb/entries/entry.json", `{"title":"kb"}`)
	return work
}

func seedPaths(t *testing.T, work, runID string, resume bool) []string {
	t.Helper()
	ext, err := seedCaseInputs(work, runID, resume)
	if err != nil {
		t.Fatalf("seedCaseInputs: %v", err)
	}
	if ext == nil {
		return nil
	}
	files, err := payloads.ParseCaseSeed(ext)
	if err != nil {
		t.Fatalf("parse back: %v", err)
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return paths
}

// A fresh dispatch seeds every file the executor reads at turn start, each at
// its case-relative path — the same relative paths the brief and the run-input
// manifest name, so they resolve in the node's workspace too.
func TestSeedPlanCoversTurnStartInputs(t *testing.T) {
	work := seedCaseForTests(t)
	got := strings.Join(seedPaths(t, work, "r1", false), "\n")
	for _, want := range []string{
		".zrcin/identity.json",
		".zrcin/auth",
		".zrcin/run-input.json",
		".zrcin/inputs/r1/.zrcin/graph.json",
		".zrcin/inputs/r1/.zrcin/focus/page-1.json",
		".zrcin/briefs/r1.md",
		".zrcin/access/index.json",
		".zrcin/skills/collaborate/SKILL.md",
		".zrcin/facts.jsonl",
		".zrcin/worker-note.md",
		".zrcin/kb/entries/entry.json",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("seed plan misses %s; got:\n%s", want, got)
		}
	}
	if strings.Contains(got, "aop-session") {
		t.Fatalf("the control-plane session marker must not be seeded:\n%s", got)
	}
}

// A resumed turn re-seeds only what the control plane authors per run. The
// accumulating files (facts.jsonl, worker note) and the knowledge base live in
// the node's workspace already; overwriting them from the control-plane mirror
// could erase node-side lines the evidence channel has not delivered yet.
func TestSeedPlanOnResumeSkipsAccumulatedFiles(t *testing.T) {
	work := seedCaseForTests(t)
	got := strings.Join(seedPaths(t, work, "r1", true), "\n")
	for _, want := range []string{".zrcin/identity.json", ".zrcin/run-input.json", ".zrcin/briefs/r1.md", ".zrcin/skills/collaborate/SKILL.md"} {
		if !strings.Contains(got, want) {
			t.Fatalf("resume seed misses %s; got:\n%s", want, got)
		}
	}
	for _, absent := range []string{".zrcin/facts.jsonl", ".zrcin/worker-note.md", ".zrcin/kb/entries/entry.json"} {
		if strings.Contains(got, absent) {
			t.Fatalf("resume seed must not carry %s; got:\n%s", absent, got)
		}
	}
}

// Crossing a wire limit fails the pack with the file and the budget named —
// no truncation, no silent drop.
func TestSeedPlanOverLimitFailsNamingTheFile(t *testing.T) {
	work := t.TempDir()
	big := strings.Repeat("x", payloads.MaxSeedFileBytes+1)
	if err := os.MkdirAll(filepath.Join(work, ".zrcin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".zrcin", "worker-note.md"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := seedCaseInputs(work, "r1", false)
	if err == nil || !strings.Contains(err.Error(), "worker-note.md") || !strings.Contains(err.Error(), "单文件上限") {
		t.Fatalf("err = %v, want the single-file refusal naming the file", err)
	}
}

// A project with no case state (no collaboration, no inputs) seeds nothing:
// the extension stays absent instead of an empty payload.
func TestSeedPlanEmptyCaseYieldsNoExtension(t *testing.T) {
	work := t.TempDir()
	ext, err := seedCaseInputs(work, "r1", false)
	if err != nil {
		t.Fatalf("seedCaseInputs: %v", err)
	}
	if ext != nil {
		t.Fatalf("empty case must not produce an extension: %v", ext.GetTypeUrl())
	}
}

// The dispatch node decision reads the declaration off the node list; an
// unknown or unresolvable node keeps the historical shared reading.
func TestNodeSharesCaseResolution(t *testing.T) {
	falsy, truthy := false, true
	ex := fakeNodeAware{nodes: []executor.NodeInfo{
		{ID: "local"},
		{ID: "remote", SharedCase: &falsy},
		{ID: "explicit", SharedCase: &truthy},
	}}
	cases := []struct {
		requested string
		shared    bool
	}{
		{"", true},
		{"local", true},
		{"remote", false},
		{"explicit", true},
		{"ghost", true},
	}
	for _, c := range cases {
		if got := executor.NodeSharesCase(ex, c.requested); got != c.shared {
			t.Fatalf("nodeSharesCase(%q) = %v, want %v", c.requested, got, c.shared)
		}
	}
}

type fakeNodeAware struct{ nodes []executor.NodeInfo }

func (f fakeNodeAware) Name() string { return "fake" }
func (f fakeNodeAware) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	return executor.Result{}, nil
}
func (f fakeNodeAware) Nodes() []executor.NodeInfo          { return f.nodes }
func (f fakeNodeAware) ResolveNode(requested string) string { return requested }
