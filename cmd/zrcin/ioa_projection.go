package main

// Projection of the hub's IOA observations onto this project's participants.
//
// IOA owns the transport record: message id, sender node, content and refs. The
// harness v1 envelope adds the session addresses (source/target) and the stable
// event id. This file turns those records into the project-facing view the
// console and (later) the prompt delivery path read: who spoke to whom, the
// text, the reply edge (refs.messages), and whether the target session was live
// when the record was created.
//
// It is read-only: no project state is written and no message is sent or acked.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aopexec"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/ioa"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// projectedParticipant is one addressable project participant. A session id is
// opaque on the wire, so every projection goes through this map: a session that
// is not in it must stay unlabelled rather than being guessed to be a person.
type projectedParticipant struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // commander|intent
	IntentID   string `json:"intent_id,omitempty"`
	Title      string `json:"title"`
	Session    string `json:"session,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	Generation int    `json:"generation,omitempty"`
}

// projectedMessage is one direct IOA message as this project reads it.
//
// Status is the delivery position the control plane can prove:
//   - saved: the record is in IOA but the target session was not live when it
//     was created, so the harness could not hand it to a session;
//   - delivered: the target session had a live run when the record was created,
//     which is when the harness IOA extension hands a targeted message to that
//     session's inbox.
//
// Kind is the message semantics the sender declared (question/result/notice/…).
// It is separate from content_type: that names a protocol body (for example a
// checkpoint), while kind describes how the record reads as a message.
//
// Replied is separate because a reply never changes the original record; the
// edge is the later message's refs.messages.
type projectedMessage struct {
	SenderNode   string   `json:"sender_node,omitempty"`
	IOAMessageID string   `json:"ioa_message_id"`
	EventID      string   `json:"event_id,omitempty"`
	From         string   `json:"from,omitempty"`
	FromTitle    string   `json:"from_title,omitempty"`
	To           string   `json:"to,omitempty"`
	ToTitle      string   `json:"to_title,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Text         string   `json:"text,omitempty"`
	ContentType  string   `json:"content_type,omitempty"`
	FactRefs     []string `json:"fact_refs,omitempty"`
	CreatedAt    string   `json:"created_at,omitempty"`
	RefsMessages []string `json:"refs_messages,omitempty"`
	InReplyTo    string   `json:"in_reply_to,omitempty"`
	QuotedID     string   `json:"quoted_id,omitempty"`
	Status       string   `json:"status"`
	Replied      bool     `json:"replied,omitempty"`
}

