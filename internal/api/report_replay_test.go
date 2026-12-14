package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"

	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/report"
	"github.com/c1ayooo/4zrcin/internal/store"
)

const replayZipPacket = "GET http://10.0.0.1:8080/admin HTTP/1.1\r\nHost: 10.0.0.1:8080\r\nContent-Length: 0\r\n\r\n"

// GET /api/reports/{id}/replay.zip 与 has_replay 同一口径：ready 且证据副本
// 里有完整报文才给 zip；没有可复现请求 404（不返回空包）；非交付态 409。
func TestServeReportReplay(t *testing.T) {
	root := t.TempDir()
	writeReportDir(t, root, "rep_ok", report.Meta{Status: report.StatusReady, HasReplay: true}, map[string]string{
		"index.md":                  "# 报告\n",
		"evidence/e_1-capture.http": replayZipPacket,
	})
	writeReportDir(t, root, "rep_empty", report.Meta{Status: report.StatusReady}, map[string]string{
		"index.md":              "# 报告\n",
		"evidence/e_2-note.txt": "只是文本",
	})
	writeReportDir(t, root, "rep_draft", report.Meta{Status: report.StatusDraft}, map[string]string{
		"evidence/e_1-capture.http": replayZipPacket,
	})
	s := New(nil, nil, t.TempDir(), root)
	serve := func(id string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/reports/"+id+"/replay.zip", nil)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.serveReportReplay(rec, req)
		return rec
	}

	// ready + 完整报文：可解压的 zip，manifest 列出该条请求。
	res := serve("rep_ok")
	if res.Code != http.StatusOK {
		t.Fatalf("replay.zip = %d %s", res.Code, res.Body.String())
	}
	if got := res.Header().Get("Content-Type"); got != "application/zip" {
		t.Fatalf("Content-Type = %q", got)
	}
	zr, err := zip.NewReader(bytes.NewReader(res.Body.Bytes()), int64(res.Body.Len()))
	if err != nil {
		t.Fatalf("response is not a zip: %v", err)
	}
	var manifestBytes []byte
	requestFiles := 0
	for _, f := range zr.File {
		switch {
		case f.Name == "manifest.json":
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			manifestBytes, err = io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
		case strings.HasPrefix(f.Name, "requests/"):
			requestFiles++
		}
	}
	if manifestBytes == nil || requestFiles != 1 {
		t.Fatalf("zip entries: requests=%d, manifest present=%v", requestFiles, manifestBytes != nil)
	}
	var manifest struct {
		Entries []struct {
			ID     string `json:"id"`
			Scheme string `json:"scheme"`
		} `json:"entries"`
	}
	if json.Unmarshal(manifestBytes, &manifest) != nil || len(manifest.Entries) != 1 || manifest.Entries[0].ID != "e_1" || manifest.Entries[0].Scheme != "http" {
		t.Fatalf("manifest = %s", manifestBytes)
	}

	// ready 但没有完整报文：404，不返回空包。
	if res := serve("rep_empty"); res.Code != http.StatusNotFound {
		t.Fatalf("no replayable request = %d %s", res.Code, res.Body.String())
	}

	// 草稿不可交付：409。
	if res := serve("rep_draft"); res.Code != http.StatusConflict {
		t.Fatalf("draft = %d", res.Code)
	}

	// 报告 id 路径穿越：404。
	if res := serve("..%2Frep_ok"); res.Code == http.StatusOK {
		t.Fatal("path traversal must be refused")
	}
}

// has_replay 原样带出：列表接口逐条返回 report.json 的标记。
func TestListReportsCarriesHasReplay(t *testing.T) {
	root := t.TempDir()
	writeReportDir(t, root, "rep_ok", report.Meta{Status: report.StatusReady, HasReplay: true}, map[string]string{
		"index.md": "# 报告\n",
	})
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{CaseRoot: root, Store: st}
	rec := httptest.NewRecorder()
	s.listReports(rec, httptest.NewRequest(http.MethodGet, "/api/reports", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Reports []report.Meta `json:"reports"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Reports) != 1 || !out.Reports[0].HasReplay {
		t.Fatalf("reports = %+v", out.Reports)
	}
}
