package api

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zcontrol/llmfail"
	"github.com/c1ayooo/4zcontrol/runwindow"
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

func at(t *testing.T, s string) time.Time {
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
// cancels the executing intent runs and leaves the report run alone; the next
// start instant rides the state.
func TestWindowClosePausesProjectAndCancelsOnlyIntentRuns(t *testing.T) {
	s, p := newBindingServer(t)
	clock := at(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	intentCanceled := false
	release := s.Lifecycle.AdoptRun("intent-1", func() { intentCanceled = true })
	defer release()
	purposeCanceled := false
	purposeRelease := s.Lifecycle.TrackPurposeRun("report-1", func() { purposeCanceled = true })
	defer purposeRelease()

	clock = at(t, "2026-03-10T22:00:01Z")
	s.runWindowTick()
	requireRunWindowPause(t, s, p)
	if !intentCanceled {
		t.Fatal("executing intent run was not canceled")
	}
	if purposeCanceled {
		t.Fatal("report run was canceled by the window close")
	}
	st := s.projectState()
	if st.RunWindowNextStart != "2026-03-11T08:00:00Z" {
		t.Fatalf("run_window_next_start = %q, want next day's 08:00Z", st.RunWindowNextStart)
	}
	if got := runWindowPauseReason(); got != "运行窗口已到暂停时间，到启动时间后自动恢复" {
		t.Fatalf("pause reason = %q, want the closing line without an embedded timestamp", got)
	}
}

// Reopening resumes exactly the pause the window wrote; a manual pause stays
// for a human even though the window is open again.
func TestWindowOpenResumesOnlyItsOwnPause(t *testing.T) {
	s, p := newBindingServer(t)
	clock := at(t, "2026-03-10T23:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	clock = at(t, "2026-03-11T08:00:01Z")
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
	clock = at(t, "2026-03-11T22:00:01Z")
	s.runWindowTick() // close under manual pause: the gate is already shut
	clock = at(t, "2026-03-12T08:00:01Z")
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
	clockOut := at(t, "2026-03-10T23:00:00Z")
	armWindow(t, outside, utcWindow("08:00", "22:00"), &clockOut)
	outside.CheckRunWindowMount()
	requireRunWindowPause(t, outside, pOut)

	inside, pIn := newBindingServer(t)
	clockIn := at(t, "2026-03-10T10:00:00Z")
	armWindow(t, inside, utcWindow("08:00", "22:00"), &clockIn)
	inside.CheckRunWindowMount()
	if inside.paused.Load() || pIn.IsPaused() {
		t.Fatal("mount inside the window paused the project")
	}
}

// A window crossing midnight closes at its pause boundary in the morning and
// opens at the evening start boundary, in the window's own time zone.
func TestCrossMidnightWindowClosesAtMorningAndOpensAtEvening(t *testing.T) {
	s, p := newBindingServer(t)
	clock := at(t, "2026-03-10T20:00:00Z") // 20:00 UTC, inside 22:00–06:00? No: before 22:00, outside
	armWindow(t, s, utcWindow("22:00", "06:00"), &clock)
	// At 20:00 the window is closed (opens at 22:00); jump forward into it.
	clock = at(t, "2026-03-10T23:00:00Z")
	s.runWindowTick()
	if s.paused.Load() {
		t.Fatal("opening transition paused instead of doing nothing")
	}
	// Morning pause edge: 06:00:01 local (UTC here) is outside.
	clock = at(t, "2026-03-11T06:00:01Z")
	s.runWindowTick()
	requireRunWindowPause(t, s, p)
	if got := s.projectState().RunWindowNextStart; got != "2026-03-11T22:00:00Z" {
		t.Fatalf("cross-midnight next start = %q, want the same evening 22:00Z", got)
	}
	// Evening open edge resumes.
	clock = at(t, "2026-03-11T22:00:00Z")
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
	clock := at(t, "2026-03-10T23:00:00Z")
	armWindow(t, s, cfg, &clock)
	s.CheckRunWindowMount()
	clock = at(t, "2026-03-11T12:00:00Z")
	s.runWindowTick()
	if s.paused.Load() || p.IsPaused() {
		t.Fatal("disabled window paused the project")
	}
}

// run_window_next_start is present and parses back with the window's offset
// only while the pause is the window's; every other kind leaves it empty.
func TestNextStartOnlyOnRunWindowPause(t *testing.T) {
	s, p := newBindingServer(t)
	clock := at(t, "2026-03-10T23:00:00Z")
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

	// Another pause kind: empty.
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

// The state endpoint exposes the llmfail class behind a provider pause and
// the resume funnel clears it.
func TestModelFaultClassRidesPauseAndClearsOnResume(t *testing.T) {
	s, _ := newBindingServer(t)
	for _, tc := range []struct {
		class llmfail.Failure
		want  string
	}{
		{llmfail.Quota, "quota"},
		{llmfail.Timeout, "timeout"},
		{llmfail.Auth, "auth"},
	} {
		s.modelFaultDedupe.Reset()
		s.SetPaused(false)
		s.pauseForProviderFailure(tc.class, "测试")
		st := s.projectState()
		if st.ModelFaultClass != tc.want {
			t.Fatalf("%s pause state class = %q, want %q", tc.want, st.ModelFaultClass, tc.want)
		}
		if st.Kind != pauseKindProviderFault {
			t.Fatalf("%s pause kind = %s, want provider_fault", tc.want, st.Kind)
		}
	}
	s.SetPaused(false)
	if err := s.setProjectPausedKind(false, ""); err != nil {
		t.Fatal(err)
	}
	if got := s.projectState(); got.ModelFaultClass != "" || got.Kind != pauseKindRunning {
		t.Fatalf("state after resume = %+v, want cleared class and running", got)
	}
}

// A config update is judged at once under the new table: clearing (or
// disabling) the window releases its own run_window pause through the same
// path the window-open tick uses — never a dead "paused by the window, no
// window" state.
func TestRunWindowChangeReleasesClearedPause(t *testing.T) {
	s, p := newBindingServer(t)
	clock := at(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)
	clock = at(t, "2026-03-10T22:00:01Z")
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
	clock := at(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)

	clock = at(t, "2026-03-10T23:00:00Z") // already outside when the config lands
	s.SetRunWindow(mustWindowSchedule(t, utcWindow("08:00", "22:00")), func() time.Time { return clock })
	s.ApplyRunWindowChange()
	requireRunWindowPause(t, s, p)
}
