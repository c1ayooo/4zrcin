package main

// The rule mirror assembly (docs/01-architecture.md §11). The instance rule
// library is the single source of truth; every full-engine node holds a copy
// that upstream's 4zrulesync brick applies and reports back on. The delivery
// (internal/rulesync) already owns the query-compare-push loop; this file
// wires it to the instance: the node registry for addressing, the rule store
// as the library, and the two triggers that keep a node current — a library
// write pushes to every node, and a node coming back online reconciles
// immediately (EnsureReady, bypassing the cached record, so a failure recorded
// while the node was down is retried now rather than after the next write).

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/c1ayooo/4zrcin/internal/rulesync"
	rulesyncpb "github.com/chainreactors/cyber/exts/4zrulesync"
)

// assembleRulesSync builds the delivery and registers the library-write
// trigger. nil (no registry or no library) keeps the historical shape: rules
// reach the local node through CYBER_RULES_DIR and no status records exist.
func assembleRulesSync(ctx context.Context, cfg hubConfig, lib *rules.Store) *rulesync.Delivery {
	if cfg.Nodes == nil || lib == nil {
		return nil
	}
	reg := cfg.Nodes
	delivery := rulesync.NewDelivery(rulesync.Deps{
		Caller:  nodeRuleSyncCaller{reg: reg},
		Library: lib,
		// The sidecar names a bare AOP agent id, so the spec has to pin one.
		// Discovery-created specs always do; a nodes.json entry without
		// `agent` stays unaddressable and its record says so.
		AgentID: func(nodeID string) (string, bool) {
			spec, ok := reg.Spec(nodeID)
			if !ok || spec.Audit || spec.AOP == "" {
				return "", false
			}
			agent := strings.TrimSpace(spec.Agent)
			return agent, agent != ""
		},
		Nodes: func() []string {
			// The local node reads the library directory directly
			// (CYBER_RULES_DIR); a socket push would feed it a second copy of
			// the same bytes. Audit nodes have no brick to receive one. The
			// mirror is a remote-node concern.
			local := reg.LocalID()
			out := make([]string, 0, len(reg.IDs()))
			for _, id := range reg.IDs() {
				if id == local || id == "" {
					continue
				}
				if spec, ok := reg.Spec(id); ok && (spec.Audit || spec.AOP == "") {
					continue
				}
				out = append(out, id)
			}
			return out
		},
		Logf: func(format string, args ...any) { log.Printf("rules-sync: "+format, args...) },
	})
	// Library writes push to every node from their own goroutine: a rule
	// upload must not wait on several nodes' 90-second sync budgets, and the
	// per-node locks inside the delivery make overlapping triggers safe.
	lib.SetOnChange(func() {
		go delivery.PushAll(ctx)
	})
	return delivery
}

// rulesNodeFlipped is the node-online trigger, called from the health probe's
// flip callback in main. A node that just recovered syncs at once: its record
// may name a failure from while it was down, and the next library write could
// be a long way off.
func (h *hub) rulesNodeFlipped(nodeID string, online bool) {
	if !online || h.rulesSync == nil {
		return
	}
	go h.rulesSync.EnsureReady(nodeID)
}

// nodeRuleSyncCaller dials the node's host per call. The registry is scanned
// fresh every time, so an edited endpoint or token takes effect without a
// restart; the dial itself reuses the application stream's connect budget.
type nodeRuleSyncCaller struct {
	reg *node.Registry
}

func (c nodeRuleSyncCaller) SyncRules(ctx context.Context, agentID string, request *rulesyncpb.ProtocolMessage) (*rulesyncpb.ProtocolMessage, error) {
	spec, ok := specForAgent(c.reg, agentID)
	if !ok {
		return nil, fmt.Errorf("节点清单里找不到 agent %s：规则同步要求节点在 nodes.json 里写明 agent", agentID)
	}
	conn, err := aop.New(spec.AOP, spec.Token).Dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.SyncRules(ctx, agentID, request)
}

// specForAgent finds the AOP node spec that pins this agent id.
func specForAgent(reg *node.Registry, agentID string) (node.Spec, bool) {
	for _, id := range reg.IDs() {
		spec, ok := reg.Spec(id)
		if !ok || spec.Audit || spec.AOP == "" {
			continue
		}
		if strings.TrimSpace(spec.Agent) == agentID {
			return spec, true
		}
	}
	return node.Spec{}, false
}
