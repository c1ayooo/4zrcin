package api

import "net/http"

// RegisterProduct mounts the product's project routes. The kernel's Register
// calls it (api.go) on the same project mux: a path the kernel
// already owns is never re-registered here — the product picks its own path
// instead (the asset library's query search lives under /api/assets/search
// because GET /api/assets stays the kernel's imported-asset list).
func (s *Server) RegisterProduct(mux *http.ServeMux) {
	// 操作员上传的文件：写与删只在操作员面。
	s.registerOperatorFiles(mux)

	// Report evaluation (internal/api/eval_seed.go, docs/report-eval.md): the
	// report-eval command's operator-only seed and trigger exist only when the
	// instance started with --report-eval. A real instance without the flag
	// answers 404 on both, so a mistyped ZRCIN_EVAL_BASE_URL finds nothing to
	// talk to.
	if s.evalModeOn() {
		mux.HandleFunc("POST /api/eval/seed", s.evalSeed)
		mux.HandleFunc("POST /api/eval/report", s.evalReport)
	}

	// Asset library (internal/assetsmirror).
	mux.HandleFunc("GET /api/assets/search", s.searchAssets)
	mux.HandleFunc("GET /api/assets/{id}", s.assetDetail)
	mux.HandleFunc("GET /api/assets/members", s.listAssetMembers)
	mux.HandleFunc("GET /api/assets/candidates", s.listAssetCandidates)
	mux.HandleFunc("POST /api/assets/candidates/{id}/evaluate", s.evaluateAssetCandidate)
	mux.HandleFunc("POST /api/assets/candidates/{id}/register", s.registerAssetCandidate)
	mux.HandleFunc("POST /api/assets/candidates/{id}/drop", s.dropAssetCandidate)
	mux.HandleFunc("GET /api/assets/tree", s.assetTree)
	mux.HandleFunc("GET /api/assets/units", s.assetUnits)
	mux.HandleFunc("POST /api/assets/units", s.assetUnitCreate)
	mux.HandleFunc("DELETE /api/assets/units/{id}", s.assetUnitDelete)
	mux.HandleFunc("POST /api/assets/{id}/unit", s.assetUnitAssign)
	mux.HandleFunc("GET /api/assets/export", s.assetExport)
	mux.HandleFunc("POST /api/assets/rebuild", s.assetRebuild)

	// Fence console side: scope rules and the egress proxy record.
	mux.HandleFunc("GET /api/scope-rules", s.getScopeRules)
	mux.HandleFunc("PUT /api/scope-rules", s.saveScopeRules)
	mux.HandleFunc("GET /api/egress-proxy", s.getEgressProxy)
	mux.HandleFunc("PUT /api/egress-proxy", s.saveEgressProxy)

	// Automatic report switch (cmd/zrcin/feishu_report.go reads it at the trigger).
	mux.HandleFunc("GET /api/reports/settings", s.reportSettings)
	mux.HandleFunc("PUT /api/reports/settings", s.updateReportSettings)

	// Report replay archive (internal/report/replay.go, 4zreport/replay).
	mux.HandleFunc("GET /api/reports/{id}/replay.zip", s.serveReportReplay)

	// Daily run window (internal/api/run_window.go, 4zcontrol/runwindow).
	mux.HandleFunc("GET /api/run-window", s.getRunWindow)
	mux.HandleFunc("PUT /api/run-window", s.putRunWindow)
	// WAF identification policy (internal/api/waf_policy.go, 4zcontrol/wafpolicy).
	mux.HandleFunc("GET /api/waf-policy", s.getWafPolicy)
	mux.HandleFunc("PUT /api/waf-policy", s.putWafPolicy)

	// Post-fix retest (internal/verifier/retest.go, 4zreport/retest).
	mux.HandleFunc("POST /api/facts/{id}/retest", s.startFactRetest)
	mux.HandleFunc("GET /api/facts/{id}/retests", s.listFactRetests)

	// Evidence backfill (internal/verifier/backfill.go).
	mux.HandleFunc("POST /api/facts/{id}/backfill", s.startFactBackfill)

	// Scan jobs.
	mux.HandleFunc("GET /api/scans", s.listScanJobs)
	mux.HandleFunc("POST /api/scans", s.createScanJob)
	mux.HandleFunc("POST /api/scans/{id}/cancel", s.cancelScanJob)
	mux.HandleFunc("GET /api/scans/{id}/artifacts", s.listScanJobArtifacts)
	mux.HandleFunc("POST /api/scans/{id}/artifacts", s.syncScanJobArtifacts)
	mux.HandleFunc("POST /api/scans/{id}/import", s.importScanJobAssets)

	// Hub administration.
	mux.HandleFunc("GET /api/hub/status", s.hubStatus)
	mux.HandleFunc("GET /api/hub/sessions", s.hubSessions)
	mux.HandleFunc("DELETE /api/hub/sessions/{id}", s.hubSessionDelete)
	mux.HandleFunc("GET /api/hub/app", s.hubApp)
	mux.HandleFunc("GET /api/hub-config", s.hubConfigRoute)
	mux.HandleFunc("POST /api/hub-config/test", s.hubConfigRoute)

	// Webshell ledger.
	mux.HandleFunc("GET /api/shells", s.listShells)
	mux.HandleFunc("POST /api/shells", s.registerShell)
	mux.HandleFunc("PUT /api/shells/{id}", s.updateShell)
	mux.HandleFunc("DELETE /api/shells/{id}", s.forgetShell)
	mux.HandleFunc("POST /api/shells/{id}/op", s.runShellOp)

	// Remote operations (4zops).
	mux.HandleFunc("GET /api/ops/connections", s.listOpsConnections)
	mux.HandleFunc("POST /api/ops/connections", s.createOpsConnection)
	mux.HandleFunc("GET /api/ops/connections/{id}", s.getOpsConnection)
	mux.HandleFunc("PUT /api/ops/connections/{id}", s.updateOpsConnection)
	mux.HandleFunc("DELETE /api/ops/connections/{id}", s.deleteOpsConnection)
	mux.HandleFunc("POST /api/ops/connections/{id}/probe", s.probeOpsConnection)
	mux.HandleFunc("POST /api/ops/connections/{id}/files/list", s.listOpsFiles)
	mux.HandleFunc("POST /api/ops/connections/{id}/files/mkdir", s.mkdirOpsFiles)
	mux.HandleFunc("POST /api/ops/connections/{id}/files/rename", s.renameOpsFiles)
	mux.HandleFunc("POST /api/ops/connections/{id}/files/delete", s.deleteOpsFiles)
	mux.HandleFunc("POST /api/ops/connections/{id}/catalog", s.catalogOpsConnection)
	mux.HandleFunc("POST /api/ops/connections/{id}/browse", s.browseOpsConnection)
	mux.HandleFunc("POST /api/ops/connections/{id}/query", s.queryOpsConnection)
	mux.HandleFunc("GET /api/ops/connections/{id}/history", s.listOpsQueries)
	mux.HandleFunc("POST /api/ops/connections/{id}/history/{query}/rerun", s.rerunOpsQuery)
	mux.HandleFunc("GET /api/ops/connections/{id}/terminal", s.opsTerminalWS)
	mux.HandleFunc("GET /api/ops/connections/{id}/files/transfer", s.opsTransferWS)
	mux.HandleFunc("GET /api/ops/actions", s.listOpsActions)

	mux.HandleFunc("GET /api/jev/library", s.jevLibrary)
	mux.HandleFunc("/api/skills", s.skillsRoute)
	mux.HandleFunc("/api/skills/{name}", s.skillsRoute)
	mux.HandleFunc("GET /api/runs/{id}/events/stream", s.runEventsStream)
}
