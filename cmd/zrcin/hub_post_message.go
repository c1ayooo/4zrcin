package main

// Send-time IOA writes.
//
// A producer that has switched away from the ledger message service calls
// Server.PostMessage: the hub resolves the recipient to a live session when one
// exists and to the participant's stable sentinel otherwise, then writes exactly
// one v1 record into IOA. The harness delivers a live-session record into that
// run; a sentinel record stays "saved" for the console projection and the
// recipient's next prompt, and its observation edge names this control plane so
// no agent session mistakes the sentinel for a session it failed to find.
// Resolving the address here (not in the API) is what keeps a producer from
// addressing someone else's session.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/aopexec"
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/ioa"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// Sentinel session ids. They are not sessions: the harness cannot route to
// them, so the record stays in IOA until the recipient's next prompt reads it
// from the projection. Commander and operator sentinels carry the project id:
// both participants exist in every project, so an unscoped placeholder would
// make one project's notice resolve (and be injected) in every other project.
// Intent ids are already opaque and project-unique, so their sentinel needs no
// extra scope.
const (
	intentSentinelPrefix    = "zrcin:intent:"
	commanderSentinelPrefix = "zrcin:commander:"
	operatorSentinelPrefix  = "zrcin:operator:"
)

func commanderSentinel(projectID string) string { return commanderSentinelPrefix + projectID }
func operatorSentinel(projectID string) string  { return operatorSentinelPrefix + projectID }

// senderSource is the replyable envelope source for a 4zrcin-proxied record.
// The display attribution stays in content (from); the envelope source is
// the only side a harness reply can target, so it must be the sender
// participant's sentinel, never the IOA node id. An unknown sender keeps an
// empty source instead of guessing a participant.
func senderSource(from, projectID string) string {
	from = strings.TrimSpace(from)
	switch {
	case from == collab.CommanderID && strings.TrimSpace(projectID) != "":
		return commanderSentinel(projectID)
	case from == collab.OperatorID && strings.TrimSpace(projectID) != "":
		return operatorSentinel(projectID)
	case strings.HasPrefix(from, "pt_"):
		if intentID, ok := collab.IntentIDFromParticipant(from); ok {
			return intentSentinelPrefix + intentID
		}
	}
	return ""
}

// postMessage is the hub side of api.PostMessage. It resolves one participant id
// to its addressing and posts the record. An unknown participant or an audit
// node is an error: the producer must fall back to the ledger path rather than
// write into IOA under someone else's identity.
func (h *hub) postMessage(ctx context.Context, k *kit, req api.PostMessageRequest) (string, error) {
	if k == nil || k.srv == nil || k.proj == nil {
		return "", fmt.Errorf("没有可写的项目")
	}
	if h.cfg.Nodes == nil {
		return "", fmt.Errorf("没有节点清单，IOA 不可用")
	}
	target := strings.TrimSpace(req.ToParticipantID)
	text := strings.TrimSpace(req.Text)
	if target == "" {
		return "", fmt.Errorf("消息没有收件人")
	}
	if text == "" {
		return "", fmt.Errorf("消息内容为空")
	}

	address := ioa.SendTarget{}
	nodeID := ""
	switch {
	case target == collab.CommanderID:
		address.SessionID = commanderSentinel(k.proj.ID)
		address.Saved = true
		nodeID = h.localNodeID()
		if run, live := liveCommanderRun(k); live {
			if sess, ok := aopexec.ReadSession(k.srv.CommanderDir()); ok && sess.Session != "" {
				address.SessionID = sess.Session
				address.Saved = false
				if run.Node != "" {
					nodeID = run.Node
				}
			}
		}
	case strings.HasPrefix(target, "pt_"):
		intentID, ok := collab.IntentIDFromParticipant(target)
		if !ok {
			return "", fmt.Errorf("无法识别的参与者 %s", target)
		}
		in, ok := k.proj.Store.GetIntent(intentID)
		if !ok {
			return "", fmt.Errorf("意图 %s 不存在", intentID)
		}
		address.SessionID = intentSentinelPrefix + in.ID
		address.TaskID = in.ID
		address.Saved = true
		if liveIntent(k, in) {
			if sess, ok := aopexec.ReadSession(filepath.Join(k.srv.CaseRoot, in.ID)); ok && sess.Session != "" {
				address.SessionID = sess.Session
				address.Saved = false
			}
			nodeID = in.Node
		} else {
			// A sentinel record is observed by this control plane and injected
			// by its prompt path, so it can be written to the local IOA regardless
			// of where the intent will next run.
			nodeID = h.localNodeID()
		}
	case target == collab.OperatorID:
		// The operator has no model session to wake; the record still belongs to
		// the participant so the console projection can show it.
		address.SessionID = operatorSentinel(k.proj.ID)
		address.Saved = true
		nodeID = h.localNodeID()
	default:
		return "", fmt.Errorf("无法识别的参与者 %s", target)
	}
	if nodeID == "" {
		nodeID = h.localNodeID()
	}
	spec, ok := h.cfg.Nodes.Spec(nodeID)
	if !ok {
		return "", fmt.Errorf("参与者所在节点 %s 不在清单里", nodeID)
	}
	if spec.Audit {
		return "", fmt.Errorf("节点 %s 是 audit 节点，没有 IOA 消息服务", nodeID)
	}
	if spec.AOP == "" {
		return "", api.ErrSayUnavailable
	}

	msgID, err := h.ioaFor(spec).SendTo(ctx, address, text, ioa.Outgoing{
		EventID:    strings.TrimSpace(req.EventID),
		ReplyTo:    strings.TrimSpace(req.ReplyTo),
		Interrupt:  req.Interrupt,
		TaskResult: req.Kind == model.MessageResult,
		Chain:      req.Chain,
		From:       strings.TrimSpace(req.From),
		Kind:       strings.TrimSpace(req.Kind),
		FactRefs:   req.FactRefs,
		InReplyTo:  strings.TrimSpace(req.InReplyTo),
		Source:     senderSource(req.From, k.proj.ID),
	})
	if err != nil {
		return "", fmt.Errorf("写 IOA 失败：%w", err)
	}
	return msgID, nil
}

// liveCommanderRun is the commander round running right now, if any. A record
// written while a round is live enters that session through the harness instead
// of waiting for the next prompt.
func liveCommanderRun(k *kit) (model.Run, bool) {
	if k == nil || k.srv == nil || k.srv.Store == nil {
		return model.Run{}, false
	}
	for _, run := range k.srv.Store.Runs() {
		if run.Purpose == "commander" && run.Status == model.RunRunning {
			return run, true
		}
	}
	return model.Run{}, false
}

// liveIntent mirrors the API's live-delivery decision: the intent must be
// running with a live run and a session marker. It decides the address only;
// whether the record was accepted is the IOA server's answer.
func liveIntent(k *kit, in model.Intent) bool {
	if in.Status != model.StatusRunning || in.RunID == "" {
		return false
	}
	run, ok := k.proj.Store.GetRun(in.RunID)
	if !ok || run.Status != model.RunRunning {
		return false
	}
	_, ok = aopexec.ReadSession(filepath.Join(k.srv.CaseRoot, in.ID))
	return ok
}

// localNodeID is the node this control plane owns. Product launches call
// SetLocalID; a registry built without it (tests, embedded) falls back to its
// default node rather than failing every send-time write.
func (h *hub) localNodeID() string {
	if id := strings.TrimSpace(h.cfg.Nodes.LocalID()); id != "" {
		return id
	}
	return h.cfg.Nodes.Default()
}
