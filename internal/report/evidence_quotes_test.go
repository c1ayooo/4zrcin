package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// evidence_quotes 是「只提示不判负」的检查：转写是否逐字不是交付门槛。
// 这组表锁定三件事——计数正确、Detail 带未匹配引用与「报告内副本」说明、
// 未匹配再多 OK 恒为 true（report.go 的状态循环只看 OK，恒真即永不因它
// incomplete）。
func TestValidateEvidenceQuotes(t *testing.T) {
	build := func(t *testing.T, description, reproduction string) []Check {
		t.Helper()
		root := t.TempDir()
		dir := filepath.Join(root, "reports", "rep_1")
		if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "HTTP/1.1 200 OK\nadmin visible\nmore context lines here"
		if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_1-packet.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		findings := []Finding{{
			Fact: "f_1", FactClaimVersion: 1, Title: "越权",
			Description: description, Reproduction: reproduction,
			Evidence: []string{"evidence/e_1-packet.txt"},
		}}
		raw, err := json.Marshal(findings)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, Findings), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "越权", EvidenceIDs: []string{"e_1"}}
		db := store.DB{
			Facts:    []model.Fact{fact},
			Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/packet.txt", Digest: digestOf([]byte(body))}},
		}
		return Validate(dir, db)
	}

	quotesCheck := func(checks []Check) Check {
		for _, c := range checks {
			if c.Rule == "evidence_quotes" {
				return c
			}
		}
		t.Fatal("evidence_quotes check missing")
		return Check{}
	}

	t.Run("counts and detail", func(t *testing.T) {
		checks := build(t,
			"描述里有逐字原文：\n```\nadmin visible\n```",
			"复现命令是模型自己写的：\n```\ncurl http://nowhere.example/none\n```",
		)
		check := quotesCheck(checks)
		if !check.OK {
			t.Fatalf("evidence_quotes is advisory and must always be OK: %+v", check)
		}
		if !strings.HasPrefix(check.Detail, "引用核验：2 段，1 段未在证据中定位") {
			t.Fatalf("detail = %q", check.Detail)
		}
		// 前端文案从这两个结构化字段拼，不解析 Detail。
		if check.QuotesTotal != 2 || check.QuotesUnmatched != 1 {
			t.Fatalf("structured counts = %d/%d, want 2/1", check.QuotesTotal, check.QuotesUnmatched)
		}
		if !strings.Contains(check.Detail, "报告内证据副本") {
			t.Fatalf("detail must say the comparison is against the report's own copies: %q", check.Detail)
		}
		if !strings.Contains(check.Detail, "curl http://nowhere.example/none") {
			t.Fatalf("detail must list the unmatched quote: %q", check.Detail)
		}
	})

	t.Run("no quotes at all", func(t *testing.T) {
		checks := build(t, "没有围栏的描述", "没有围栏的复现")
		check := quotesCheck(checks)
		if !check.OK {
			t.Fatalf("advisory check stays OK: %+v", check)
		}
		if !strings.Contains(check.Detail, "引用核验：0 段，0 段未在证据中定位") {
			t.Fatalf("detail = %q", check.Detail)
		}
	})

	t.Run("all unmatched is still not a failed check", func(t *testing.T) {
		checks := build(t,
			"```\ncurl http://nowhere.example/one\n```",
			"```\ncurl http://nowhere.example/two\n```",
		)
		check := quotesCheck(checks)
		if !check.OK {
			t.Fatalf("the report must not turn incomplete over unmatched quotes: %+v", check)
		}
		if !strings.HasPrefix(check.Detail, "引用核验：2 段，2 段未在证据中定位") {
			t.Fatalf("detail = %q", check.Detail)
		}
	})
}

// 证据副本超过读取上限（4 MiB）时不比对该条结论的引用：Detail 注明「证据
// 过大未比对」，计数不计入该条（S4 乙-6）。防的失败：读取层无上限时，一份
// 超大证据副本在 4 秒轮询的校验路径里全量进内存。
func TestValidateEvidenceQuotesSkipsOversizeEvidence(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "reports", "rep_1")
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	oversize := strings.Repeat("A", (4<<20)+1)
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_1-packet.txt"), []byte(oversize), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := []Finding{{
		Fact: "f_1", FactClaimVersion: 1, Title: "越权",
		Description:  "普通用户可读订单\n```\ncurl http://nowhere.example/none\n```",
		Reproduction: "",
		Evidence:     []string{"evidence/e_1-packet.txt"},
	}}
	raw, err := json.Marshal(findings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, Findings), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "越权", EvidenceIDs: []string{"e_1"}}
	db := store.DB{
		Facts:    []model.Fact{fact},
		Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/packet.txt", Digest: digestOf([]byte(oversize))}},
	}
	checks := Validate(dir, db)
	var c Check
	for _, check := range checks {
		if check.Rule == "evidence_quotes" {
			c = check
		}
	}
	if !c.OK {
		t.Fatal("evidence_quotes stays non-gating")
	}
	if c.QuotesTotal != 0 {
		t.Fatalf("oversize finding's quotes were counted: total=%d", c.QuotesTotal)
	}
	if !strings.Contains(c.Detail, "证据过大未比对") {
		t.Fatalf("detail missing the oversize note: %q", c.Detail)
	}
}

// 提取面扩到十段骨架：复现步骤（标题、上下文、请求块、结果）与危害段里的
// 围栏引用同样参与逐字核验——步骤里的请求块是最大的转写面，漏掉它核验就
// 只覆盖旧体例的两项。
func TestValidateEvidenceQuotesCoversStepsAndHarms(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "reports", "rep_1")
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "HTTP/1.1 200 OK\nadmin visible"
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_1-packet.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := []Finding{{
		Fact: "f_1", FactClaimVersion: 1, Title: "越权",
		Description:  "描述",
		Reproduction: "旧字段没有围栏",
		Evidence:     []string{"evidence/e_1-packet.txt"},
		Vuln: &VulnRow{
			VulnDetails: model.VulnDetails{
				Steps: []model.VulnStep{{
					Title:   "第一步",
					Request: "```\nadmin visible\n```",
					Result:  "",
				}},
				Harms: []string{"危害引用：", "```\ncurl http://nowhere.example/none\n```"},
			},
		},
	}}
	raw, err := json.Marshal(findings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, Findings), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "越权", EvidenceIDs: []string{"e_1"}}
	db := store.DB{
		Facts:    []model.Fact{fact},
		Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/packet.txt", Digest: digestOf([]byte(body))}},
	}
	var c Check
	for _, check := range Validate(dir, db) {
		if check.Rule == "evidence_quotes" {
			c = check
		}
	}
	if !c.OK {
		t.Fatal("evidence_quotes stays non-gating")
	}
	// 步骤请求块里 1 段命中、危害段里 1 段未命中；description/reproduction
	// 没有围栏，计数全部来自步骤与危害。
	if c.QuotesTotal != 2 || c.QuotesUnmatched != 1 {
		t.Fatalf("structured counts = %d/%d, want 2/1", c.QuotesTotal, c.QuotesUnmatched)
	}
	if !strings.Contains(c.Detail, "curl http://nowhere.example/none") {
		t.Fatalf("detail must name the unmatched harm quote: %q", c.Detail)
	}
}
