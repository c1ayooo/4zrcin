package vulnlib

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestUpsertKeepsOneRowPerFact(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := l.Upsert(Entry{
		ProjectID: "acme", Project: "Acme", SourceID: "f_1",
		Title: "越权读订单", Summary: "普通用户可读全部订单",
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.Upsert(Entry{
		ProjectID: "acme", Project: "Acme", SourceID: "f_1",
		Title: "越权读订单", Summary: "普通用户可读全部订单", Withdrawn: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("re-declaration created a second row: %s vs %s", first.ID, second.ID)
	}
	if !first.CreatedAt.Equal(second.CreatedAt) {
		t.Fatal("created_at moved on update")
	}
	list := l.List("", "", 0)
	if len(list) != 1 || !list[0].Withdrawn {
		t.Fatalf("want one withdrawn row, got %+v", list)
	}
	if l.Len() != 1 {
		t.Fatalf("len = %d, want 1", l.Len())
	}
}

// 失败原因：漏洞库 Count 把已撤回条目也算进去，图谱芯片（board.facts.by_kind）
// 却跳过 retracted 事实；项目内两处数字因此不一致。项目页改读 active，列表
// 仍保留撤回条目供审计。
func TestCountActiveExcludesWithdrawnButListKeepsIt(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "acme", SourceID: "f_1", Title: "有效漏洞"},
		{ProjectID: "acme", SourceID: "f_2", Title: "已撤回漏洞", Withdrawn: true},
		{ProjectID: "other", SourceID: "f_3", Title: "别的项目"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	if got := l.Count("acme", ""); got != 2 {
		t.Fatalf("Count(acme) = %d, want 2（含撤回）", got)
	}
	if got := l.CountActive("acme", ""); got != 1 {
		t.Fatalf("CountActive(acme) = %d, want 1（不含撤回）", got)
	}
	if got := len(l.List("acme", "", 100)); got != 2 {
		t.Fatalf("List(acme) = %d rows, want 2（撤回条目仍在）", got)
	}
}

// The library must be self-contained: proof mode and the latest review record
// are copied in at capture time, so they survive a restart (and a project
// delete) with no ledger left to ask (D105).
func TestUpsertRoundTripsProofAndReview(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	if _, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_1", Title: "固件里的硬编码密钥",
		Proof: "static",
		Review: &Review{
			Verdict:     "pass",
			Notes:       "在 v2.1 固件里重放 strings 命令，密钥一致",
			VerifierRun: "r_99",
			CreatedAt:   created,
		},
	}); err != nil {
		t.Fatal(err)
	}

	l2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got := l2.List("", "", 0)
	if len(got) != 1 {
		t.Fatalf("reloaded %d rows, want 1", len(got))
	}
	if got[0].Proof != "static" {
		t.Fatalf("proof = %q, want static", got[0].Proof)
	}
	r := got[0].Review
	if r == nil {
		t.Fatal("review lost on reload")
	}
	if r.Verdict != "pass" || r.Notes == "" || r.VerifierRun != "r_99" || !r.CreatedAt.Equal(created) {
		t.Fatalf("review = %+v", r)
	}
}

func TestUpsertWithoutReviewStaysNil(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_2", Title: "待复核",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Review != nil {
		t.Fatalf("a fact without reviews must not invent one: %+v", got.Review)
	}
}

func TestListFiltersByProjectAndText(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "a", SourceID: "f1", Title: "SQL 注入"},
		{ProjectID: "b", SourceID: "f2", Title: "弱口令", Summary: "sa/123456"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	if got := l.List("a", "", 0); len(got) != 1 || got[0].ProjectID != "a" {
		t.Fatalf("project filter: %+v", got)
	}
	if got := l.List("", "弱口令", 0); len(got) != 1 || got[0].SourceID != "f2" {
		t.Fatalf("text filter: %+v", got)
	}
	if got := l.List("", "", 0); len(got) != 2 {
		t.Fatalf("unfiltered: %+v", got)
	}
}

