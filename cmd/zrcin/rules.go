package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/rules"
)

// The rule library is instance-level: rules are tooling, not an engagement,
// so the global shell talks to /api/rules directly (docs/rules.md). Every
// route is the operator's; a harness session looks up what the node runs with
// the cyberhub tool instead.

func (h *hub) ruleLibrary(w http.ResponseWriter) *rules.Store {
	if h.rules == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "规则库未配置"})
		return nil
	}
	return h.rules
}

// serveRules lists the library: both layers and, for the instance files, the
// node's report of whether it runs them.
func (h *hub) serveRules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit > 500 {
		limit = 500
	}
	// The console's filters name the whole library "all"; the library takes an
	// empty filter for that, so "all" must never reach it as a value.
	kind, origin := r.URL.Query().Get("kind"), r.URL.Query().Get("source")
	if kind == "all" {
		kind = ""
	}
	if origin == "all" {
		origin = ""
	}
	page, matched, err := lib.List(rules.ListOptions{
		Kind:   kind,
		Origin: origin,
		Query:  r.URL.Query().Get("q"),
		Offset: offset,
		Limit:  limit,
	})
	if err != nil {
		rulesError(w, err)
		return
	}
	meta, err := lib.Meta()
	if err != nil {
		rulesError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dir": lib.Dir, "rules": page, "matched": matched,
		"fallback_kinds": meta.FallbackKinds, "builtin": meta.Builtin,
	})
}

// serveRuleKinds is the console's only list of kinds: the twelve directories
// with their extensions, source shape, layout and identity.
func (h *hub) serveRuleKinds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"kinds": rules.Kinds()})
}

// serveRuleContent returns one rule's text: an instance file by path, a
// built-in by kind and name. Without a source, a path means the instance
// layer and a name means the built-in one.
func (h *hub) serveRuleContent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	query := r.URL.Query()
	ref := rules.ContentRef{Kind: query.Get("kind"), Origin: query.Get("source"), Path: query.Get("path"), Name: query.Get("name")}
	if ref.Origin == "" {
		if ref.Path != "" {
			ref.Origin = rules.OriginInstance
		} else {
			ref.Origin = rules.OriginBuiltin
		}
	}
	content, err := lib.Content(ref)
	if err != nil {
		rulesError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind": ref.Kind, "origin": ref.Origin, "path": ref.Path, "name": ref.Name, "content": content,
	})
}

// serveRuleFile writes and removes an instance file. A pasted rule is posted
// without a path or a revision: its content names the file. A rewrite and a
// deletion carry the revision the console read; a mismatch is the console
// working from a stale list, not a race to win.
func (h *hub) serveRuleFile(w http.ResponseWriter, r *http.Request) {
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		var in struct {
			Path     string `json:"path"`
			Kind     string `json:"kind"`
			Name     string `json:"name"`
			Category string `json:"category"`
			Content  string `json:"content"`
			Revision string `json:"revision"`
		}
		// The JSON envelope carries the rule text; allow the 16 MiB single-file
		// limit plus escaping and the other fields.
		bodyLimit := rules.MaxSingleFileSize + 2<<20
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyLimit)).Decode(&in); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "规则内容超过 16 MiB"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
			return
		}
		if in.Path == "" {
			if r.Method == http.MethodPut {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "改写已有规则需要 path"})
				return
			}
			path, err := rules.DerivePath(in.Kind, in.Content, in.Category, in.Name)
			if err != nil {
				rulesError(w, err)
				return
			}
			in.Path = path
		}
		rows, err := lib.Put(in.Path, in.Content, in.Revision)
		if err != nil {
			rulesError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rules": rows})
	case http.MethodDelete:
		var in struct {
			Path     string `json:"path"`
			Revision string `json:"revision"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
			return
		}
		if err := lib.Delete(in.Path, in.Revision); err != nil {
			rulesError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST / PUT / DELETE"})
	}
}

// serveRulePromote moves an executioner's generated file into the operator's
// layout. The revision is the ordinary stale-console guard; a target holding
// different bytes is a conflict.
func (h *hub) serveRulePromote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	var in struct {
		Path     string `json:"path"`
		Revision string `json:"revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
		return
	}
	promotion, err := lib.Promote(in.Path, in.Revision)
	if err != nil {
		rulesError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, promotion)
}

// importRules copies rule files into the library. Relative paths resolve
// against the data directory, like every other import.
func (h *hub) importRules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	var in struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
		return
	}
	p := strings.TrimSpace(in.Path)
	if p == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "需要 path：规则文件或目录（相对 <data>）"})
		return
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(h.cfg.DataDir, filepath.FromSlash(p))
	}
	res, err := lib.Import(p, in.Kind)
	if err != nil {
		rulesError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// serveRulesStatus returns the node's report as it wrote it, and whether the
// node reported at all.
func (h *hub) serveRulesStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	state, reported, err := lib.Status()
	if err != nil {
		rulesError(w, err)
		return
	}
	// Per-node delivery results (ticket 15): a node with no record is
	// reported as unreported, never as synced.
	writeJSON(w, http.StatusOK, map[string]any{
		"reported": reported, "state": state, "nodes": h.rulesSyncStatus(),
	})
}

// uploadRules takes one rule file or an archive of them into the library.
// The body is the raw bytes (application/octet-stream); name, category and
// overwrite travel in the query. The library plans everything in memory and
// answers with a per-file verdict, so a conflict is something the operator
// sees and resolves, never something the server guesses.
func (h *hub) uploadRules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	lib := h.ruleLibrary(w)
	if lib == nil {
		return
	}
	// The archive limit is the upper bound of any upload; a single yaml has
	// its own, tighter one that the library names in its refusal.
	if r.ContentLength > rules.MaxArchiveSize {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": fmt.Sprintf("上传最大 %d MiB", rules.MaxArchiveSize>>20)})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, rules.MaxArchiveSize))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "读取上传内容失败（超过大小限制）"})
		return
	}
	query := r.URL.Query()
	report, err := lib.Upload(rules.UploadOptions{
		Name:      query.Get("name"),
		Kind:      query.Get("kind"),
		Category:  query.Get("category"),
		Overwrite: query.Get("overwrite") == "1" || query.Get("overwrite") == "true",
		Data:      data,
	})
	if err != nil {
		rulesError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// rulesError maps the library's refusals: a stale revision is a conflict, a
// missing rule is a 404, an unconfigured library is a 503, and an oversized
// upload is a 413.
func rulesError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, rules.ErrRevision):
		status = http.StatusConflict
	case errors.Is(err, rules.ErrNotFound), errors.Is(err, rules.ErrBuiltinContent):
		status = http.StatusNotFound
	case errors.Is(err, rules.ErrNotConfigured):
		status = http.StatusServiceUnavailable
	case errors.Is(err, rules.ErrTooLarge):
		status = http.StatusRequestEntityTooLarge
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
