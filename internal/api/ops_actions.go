package api

// Operator read surface for the remote-operation action log. Action rows are
// already written by every ops handler; the console and acceptance scripts need
// one bounded, credential-free view without running a commander round.

import (
	"net/http"
	"strconv"
	"strings"
)

type opsActionView struct {
	Seq  uint64 `json:"seq"`
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Text string `json:"text,omitempty"`
}

func (s *Server) listOpsActions(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	s.recentMu.Lock()
	all := append([]recentAction(nil), s.recent...)
	s.recentMu.Unlock()
	out := make([]opsActionView, 0, limit)
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		if !strings.HasPrefix(all[i].Kind, "ops_") {
			continue
		}
		out = append(out, opsActionView{Seq: all[i].Seq, Kind: all[i].Kind, ID: all[i].ID, Text: all[i].Text})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"actions": out})
}