func TestCountMatchesListFilters(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "a", SourceID: "f1", Title: "SQL 注入", Summary: "登录接口布尔盲注"},
		{ProjectID: "a", SourceID: "f2", Title: "越权读订单", Doc: "普通用户可读全部订单"},
		{ProjectID: "b", SourceID: "f3", Title: "弱口令", Summary: "sa/123456"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		project, q string
		want       int
		why        string
	}{
		{"", "", 3, "no filter counts the whole library"},
		{"a", "", 2, "project a"},
		{"b", "", 1, "project b"},
		{"c", "", 0, "project without entries"},
		{"", "弱口令", 1, "text in title"},
		{"", "全部订单", 1, "text in doc"},
		{"", "sql", 1, "text match ignores case"},
		{"a", "弱口令", 0, "project and text are ANDed"},
		{"b", "弱口令", 1, "project and text hit the same entry"},
	}
	for _, c := range cases {
		if got := l.Count(c.project, c.q); got != c.want {
			t.Errorf("Count(%q, %q) = %d, want %d (%s)", c.project, c.q, got, c.want, c.why)
		}
		// The count is only useful if it agrees with the rows List returns.
		if got := len(l.List(c.project, c.q, 0)); got != c.want {
			t.Errorf("List(%q, %q, 0) returned %d rows, want %d", c.project, c.q, got, c.want)
		}
	}
}

func TestCountIgnoresLimit(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "a", SourceID: "f1", Title: "SQL 注入"},
		{ProjectID: "b", SourceID: "f2", Title: "弱口令"},
		{ProjectID: "b", SourceID: "f3", Title: "弱口令 复用"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	if got := l.List("", "", 1); len(got) != 1 {
		t.Fatalf("List(limit 1) = %d rows, want 1", len(got))
	}
	if got := l.Count("", ""); got != 3 {
		t.Fatalf("Count = %d, want all 3 even though the page holds 1", got)
	}
	if got := l.List("", "弱口令", 1); len(got) != 1 {
		t.Fatalf("filtered List(limit 1) = %d rows, want 1", len(got))
	}
	if got := l.Count("", "弱口令"); got != 2 {
		t.Fatalf("filtered Count = %d, want all 2 matches beyond the page limit", got)
	}
}

func TestCountEmptyLibrary(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Count("", ""); got != 0 {
		t.Fatalf("Count on empty library = %d, want 0", got)
	}
	if got := l.Count("a", "弱口令"); got != 0 {
		t.Fatalf("filtered Count on empty library = %d, want 0", got)
	}
}

func TestKeepEvidenceDropsWorkingPathURIs(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseRoot, "in_x", "resp.txt"), []byte("200 OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A working-path URI has no digest, so the library copy could never be
	// re-hashed: it is dropped instead of kept as unprovable proof.
	kept, dropped := l.KeepEvidence("acme", caseRoot, []string{"in_x/resp.txt", "in_x/missing.txt"})
	if len(kept) != 0 {
		t.Fatalf("kept = %v, want nothing kept", kept)
	}
	if len(dropped) != 2 || dropped[0] != "in_x/resp.txt" || dropped[1] != "in_x/missing.txt" {
		t.Fatalf("dropped = %v", dropped)
	}
	if _, err := os.Stat(filepath.Join(root, "evidence", "acme", "in_x", "resp.txt")); !os.IsNotExist(err) {
		t.Fatalf("working-path evidence must not be copied: err=%v", err)
	}
}

func TestEvidencePathRefusesEscape(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.EvidencePath("evidence/../../etc/passwd"); ok {
		t.Fatal("path traversal accepted")
	}
	if _, ok := l.EvidencePath("vulns.json"); ok {
		t.Fatal("index file is not evidence")
	}
}

func TestMarkOrphanedKeepsRows(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f1", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "beta", SourceID: "f2", Title: "y"}); err != nil {
		t.Fatal(err)
	}
	n, err := l.MarkOrphaned("acme")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("marked %d rows, want 1", n)
	}
	list := l.List("", "", 0)
	if len(list) != 2 {
		t.Fatalf("delete removed rows: %+v", list)
	}
	for _, e := range list {
		if (e.ProjectID == "acme") != e.Orphaned {
			t.Fatalf("orphan flag wrong for %+v", e)
		}
	}

	// The flag must survive a restart: the library is the record.
	l2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range l2.List("acme", "", 0) {
		if !e.Orphaned {
			t.Fatal("orphan flag lost on reload")
		}
	}
}

