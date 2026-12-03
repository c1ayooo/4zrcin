package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestOpsActionReadSurfaceIsBoundedAndOpsOnly(t *testing.T) {
	s, _ := probeServer(t)
	s.recordAction("ops_probe", "oc_fixture", "probe ok")
	s.recordAction("project_pause", "", "not an ops row")
	s.recordAction("ops_file_list", "oc_fixture", "/")
	rec := call(t, s, http.MethodGet, "/api/ops/actions?limit=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("actions = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Actions []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Actions) != 1 || out.Actions[0].Kind != "ops_file_list" || out.Actions[0].ID != "oc_fixture" {
		t.Fatalf("bounded ops rows = %+v", out.Actions)
	}
	rec = call(t, s, http.MethodGet, "/api/ops/actions", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Actions) != 2 {
		t.Fatalf("ops rows = %+v", out.Actions)
	}
	for _, action := range out.Actions {
		if action.Kind == "project_pause" {
			t.Fatalf("non-ops row leaked: %+v", action)
		}
	}
}
