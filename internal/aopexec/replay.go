package aopexec

// Replay folding for a run whose host turn outlived the control plane.
//
// A local host keeps executing after a crash of the process that started the
// turn. The real terminal is therefore already in Hub history while the ledger
// row still says running. Replay turns a session's recorded events back into the
// Result the live executor would have reported, using the same event mapping and
// absorb path as the live stream so the two cannot drift.

import (
	"strings"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/executor"
)

// Replay folds the events of one session into the Result of the run's tracked
// turn. It returns the result, whether that turn has a turn_ended, and the last
// event id seen for the turn.
//
// Only the named turn is folded: an earlier turn's terminal must never settle
// this run (the live executor's turn filter exists for the same reason, and a
// resumed session replays its whole history). An empty turnID degrades to the
// session's latest closed turn because a case pointer can be written before the
// host reports the accepted turn id; that fallback refuses to infer a terminal
// while a newer turn has been started.
func Replay(events []*pb.Event, turnID string) (executor.Result, bool, string) {
	var res executor.Result
	finalized, lastID := ReplayInto(&res, events, turnID)
	return res, finalized, lastID
}

// ReplayInto is Replay into a caller-owned Result. A boot observer re-reads the
// same turn from its startup cursor on every poll, so it folds into a fresh
// Result and uses this form to keep one fold path; folding all events (instead
// of merging poll deltas) is what keeps the usage one authoritative total.
func ReplayInto(res *executor.Result, events []*pb.Event, turnID string) (finalized bool, lastID string) {
	if res == nil {
		return false, ""
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		turnID = latestClosedTurn(events)
		if turnID == "" {
			return false, ""
		}
	}
	for _, ev := range events {
		if ev.GetTurnId() != turnID {
			continue
		}
		if id := ev.GetId(); id != "" {
			lastID = id
		}
		// Events is the number of folded events: the live counter also counts
		// the prompt and any synthesized message, which a replay cannot see.
		res.Events++
		absorb(res, event(ev))
		if ev.GetTurnEnded() != nil {
			finalized = true
		}
	}
	return finalized, lastID
}

// latestClosedTurn returns the session's newest turn only when it is closed. A
// turn_started after the last turn_ended means a turn is still in flight, so no
// terminal may be inferred from the older end.
func latestClosedTurn(events []*pb.Event) string {
	open, closed := "", ""
	for _, ev := range events {
		id := ev.GetTurnId()
		if id == "" {
			continue
		}
		switch ev.GetPayload().(type) {
		case *pb.Event_TurnStarted:
			open = id
		case *pb.Event_TurnEnded:
			if open == id {
				open = ""
			}
			closed = id
		}
	}
	if open != "" {
		return ""
	}
	return closed
}
