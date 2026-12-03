package api

import (
	"net/http"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// broadcastExecutorDirective writes one IOA record per live direction. IOA is
// the message store, so there is no batch row to persist: the recipient set is
// the live directions at send time, and each send carries a stable application
// id derived from the operator's key, so retrying the same request does not
// duplicate a record the projection already has.
func (s *Server) broadcastExecutorDirective(w http.ResponseWriter, r *http.Request, text, key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		writeErr(w, 400, "群发必须带 idempotency_key")
		return
	}
	type result struct {
		IntentID string         `json:"intent_id"`
		Message  *model.Message `json:"message,omitempty"`
		Created  bool           `json:"created"`
		Error    string         `json:"error,omitempty"`
	}
	results := make([]result, 0)
	failed := 0
	for _, in := range s.Store.ListIntents() {
		switch in.Status {
		case model.StatusPending, model.StatusRunning, model.StatusWaiting:
		default:
			continue
		}
		item := result{IntentID: in.ID}
		msg, err := s.sendOutgoing(r.Context(), outgoingMessage{
			To: collab.ParticipantID(in.ID), From: collab.OperatorID, Kind: "directive", Text: text,
			EventID: messageEventID("broadcast\x00" + s.projectID() + "\x00" + in.ID + "\x00" + key),
		})
		if err != nil {
			item.Error = err.Error()
			failed++
		} else {
			item.Created = true
			item.Message = &msg
		}
		results = append(results, item)
	}
	batchID := messageEventID("broadcast-batch\x00" + s.projectID() + "\x00" + key)
	s.recordAction("directive_broadcast", batchID, text)
	writeJSON(w, http.StatusAccepted, map[string]any{"kind": "broadcast", "target": "executors", "batch_id": batchID, "recipients": results, "failed": failed, "total": len(results), "persistent": false})
}
