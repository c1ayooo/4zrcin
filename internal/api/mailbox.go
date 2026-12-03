package api

// The prompt inbox is the IOA-native mail the target could not receive live.
// Messages live in IOA; the ledger keeps only the per-participant injection
// cursor and the journal event that says which text rode which prompt. There is
// no ledger message queue left to merge, so this file is the one start-up
// section, shared by a commander round and an executor dispatch.

import (
	"net/http"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// inboxLimit bounds how many native messages one run carries. The rest stay in
// IOA and ride later runs, so a backlog cannot turn a prompt into the whole
// conversation.
const inboxLimit = 10
const inboxByteBudget = 128 << 10

// Mechanical notices are references, not conversation. They get their own
// bounded block so a burst of fact changes cannot consume the ten message slots
// and starve an operator instruction or a peer question.
const (
	inboxNoticeLimit  = 8
	inboxNoticeBudget = 16 << 10
)

// liveCommanderRun is the commander round that is running right now, if any.
// It is the only condition under which IOA can reach the commander mid-turn.
func (s *Server) liveCommanderRun() (model.Run, bool) {
	for _, r := range s.Store.Runs() {
		if r.Purpose == "commander" && r.Status == model.RunRunning {
			return r, true
		}
	}
	return model.Run{}, false
}

// startupInbox is the single explicit-start entry for a registered run: it
// renders the participant's saved IOA-native mail and advances the cursor. The
// commander round and an executor dispatch differ only in the participant and
// the optional prefix; keeping the audit here is what makes the two call sites
// one flow instead of two concatenations that can drift.
func (s *Server) startupInbox(participant, runID, prefix, _ string) string {
	native := s.nativeInboxSection(participant, runID)
	if native != "" {
		s.NoteInjected(runID, "message", "", len(native), "native_inbox")
	}
	return prefix + native
}

// actorOf resolves who is speaking on the console API. The gate stamps
// X-Zrcin-Actor from the agent token (cmd/zrcin auth.wrap), so a harness write is
// attributed to the commander even when the model forgets the header; a request
// on the operator credential stays the operator. The header remains a claim
// about the speaker, not a second security boundary.
func actorOf(r *http.Request) string {
	if r != nil && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Zrcin-Actor")), collab.CommanderID) {
		return collab.CommanderID
	}
	return collab.OperatorID
}

// senderOf is the sender for a message action: an agent request carries a
// verified identity, a console request carries only the claim above.
func senderOf(r *http.Request) string {
	if id, ok := identityOf(r); ok {
		return id.ParticipantID
	}
	return actorOf(r)
}

// quotedMessage is what a reply may cite. ID is the IOA transport id the edge
// needs; the application id the prompt showed is what the caller passes in.
type quotedMessage struct {
	ID   string
	From string
	To   string
	Kind string
	Text string
}

// resolveQuoted resolves one quoted identity through the IOA projection. The
// prompt shows the application identity (envelope event id); a harness-native
// record may also be quoted by its transport id. An unknown id stays unknown: a
// reply must not be accepted against a message nobody can verify.
func (s *Server) resolveQuoted(id string) (quotedMessage, bool) {
	native, ok := s.nativeMessageByID(strings.TrimSpace(id))
	if !ok {
		return quotedMessage{}, false
	}
	return quotedMessage{ID: native.IOAMessageID, From: native.From, To: native.To, Kind: native.Kind, Text: native.Text}, true
}