// projectParticipants maps every session this project owns to its participant.
// Current sessions come from the case's session marker (the same file the
// dispatcher writes), historical sessions from run rows so bootstrap/recovery
// records still attribute after a session rotation or a restart.
func projectParticipants(k *kit) map[string]projectedParticipant {
	if k == nil || k.srv == nil || k.srv.Store == nil {
		return nil
	}
	out := make(map[string]projectedParticipant)
	add := func(session string, p projectedParticipant) {
		session = strings.TrimSpace(session)
		if session == "" {
			return
		}
		if _, exists := out[session]; exists {
			return
		}
		p.Session = session
		out[session] = p
	}
	if sess, ok := aopexec.ReadSession(k.srv.CommanderDir()); ok {
		add(sess.Session, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
	}
	intents := k.srv.Store.ListIntents()
	for _, in := range intents {
		if sess, ok := aopexec.ReadSession(filepath.Join(k.srv.CaseRoot, in.ID)); ok {
			add(sess.Session, projectedParticipant{
				ID: collab.ParticipantID(in.ID), Kind: "intent", IntentID: in.ID,
				Title: in.Title, RunID: in.RunID, Generation: in.Attempts,
			})
		}
	}
	titles := make(map[string]string, len(intents))
	for _, in := range intents {
		titles[in.ID] = in.Title
	}
	for _, run := range k.srv.Store.Runs() {
		if run.SessionID == "" {
			continue
		}
		switch {
		case run.Purpose == "commander":
			add(run.SessionID, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
		case run.Purpose != "":
			// Report/verifier runs are operator-side support work: no participant.
			continue
		default:
			add(run.SessionID, projectedParticipant{
				ID: collab.ParticipantID(run.IntentID), Kind: "intent", IntentID: run.IntentID,
				Title: titles[run.IntentID], RunID: run.ID,
			})
		}
	}
	return out
}

// projectMessages renders the direct IOA messages of this project. It reads only
// what the observer recorded; envelope-less or rejected records stay out (they
// are visible in the raw observation list). Order is the observation order.
func projectMessages(k *kit, records []ioa.Record) []projectedMessage {
	bySession := projectParticipants(k)
	byID := projectParticipantIDs(bySession)
	projectID := ""
	if k != nil && k.proj != nil {
		projectID = k.proj.ID
	}
	replied := make(map[string]bool)
	for _, rec := range records {
		if rec.Refs == nil {
			continue
		}
		for _, id := range rec.Refs.Messages {
			replied[id] = true
		}
	}
	out := make([]projectedMessage, 0)
	for _, rec := range records {
		if rec.Error != "" || rec.Envelope == nil {
			continue
		}
		// A v1 message and a task.result are both records a recipient reads. The
		// result event carries the delegation chain but has the same text body;
		// omitting it made an offline `kind=result` invisible to the next prompt.
		if rec.Envelope.Event != ioa.EventMessage && rec.Envelope.Event != ioa.EventTaskResult {
			continue
		}
		pm := projectedMessage{
			SenderNode:   rec.Sender,
			IOAMessageID: rec.IOAMessageID,
			EventID:      rec.Envelope.ID,
			CreatedAt:    rec.CreatedAt,
			Text:         messageText(rec.Content),
			Status:       "saved",
		}
		if pm.Text == "" {
			continue
		}
		if ct, ok := rec.Content["content_type"].(string); ok {
			pm.ContentType = strings.TrimSpace(ct)
		}
		if kind, ok := rec.Content["kind"].(string); ok {
			pm.Kind = strings.TrimSpace(kind)
		}
		if pm.Kind == "" && rec.Envelope.Event == ioa.EventTaskResult {
			pm.Kind = "result"
		}
		pm.FactRefs = contentStrings(rec.Content, "facts")
		if quoted, ok := rec.Content["in_reply_to"].(string); ok {
			pm.QuotedID = strings.TrimSpace(quoted)
		}
		if from, ok := bySession[rec.Envelope.Source.SessionID]; ok {
			pm.From, pm.FromTitle = from.ID, from.Title
		} else if from, ok := sentinelParticipant(byID, projectID, rec.Envelope.Source.SessionID); ok {
			// A 4zrcin-proxied record carries the sender participant's sentinel
			// as the envelope source, so a reply can target that participant
			// instead of the IOA node. Prefer it over the display attribution.
			pm.From, pm.FromTitle = from.ID, from.Title
		} else if id := senderAttribution(rec.Content); id != "" {
			// A 4zrcin-proxied message has no live source session: the sender id
			// travels in content (saker_from). Only a known participant is
			// labelled; an unfamiliar id stays unlabelled rather than guessed.
			if from, ok := byID[id]; ok {
				pm.From, pm.FromTitle = from.ID, from.Title
			}
		}
		if to, ok := projectTarget(bySession, byID, projectID, rec.Envelope.Target); ok {
			pm.To, pm.ToTitle = to.ID, to.Title
		}
		if rec.Refs != nil && len(rec.Refs.Messages) > 0 {
			pm.RefsMessages = append([]string(nil), rec.Refs.Messages...)
			pm.InReplyTo = rec.Refs.Messages[0]
		}
		pm.Replied = replied[rec.IOAMessageID]
		if pm.To != "" && sessionLiveAt(k, rec.Envelope.Target.SessionID, rec.CreatedAt) {
			pm.Status = "delivered"
		}
		out = append(out, pm)
	}
	return out
}

// projectTarget resolves the envelope target: a live or historical session
// first, then the stable sentinel a 4zrcin-proxied message uses when the target
// has no session (the project-scoped commander/operator sentinels, or
// zrcin:intent:<id>), then the task id an intent-addressed record names. The
// order matters: a session id is always authoritative, the sentinel and task id
// are fallbacks that cannot be confused with one.
func projectTarget(bySession, byID map[string]projectedParticipant, projectID string, target ioa.Address) (projectedParticipant, bool) {
	if p, ok := bySession[target.SessionID]; ok {
		return p, true
	}
	// A participant id is a stable address the collaboration surface exposes,
	// and native `ioa send` may address it directly instead of a run session.
	// It is not a live session, so the row stays "saved" and the native inbox
	// hands it to that participant's next run. Without this fallback such a
	// message projected as an unlabelled target and never reached the inbox.
	if p, ok := byID[strings.TrimSpace(target.SessionID)]; ok {
		return p, true
	}
	if p, ok := sentinelParticipant(byID, projectID, target.SessionID); ok {
		return p, true
	}
	if target.TaskID != "" {
		if p, ok := byID[collab.ParticipantID(target.TaskID)]; ok {
			return p, true
		}
	}
	return projectedParticipant{}, false
}

// sentinelParticipant resolves the session placeholders 4zrcin uses when the
// target participant has no live session. They are not real sessions, so the
// harness cannot deliver to them; the record stays saved for the native inbox.
// The commander and operator sentinels carry the project id because both
// participants exist in every project: an unscoped placeholder would make one
// project's mail resolve in every other project.
func sentinelParticipant(byID map[string]projectedParticipant, projectID, session string) (projectedParticipant, bool) {
	session = strings.TrimSpace(session)
	switch {
	case session == "":
		return projectedParticipant{}, false
	case strings.HasPrefix(session, commanderSentinelPrefix):
		if strings.TrimPrefix(session, commanderSentinelPrefix) != projectID {
			return projectedParticipant{}, false
		}
		p, ok := byID[collab.CommanderID]
		return p, ok
	case strings.HasPrefix(session, operatorSentinelPrefix):
		if strings.TrimPrefix(session, operatorSentinelPrefix) != projectID {
			return projectedParticipant{}, false
		}
		p, ok := byID[collab.OperatorID]
		return p, ok
	case strings.HasPrefix(session, intentSentinelPrefix):
		intentID := strings.TrimPrefix(session, intentSentinelPrefix)
		p, ok := byID[collab.ParticipantID(intentID)]
		return p, ok
	}
	return projectedParticipant{}, false
}

// projectParticipantIDs is the reverse lookup participant id → participant. The
// operator owns no session, so it is added explicitly; the commander and
// intents come from the same session/run history the session map uses, so a
// rotated-away session still attributes through its participant.
func projectParticipantIDs(bySession map[string]projectedParticipant) map[string]projectedParticipant {
	out := make(map[string]projectedParticipant, len(bySession)+2)
	for _, p := range bySession {
		if _, exists := out[p.ID]; !exists {
			out[p.ID] = p
		}
	}
	if _, exists := out[collab.OperatorID]; !exists {
		out[collab.OperatorID] = projectedParticipant{ID: collab.OperatorID, Kind: "operator", Title: "操作员"}
	}
	// The commander is a project participant even before its first round exists:
	// a sentinel record addressed to it must still resolve, or a message sent
	// before any commander run would be dropped from the next prompt. The title
	// is the generic one; a live/historical session overrides the same id.
	if _, exists := out[collab.CommanderID]; !exists {
		out[collab.CommanderID] = projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"}
	}
	// The mechanical ledger is not a person, but a fact notice the console reads
	// must still name its author instead of looking like an anonymous session.
	if _, exists := out[model.NoticeSenderID]; !exists {
		out[model.NoticeSenderID] = projectedParticipant{ID: model.NoticeSenderID, Kind: "notice", Title: "账本机械通知"}
	}
	return out
}

// senderAttribution reads the non-protocol sender field a 4zrcin-proxied record
// carries in content. The harness delivers only content.text, so the field never
// reaches a model; it exists for the projection (and for the console, which has
// no other way to tell operator, commander and executor apart once the ledger
// message write is retired).
func senderAttribution(content map[string]any) string {
	from, _ := content["saker_from"].(string)
	return strings.TrimSpace(from)
}

// contentStrings reads one string-list content field written by 4zrcin. The
// values are message content, so a malformed entry is dropped rather than
// turned into a fake id.
func contentStrings(content map[string]any, key string) []string {
	raw, ok := content[key].([]any)
	if !ok {
		if direct, ok := content[key].([]string); ok {
			out := make([]string, 0, len(direct))
			for _, value := range direct {
				if value = strings.TrimSpace(value); value != "" {
					out = append(out, value)
				}
			}
			if len(out) == 0 {
				return nil
			}
			return out
		}
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		text, ok := value.(string)
		if !ok {
			continue
		}
		if text = strings.TrimSpace(text); text != "" {
			out = append(out, text)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// messageText is the readable body IOA carries in content.text. A protocol
// message without text (for example a checkpoint) keeps its content as JSON so
// the console can show the record instead of an empty row.
func messageText(content map[string]any) string {
	if text, ok := content["text"].(string); ok && strings.TrimSpace(text) != "" {
		return text
	}
	if len(content) == 0 {
		return ""
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return ""
	}
	return string(raw)
}

// sessionLiveAt reports whether the session was inside a dispatched run when the
// record was created. A live session is the one condition under which the
// harness IOA extension can hand a targeted message to that session's inbox;
// outside it the message stays in IOA for the next run.
func sessionLiveAt(k *kit, session, createdAt string) bool {
	session = strings.TrimSpace(session)
	if k == nil || k.srv == nil || k.srv.Store == nil || session == "" {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return false
	}
	for _, run := range k.srv.Store.Runs() {
		if run.SessionID != session || run.StartedAt.IsZero() || at.Before(run.StartedAt) {
			continue
		}
		if run.EndedAt == nil || !at.After(*run.EndedAt) {
			return true
		}
	}
	return false
}
