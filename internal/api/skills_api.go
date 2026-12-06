package api

// 技能库管理面：上传、列表、删除
// <数据目录>/skills/ 下的技能。操作员专属：技能决定执行者拿到的契约，会话不能
// 替操作员改它（harnessSession 一律 403）。仓库本身的形状在 internal/skills
// （zip 校验、zip slip、重名拒绝），这里只是接口面。
//
// 挂载两处：项目面 mux（/p/<id>/api/skills）与实例面（/api/skills，设置页）。
// 两处调用同一个 ServeSkills，规则只有一份。

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/skills"
)

// ServeSkills is the whole skill-library route: GET lists, POST uploads the
// archive body (?overwrite=true to replace), DELETE removes ?name= or the
// /api/skills/{name} path segment.
func ServeSkills(dir string, w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "技能库属于操作员：会话不能上传、列表或删除自己的技能。",
			"code":  "operator_only",
		})
		return
	}
	switch {
	case r.URL.Path == "/api/skills" && r.Method == http.MethodGet:
		entries, err := skills.List(dir)
		if err != nil {
			writeErr(w, 500, "读取技能目录失败："+err.Error())
			return
		}
		if entries == nil {
			entries = []skills.Entry{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"skills": entries})
	case r.URL.Path == "/api/skills" && r.Method == http.MethodPost:
		if s := strings.TrimSpace(r.Header.Get("Content-Type")); !strings.HasPrefix(s, "application/zip") && !strings.HasPrefix(s, "application/octet-stream") && s != "" {
			writeErr(w, http.StatusUnsupportedMediaType, "技能上传的请求体是 zip 文件（Content-Type: application/zip）")
			return
		}
		overwrite, err := strconv.ParseBool(r.URL.Query().Get("overwrite"))
		if err != nil {
			overwrite = false
		}
		entry, err := skills.InstallZip(dir, r.Body, overwrite)
		if err != nil {
			writeSkillError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"skill": entry})
	case r.Method == http.MethodDelete && (r.URL.Path == "/api/skills" || strings.HasPrefix(r.URL.Path, "/api/skills/")):
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" && strings.HasPrefix(r.URL.Path, "/api/skills/") {
			name = strings.TrimPrefix(r.URL.Path, "/api/skills/")
		}
		if err := skills.Delete(dir, name); err != nil {
			writeSkillError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "name": name})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "技能库支持 GET/POST /api/skills 与 DELETE /api/skills/{name}")
	}
}

// writeSkillError maps the library's refusals onto the documented statuses: a
// duplicate or a builtin-name refusal is a 409 with a code the console can act
// on (overwrite prompt / no delete button), everything else is the operator's
// input problem (400) unless the library itself broke.
func writeSkillError(w http.ResponseWriter, err error) {
	text := err.Error()
	switch {
	case strings.Contains(text, "已存在同名技能"):
		writeJSON(w, http.StatusConflict, map[string]any{"error": text, "code": "skill_exists"})
	case strings.Contains(text, "内置技能"):
		writeJSON(w, http.StatusConflict, map[string]any{"error": text, "code": "skill_builtin"})
	case strings.Contains(text, "没有这个技能"):
		writeErr(w, 404, text)
	default:
		writeErr(w, 400, text)
	}
}

// skillsRoute is the Server method behind the project-mux registration; it
// serves the instance-level SkillsDir.
func (s *Server) skillsRoute(w http.ResponseWriter, r *http.Request) {
	ServeSkills(s.SkillsDir, w, r)
}
