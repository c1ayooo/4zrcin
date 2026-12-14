package report

// 4z fork-owned. The automatic report triggers — a recorded vulnerability, an
// engagement whose goals are all met — both start through StartAuto. It is
// Start with two differences: the run registers through TrackAuto, so the
// auto-pause its own completion trigger causes cannot cancel it, and the
// written report is handed to OnAutoReady, which publishes it. A non-empty
// fact ID scopes the run to that one finding: the kernel's report, written
// about a single conclusion. report.go carries five one-line hooks into this
// file; to a manual run (Start, Generate) every one of them is a no-op.
// StartEvalReport shares the shape and skips only the publishing.

import (
	"context"
	"errors"

	"github.com/c1ayooo/4zrcin/internal/store"
)

// ErrBusy is StartAuto's answer while another report holds the generator. It
// is a sentinel so a trigger can wait for the generator instead of reporting
// a failure the operator cannot act on.
var ErrBusy = errors.New("已有报告在生成中")

// StartAuto reserves the generator and persists a run before returning its
// receipt. The markers are written under the generator's mutex while the
// reservation is held and cleared the same way before it is released, so a
// run that is not auto always reads them empty.
func (g *Generator) StartAuto(ctx context.Context, factID string, onError func(error)) (string, error) {
	return g.startAuto(ctx, factID, false, onError)
}

// StartEvalReport generates the engagement's report for the report-eval
// command (zrcin-report-eval, reachable only in the instance's evaluation
// mode). It registers the way an automatic run does — the pause-exempt
// channel, so the auto-pause a completion trigger causes cannot cancel it —
// and never publishes: the samples are synthetic, and a written report must
// not reach a real channel through the auto path. A non-empty fact ID scopes
// the run to that one finding.
func (g *Generator) StartEvalReport(ctx context.Context, factID string, onError func(error)) (string, error) {
	return g.startAuto(ctx, factID, true, onError)
}

// startAuto is the one auto-shaped start: publish false marks the run as one
// whose written report stays on disk.
func (g *Generator) startAuto(ctx context.Context, factID string, noPublish bool, onError func(error)) (string, error) {
	if !g.reserve() {
		return "", ErrBusy
	}
	g.setAuto(factID, noPublish)
	if err := g.preflight(); err != nil {
		g.clearAuto()
		g.release()
		return "", err
	}
	run, err := g.prepareRun()
	if err != nil {
		g.clearAuto()
		g.release()
		return "", err
	}
	go func() {
		defer g.release()
		_, err := g.generate(ctx, run)
		g.clearAuto()
		if err != nil && onError != nil {
			onError(err)
		}
	}()
	return run.ID, nil
}

// auto reports whether the current run is an automatic one and, when it is
// scoped to one finding, that finding's id. Every read and write of the two
// markers goes through the generator's mutex: the API's precheck reads them
// on its own goroutine while a run may be starting.
func (g *Generator) auto() (run bool, factID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.autoRun, g.autoFact
}

func (g *Generator) setAuto(factID string, noPublish bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.autoRun, g.autoFact, g.noPublish = true, factID, noPublish
}

func (g *Generator) clearAuto() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.autoRun, g.autoFact, g.noPublish = false, "", false
}

// track is the registration channel of one run: an auto run takes TrackAuto
// when the control plane set it, and every other run takes Track.
func (g *Generator) track() func(runID string, cancel context.CancelFunc) func() string {
	if auto, _ := g.auto(); auto && g.TrackAuto != nil {
		return g.TrackAuto
	}
	return g.Track
}

// autoScope narrows the frozen snapshot to the one finding an auto run is
// about. The precheck, findings, evidence copies, snapshot.json, validation
// and the prompt's finding count all read this one value, so none of them can
// cite a conclusion — or be blocked by a broken evidence file under one — the
// report was not about. The snapshot is the store's clone; the ledger is
// untouched. The report's source digest is the one rule that reads the whole
// frozen ledger: staleness compares it with the project's current digest, and
// a digest over one finding would differ from that forever.
func (g *Generator) autoScope(db store.DB) store.DB {
	_, factID := g.auto()
	if factID == "" {
		return db
	}
	out := db
	out.Facts = nil
	for _, f := range db.Facts {
		if f.ID == factID {
			out.Facts = append(out.Facts, f)
		}
	}
	return out
}

// autoReady hands a written auto report to the publisher together with the
// finding it was about ("" for the whole engagement). A manual run, an
// evaluation run, or a generator without a publisher publishes nothing.
func (g *Generator) autoReady(meta Meta) {
	g.mu.Lock()
	auto, factID, quiet := g.autoRun, g.autoFact, g.noPublish
	g.mu.Unlock()
	if auto && !quiet && g.OnAutoReady != nil {
		g.OnAutoReady(meta, factID)
	}
}
