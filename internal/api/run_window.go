package api

import (
	"context"
	"log"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// runWindowTickInterval bounds how long the engagement may keep executing
// after its window closes. Window boundaries are whole minutes in the
// window's own time zone (runwindow HH:MM), so 15s caps the overshoot at a
// quarter minute while costing four wall-clock checks per project per minute
// — nothing the ledger or the decider would notice. Requests never trigger
// the check: a project with no traffic still pauses when the window closes.
const runWindowTickInterval = 15 * time.Second

// SetRunWindow arms the project's window. The schedule must have passed
// runwindow.Validate (the settings API validates before storing, the boot
// path validates what the manifest carries); now is injectable so tests drive
// the clock instead of sleeping, nil keeps time.Now. The baseline verdict is
// recorded here, so the first tick reacts only to a real transition.
func (s *Server) SetRunWindow(schedule *runwindow.Schedule, now func() time.Time) {
	s.runWindowMu.Lock()
	defer s.runWindowMu.Unlock()
	s.runWindow = schedule
	if now == nil {
		now = time.Now
	}
	s.runWindowNow = now
	// A stored-but disabled window is armed but restricts nothing: Enabled
	// answers that directly, and Allows stays true for it forever.
	if schedule != nil && schedule.Enabled() {
		s.runWindowLastAllowed = schedule.Allows(now())
		return
	}
	s.runWindowLastAllowed = true
}

// WatchRunWindow runs the per-project clock until the project's context ends
// (delete cancels the kit context; instance exit ends the process). Each tick
// only acts on a transition: closing pauses, opening resumes a pause the
// window itself wrote.
func (s *Server) WatchRunWindow(ctx context.Context) {
	ticker := time.NewTicker(runWindowTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runWindowTick()
		}
	}
}

