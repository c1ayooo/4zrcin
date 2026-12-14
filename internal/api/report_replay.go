package api

// 4z product file: the report's replay archive. has_replay in report.json is
// computed at generation time from the same classifier (report.ReplayRequests),
// so the endpoint re-runs it and answers 404 when the evidence copies hold no
// full HTTP packet — the flag is a promise the download can still keep or
// honestly refuse, never an empty archive. Only a deliverable (ready) report
// hands out its material, same rule as the file endpoint; the package is the
// preserved original, unredacted.

import (
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/c1ayooo/4zrcin/internal/report"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// serveReportReplay assembles the report's replay.zip on download.
func (s *Server) serveReportReplay(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.reportDir(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "report not found")
		return
	}
	meta, err := report.ReadMeta(dir)
	if err != nil {
		writeErr(w, http.StatusConflict, "报告尚未就绪：report.json 缺失或不可读")
		return
	}
	status := meta.Status
	if meta.Status == report.StatusReady && s.Store != nil {
		status = effectiveStatus(meta, s.contentDigest(), report.ScopeDigest(s.ReportScope()))
	}
	if status != report.StatusReady {
		writeErr(w, http.StatusConflict, reportNotDeliverable(meta, status))
		return
	}
	var db store.DB
	if s.Store != nil {
		db = s.Store.Snapshot()
	}
	zipBytes, err := report.BuildReplayArchive(dir, db, time.Now())
	if errors.Is(err, report.ErrNoReplay) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "整理复现材料失败："+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "replay.zip"}))
	_, _ = w.Write(zipBytes)
}
