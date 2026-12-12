package assetsmirror

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zassets/model"
	assetstore "github.com/c1ayooo/4zassets/store"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
)

func testService(t *testing.T) *Service {
	t.Helper()
	store, err := assetstore.Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &Service{Store: store}
}

func fact(kind, title string, version uint64) shellmodel.Fact {
	return shellmodel.Fact{ID: "f-" + title, Kind: kind, Title: title, ClaimVersion: version}
}

// Host facts mirror by their title shape: an IP is an IP entity, a
// registrable domain a root domain, a name below it a subdomain.
func TestEntityForFactHostIPAndDomainFacts(t *testing.T) {
	for _, tc := range []struct {
		title    string
		wantType model.Type
	}{
		{"10.0.0.5", model.TypeIP},
		{"example.com", model.TypeRootDomain},
		{"app.example.com", model.TypeSubdomain},
	} {
		entity, ok := EntityForFact(fact("host", tc.title, 1))
		if !ok || entity.Type() != tc.wantType {
			t.Fatalf("EntityForFact(host %q) = %v, %t; want %s", tc.title, entity, ok, tc.wantType)
		}
	}
}

// A service fact's `host:port` title becomes a non-HTTP service under its
// host, on both the IP side and the domain side.
func TestEntityForFactServiceTitleHostPort(t *testing.T) {
	entity, ok := EntityForFact(fact("service", "10.0.0.5:8443", 1))
	if !ok || entity.Type() != model.TypeService {
		t.Fatalf("service by IP = %v, %t", entity, ok)
	}
	if entity.Key() != "|10.0.0.5|8443|" {
		t.Fatalf("service key = %q, want the empty-name form", entity.Key())
	}
	if entity.Parent().Key() != "10.0.0.5" {
		t.Fatalf("service parent = %v, want the IP", entity.Parent())
	}
	entity, ok = EntityForFact(fact("service", "app.example.com:443", 1))
	// The domain parent is the subdomain row (key carries the empty record
	// segment), which hangs under the root domain.
	if !ok || entity.Parent().Key() != "app.example.com|" {
		t.Fatalf("service by domain = %v, %t", entity, ok)
	}
}

// A title that is neither host nor port nor URL is not an asset: the fact is
// skipped (counted), never guessed into shape.
func TestEntityForFactUnparseableTitleCountsAndSkips(t *testing.T) {
	svc := testService(t)
	before := svc.Skipped()
	if _, ok := EntityForFact(fact("vuln", "Struts2 RCE on the login page", 1)); ok {
		t.Fatal("free-text title classified as an asset")
	}
	svc.MirrorFact("p1", fact("host", "10.0.0.9", 1), nil)
	svc.MirrorFact("p1", fact("host", "не-домен и не IP", 1), nil)
	if svc.Skipped() != before+1 || svc.Mirrored() != 1 {
		t.Fatalf("counters mirrored=%d skipped=%d, want 1/1", svc.Mirrored(), svc.Skipped())
	}
}

// Re-mirroring the same fact updates the stored assertion version — the
// library carries the latest claim, not a pile of superseded ones.
func TestMirrorFactRerunsUpdateAssertVersion(t *testing.T) {
	svc := testService(t)
	f := fact("host", "10.0.0.7", 1)
	svc.MirrorFact("p1", f, nil)
	f.ClaimVersion = 3
	svc.MirrorFact("p1", f, nil)
	roots, err := svc.Store.Roots()
	if err != nil || len(roots) != 1 {
		t.Fatalf("Roots = %v, %v; want exactly one asset", roots, err)
	}
	sources, err := svc.Store.Sources(roots[0].ID)
	if err != nil || len(sources) != 1 || sources[0].AssertVer != 3 {
		t.Fatalf("sources = %+v, %v; want one row at assert_ver 3", sources, err)
	}
}

// A withdrawn fact withdraws its source and nothing else: the asset stays,
// other sources stay, and a later fresh assertion revives the source.
func TestMirrorFactWithdrawalWithdrawsSource(t *testing.T) {
	svc := testService(t)
	f := fact("host", "10.0.0.8", 1)
	svc.MirrorFact("p1", f, nil)
	f.RetractedAt = &time.Time{}
	svc.MirrorFact("p1", f, nil)
	roots, _ := svc.Store.Roots()
	sources, err := svc.Store.Sources(roots[0].ID)
	if err != nil || len(sources) != 1 || sources[0].Status != "withdrawn" {
		t.Fatalf("sources after withdrawal = %+v, %v", sources, err)
	}
	f.RetractedAt = nil
	f.ClaimVersion = 2
	svc.MirrorFact("p1", f, nil)
	sources, _ = svc.Store.Sources(roots[0].ID)
	if sources[0].Status != "active" || sources[0].AssertVer != 2 {
		t.Fatalf("sources after re-declaration = %+v; want active at v2", sources[0])
	}
}

// A mirror failure is absorbed: the ledger write that triggered the hook is
// already durable, so the hook panicking or erroring must not surface — the
// fact write succeeds and the failure is counted.
func TestHookFailureNeverFailsFactWrite(t *testing.T) {
	svc := testService(t)
	// Pull the store out from under the service: every mirror now fails at
	// the SQL layer, the worst case the hook can see.
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	svc.MirrorFact("p1", fact("host", "10.0.0.10", 1), nil)
	if svc.Mirrored() != 0 || svc.Failed() != 1 {
		t.Fatalf("counters mirrored=%d failed=%d, want 0/1", svc.Mirrored(), svc.Failed())
	}
}

