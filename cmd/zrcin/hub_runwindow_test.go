package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// windowAroundNow is a UTC window that either contains this instant (two hours
// either side) or excludes it (a five-minute window half an hour from now).
// The runtime reads the real clock at boot, so the table is built around it.
func windowAroundNow(inside bool) runwindow.Config {
	now := time.Now().UTC()
	start, pause := now.Add(-2*time.Hour), now.Add(2*time.Hour)
	if !inside {
		start, pause = now.Add(30*time.Minute), now.Add(35*time.Minute)
	}
	return runwindow.Config{Version: runwindow.FormatVersion, Enabled: true,
		StartTime: start.Format("15:04"), PauseTime: pause.Format("15:04"), TimeZone: "UTC"}
}

// Boot judges the run window in both directions (hub.go attachBoot →
// api.CheckRunWindowMount). 复现的失败：窗口关闭时项目暂停、重启时窗口已经
// 打开——挂载只判「窗口外就暂停」，项目一直停到下一个日界。
func TestBootJudgesTheRunWindow(t *testing.T) {
	for _, tc := range []struct {
		name            string
		inside          bool
		persistedKind   string
		wantPaused      bool
		wantPauseKindIn string
	}{
		{"window's own pause, restarted inside the window", true, project.PauseKindRunWindow, false, ""},
		{"window's own pause, restarted outside the window", false, project.PauseKindRunWindow, true, project.PauseKindRunWindow},
		{"operator pause, restarted inside the window", true, project.PauseKindManualPause, true, project.PauseKindManualPause},
		{"running project, restarted outside the window", false, "", true, project.PauseKindRunWindow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := project.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			p, err := mgr.Create("acme", "acme.example")
			if err != nil {
				t.Fatal(err)
			}
			cfg := windowAroundNow(tc.inside)
			if err := p.SetRunWindow(&cfg); err != nil {
				t.Fatal(err)
			}
			if tc.persistedKind != "" {
				if err := p.SetPausedWithKind(true, tc.persistedKind); err != nil {
					t.Fatal(err)
				}
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h := newBootHub(ctx, mgr)
			h.start()
			t.Cleanup(func() { shutdownKits(h) })

			k := h.kits[p.ID]
			if k == nil {
				t.Fatal("boot did not attach the project")
			}
			body := boardBody(t, k)
			want := `"project_paused":` + map[bool]string{true: "true", false: "false"}[tc.wantPaused]
			if !strings.Contains(body, want) {
				t.Fatalf("board after boot lacks %s: %s", want, body)
			}
			if tc.wantPauseKindIn == "" {
				if strings.Contains(body, `"project_pause_kind"`) {
					t.Fatalf("a resumed project still reports a pause kind: %s", body)
				}
			} else if !strings.Contains(body, `"project_pause_kind":"`+tc.wantPauseKindIn+`"`) {
				t.Fatalf("board after boot lacks pause kind %q: %s", tc.wantPauseKindIn, body)
			}
			after := mgr.Get(p.ID)
			if after.IsPaused() != tc.wantPaused || (after.PauseKindOf() != "") != (tc.wantPauseKindIn != "") {
				t.Fatalf("manifest after boot: paused=%v kind=%q, want paused=%v kind=%q",
					after.IsPaused(), after.PauseKindOf(), tc.wantPaused, tc.wantPauseKindIn)
			}
		})
	}
}
