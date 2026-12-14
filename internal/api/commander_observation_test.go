package api

import (
	"context"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// commanderChildExec returns one observed child session, the way a real
// commander round that delegated through the harness's native subagent tool
// does. The child is async: its terminal and usage can arrive after the round
// settled.
type commanderChildExec struct{ *commanderExec }

func (e *commanderChildExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	res, err := e.commanderExec.Run(ctx, req, emit)
	if err != nil {
		return res, err
	}
	child := executor.ChildSession{
		SessionID:        "child-1",
		ParentToolCallID: "call-1",
		RunMode:          "background",
		ContextMode:      "fresh",
		Usage:            executor.ChildUsage{Tokens: 5, UsageKnown: true},
		Turns:            []executor.ChildTurn{{ID: "turn-1", Usage: executor.ChildUsage{Tokens: 5, UsageKnown: true}}},
	}
	res.ObservationCursor = "cursor-0"
	res.ParentToolCalls = []string{"call-1"}
	res.Children = []executor.ChildSession{child}
	res.ChildUsage = child.Usage
	return res, nil
}

// A commander round is a harness session too and can use the native subagent
// tool. Its async children report after the round, so the commander path must
// start the same settled-run projection intent runs use; before this it only
// recorded the delegation observation at round time and the late terminal/usage
// were never read back.
func TestCommanderRoundProjectsObservedChildrenForLateBackfill(t *testing.T) {
	s, _, st := newCommanderServer(t)
	s.Exec = &commanderChildExec{commanderExec: &commanderExec{}}
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮\nboard"), false); err != nil {
		t.Fatal(err)
	}
	var commander model.Run
	found := false
	for _, run := range st.Runs() {
		if run.Purpose == "commander" {
			commander, found = run, true
			break
		}
	}
	if !found {
		t.Fatal("commander run missing")
	}
	if commander.Observation == nil {
		t.Fatalf("commander run has no child projection: %+v", commander)
	}
	if len(commander.Observation.Children) != 1 || commander.Observation.Children["child-1"].SessionID != "child-1" {
		t.Fatalf("projection children = %+v", commander.Observation.Children)
	}
	if commander.ChildUsage == nil || commander.ChildUsage.Tokens != 5 {
		t.Fatalf("child usage = %+v", commander.ChildUsage)
	}
}
