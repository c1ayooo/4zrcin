package api

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func skillZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const apiSkillMD = "---\nname: recon-helper\ndescription: 快速侦察套路\n---\n正文\n"

func skillsServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	s := &Server{SkillsDir: t.TempDir()}
	mux := http.NewServeMux()
	s.Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, ts
}

// 操作员路径：上传 → 列表可见 → 重名 409 → overwrite 覆盖 → 删除。
func TestSkillsRouteOperatorFlow(t *testing.T) {
	_, ts := skillsServer(t)

	upload, err := http.Post(ts.URL+"/api/skills", "application/zip", bytes.NewReader(skillZip(t, map[string]string{"SKILL.md": apiSkillMD})))
	if err != nil {
		t.Fatal(err)
	}
	if upload.StatusCode != http.StatusCreated {
		t.Fatalf("upload = %d %s", upload.StatusCode, readBody(upload))
	}

	list, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(list)
	if list.StatusCode != http.StatusOK || !strings.Contains(body, "recon-helper") || !strings.Contains(body, "快速侦察套路") {
		t.Fatalf("list = %d %s", list.StatusCode, body)
	}

	conflict, err := http.Post(ts.URL+"/api/skills", "application/zip", bytes.NewReader(skillZip(t, map[string]string{"SKILL.md": apiSkillMD})))
	if err != nil {
		t.Fatal(err)
	}
	if conflict.StatusCode != http.StatusConflict || !strings.Contains(readBody(conflict), "skill_exists") {
		t.Fatalf("duplicate = %d %s", conflict.StatusCode, readBody(conflict))
	}

	overwrite, err := http.Post(ts.URL+"/api/skills?overwrite=true", "application/zip", bytes.NewReader(skillZip(t, map[string]string{"SKILL.md": apiSkillMD})))
	if err != nil {
		t.Fatal(err)
	}
	if overwrite.StatusCode != http.StatusCreated {
		t.Fatalf("overwrite = %d %s", overwrite.StatusCode, readBody(overwrite))
	}

	del, err := http.NewRequest(http.MethodDelete, ts.URL+"/api/skills/recon-helper", nil)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := http.DefaultClient.Do(del)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.StatusCode != http.StatusOK {
		t.Fatalf("delete = %d %s", deleted.StatusCode, readBody(deleted))
	}
}

// 坏压缩包、没有 SKILL.md、zip slip 都以 400 明确拒绝，错误文本说人话。
func TestSkillsRouteRejectsBadArchives(t *testing.T) {
	_, ts := skillsServer(t)
	cases := map[string][]byte{
		"not a zip":    []byte("this is not a zip"),
		"no SKILL.md":  skillZip(t, map[string]string{"README.md": "x\n"}),
		"zip slip":     skillZip(t, map[string]string{"SKILL.md": apiSkillMD, "../../evil.md": "x\n"}),
		"builtin name": skillZip(t, map[string]string{"SKILL.md": "---\nname: commander\ndescription: x\n---\n"}),
	}
	for name, body := range cases {
		resp, err := http.Post(ts.URL+"/api/skills", "application/zip", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: upload = %d %s, want 400", name, resp.StatusCode, readBody(resp))
		}
	}
}

// 会话身份拿到 403：技能是执行者契约的一部分，不能替操作员改。
func TestSkillsRouteForbiddenForHarnessSession(t *testing.T) {
	s, _ := skillsServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/skills", nil)
	rec := httptest.NewRecorder()
	ServeSkills(s.SkillsDir, rec, req.WithContext(WithAgentSurface(req.Context())))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "operator_only") {
		t.Fatalf("session GET /api/skills = %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/api/skills", strings.NewReader("x"))
	rec = httptest.NewRecorder()
	ServeSkills(s.SkillsDir, rec, req.WithContext(WithAgentSurface(req.Context())))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("session POST /api/skills = %d %s", rec.Code, rec.Body.String())
	}
}

// 项目面注册的路由在 /api/skills 与 /api/skills/{name} 两个形状上都可达。
func TestSkillsRouteIsRegistered(t *testing.T) {
	s := &Server{SkillsDir: t.TempDir()}
	mux := http.NewServeMux()
	s.Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	resp, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/skills = %d", resp.StatusCode)
	}
	if _, err := http.Get(ts.URL + "/api/skills/some-name"); err != nil {
		t.Fatal(err)
	}
}

func readBody(resp *http.Response) string {
	if resp == nil || resp.Body == nil {
		return ""
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return buf.String()
}
