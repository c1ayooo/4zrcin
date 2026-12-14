package api

// Read-only projection of the ledger's scope cells (internal/coverage).
//
// This is a read over recorded facts and evidence, not a scan and not a target
// list: a cell exists only because the ledger recorded a scope (endpoint,
// prefix or host) on a fact, and it is "tested" only when that cell carries an
// attributable observation whose claim form counts as a test. Endpoints nobody
// recorded remain unknown, which is why the response carries a note instead of
// implying a whole-site enumeration.

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/coverage"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

const (
	coverageDefaultLimit = 50
	coverageMaxLimit     = 200
	// coverageBlindPreviewLimit is the bounded glance returned beside the page:
	// the state page and the board show at most ten. The complete blind list is
	// the layer=blind page itself.
	coverageBlindPreviewLimit = 10
	// coverageNote states what the counts are and are not. It is fixed, not
	// derived: no wording can turn a discovered subset into a denominator.
	coverageNote = "这些 cell 由账本中已有的事实与证据派生，不是整站端点枚举；账本里没有记录的端点仍然未知，未测数量只覆盖已经发现的作用域。"
)

// coverageListResponse is the public shape of GET /api/coverage. Counts are
// whole-scope (the intent filter, when present), not page counts. Cells is the
// requested layer page; BlindSpots is the bounded glance independent of the
// page. Unattributed lists the originals no condition-level result can be tied
// to; it is always a JSON array, like BlindSpots.
type coverageListResponse struct {
	Cells        []coverage.Cell                 `json:"cells"`
	BlindSpots   []coverage.Cell                 `json:"blind_spots"`
	Unattributed []coverage.UnattributedEvidence `json:"unattributed"`
	Tested       int                             `json:"tested"`
	Untested     int                             `json:"untested"`
	Hosts        []coverage.HostCoverage         `json:"hosts"`
	NextCursor   string                          `json:"next_cursor,omitempty"`
	HasMore      bool                            `json:"has_more"`
	Note         string                          `json:"note"`
}

// coverageList serves GET /api/coverage?intent=&layer=blind|tested|all&limit=&cursor=.
//
// The route is mounted on the same authenticated mux as the other project
// reads, so the console token and the harness session credential reach it the
// same way. A harness session gets the same projection: it is labels and fact
// ids derived from facts the session can already read; evidence bytes stay
// behind the operator-only evidence endpoints.
func (s *Server) coverageList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	layer := strings.TrimSpace(q.Get("layer"))
	if layer == "" {
		layer = "blind"
	}
	switch layer {
	case "blind", "tested", "all":
	default:
		writeErr(w, http.StatusBadRequest, "layer 只能是 blind、tested 或 all")
		return
	}

	limit := coverageDefaultLimit
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > coverageMaxLimit {
			writeErr(w, http.StatusBadRequest, "limit 必须是 1 至 200 的整数")
			return
		}
		limit = n
	}
	// The cursor is a plain offset into the stable, sorted cell list. It is
	// deliberately not a snapshot token: a rebuild between pages can shift
	// rows, and the response says "has_more" instead of pretending otherwise.
	offset := 0
	if cursor := strings.TrimSpace(q.Get("cursor")); cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "cursor 是上一次响应里的 next_cursor")
			return
		}
		offset = n
	}

	db := s.Store.Snapshot()
	if intent := strings.TrimSpace(q.Get("intent")); intent != "" {
		if _, ok := s.Store.GetIntent(intent); !ok {
			writeErr(w, http.StatusNotFound, "intent not found")
			return
		}
		db = coverageIntentDB(db, intent)
	}
	cov := coverage.Build(db)

	rows := coverageCellsForLayer(cov, layer)
	// Clamp once so both the slice and the cursor arithmetic work on offsets
	// that actually exist; a cursor past the end is an empty last page, not an
	// error and not an integer-overflowed next_cursor.
	if offset > len(rows) {
		offset = len(rows)
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	page := append([]coverage.Cell{}, rows[offset:end]...)
	hasMore := end < len(rows)
	next := ""
	if hasMore {
		next = strconv.Itoa(end)
	}

	blind := cov.BlindSpots
	if len(blind) > coverageBlindPreviewLimit {
		blind = blind[:coverageBlindPreviewLimit]
	}
	if blind == nil {
		blind = []coverage.Cell{}
	}
	unattributed := cov.Unattributed
	if unattributed == nil {
		unattributed = []coverage.UnattributedEvidence{}
	}
	hosts := cov.Hosts
	if hosts == nil {
		hosts = []coverage.HostCoverage{}
	}

	writeJSON(w, http.StatusOK, coverageListResponse{
		Cells:        page,
		BlindSpots:   blind,
		Unattributed: unattributed,
		Tested:       cov.Tested,
		Untested:     cov.Untested,
		Hosts:        hosts,
		NextCursor:   next,
		HasMore:      hasMore,
		Note:         coverageNote,
	})
}

// coverageCellsForLayer selects the page source. All three lists keep the
// coverage package's stable host/selector/condition order.
func coverageCellsForLayer(cov coverage.Coverage, layer string) []coverage.Cell {
	switch layer {
	case "blind":
		return cov.BlindSpots
	case "tested":
		tested := make([]coverage.Cell, 0, cov.Tested)
		for _, c := range cov.Cells {
			if c.Tested {
				tested = append(tested, c)
			}
		}
		return tested
	default:
		return cov.Cells
	}
}

// coverageIntentDB narrows the projection to one direction's facts and the
// evidence those facts cite. It keeps the coverage package unchanged: the
// filter is a smaller input snapshot, not a second derivation rule. Facts keep
// their recorded intent_id; an id that no longer exists is a 404 in the handler.
func coverageIntentDB(db store.DB, intentID string) store.DB {
	cited := make(map[string]bool)
	facts := make([]model.Fact, 0, len(db.Facts))
	for _, f := range db.Facts {
		if f.IntentID != intentID {
			continue
		}
		facts = append(facts, f)
		for _, id := range f.EvidenceIDs {
			if id != "" {
				cited[id] = true
			}
		}
	}
	evidence := make([]model.Evidence, 0, len(cited))
	for _, e := range db.Evidence {
		if cited[e.ID] {
			evidence = append(evidence, e)
		}
	}
	return store.DB{Facts: facts, Evidence: evidence}
}
