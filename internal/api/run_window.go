package api

// 4z product file. 运行窗口（4zcontrol/runwindow）：项目每天的授权执行时段。
// 窗口关闭时项目按 run_window 暂停——停派发、停指挥官、取消对外执行（意图运行
// 与复测运行），报告与复核运行照常；窗口打开时只恢复窗口自己写下的暂停，其它
// 暂停留给操作员。暂停原因落清单（PauseKindRunWindow），重启后仍认得出是窗口
// 暂停。配置存项目清单，读写走项目面的 /api/run-window。

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

const (
	pauseKindRunWindow  = project.PauseKindRunWindow
	pauseCauseRunWindow = "run_window"

	// runWindowTickInterval bounds how long the engagement may keep executing
	// after its window closes. Window boundaries are whole minutes in the
	// window's own time zone (runwindow HH:MM), so 15s caps the overshoot at a
	// quarter minute. Requests never trigger the check: a project with no
	// traffic still pauses when the window closes.
	runWindowTickInterval = 15 * time.Second
)

// SetRunWindow arms the project's window. The schedule has passed
// runwindow.Validate (the settings route validates before storing, the boot
// path validates what the manifest carries); now is injectable so tests drive
// the clock instead of sleeping, nil keeps time.Now. The baseline verdict is
// recorded here, so the first tick reacts only to a real transition.
func (s *Server) SetRunWindow(schedule *runwindow.Schedule, now func() time.Time) {
	ps := s.ProductState()
	ps.runWindowMu.Lock()
	defer ps.runWindowMu.Unlock()
	ps.runWindow = schedule
	if now == nil {
		now = time.Now
	}
	ps.runWindowNow = now
	// A disabled window is armed but restricts nothing: it never flips Allows,
	// so the transition check stays silent for it.
	if schedule != nil && schedule.Enabled() {
		ps.runWindowLastAllowed = schedule.Allows(now())
		return
	}
	ps.runWindowLastAllowed = true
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

// CheckRunWindowMount applies the window once when a runtime is attached: a
// project mounted outside its window is paused with the run_window cause; a
// project paused by the window and mounted inside it is resumed — a restart
// must not leave the engagement parked until the next daily boundary. Every
// other pause is left to a human.
func (s *Server) CheckRunWindowMount() {
	schedule, allowed, now := s.runWindowVerdict()
	if schedule == nil {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	if allowed {
		s.resumeForRunWindowLocked()
		return
	}
	ps := s.ProductState()
	ps.runWindowMu.Lock()
	ps.runWindowLastAllowed = false
	ps.runWindowMu.Unlock()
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
	ps := s.ProductState()
	ps.runWindowMu.Lock()
	if schedule != nil {
		ps.runWindowLastAllowed = allowed
	}
	ps.runWindowMu.Unlock()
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
	ps := s.ProductState()
	ps.runWindowMu.Lock()
	defer ps.runWindowMu.Unlock()
	if ps.runWindow == nil || !ps.runWindow.Enabled() || ps.runWindowNow == nil {
		return nil, true, time.Time{}
	}
	now := ps.runWindowNow()
	return ps.runWindow, ps.runWindow.Allows(now), now
}

func (s *Server) runWindowTick() {
	schedule, allowed, now := s.runWindowVerdict()
	if schedule == nil {
		return
	}
	ps := s.ProductState()
	ps.runWindowMu.Lock()
	previous := ps.runWindowLastAllowed
	ps.runWindowLastAllowed = allowed
	ps.runWindowMu.Unlock()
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

// pauseForRunWindowLocked stops dispatch, the commander and the outbound runs
// when the window closes. The pause persists with the run_window cause so the
// window-open transition can recognise its own pause after a restart. The
// caller holds controlMu.
func (s *Server) pauseForRunWindowLocked(next time.Time) {
	if s.paused.Load() {
		return
	}
	// Record the structured cause before the gate flips: a reader that sees
	// paused=true must never have to wait for the cause to be written.
	s.pauseCause = pauseCauseRunWindow
	s.SetPaused(true)
	if err := s.setProjectPausedKind(true, pauseKindRunWindow); err != nil {
		log.Printf("run_window: %s 窗口暂停落盘失败：%v（运行态仍暂停）", s.projectIDOrEmpty(), err)
	}
	reason := runWindowPauseReason()
	if s.Decider != nil {
		s.Decider.PauseFor(reason)
	}
	canceled := s.cancelOutbound(model.CancelCausePause, reason)
	log.Printf("run_window: project=%s paused canceled_runs=%d next_start=%s", s.projectIDOrEmpty(), canceled, next.Format(time.RFC3339))
}

func (s *Server) projectIDOrEmpty() string {
	if s.Project == nil {
		return ""
	}
	return s.Project.ID
}

// cancelOutbound stops the runs a window boundary owns. Without a lifecycle
// service (a bare test server) nothing is registered to stop.
func (s *Server) cancelOutbound(cause, reason string) int {
	if s.Lifecycle == nil {
		return 0
	}
	return s.Lifecycle.CancelOutboundWithCause(cause, reason)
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
// — persist first, then the runtime half — so the redispatch behaves exactly
// like 继续项目. The caller holds controlMu.
func (s *Server) resumeForRunWindowLocked() bool {
	if !s.paused.Load() || s.projectStateLocked().Kind != pauseKindRunWindow {
		return false
	}
	if err := s.setProjectPausedKind(false, ""); err != nil {
		log.Printf("run_window: %s 窗口恢复落盘失败：%v（项目保持暂停）", s.projectIDOrEmpty(), err)
		return false
	}
	s.resumeProjectLocked("run_window_opened")
	return true
}

// runWindowNextStartValue formats the schedule's next switch; empty without an
// armed schedule. Called from projectStateLocked, i.e. with controlMu held or
// free; runWindowMu is only ever taken while controlMu is held or free, never
// the reverse, so the state read and the schedule read cannot deadlock.
func (s *Server) runWindowNextStartValue() string {
	ps := s.ProductState()
	ps.runWindowMu.Lock()
	schedule, nowFn := ps.runWindow, ps.runWindowNow
	ps.runWindowMu.Unlock()
	if schedule == nil || nowFn == nil {
		return ""
	}
	next := schedule.NextSwitch(nowFn())
	if next.IsZero() {
		return ""
	}
	return next.Format(time.RFC3339)
}

// reasonPausedRunWindow is the 继续 contract's code for the window's own
// pause. Like the kernel's reason codes it may not change once the console
// reads it; the prose may.
const reasonPausedRunWindow = "paused_run_window"

// runWindowResumeAction is the 继续 action while the window is closed. Without
// it the window pause would fall through to the kernel's default and read as a
// manual pause; 继续 is available (it clears the pause until the window closes
// again), and the next start still travels in run_window_next_start.
func runWindowResumeAction() ProjectAction {
	return ProjectAction{
		ID:         actionResume,
		Enabled:    true,
		ReasonCode: reasonPausedRunWindow,
		Reason:     "运行窗口外暂停：到启动时间会自动恢复，也可以现在继续",
	}
}

type runWindowSettings struct {
	// RunWindow is the stored config, exactly as the manifest holds it; null
	// means no window.
	RunWindow *runwindow.Config `json:"run_window"`
}

// getRunWindow handles GET /api/run-window.
func (s *Server) getRunWindow(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, runWindowSettings{RunWindow: s.Project.RunWindowConfig()})
}

// putRunWindow handles PUT /api/run-window: the body is {"run_window":
// <config>|null}. The config is validated whole before anything persists, so a
// bad field keeps the previous window untouched; a cleared or disabled window
// releases its own pause at once, a window that does not allow right now
// pauses at once.
func (s *Server) putRunWindow(w http.ResponseWriter, r *http.Request) {
	if s.Project == nil {
		writeErr(w, http.StatusConflict, "独立服务没有项目清单，无法保存运行窗口")
		return
	}
	var in struct {
		RunWindow json.RawMessage `json:"run_window"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || len(in.RunWindow) == 0 {
		writeErr(w, http.StatusBadRequest, `请求体需要 {"run_window": {…}} 或 {"run_window": null}`)
		return
	}
	var stored *runwindow.Config
	if string(in.RunWindow) != "null" {
		var cfg runwindow.Config
		if err := json.Unmarshal(in.RunWindow, &cfg); err != nil {
			writeErr(w, http.StatusBadRequest, "run_window 不是合法的 JSON 对象")
			return
		}
		if _, err := runwindow.Validate(cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		stored = &cfg
	}
	// A settings save and a delete end at the same manifest: hold the
	// project's lifecycle lock for the write, as the hub's settings save does.
	unlock, locked := s.Project.TryLockLifecycle()
	if !locked {
		writeErr(w, http.StatusConflict, "项目正在执行另一个操作（保存或删除），稍后重试")
		return
	}
	defer unlock()
	if err := s.Project.SetRunWindow(stored); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败："+err.Error())
		return
	}
	schedule, err := s.Project.RunWindowSchedule()
	if err != nil {
		// Unreachable after Validate above; the stored config is what was just
		// validated, so an error here means the manifest and the validator
		// disagree, and the operator must see it rather than run on a stale table.
		writeErr(w, http.StatusInternalServerError, "保存的配置没有通过校验："+err.Error())
		return
	}
	s.SetRunWindow(schedule, nil)
	s.ApplyRunWindowChange()
	writeJSON(w, http.StatusOK, runWindowSettings{RunWindow: stored})
}
