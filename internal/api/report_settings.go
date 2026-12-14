package api

// 4z fork-owned. The console's read and write of the engagement's
// automatic-report switch (project/auto_report.go). The routes are mounted by
// RegisterProduct.

import (
	"encoding/json"
	"net/http"
)

type reportAutoSettings struct {
	AutoReport bool `json:"auto_report"`
}

// reportSettings answers the switch state. A nil project (bare test server) is
// answered as off — the manual default — rather than pretending there is
// something to generate for.
func (s *Server) reportSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, reportAutoSettings{AutoReport: s.Project != nil && s.Project.AutoReportOn()})
}

// updateReportSettings flips the switch and persists it in the manifest. The
// write goes through project.Project so a failed disk write rolls the in-memory
// value back instead of leaving the page ahead of the file.
func (s *Server) updateReportSettings(w http.ResponseWriter, r *http.Request) {
	if s.Project == nil {
		writeErr(w, 409, "独立服务没有项目清单，无法保存自动报告开关")
		return
	}
	var in struct {
		AutoReport *bool `json:"auto_report"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.AutoReport == nil {
		writeErr(w, 400, `请求体需要 {"auto_report": true|false}`)
		return
	}
	if err := s.Project.SetAutoReport(*in.AutoReport); err != nil {
		writeErr(w, 500, "保存失败："+err.Error())
		return
	}
	writeJSON(w, 200, reportAutoSettings{AutoReport: *in.AutoReport})
}
