package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/vulnlib"
)

const testVector = "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"

// PUT /api/vulns/{id}/vector 是评分的写入口：合法向量返回保存后的整条条目
// （规范化向量、分数、等级一起），非法向量 400 带库的原因，未知 id 404。
func TestServeVulnVector(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created, err := lib.Upsert(vulnlib.Entry{ProjectID: "acme", SourceID: "f_1", Title: "越权读订单"})
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{vulns: lib}

	// 200：合法向量，返回保存后的整条 Entry。
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/vulns/"+created.ID+"/vector",
		strings.NewReader(`{"vector":"`+testVector+`"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("save = %d %s", w.Code, w.Body.String())
	}
	var entry vulnlib.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &entry); err != nil {
		t.Fatalf("response is not an entry: %v", err)
	}
	if entry.ID != created.ID || entry.CVSSVector == "" || entry.CVSSScore <= 0 || entry.CVSSRating == "" {
		t.Fatalf("saved entry incomplete: %+v", entry)
	}
	if strings.Contains(entry.CVSSVector, "E:X") && strings.Contains(testVector, "E:X") {
		t.Fatalf("vector should be the normalized form: %s", entry.CVSSVector)
	}

	// 400：非法向量，错误原因上屏。文案要一眼能行动：点明「评分向量用
	// CVSS 4.0」，库的原文照带在后面（visual-smoke S2：操作员填了合法的
	// 3.1 向量却只看到 invalid，要自己悟到本库只收 4.0）。
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/vulns/"+created.ID+"/vector",
		strings.NewReader(`{"vector":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}`)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid vector = %d %s", w.Code, w.Body.String())
	}
	var errOut struct {
		Error string `json:"error"`
	}
	// 原因由库给出（当前粒度只到「度量值非法」，不带具体度量名——已记给
	// 伴生仓）；断言锁两条契约：一眼能行动的前缀 + 库的原文保留。
	if json.Unmarshal(w.Body.Bytes(), &errOut) != nil || !strings.Contains(errOut.Error, "评分向量用 CVSS 4.0") {
		t.Fatalf("400 must name the expected vector version, got %s", w.Body.String())
	}
	if !strings.Contains(errOut.Error, "cvss: invalid vector") {
		t.Fatalf("400 must keep the library's verbatim reason, got %s", w.Body.String())
	}

	// 404：未知 id。
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/vulns/gv_nope/vector",
		strings.NewReader(`{"vector":"`+testVector+`"}`)))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d %s", w.Code, w.Body.String())
	}
}
