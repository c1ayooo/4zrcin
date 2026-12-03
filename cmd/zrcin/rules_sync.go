package main

import (
	"time"

	"github.com/c1ayooo/4zrcin/internal/rulesync"
)

// The rules sync glue, slimmed to the console's shape. the console has no remote nodes, no
// tunnel deployment and no proxy-delivery caller, so there is nothing to dial:
// the delivery is never assembled here and the rule library reaches the local
// node through CYBER_RULES_DIR (internal/host) and the brick's own watch.
// What remains is the status projection the rules API reports: records a test
// (or a future delivery) put on the hub, and every registry node without one
// as unreported — never as synced.

// rulesSyncStatus is the status endpoint's per-node projection; nodes without
// a record are reported as unreported, never as successful.
func (h *hub) rulesSyncStatus() []map[string]any {
	seen := map[string]bool{}
	out := []map[string]any{}
	if h.rulesSync != nil {
		for _, record := range h.rulesSync.Records() {
			seen[record.Node] = true
			row := map[string]any{
				"node": record.Node, "state": string(record.State),
				"digest": record.Digest, "applied": record.Applied,
				"error": record.Error, "conflicts": record.Conflicts,
				"at": record.At.Format(time.RFC3339),
			}
			out = append(out, row)
		}
	}
	if h.cfg.Nodes != nil {
		for _, info := range h.cfg.Nodes.Infos() {
			if seen[info.ID] {
				continue
			}
			out = append(out, map[string]any{"node": info.ID, "state": string(rulesync.StateUnreported)})
		}
	}
	return out
}