// CheckRunWindowMount applies the window once at attach: a project mounted
// outside its window starts paused with the run_window cause; a project
// inside its window is untouched by the window. The hub calls it after the
// runtime is armed (and, on the boot path, after the restart recovery had its
// say).
func (s *Server) CheckRunWindowMount() {
	schedule, allowed, now := s.runWindowVerdict()
	if schedule == nil || allowed {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.runWindowMu.Lock()
	s.runWindowLastAllowed = false
	s.runWindowMu.Unlock()
	s.pauseForRunWindowLocked(schedule.NextSwitch(now))
}

// ApplyRunWindowChange re-judges the window immediately after a config
// update, equivalent to one tick under the new table: the baseline resets to
// the current verdict, an allowed (or disabled or cleared) table resumes a
// run_window pause through the same path the window-open tick uses, and a
// table that does not allow right now pauses an unpaused project at once
// instead of waiting for the next tick. A project must never sit paused "by
// the window" with no window, nor run on inside a window that just closed.
func (s *Server) ApplyRunWindowChange() {
	schedule, allowed, now := s.runWindowVerdict()
	s.runWindowMu.Lock()
	if schedule != nil {
		s.runWindowLastAllowed = allowed
	}
	s.runWindowMu.Unlock()
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	if allowed {
		s.resumeForRunWindowLocked()
		return
	}
	s.pauseForRunWindowLocked(schedule.NextSwitch(now))
}

// runWindowVerdict returns the schedule with its current allowed verdict;
// schedule == nil means no armed window and nothing to do.
func (s *Server) runWindowVerdict() (*runwindow.Schedule, bool, time.Time) {
	s.runWindowMu.Lock()
	defer s.runWindowMu.Unlock()
	// A disabled window never flips Allows, so the transition check below
	// stays silent for it; only a missing or disabled schedule means "nothing
	// armed".
	if s.runWindow == nil || !s.runWindow.Enabled() || s.runWindowNow == nil {
		return nil, true, time.Time{}
	}
	now := s.runWindowNow()
	return s.runWindow, s.runWindow.Allows(now), now
}

func (s *Server) runWindowTick() {
	schedule, allowed, now := s.runWindowVerdict()
	if schedule == nil {
		return
	}
	s.runWindowMu.Lock()
	previous := s.runWindowLastAllowed
	s.runWindowLastAllowed = allowed
	s.runWindowMu.Unlock()
	if previous == allowed {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	if allowed {
		s.resumeForRunWindowLocked()
		return
	}
	s.pauseForRunWindowLocked(schedule.NextSwitch(now))
}

// pauseForRunWindowLocked stops dispatch, the commander and the executing
// runs when the window closes — the same machinery as the provider-fault
// pause, minus the account chain (a window is not a gateway failure the route
// could absorb) and with the intent-only cancel: report and review runs keep
// writing, they are not outbound execution. The pause persists with the
// run_window cause so the window-open transition can recognise its own pause
// after a restart. The caller holds controlMu.
func (s *Server) pauseForRunWindowLocked(next time.Time) {
	if s.paused.Load() {
		return
	}
	id := ""
	if s.Project != nil {
		id = s.Project.ID
	}
	s.SetPaused(true)
	if err := s.setProjectPausedKind(true, project.PauseKindRunWindow); err != nil {
		log.Printf("run_window: %s 窗口暂停落盘失败：%v（运行态仍暂停）", id, err)
	}
	s.pauseCause = pauseCauseRunWindow
	reason := runWindowPauseReason()
	if s.Decider != nil {
		s.Decider.PauseFor(reason)
	}
	canceled := s.CancelIntentRunsWithCause(model.CancelCausePause, reason)
	log.Printf("run_window: project=%s paused canceled_runs=%d next_start=%s", id, canceled, next.Format(time.RFC3339))
}

// runWindowPauseReason is the operator-facing pause sentence. The next start
// instant travels only through the structured run_window_next_start field;
// prose never embeds a timestamp the console would have to strip.
func runWindowPauseReason() string {
	return "运行窗口已到暂停时间，到启动时间后自动恢复"
}

// resumeForRunWindowLocked resumes only a pause the window itself wrote: an
// operator pause, a model fault, a restart pause or a not-yet-started project
// stays parked for a human, and an operator who resumed outside the window
// will be paused again at the next close. It walks the operator's resume path
// — persist first, then the runtime half — so the model-fault dedupe reset and
// the redispatch behave exactly like 继续项目. The caller holds controlMu.
func (s *Server) resumeForRunWindowLocked() bool {
	if !s.paused.Load() || s.projectStateLocked().Kind != pauseKindRunWindow {
		return false
	}
	id := ""
	if s.Project != nil {
		id = s.Project.ID
	}
	if err := s.setProjectPausedKind(false, ""); err != nil {
		log.Printf("run_window: %s 窗口恢复落盘失败：%v（项目保持暂停）", id, err)
		return false
	}
	s.resumeProjectLocked("run_window_opened")
	return true
}

// RunWindowNextStart is the RFC3339 instant the window next opens, carrying
// the window's own time-zone offset; empty while the current pause is not the
// window's (the console reads it next to state.kind, never on its own). The
// instant is computed at call time from the armed schedule, so a value the
// console shows is the verdict of the moment it read the state — the next
// tick may already know a different boundary after a config change.
func (s *Server) RunWindowNextStart() string {
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	if s.projectStateLocked().Kind != pauseKindRunWindow {
		return ""
	}
	return s.runWindowNextStartValue()
}

// runWindowNextStartValue formats the schedule's next switch. Callers hold
// controlMu (projectStateLocked) or have already checked the pause kind. The
// two locks never nest here in the other order: runWindowMu is only ever
// taken while controlMu is held or free, never the reverse, so the state
// read and the schedule read cannot deadlock.
func (s *Server) runWindowNextStartValue() string {
	s.runWindowMu.Lock()
	schedule, nowFn := s.runWindow, s.runWindowNow
	s.runWindowMu.Unlock()
	if schedule == nil || nowFn == nil {
		return ""
	}
	next := schedule.NextSwitch(nowFn())
	if next.IsZero() {
		return ""
	}
	return next.Format(time.RFC3339)
}

// setModelFaultClass records which llmfail class produced the current
// provider pause; cleared wherever the project un-pauses.
func (s *Server) setModelFaultClass(class string) {
	s.modelFaultClassMu.Lock()
	s.modelFaultClass = class
	s.modelFaultClassMu.Unlock()
}

// ModelFaultClassOf returns the class behind the current provider pause;
// empty when there is none (the state endpoint reads it for
// model_fault_class).
func (s *Server) ModelFaultClassOf() string {
	s.modelFaultClassMu.Lock()
	defer s.modelFaultClassMu.Unlock()
	return s.modelFaultClass
}
