package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/traffic"
	"google.golang.org/protobuf/encoding/protojson"
)

// isControlPlaneFlow reports a capture whose endpoint is this instance's own
// console API. Session tools call $ZRCIN_API for facts, run tails and
// experience; those are bookkeeping, not target traffic. New rounds are
// exempted before capture, but older instances stored some of them, so the
// view hides the rows while the files stay on disk as history.
func (s *Server) isControlPlaneFlow(c traffic.Capture) bool {
	baseHost, basePort := urlEndpoint(s.apiBase())
	host, port := urlEndpoint(c.URL)
	return baseHost != "" && host == baseHost && port == basePort
}

func urlEndpoint(raw string) (host, port string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", ""
	}
	host = strings.ToLower(u.Hostname())
	port = u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		default:
			port = "80"
		}
	}
	return host, port
}

func (s *Server) listHTTPFlows(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	s.artifactMu.Lock()
	rows, total, err := traffic.ListCaptures(s.CaseRoot, q.Get("q"), q.Get("run"), q.Get("verdict"), offset, limit, s.isControlPlaneFlow)
	s.artifactMu.Unlock()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if harnessSession(r) {
		// A report/verification run's captures are the review's own HTTP output.
		// Filter them by the owning run's purpose and recount from the visible
		// rows, so a harness session cannot infer the hidden count either.
		visible := make([]traffic.Capture, 0, len(rows))
		for _, row := range rows {
			if s.supportProductHidden(r, row.RunID) {
				continue
			}
			visible = append(visible, row)
		}
		rows = visible
		total = len(rows)
	}
	writeJSON(w, 200, map[string]any{"flows": rows, "total": total})
}

func (s *Server) httpFlow(w http.ResponseWriter, r *http.Request) {
	s.artifactMu.Lock()
	meta, flow, err := traffic.ReadCapture(s.CaseRoot, r.URL.Query().Get("ref"))
	s.artifactMu.Unlock()
	if err != nil {
		writeErr(w, 404, "流量原件不可用："+err.Error())
		return
	}
	if s.supportProductHidden(r, meta.RunID) || s.isControlPlaneFlow(meta) {
		// Same 404 as a missing capture: do not confirm a support run's HTTP
		// observation exists (docs/01-architecture.md §8), and keep the
		// instance's own API bookkeeping out of the target-traffic view.
		writeErr(w, 404, "流量原件不可用：没有这条记录")
		return
	}
	b, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(flow)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="http-flow.json"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(b)
		return
	}
	writeJSON(w, 200, map[string]any{"record": meta, "flow": json.RawMessage(b)})
}
