package assetsmirror

import (
	"path/filepath"
	"testing"

	assetstore "github.com/c1ayooo/4zassets/store"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func ledgerFixture(t *testing.T) *project.Project {
	t.Helper()
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	return p
}

func ledgerFact(kind, title string) shellmodel.Fact {
	return shellmodel.Fact{Kind: kind, Title: title, DeclaredConfidence: "observed"}
}

// Backfill reads one ledger's asset-bearing facts into the service's own
// library and writes the done marker into that same library — the library is
// the project's (docs/assets.md), so its marker lives with it, and a ledger
// fact that is not an asset (the vuln title) never lands.
func TestBackfillMirrorsOneLedgerIntoItsOwnStore(t *testing.T) {
	p := ledgerFixture(t)
	if _, err := p.Store.AddFact(ledgerFact("host", "backfill.example.com")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(ledgerFact("service", "10.0.0.5:8080")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(ledgerFact("vuln", "自由的漏洞标题，不是资产")); err != nil {
		t.Fatal(err)
	}
	svc := testService(t)
	if !needsBackfill(svc) {
		t.Fatal("a fresh library must owe its first backfill")
	}
	if facts := svc.Backfill(p.ID, p.Store); facts != 2 {
		t.Fatalf("backfill = %d facts, want 2 (the vuln title is not an asset)", facts)
	}
	if _, ok, _ := svc.Store.GetMeta(backfillMarker); !ok {
		t.Fatal("backfill finished without writing its done marker")
	}
	if needsBackfill(svc) {
		t.Fatal("a marked library still owes a backfill")
	}
	if facts := svc.Backfill(p.ID, p.Store); facts != 2 {
		t.Fatalf("second backfill = %d, want the same facts (idempotent)", facts)
	}
	roots, _ := svc.Store.Roots()
	if len(roots) != 2 {
		t.Fatalf("roots after two backfills = %d, want 2 (an IP and a domain)", len(roots))
	}
	// 来源行带本项目编号：库只装本项目的账本。来源挂在被镜像的叶子实体上，
	// 所以遍历全部资产行核对。
	res, err := svc.Store.Search(p.ID, "", assetstore.SearchOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, a := range res.Items {
		sources, err := svc.Store.Sources(a.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, src := range sources {
			rows++
			if src.ProjectID != p.ID {
				t.Fatalf("source project = %q, want %q (a project library carries only its own ledger)", src.ProjectID, p.ID)
			}
		}
	}
	if rows == 0 {
		t.Fatal("backfill left no source rows behind")
	}
}

// CTF 账本的资产写在 vuln 的 profile.assets 与 note 的 entity_ref 上，没有
// host/service 行。按 kind 过滤的回填会把整个项目读成 0 个资产。
func TestBackfillMirrorsDeclaredSurfaces(t *testing.T) {
	p := ledgerFixture(t)
	if _, err := p.Store.AddFact(shellmodel.Fact{
		Kind: "vuln", Title: "合同下载接口未校验文件路径，登录用户可读取任意文件",
		DeclaredConfidence: "observed",
		Profile:            &shellmodel.VulnDetails{Assets: []string{"http://10.0.181.144/download.php"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(shellmodel.Fact{
		Kind: "note", Title: "b-01 剩余 flag3/flag4 未取", EntityRef: "host:10.0.181.146",
		DeclaredConfidence: "observed",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(shellmodel.Fact{
		Kind: "note", Title: "f2-05 二进制里的密文不是 flag", EntityRef: "artifact:f205-validator",
		DeclaredConfidence: "observed",
	}); err != nil {
		t.Fatal(err)
	}

	svc := testService(t)
	if facts := svc.Backfill(p.ID, p.Store); facts != 2 {
		t.Fatalf("backfill = %d facts, want 2 (the vuln surface and the note host; artifact refs are not assets)", facts)
	}
	roots, err := svc.Store.Roots()
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 2 {
		t.Fatalf("roots = %+v, want the endpoint chain and the bare IP", roots)
	}
}

// 回填与 rebuild 的 facts 计数只算真正镜像成功的事实——不可解析被跳过的、
// 镜像失败的都不计入（曾经两种都按「已镜像」计数，rebuild 返回值偏大）。
func TestBackfillCountsOnlyMirroredFacts(t *testing.T) {
	p := ledgerFixture(t)
	if _, err := p.Store.AddFact(ledgerFact("host", "count.example.com")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(ledgerFact("host", "不 是 资 产")); err != nil {
		t.Fatal(err)
	}
	svc := testService(t)
	if facts := svc.Backfill(p.ID, p.Store); facts != 1 {
		t.Fatalf("backfill = %d facts, want 1 (the unparseable title is skipped, not counted)", facts)
	}

	// 镜像失败注入：关掉库，所有 Mirror 都失败——不计入 facts。
	broken := ledgerFixture(t)
	if _, err := broken.Store.AddFact(ledgerFact("host", "broken.example.com")); err != nil {
		t.Fatal(err)
	}
	svc2 := testService(t)
	if err := svc2.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if facts := svc2.Backfill(broken.ID, broken.Store); facts != 0 {
		t.Fatalf("all-mirror-failed backfill = %d facts, want 0", facts)
	}
}

// A half-written index (assets present, marker missing — a crashed backfill)
// must resume on the next start: needsBackfill reports it, the pass reruns and
// completes.
func TestBackfillResumesHalfWrittenIndex(t *testing.T) {
	p := ledgerFixture(t)
	if _, err := p.Store.AddFact(ledgerFact("host", "half.example.com")); err != nil {
		t.Fatal(err)
	}
	svc := testService(t)
	// Simulate the crash: the pass mirrored a fact and died before the marker.
	svc.MirrorFact(p.ID, shellmodel.Fact{ID: "f-half", Kind: "host", Title: "half.example.com", ClaimVersion: 1}, nil)
	if _, ok, _ := svc.Store.GetMeta(backfillMarker); ok {
		t.Fatal("fixture failed to leave the marker unset")
	}
	if !needsBackfill(svc) {
		t.Fatal("a half-written index (assets, no marker) must resume the backfill")
	}
	if facts := svc.Backfill(p.ID, p.Store); facts != 1 {
		t.Fatalf("resumed backfill = %d facts, want 1", facts)
	}
	if _, ok, _ := svc.Store.GetMeta(backfillMarker); !ok {
		t.Fatal("resumed backfill finished without its marker")
	}
	if needsBackfill(svc) {
		t.Fatal("a completed backfill still reports as owed")
	}
}

// The backfill path keeps a store-relative helper so callers cannot point a
// library at the wrong ledger by accident: the path lives next to the project.
func TestLibraryPathSitsBesideTheLedger(t *testing.T) {
	p := ledgerFixture(t)
	if got, want := LibraryPath(p.Dir), filepath.Join(p.Dir, "assets", "assets.db"); got != want {
		t.Fatalf("LibraryPath = %s, want %s (same level as the ledger)", got, want)
	}
}
