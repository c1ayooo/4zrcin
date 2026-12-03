package main

import (
	"net/http"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/rulesync"
)

// The status endpoint carries one row per node, and a node the control plane
// never reached reads unreported — never as synced.
func TestRulesStatusCarriesPerNodeResults(t *testing.T) {
	h, _ := ruleHub(t)
	delivery := rulesync.NewDelivery(rulesync.Deps{
		Library:  h.rules,
		AgentID:  func(string) (string, bool) { return "", false },
		Capture:  func(string) bool { return false },
		Instance: func(string) int32 { return 0 },
	})
	delivery.Sync(t.Context(), "scan_offline")
	h.rulesSync = delivery

	code, out := serve(t, h.serveRulesStatus, http.MethodGet, "/api/rules/status", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	rows, _ := out["nodes"].([]any)
	if len(rows) != 1 {
		t.Fatalf("nodes = %v, want one row", out["nodes"])
	}
	row, _ := rows[0].(map[string]any)
	if row["node"] != "scan_offline" || row["state"] != string(rulesync.StateUnanswered) || row["error"] == "" {
		t.Fatalf("row = %v, want the unanswered record", row)
	}
}

// A node the delivery has no record for is reported as unreported, not as a
// success.
func TestRulesStatusMarksUnreportedNodes(t *testing.T) {
	h, _ := ruleHub(t)
	reg, err := node.New([]node.Spec{{ID: "scan_idle", Agent: "idle", AOP: "http://127.0.0.1:1", Token: "t"}}, "scan_idle")
	if err != nil {
		t.Fatal(err)
	}
	h.cfg.Nodes = reg
	h.rulesSync = rulesync.NewDelivery(rulesync.Deps{
		Library:  h.rules,
		AgentID:  func(string) (string, bool) { return "", false },
		Instance: func(string) int32 { return 0 },
	})
	code, out := serve(t, h.serveRulesStatus, http.MethodGet, "/api/rules/status", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	rows, _ := out["nodes"].([]any)
	if len(rows) != 1 {
		t.Fatalf("nodes = %v, want the registry's node", out["nodes"])
	}
	row, _ := rows[0].(map[string]any)
	if row["node"] != "scan_idle" || row["state"] != string(rulesync.StateUnreported) {
		t.Fatalf("row = %v, want unreported", row)
	}
}
