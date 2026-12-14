package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func mustWindowSchedule(t *testing.T, cfg runwindow.Config) *runwindow.Schedule {
	t.Helper()
	schedule, err := runwindow.Validate(cfg)
	if err != nil {
		t.Fatalf("Validate(%+v): %v", cfg, err)
	}
	return &schedule
}

// armWindow arms the server's window with a caller-driven clock; the clock is
// a pointer so tests jump time instead of sleeping.
func armWindow(t *testing.T, s *Server, cfg runwindow.Config, clock *time.Time) {
	t.Helper()
	s.SetRunWindow(mustWindowSchedule(t, cfg), func() time.Time { return *clock })
}

func utcWindow(start, pause string) runwindow.Config {
	return runwindow.Config{
		Version:   runwindow.FormatVersion,
		Enabled:   true,
		StartTime: start,
		PauseTime: pause,
		TimeZone:  "UTC",
	}
}

func windowAt(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func requireRunWindowPause(t *testing.T, s *Server, p *project.Project) {
	t.Helper()
	if !s.paused.Load() {
		t.Fatal("runtime gate did not pause")
	}
	if !p.IsPaused() || p.PauseKindOf() != project.PauseKindRunWindow {
		t.Fatalf("manifest pause kind = %q/%v, want persisted run_window", p.PauseKindOf(), p.IsPaused())
	}
	if st := s.projectState(); st.Kind != pauseKindRunWindow {
		t.Fatalf("state kind = %s, want run_window", st.Kind)
	}
}

// Closing the window pauses the project with the persisted run_window kind,
// cancels the executing intent runs and the retest runs, and leaves the report
// and review runs alone; the next start instant rides the state.
func TestWindowClosePausesProjectAndCancelsOnlyOutboundRuns(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	intentCanceled := false
	release := s.Lifecycle.AdoptRun("intent-1", func() { intentCanceled = true })
	defer release()
	reportCanceled := false
	purposeRelease := s.Lifecycle.TrackPurposeRun("report-1", func() { reportCanceled = true })
	defer purposeRelease()
	reviewCanceled := false
	reviewRelease := s.Lifecycle.TrackReviewRun("review-1", func() { reviewCanceled = true })
	defer reviewRelease()
	// A retest registers like a report run; its run row is what marks it as
	// outbound execution.
	retest, err := p.Store.AddRun(model.Run{Purpose: "retest"})
	if err != nil {
		t.Fatal(err)
	}
	retestCanceled := false
	retestRelease := s.Lifecycle.TrackPurposeRun(retest.ID, func() { retestCanceled = true })
	defer retestRelease()

	clock = windowAt(t, "2026-03-10T22:00:01Z")
	s.runWindowTick()
	requireRunWindowPause(t, s, p)
	if !intentCanceled || !retestCanceled {
		t.Fatalf("outbound runs after the window close: intent canceled=%t retest canceled=%t", intentCanceled, retestCanceled)
	}
	if reportCanceled || reviewCanceled {
		t.Fatalf("a non-outbound run was canceled by the window close: report=%t review=%t", reportCanceled, reviewCanceled)
	}
	st := s.projectState()
	if st.RunWindowNextStart != "2026-03-11T08:00:00Z" {
		t.Fatalf("run_window_next_start = %q, want next day's 08:00Z", st.RunWindowNextStart)
	}
	if got := runWindowPauseReason(); got != "运行窗口已到暂停时间，到启动时间后自动恢复" {
		t.Fatalf("pause reason = %q, want the closing line without an embedded timestamp", got)
	}
	if cause := reviewRelease(); cause != "" {
		t.Fatalf("review settled with cause %q, want nobody having stopped it", cause)
	}
}

// Reopening resumes exactly the pause the window wrote; a manual pause stays
// for a human even though the window is open again.
func TestWindowOpenResumesOnlyItsOwnPause(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T23:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	clock = windowAt(t, "2026-03-11T08:00:01Z")
	s.runWindowTick()
	if s.paused.Load() || p.IsPaused() {
		t.Fatal("window open did not resume its own pause")
	}

	// Same transition, but the operator paused the project meanwhile.
	s.SetPaused(true)
	if err := p.SetPausedWithKind(true, project.PauseKindManualPause); err != nil {
		t.Fatal(err)
	}
	s.pauseCause = pauseCauseManual
	clock = windowAt(t, "2026-03-11T22:00:01Z")
	s.runWindowTick() // close under manual pause: the gate is already shut
	clock = windowAt(t, "2026-03-12T08:00:01Z")
	s.runWindowTick() // open again
	if !s.paused.Load() || p.PauseKindOf() != project.PauseKindManualPause {
		t.Fatalf("manual pause was resumed by the window: paused=%t kind=%s",
			s.paused.Load(), p.PauseKindOf())
	}
}

// A project mounted outside its window starts paused with the run_window
// cause; inside the window the mount does nothing.
func TestMountOutsideWindowPausesInsideDoesNot(t *testing.T) {
	outside, pOut := newBindingServer(t)
	clockOut := windowAt(t, "2026-03-10T23:00:00Z")
	armWindow(t, outside, utcWindow("08:00", "22:00"), &clockOut)
	outside.CheckRunWindowMount()
	requireRunWindowPause(t, outside, pOut)

	inside, pIn := newBindingServer(t)
	clockIn := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, inside, utcWindow("08:00", "22:00"), &clockIn)
	inside.CheckRunWindowMount()
	if inside.paused.Load() || pIn.IsPaused() {
		t.Fatal("mount inside the window paused the project")
	}
}