// The library List orders by severity first (critical > high > medium > low >
// ungraded), newest-first within a grade. The console loads one page (limit
// 200) and must not re-sort client-side, so the server owns the order; the
// project page and the global page read the same List.
func TestListOrdersBySeverityThenTime(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rows := []Entry{
		{ProjectID: "a", SourceID: "f_low_old", Title: "低危旧", Severity: model.SeverityLow, UpdatedAt: base},
		{ProjectID: "a", SourceID: "f_crit", Title: "严重", Severity: model.SeverityCritical, UpdatedAt: base.Add(time.Hour)},
		{ProjectID: "a", SourceID: "f_ungraded", Title: "未标注", UpdatedAt: base.Add(2 * time.Hour)},
		{ProjectID: "a", SourceID: "f_high_new", Title: "高危新", Severity: model.SeverityHigh, UpdatedAt: base.Add(3 * time.Hour)},
		{ProjectID: "a", SourceID: "f_high_old", Title: "高危旧", Severity: model.SeverityHigh, UpdatedAt: base},
		{ProjectID: "a", SourceID: "f_med", Title: "中危", Severity: model.SeverityMedium, UpdatedAt: base.Add(4 * time.Hour)},
	}
	for _, e := range rows {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	got := l.List("", "", 0)
	want := []string{"f_crit", "f_high_new", "f_high_old", "f_med", "f_low_old", "f_ungraded"}
	if len(got) != len(want) {
		t.Fatalf("List = %d rows, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].SourceID != id {
			t.Fatalf("row %d = %s, want %s (severity desc, newest first within a grade)", i, got[i].SourceID, id)
		}
	}
}

// The mirrored entry carries the structured write-up and the grade rationale
// the fact declared, and both survive a reload: the library outlives the
// project, so a deleted project's entries must still render their write-up.
func TestUpsertMirrorsProfileAndSeverityNote(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_1", Title: "越权读订单",
		Severity:     model.SeverityHigh,
		SeverityNote: "可枚举他人订单，属越权",
		Profile: &model.VulnDetails{
			VulnType: "越权（IDOR）", Impact: "任意用户可枚举全部订单数据",
			Steps: []model.VulnStep{{Title: "普通用户读他人订单", Evidence: []string{"raw/resp.txt"}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	l2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got := l2.List("", "", 0)
	if len(got) != 1 {
		t.Fatalf("reloaded %d rows, want 1", len(got))
	}
	if got[0].SeverityNote != "可枚举他人订单，属越权" {
		t.Fatalf("severity_note lost: %q", got[0].SeverityNote)
	}
	if got[0].Profile == nil || got[0].Profile.VulnType != "越权（IDOR）" || len(got[0].Profile.Steps) != 1 {
		t.Fatalf("profile lost on reload: %+v", got[0].Profile)
	}
}

// 条目与核验记录的断言版本随镜像落盘并在重载后保留：界面靠它区分「记录证明
// 当前断言」与「记录证明旧断言」（补写升版本后的未核验状态必须可见，项目
// 删除后没有账本可问）。
func TestUpsertMirrorsClaimVersions(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_1", Title: "越权读订单",
		ClaimVersion: 3,
		Review:       &Review{Verdict: "pass", ClaimVersion: 2},
	}); err != nil {
		t.Fatal(err)
	}
	// 字段名直接锁在序列化字节上：控制台（serveVulns 直接序列化 Entry）与
	// web 端 types.ts 按这个名字读，往返一致锁不住改名（tag 同步改仍一致）。
	b, err := json.Marshal(l.List("", "", 0)[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"claim_version":3`, `"claim_version":2`} {
		if !strings.Contains(string(b), field) {
			t.Fatalf("serialized entry lost %s: %s", field, b)
		}
	}
	l2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got := l2.List("", "", 0)
	if len(got) != 1 {
		t.Fatalf("reloaded %d rows, want 1", len(got))
	}
	if got[0].ClaimVersion != 3 {
		t.Fatalf("entry claim_version lost on reload: %d", got[0].ClaimVersion)
	}
	if got[0].Review == nil || got[0].Review.ClaimVersion != 2 {
		t.Fatalf("review claim_version lost on reload: %+v", got[0].Review)
	}
	// 版本不同的记录与当前断言可区分——界面的「证明 vN / 旧断言」判据。
	if got[0].Review.ClaimVersion == got[0].ClaimVersion {
		t.Fatal("stale review must be distinguishable from the current assertion")
	}
}
