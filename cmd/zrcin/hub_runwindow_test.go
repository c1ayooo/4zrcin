package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// The run window rides the project settings PUT. A valid config persists; a
// bad version, a bad time and a bad time zone are each a 400 with the reason
// and leave the previously stored window untouched — nothing is silently
// fixed.
func TestUpdateProjectRunWindow(t *testing.T) {
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{mgr: m, cfg: hubConfig{RoundTimeout: 15 * time.Minute}, kits: map[string]*kit{}}

	put := func(body string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body))
		w := httptest.NewRecorder()
		h.updateProject(w, r, p.ID)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	valid := `{"run_window":{"version":1,"enabled":true,"start_time":"08:00","pause_time":"22:00","time_zone":"Asia/Shanghai"}}`
	code, out := put(valid)
	if code != http.StatusOK {
		t.Fatalf("valid window = %d %v", code, out)
	}
	stored := m.Get(p.ID).RunWindow
	if stored == nil || !stored.Enabled || stored.StartTime != "08:00" || stored.TimeZone != "Asia/Shanghai" {
		t.Fatalf("manifest run_window = %+v, want the saved config", stored)
	}
	if got := m.Get(p.ID).ScopeText(); got != "acme.example" {
		t.Fatalf("a run-window save cleared the scope: %q", got)
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"bad version", `{"run_window":{"version":2,"enabled":true,"start_time":"08:00","pause_time":"22:00","time_zone":"UTC"}}`},
		{"bad start time", `{"run_window":{"version":1,"enabled":true,"start_time":"9:00","pause_time":"22:00","time_zone":"UTC"}}`},
		{"bad pause time", `{"run_window":{"version":1,"enabled":true,"start_time":"08:00","pause_time":"24:00","time_zone":"UTC"}}`},
		{"bad time zone", `{"run_window":{"version":1,"enabled":true,"start_time":"08:00","pause_time":"22:00","time_zone":"Local"}}`},
		{"not an object", `{"run_window":"08:00-22:00"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := put(tc.body)
			if code != http.StatusBadRequest {
				t.Fatalf("%s = %d %v, want 400", tc.name, code, out)
			}
			if msg, _ := out["error"].(string); msg == "" {
				t.Fatalf("%s answered without a reason: %v", tc.name, out)
			}
			stored := m.Get(p.ID).RunWindow
			if stored == nil || stored.StartTime != "08:00" || stored.TimeZone != "Asia/Shanghai" {
				t.Fatalf("%s changed the stored window: %+v", tc.name, stored)
			}
		})
	}

	code, out = put(`{"run_window":null}`)
	if code != http.StatusOK {
		t.Fatalf("clear = %d %v", code, out)
	}
	if m.Get(p.ID).RunWindow != nil {
		t.Fatalf("window after clear = %+v, want nil", m.Get(p.ID).RunWindow)
	}

	// The stored config is exactly what the runtime arms: re-validate the
	// saved shape through the shared validator before the manifest went away.
	code, out = put(valid)
	if code != http.StatusOK {
		t.Fatalf("re-save = %d %v", code, out)
	}
	if _, err := runwindow.Validate(*m.Get(p.ID).RunWindow); err != nil {
		t.Fatalf("stored config failed the shared validator: %v", err)
	}
}