// 复现的失败（旧实现）：窗口关闭时项目暂停，进程重启时窗口已经打开——挂载只
// 判「在窗口外就暂停」，不判「在窗口内就恢复窗口自己的暂停」，项目一直停到下
// 一个日界。窗口自己的暂停在挂载时就要恢复；其它暂停仍留给操作员。
func TestMountInsideWindowResumesItsOwnPauseOnly(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-11T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	for _, tc := range []struct {
		kind, cause string
		wantRunning bool
	}{
		{project.PauseKindRunWindow, pauseCauseRunWindow, true},
		{project.PauseKindManualPause, pauseCauseManual, false},
		{project.PauseKindNotStarted, pauseCauseNotStarted, false},
	} {
		s.SetPaused(true)
		if err := p.SetPausedWithKind(true, tc.kind); err != nil {
			t.Fatal(err)
		}
		s.pauseCause = tc.cause
		s.CheckRunWindowMount()
		if s.paused.Load() == tc.wantRunning || p.IsPaused() == tc.wantRunning {
			t.Fatalf("%s after a mount inside the window: runtime paused=%t manifest paused=%v, want running=%t",
				tc.kind, s.paused.Load(), p.IsPaused(), tc.wantRunning)
		}
	}
	// The last case keeps its own pause; the window's, mounted first, came back
	// running with the cause cleared.
	if got := s.projectState(); got.Kind != pauseKindNotStarted {
		t.Fatalf("a kept pause lost its kind after mount: %+v", got)
	}
}

// A window crossing midnight closes at its pause boundary in the morning and
// opens at the evening start boundary, in the window's own time zone.
func TestCrossMidnightWindowClosesAtMorningAndOpensAtEvening(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T20:00:00Z") // before 22:00, outside
	armWindow(t, s, utcWindow("22:00", "06:00"), &clock)
	clock = windowAt(t, "2026-03-10T23:00:00Z")
	s.runWindowTick()
	if s.paused.Load() {
		t.Fatal("opening transition paused instead of doing nothing")
	}
	clock = windowAt(t, "2026-03-11T06:00:01Z")
	s.runWindowTick()
	requireRunWindowPause(t, s, p)
	if got := s.projectState().RunWindowNextStart; got != "2026-03-11T22:00:00Z" {
		t.Fatalf("cross-midnight next start = %q, want the same evening 22:00Z", got)
	}
	clock = windowAt(t, "2026-03-11T22:00:00Z")
	s.runWindowTick()
	if s.paused.Load() || p.IsPaused() {
		t.Fatal("evening open edge did not resume the window pause")
	}
}

// A disabled window never pauses, whatever the clock says.
func TestDisabledWindowNeverPauses(t *testing.T) {
	s, p := newBindingServer(t)
	cfg := utcWindow("08:00", "22:00")
	cfg.Enabled = false
	clock := windowAt(t, "2026-03-10T23:00:00Z")
	armWindow(t, s, cfg, &clock)
	s.CheckRunWindowMount()
	clock = windowAt(t, "2026-03-11T12:00:00Z")
	s.runWindowTick()
	if s.paused.Load() || p.IsPaused() {
		t.Fatal("disabled window paused the project")
	}
}

