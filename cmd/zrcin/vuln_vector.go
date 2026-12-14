package main

// 4z product-owned: the operator's write path for one library entry's CVSS
// vector. The library side is internal/vulnlib/vector.go.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/vulnlib"
)

// serveVulnVector is the operator's write path for one entry's CVSS vector
// (PUT /api/vulns/{id}/vector). The library validates and stores the
// normalized vector with its score and rating; the saved entry comes back so
// the console can render exactly what was stored instead of re-deriving it.
// An invalid vector is a 400 carrying the library's reason — the operator
// typed it and must see why it did not stick; an unknown id is a 404.
func (h *hub) serveVulnVector(w http.ResponseWriter, r *http.Request) {
	if h.vulns == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "漏洞库未启用"})
		return
	}
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 PUT"})
		return
	}
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/vulns/"), "/vector")
	if id == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个条目"})
		return
	}
	var in struct {
		Vector string `json:"vector"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：需要 vector 字段"})
		return
	}
	entry, err := h.vulns.SetVector(id, in.Vector)
	switch {
	case errors.Is(err, vulnlib.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, entry)
	}
}
