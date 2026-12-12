package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// The operator's pre-generation note is a writing preference, not a fact. Two
// regressions are pinned: it reaches the writer's prompt (so it can affect the
// prose) and it is saved verbatim in report.json (so a reader can trace what
// the writer was asked). It must never be invented by the model or dropped on
// the way to the run.
func TestInstructionsReachPromptAndReportMeta(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	note := "复现步骤按时间排序，凭据类结论放正文最前"
	var capturedPrompt string
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		capturedPrompt = req.Prompt
		writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot}

	meta, err := g.generateRun(context.Background(), runSpec{instructions: note})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(capturedPrompt, "## 操作员的附加要求") || !strings.Contains(capturedPrompt, note) {
		t.Fatalf("instructions did not reach the writing prompt:\n%s", capturedPrompt)
	}
	if meta.Instructions != note {
		t.Fatalf("meta.Instructions = %q, want %q", meta.Instructions, note)
	}
	// 落盘留痕：report.json 里能读到原样要求，不只在返回的内存对象里。
	b, err := os.ReadFile(filepath.Join(g.Dir(meta.ID), MetaFile))
	if err != nil {
		t.Fatal(err)
	}
	var disk struct {
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(b, &disk); err != nil {
		t.Fatal(err)
	}
	if disk.Instructions != note {
		t.Fatalf("on-disk instructions = %q, want %q", disk.Instructions, note)
	}
}

// An empty note must not produce an empty "附加要求" heading — a heading with
// nothing under it is an invitation for the model to guess what was requested.
func TestNoEmptyInstructionsSection(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	var capturedPrompt string
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		capturedPrompt = req.Prompt
		writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot}
	meta, err := g.generateRun(context.Background(), runSpec{instructions: "   "})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(capturedPrompt, "操作员的附加要求") {
		t.Fatal("whitespace-only note produced an empty instructions section")
	}
	if meta.Instructions != "" {
		t.Fatalf("whitespace-only note should not be saved, got %q", meta.Instructions)
	}
}
