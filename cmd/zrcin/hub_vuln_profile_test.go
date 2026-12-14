package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/vulnlib"
)

// libraryEntryOf reads the one entry of the fixture's library through the hub's
// own list route.
func libraryEntryOf(t *testing.T, h *hub) vulnlib.Entry {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vulns", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var page vulnlib.ListPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Vulns) != 1 {
		t.Fatalf("library holds %d entries, want 1", len(page.Vulns))
	}
	return page.Vulns[0]
}

// The library entry is the fact's mirror, write-up included. 复现的失败（库条目
// 不带剖面之前）：按证据补写落到了事实上，漏洞库详情却写「这条条目没有写剖面」，
// 核验记录也不标旧断言——页面读的 profile、severity_note 与 claim_version 在
// 真实接口里永远是空的（界面的测试用的是带这些字段的模拟行）。
func TestVulnMirrorCarriesTheWriteUpAndClaimVersions(t *testing.T) {
	h, p, _ := setupLabeledProject(t)
	f, err := p.Store.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "越权读订单", Summary: "s", Severity: model.SeverityHigh,
		SeverityNote: "高：可读全部订单",
		Profile:      &model.VulnDetails{Impact: "读出全部订单", Steps: []model.VulnStep{{Title: "一步"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A review proves v1…
	if _, err := p.Store.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash}); err != nil {
		t.Fatal(err)
	}
	// …and an evidence backfill lands on the same fact: the claim moves on.
	landed, err := p.Store.UpdateFact(f.ID, func(x *model.Fact) {
		x.SeverityNote = "高危：登录后即可读出全部订单"
		x.Profile = &model.VulnDetails{Impact: "读出全部订单", Assets: []string{"api.example"}, Steps: []model.VulnStep{{Title: "一步"}, {Title: "否定对照"}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, landed, nil)

	entry := libraryEntryOf(t, h)
	if entry.SeverityNote != "高危：登录后即可读出全部订单" || entry.Profile == nil || entry.Profile.Impact != "读出全部订单" ||
		len(entry.Profile.Steps) != 2 || entry.Profile.Assets[0] != "api.example" {
		t.Fatalf("the entry does not mirror the landed write-up: note=%q profile=%+v", entry.SeverityNote, entry.Profile)
	}
	if entry.ClaimVersion != 2 {
		t.Fatalf("entry claim_version = %d, want the fact's 2", entry.ClaimVersion)
	}
	if entry.Review == nil || entry.Review.ClaimVersion != 1 || entry.Review.Verdict != "pass" {
		t.Fatalf("the copied review must say which version it proved: %+v", entry.Review)
	}

	// The stored entry owns its copy: an edit to the fact row afterwards never reaches the library through a shared slice.
	landed.Profile.Assets[0] = "mutated"
	if again := libraryEntryOf(t, h); again.Profile.Assets[0] != "api.example" {
		t.Fatalf("the entry shares backing with the fact row: %+v", again.Profile)
	}
}