// 模型常把一个开放端口声明成 host 事实、标题写成 `域名:端口`（线上数据：
// "accountclaw.cn:443"）。那是看到一个服务，按服务镜像；只认纯 IP 与纯域名时
// 这类事实全部被跳过，资产库里少掉这些端口。
func TestEntityForFactHostFactTitledHostPortIsAService(t *testing.T) {
	for _, title := range []string{"accountclaw.cn:443", "10.0.0.5:8080", "[2606:4700::1]:443"} {
		entity, ok := EntityForFact(fact("host", title, 1))
		if !ok {
			t.Fatalf("EntityForFact(host %q) skipped the fact", title)
		}
		service, isService := entity.(*model.Service)
		if !isService {
			t.Fatalf("EntityForFact(host %q) = %T, want a service", title, entity)
		}
		if service.Port() == 0 {
			t.Fatalf("EntityForFact(host %q) lost the port: %+v", title, service)
		}
	}
	// 没有端口的 host 事实仍是主机；带说明文字的标题仍不镜像。
	if entity, ok := EntityForFact(fact("host", "wia.example.com", 1)); !ok || entity.Type() == model.TypeService {
		t.Fatalf("a bare host title = %v, %t; want a host entity", entity, ok)
	}
	if _, ok := EntityForFact(fact("host", "wia.example.com CNAME 至 yundunwaf2", 1)); ok {
		t.Fatal("a prose title became an asset")
	}
}

// CTF 账本的事实很少是 host/service：vuln 把受影响面写在 profile.assets，
// note/loot 用 entity_ref 指被观察主机。只看标题形状时这些资产全部被跳过，
// 资产页显示 0（线上数据：23 条 vuln、53 条 note 一条都没进库）。
func TestEntityForFactDeclaredSurfaceAndEntityRef(t *testing.T) {
	vuln := shellmodel.Fact{
		ID: "f-vuln", Kind: "vuln", ClaimVersion: 1,
		Title:   "合同下载接口未校验文件路径，登录用户可读取服务器任意文件",
		Profile: &shellmodel.VulnDetails{Assets: []string{"http://10.0.181.144/download.php"}},
	}
	entity, ok := EntityForFact(vuln)
	if !ok || entity.Type() != model.TypeEndpoint {
		t.Fatalf("vuln profile asset = %v, %t; want an endpoint", entity, ok)
	}
	if got := entity.Parent().Key(); got != "http|10.0.181.144|80" {
		t.Fatalf("endpoint parent = %q, want the HTTP service", got)
	}
	if got := entity.Parent().Parent().Key(); got != "10.0.181.144" {
		t.Fatalf("service parent = %q, want the IP", got)
	}

	telnet := shellmodel.Fact{
		ID: "f-telnet", Kind: "vuln", ClaimVersion: 1, Title: "telnet 服务不校验身份",
		Profile: &shellmodel.VulnDetails{Assets: []string{"telnet://10.0.181.146:23"}},
	}
	entity, ok = EntityForFact(telnet)
	if !ok || entity.Type() != model.TypeService {
		t.Fatalf("telnet profile asset = %v, %t; want a service", entity, ok)
	}
	if got := entity.Parent().Key(); got != "10.0.181.146" {
		t.Fatalf("telnet parent = %q, want the IP", got)
	}

	// The scheme-less host:port form some vulns declare.
	bare := shellmodel.Fact{
		ID: "f-bare", Kind: "vuln", ClaimVersion: 1, Title: "后台弱口令配合上传",
		Profile: &shellmodel.VulnDetails{Assets: []string{"10.0.181.144:80"}},
	}
	if entity, ok := EntityForFact(bare); !ok || entity.Key() != "|10.0.181.144|80|" {
		t.Fatalf("host:port profile asset = %v, %t", entity, ok)
	}

	// A note names its host only through entity_ref.
	note := shellmodel.Fact{
		ID: "f-note", Kind: "note", ClaimVersion: 1,
		Title: "b-01 剩余 flag3/flag4 未取", EntityRef: "host:10.0.181.146",
	}
	if entity, ok := EntityForFact(note); !ok || entity.Key() != "10.0.181.146" {
		t.Fatalf("note entity_ref = %v, %t; want the IP", entity, ok)
	}
	if entity, ok := EntityForFact(shellmodel.Fact{
		ID: "f-ref", Kind: "service", ClaimVersion: 1, Title: "平台实例槽被占用",
		EntityRef: "service:10.0.181.146:22",
	}); !ok || entity.Key() != "|10.0.181.146|22|" {
		t.Fatalf("service entity_ref = %v, %t", entity, ok)
	}

	// artifact: refs are provenance, not assets.
	if _, ok := EntityForFact(shellmodel.Fact{
		ID: "f-artifact", Kind: "note", ClaimVersion: 1,
		Title: "f2-05 二进制里的 32 字节密文不是 flag", EntityRef: "artifact:f205-validator",
	}); ok {
		t.Fatal("artifact entity_ref became an asset")
	}
}