// run_window_next_start is present and parses back with the window's offset
// only while the pause is the window's; every other kind leaves it empty.
func TestNextStartOnlyOnRunWindowPause(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T23:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)
	s.CheckRunWindowMount()
	requireRunWindowPause(t, s, p)

	st := s.projectState()
	parsed, err := time.Parse(time.RFC3339, st.RunWindowNextStart)
	if err != nil {
		t.Fatalf("run_window_next_start %q does not parse: %v", st.RunWindowNextStart, err)
	}
	if _, offset := parsed.Zone(); offset != 0 {
		t.Fatalf("next start offset = %d, want the window's UTC offset", offset)
	}

	s.SetPaused(false)
	if err := p.SetPausedWithKind(false, ""); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	if err := p.SetPausedWithKind(true, project.PauseKindManualPause); err != nil {
		t.Fatal(err)
	}
	s.pauseCause = pauseCauseManual
	if got := s.projectState().RunWindowNextStart; got != "" {
		t.Fatalf("manual pause next start = %q, want empty", got)
	}
}

// A config update is judged at once under the new table: clearing (or
// disabling) the window releases its own run_window pause through the same
// path the window-open tick uses — never a dead "paused by the window, no
// window" state.
func TestRunWindowChangeReleasesClearedPause(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)
	clock = windowAt(t, "2026-03-10T22:00:01Z")
	s.runWindowTick()
	requireRunWindowPause(t, s, p)

	s.SetRunWindow(nil, func() time.Time { return clock })
	s.ApplyRunWindowChange()
	if s.paused.Load() || p.IsPaused() {
		t.Fatalf("cleared window left the project paused: runtime=%t manifest=%v",
			s.paused.Load(), p.IsPaused())
	}
}

// A window whose new table does not allow the current instant pauses an
// unpaused project immediately, not at the next tick.
func TestRunWindowChangePausesImmediatelyWhenClosed(t *testing.T) {
	s, p := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	clock = windowAt(t, "2026-03-10T23:00:00Z") // already outside when the config lands
	s.SetRunWindow(mustWindowSchedule(t, utcWindow("08:00", "22:00")), func() time.Time { return clock })
	s.ApplyRunWindowChange()
	requireRunWindowPause(t, s, p)
}

