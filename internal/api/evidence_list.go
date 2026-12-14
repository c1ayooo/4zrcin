package api

import (
	"net/http"
	"strconv"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// evidenceListRow is one evidence row plus its reverse index into the ledger.
// The index is read-derived (model.Fact.EvidenceIDs), never persisted: the
// evidence row itself stays exactly the original artifact it was admitted as.
type evidenceListRow struct {
	model.Evidence
	FactIDs []string `json:"fact_ids,omitempty"`
}

// evidenceListView is the list response with the reverse index attached. It
// keeps the page's own fields so the cursor contract does not change.
type evidenceListView struct {
	Evidence   []evidenceListRow `json:"evidence"`
	Total      int               `json:"total"`
	TotalBytes int64             `json:"total_bytes"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// evidenceRowsAttachFacts adds the fact ids that cite each evidence row. Facts
// are read once per response; an evidence row cited by no fact keeps no field
// rather than an empty array, so the console can hide the column entirely.
func evidenceRowsAttachFacts(rows []model.Evidence, factsByEvidence map[string][]string) []evidenceListRow {
	out := make([]evidenceListRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, evidenceListRow{Evidence: row, FactIDs: factsByEvidence[row.ID]})
	}
	return out
}

func (s *Server) listEvidence(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	params := r.URL.Query()
	if !params.Has("limit") && !params.Has("cursor") && !params.Has("intent") && !params.Has("run") && !params.Has("referenced") {
		// Legacy unpaged response: every row, with the same totals the paged
		// path reports so a consumer cannot read 0 for a non-empty library.
		page := s.Store.EvidenceList()
		writeJSON(w, http.StatusOK, evidenceListView{
			Evidence:   evidenceRowsAttachFacts(page.Evidence, page.FactIDs),
			Total:      page.Total,
			TotalBytes: page.TotalBytes,
		})
		return
	}

	const maxLimit = 200
	query := store.EvidenceQuery{
		Limit: maxLimit, After: params.Get("cursor"),
		IntentID: params.Get("intent"), RunID: params.Get("run"),
	}
	if params.Has("limit") {
		limit, err := strconv.Atoi(params.Get("limit"))
		if err != nil || limit < 1 || limit > maxLimit {
			writeErr(w, http.StatusBadRequest, "limit 必须是 1 至 200 的整数")
			return
		}
		query.Limit = limit
	}
	if params.Has("referenced") {
		value := params.Get("referenced")
		if value != "true" && value != "false" {
			writeErr(w, http.StatusBadRequest, "referenced 必须是 true 或 false")
			return
		}
		referenced := value == "true"
		query.Referenced = &referenced
	}

	page, ok := s.Store.EvidencePage(query)
	if !ok {
		writeErr(w, http.StatusBadRequest, "证据列表游标已失效，请刷新列表")
		return
	}
	writeJSON(w, http.StatusOK, evidenceListView{
		Evidence:   evidenceRowsAttachFacts(page.Evidence, page.FactIDs),
		Total:      page.Total,
		TotalBytes: page.TotalBytes,
		NextCursor: page.NextCursor,
	})
}
