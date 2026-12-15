package store

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// RoundProgress records evidence and intent transitions since the previous counted round.
//
// It carries three counters instead of one "progress" boolean, because a
// dead-end note, a scan result and an accepted result all used to look alike:
//
//   - Activity is executor motion (the run event counter, tool calls included).
//     It is never progress: a retry loop has high activity.
//   - Knowledge is new shared memory (fact rows and evidence rows). A dead-end
//     note is knowledge — it must be shared — but it is not acceptance.
//   - Acceptance is new acceptance evidence: a first valid current proof, a
//     closed direction, or a goal completion receipt.
//
// Only Acceptance ends a dry episode. Counting every new fact let one "卡点
// note" reset the watchdog while the direction produced nothing acceptable
// (b-02, 2026-11-24). All counters are derived from the journal's write order
// (Change.Seq / created_at), never from the writer-supplied observed_at, which
// a late declaration can backfill.
type RoundProgress struct {
	Rounds        int
	Escalate      bool
	Activity      int
	Knowledge     int
	Acceptance    int
	NewFacts      int
	NewEvidence   int
	NewProofs     int
	NewReceipts   int
	NewIntents    int
	ClosedIntents int
	// Intent changes accumulated across the current no-progress episode.
	Opened  int
	Parked  int
	Stopped int
}

// ObserveDecisionRound records one decision round against the journal watermark
// the previous round consumed. The watermark and the counter live in Memory,
// not in the runner, so a restart preserves the count. It writes through
// flushNoRev because bookkeeping must not wake the commander (the same reason
// ReviewCursors and the attention checkpoint use it).
//
// The caller decides which rounds count. A handoff round deliberately
// dispatches nothing, and a round that never reached the model is not a
// decision, so neither may advance this counter (see decider.Runner).
func (s *Store) ObserveDecisionRound(limit int) (RoundProgress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mem := Memory{Epoch: s.readEpoch, Checkpoints: map[string]Checkpoint{}}
	if s.db.Memory != nil {
		mem = *s.db.Memory
	}
	out := RoundProgress{}
	firstProofs := make(map[string]struct{})
	facts := make(map[string]model.Fact, len(s.db.Facts))
	for _, f := range s.db.Facts {
		facts[f.ID] = f
	}
	// Reviews are appended in ledger order. Find the first qualifying receipt
	// for each current claim, even if it predates this round's watermark.
	proved := make(map[string]bool)
	for i := range s.db.Reviews {
		review := s.db.Reviews[i]
		if proved[review.FactID] {
			continue
		}
		if _, ok := model.CurrentProof(facts[review.FactID], s.db.Reviews[i:i+1]); ok {
			proved[review.FactID] = true
			firstProofs[review.ID] = struct{}{}
		}
	}
	for _, c := range mem.History {
		if c.Seq <= mem.StallThrough {
			continue
		}
		switch {
		case c.Kind == "fact" && c.Operation == "create":
			out.NewFacts++
		case c.Kind == "evidence" && c.Operation == "create":
			out.NewEvidence++
		case c.Kind == "intent" && c.Operation == "create":
			out.NewIntents++
		case c.Kind == "goal" && (c.Operation == "create" || c.Operation == "update"):
			// A goal receipt is the explicit acceptance record: it must cite
			// evidence and the facts it rests on. Creation of an unmet goal is
			// not acceptance.
			var row model.Goal
			if json.Unmarshal(c.Value, &row) == nil && row.Met {
				out.NewReceipts++
			}
		case c.Kind == "review" && c.Operation == "create":
			if _, ok := firstProofs[c.ID]; ok {
				out.NewProofs++
			}
		case c.Kind == "intent" && c.Operation == "update" && slices.Contains(c.Fields, "status"):
			var row model.Intent
			if json.Unmarshal(c.Value, &row) != nil {
				continue
			}
			switch row.Status {
			case model.StatusDone:
				out.ClosedIntents++
			case model.StatusParked:
				mem.StallParked++
			case model.StatusPending:
				// A stopped pending direction (operator/watchdog stop, or the
				// last run's failure) is work waiting for a decision.
				if row.StoppedBy != "" || row.StoppedReason != "" {
					mem.StallStopped++
				}
			}
		}
	}
	// Activity is the run event counter delta. The first counted round reports
	// the ledger's cumulative events: there is no earlier watermark, and a zero
	// would hide every run that had already moved. The base is durable, so a
	// restart continues the same delta instead of replaying it.
	totalEvents := 0
	for _, r := range s.db.Runs {
		totalEvents += r.Events
	}
	out.Activity = totalEvents - mem.StallActivityBase
	if out.Activity < 0 {
		// Runs settled or were reconciled downward across a restart: the old
		// base is no longer a floor. Re-anchor instead of reporting a negative.
		out.Activity = 0
	}
	mem.StallActivityBase = totalEvents
	out.Knowledge = out.NewFacts + out.NewEvidence
	out.Acceptance = out.NewProofs + out.ClosedIntents + out.NewReceipts
	progressed := out.Acceptance > 0
	if progressed {
		mem.StallRounds = 0
		mem.StallDirections = 0
		mem.StallParked, mem.StallStopped = 0, 0
		// A stall episode ends here: the next dry run starts a fresh episode
		// and may escalate again once it has earned a full limit.
		mem.StallEscalated = false
	} else {
		mem.StallRounds++
		mem.StallDirections += out.NewIntents
	}
	out.Opened = mem.StallDirections
	out.Parked, out.Stopped = mem.StallParked, mem.StallStopped
	out.Rounds = mem.StallRounds
	if !progressed && limit > 0 && mem.StallRounds >= limit && !mem.StallEscalated {
		// One visible alert per stall episode: the flag is durable, so neither
		// the following round nor a restart repeats the same escalation.
		mem.StallEscalated = true
		out.Escalate = true
	}
	now := time.Now().UTC()
	// 4z: 决策轮序列追加一格（rounds.go）。必须在写入本轮 LastRoundAt 之前调用：
	// 这一格的窗口起点是上一计入轮的观察时间，覆写之后窗口就空了。
	appendRoundCell(&mem, out, s.db.Runs, now)
	mem.LastRoundActivity, mem.LastRoundKnowledge, mem.LastRoundAcceptance = out.Activity, out.Knowledge, out.Acceptance
	mem.LastRoundAt = &now
	mem.StallThrough = mem.Seq
	s.db.Memory = &mem
	return out, s.flushNoRev("memory")
}

// StallRounds is the durable consecutive no-progress count. It is read when a
// runner starts so the console shows the reason a direction went quiet before
// the current process existed.
func (s *Store) StallRounds() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil {
		return 0
	}
	return s.db.Memory.StallRounds
}
