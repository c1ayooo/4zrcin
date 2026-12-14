package api

// The project fence face (docs/01-architecture.md §15): the scope-rule table
// and the egress binding, read and edited like the three documents — revision
// compared on every save, the whole table refused when any field is bad, and
// the unconfigured project answered as such. Only the operator writes: these
// tables are what the asset review judges a registration against, the same
// class of edit as the documents themselves.

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/c1ayooo/4zfence/scoperules"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/c1ayooo/4zrcin/internal/settings"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// scopeRulesView is the console's read of the rule table. Set is nil for the
// unconfigured project (configured=false), where nothing is checked against
// the rules.
type scopeRulesView struct {
	Configured bool            `json:"configured"`
	Revision   uint64          `json:"revision"`
	UpdatedAt  time.Time       `json:"updated_at,omitempty"`
	UpdatedBy  string          `json:"updated_by,omitempty"`
	Set        *scoperules.Set `json:"set"`
}

func (s *Server) scopeRulesView() scopeRulesView {
	row, ok := s.Store.ScopeRules()
	if !ok {
		return scopeRulesView{}
	}
	set := row.Set
	return scopeRulesView{
		Configured: true, Revision: row.Revision,
		UpdatedAt: row.UpdatedAt, UpdatedBy: row.UpdatedBy,
		Set: &set,
	}
}

func (s *Server) getScopeRules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.scopeRulesView())
}

// saveScopeRules is the single write entry for the table. Validation runs
// before the revision check reports every offending field at once; the store
// re-validates behind the lock.
func (s *Server) saveScopeRules(w http.ResponseWriter, r *http.Request) {
	if _, participant := identityOf(r); participant || actorOf(r) != collab.OperatorID {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Revision uint64          `json:"revision"`
		Set      *scoperules.Set `json:"set"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
		return
	}
	if req.Set == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少规则表：body 需要带 set 字段"})
		return
	}
	if errs := scope.ValidateScopeRules(*req.Set); len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  "范围规则未保存，逐字段修正后重试",
			"errors": errs,
		})
		return
	}
	// The gate above admits only the operator; documentAuthor asks the same
	// question the gate does so a later mount change cannot make the ledger
	// lie about who saved.
	by := documentAuthor(r)
	row, err := s.Store.SaveScopeRules(req.Revision, *req.Set, by)
	if errors.Is(err, store.ErrDocumentConflict) {
		current := s.scopeRulesView()
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "范围规则已被改过：刷新看当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": current.Revision, "updated_at": current.UpdatedAt},
		})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": row.Revision, "updated_at": row.UpdatedAt,
		"changed": row.Revision != req.Revision,
	})
}

// egressProxyView is the console's read of the egress binding. The URL is
// masked (credentials replaced by ***): the console edits the host without
// ever echoing the secret part.
type egressProxyView struct {
	Configured bool      `json:"configured"`
	Revision   uint64    `json:"revision"`
	Enabled    bool      `json:"enabled"`
	URL        string    `json:"url,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
	UpdatedBy  string    `json:"updated_by,omitempty"`
}

func (s *Server) getEgressProxy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.egressProxyView())
}

func (s *Server) egressProxyView() egressProxyView {
	row, ok := s.Store.EgressProxy()
	if !ok {
		return egressProxyView{}
	}
	return egressProxyView{
		Configured: true, Revision: row.Revision, Enabled: row.Config.Enabled,
		URL:       settings.MaskProxyCredentials(row.Config.URL),
		UpdatedAt: row.UpdatedAt, UpdatedBy: row.UpdatedBy,
	}
}

func (s *Server) saveEgressProxy(w http.ResponseWriter, r *http.Request) {
	if _, participant := identityOf(r); participant || actorOf(r) != collab.OperatorID {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Revision uint64 `json:"revision"`
		Enabled  bool   `json:"enabled"`
		URL      string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
		return
	}
	// A masked userinfo keeps the stored credentials so the host or port can
	// change without retyping them; a mask with nothing stored behind it is an
	// error, not a silent strip.
	stored, _ := s.Store.EgressProxy()
	merged, err := settings.ApplyProxyUpdate(stored.Config.URL, req.URL)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  "出口代理未保存",
			"errors": []scope.FieldError{{Field: "url", Message: err.Error()}},
		})
		return
	}
	if err := scope.ValidateEgressURL(merged); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  "出口代理未保存",
			"errors": []scope.FieldError{{Field: "url", Message: err.Error()}},
		})
		return
	}
	by := documentAuthor(r)
	row, err := s.Store.SaveEgressProxy(req.Revision, scope.EgressConfig{Enabled: req.Enabled, URL: merged}, by)
	if errors.Is(err, store.ErrDocumentConflict) {
		current := s.egressProxyView()
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "出口代理已被改过：刷新看当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": current.Revision, "updated_at": current.UpdatedAt},
		})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": row.Revision, "updated_at": row.UpdatedAt,
		"changed": row.Revision != req.Revision,
	})
}