// 复现的失败（旧实现）：窗口暂停在「继续」动作里落进内核的默认分支，理由写成
// 「人工暂停」。窗口暂停有自己的理由码；人工暂停仍是内核原来那一句。
func TestWindowPauseHasItsOwnResumeReason(t *testing.T) {
	s, p := newBindingServer(t)
	resumeOf := func() ProjectAction {
		for _, action := range s.projectActions().Actions {
			if action.ID == actionResume {
				return action
			}
		}
		t.Fatal("the contract carries no 继续 action")
		return ProjectAction{}
	}
	clock := windowAt(t, "2026-03-10T23:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)
	s.CheckRunWindowMount()
	requireRunWindowPause(t, s, p)

	got := resumeOf()
	if !got.Enabled || got.ReasonCode != reasonPausedRunWindow {
		t.Fatalf("继续 on a window pause = %+v, want an enabled action with code %s", got, reasonPausedRunWindow)
	}

	s.SetPaused(false)
	if err := p.SetPausedWithKind(false, ""); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	if err := p.SetPausedWithKind(true, project.PauseKindManualPause); err != nil {
		t.Fatal(err)
	}
	s.pauseCause = pauseCauseManual
	if got := resumeOf(); got.ReasonCode != reasonPausedManual {
		t.Fatalf("继续 on a manual pause = %s, want the kernel's %s", got.ReasonCode, reasonPausedManual)
	}
}

func windowCall(t *testing.T, s *Server, method, body string) (int, runWindowSettings) {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/run-window", strings.NewReader(body)))
	var out runWindowSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// 运行窗口的两个接口：读取返回清单里的配置；保存先整体校验再落盘，非法字段
// 回 400 并带原因、原配置不动；null 清掉配置并当场释放窗口自己的暂停；窗口外
// 保存一个不含此刻的窗口，项目立刻暂停。
func TestRunWindowRoutes(t *testing.T) {
	s, p := newBindingServer(t)
	valid := `{"run_window":{"version":1,"enabled":true,"start_time":"08:00","pause_time":"22:00","time_zone":"Asia/Shanghai"}}`

	code, out := windowCall(t, s, http.MethodGet, "")
	if code != http.StatusOK || out.RunWindow != nil {
		t.Fatalf("initial get = %d %+v, want an empty window", code, out)
	}

	if code, _ := windowCall(t, s, http.MethodPut, valid); code != http.StatusOK {
		t.Fatalf("valid window = %d", code)
	}
	stored := p.RunWindowConfig()
	if stored == nil || !stored.Enabled || stored.StartTime != "08:00" || stored.TimeZone != "Asia/Shanghai" {
		t.Fatalf("manifest run_window = %+v, want the saved config", stored)
	}
	code, out = windowCall(t, s, http.MethodGet, "")
	if code != http.StatusOK || out.RunWindow == nil || out.RunWindow.StartTime != "08:00" {
		t.Fatalf("get after save = %d %+v", code, out)
	}

	for _, tc := range []struct{ name, body string }{
		{"bad version", `{"run_window":{"version":2,"enabled":true,"start_time":"08:00","pause_time":"22:00","time_zone":"UTC"}}`},
		{"bad start time", `{"run_window":{"version":1,"enabled":true,"start_time":"9:00","pause_time":"22:00","time_zone":"UTC"}}`},
		{"bad pause time", `{"run_window":{"version":1,"enabled":true,"start_time":"08:00","pause_time":"24:00","time_zone":"UTC"}}`},
		{"bad time zone", `{"run_window":{"version":1,"enabled":true,"start_time":"08:00","pause_time":"22:00","time_zone":"Local"}}`},
		{"not an object", `{"run_window":"08:00-22:00"}`},
		{"missing field", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _ := windowCall(t, s, http.MethodPut, tc.body)
			if code != http.StatusBadRequest {
				t.Fatalf("%s = %d, want 400", tc.name, code)
			}
			stored := p.RunWindowConfig()
			if stored == nil || stored.StartTime != "08:00" || stored.TimeZone != "Asia/Shanghai" {
				t.Fatalf("%s changed the stored window: %+v", tc.name, stored)
			}
		})
	}

	// A pause the closed window wrote (the clock is driven by hand) is released
	// when the window is cleared.
	//
	// The save above judged the table with the real clock, so whether the
	// project is paused here depends on the time of day the test runs (the
	// 2026-12-14 gate ran at 08:23 in the table's own zone, inside the window,
	// and the old shape — arming straight at a closed instant — passed only
	// outside it). The hand-driven clock takes over with one immediate verdict:
	// armed while the window is open, the project is running whatever the real
	// clock did. The tick then acts on a transition only, so the close needs
	// the open state recorded first; a baseline is not a transition.
	clock := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, *stored, &clock)
	s.ApplyRunWindowChange()
	if s.paused.Load() || p.IsPaused() {
		t.Fatalf("an open window left the project paused: runtime=%t manifest=%v", s.paused.Load(), p.IsPaused())
	}
	clock = windowAt(t, "2026-03-10T23:00:00Z")
	s.runWindowTick()
	requireRunWindowPause(t, s, p)
	code, out = windowCall(t, s, http.MethodPut, `{"run_window":null}`)
	if code != http.StatusOK || out.RunWindow != nil {
		t.Fatalf("clear = %d %+v", code, out)
	}
	if p.RunWindowConfig() != nil {
		t.Fatalf("window after clear = %+v, want nil", p.RunWindowConfig())
	}
	if s.paused.Load() || p.IsPaused() {
		t.Fatalf("clearing the window left its own pause: runtime=%t manifest=%v", s.paused.Load(), p.IsPaused())
	}
	if got := s.projectState().RunWindowNextStart; got != "" {
		t.Fatalf("next start without a window = %q, want empty", got)
	}
}

// The watcher acts on transitions only while its context lives: it returns
// when the project's context ends.
func TestWatchRunWindowStopsWithContext(t *testing.T) {
	s, _ := newBindingServer(t)
	clock := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.WatchRunWindow(ctx)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not return when its context ended")
	}
}
