package assets

import (
	"encoding/json"
	"strings"
	"testing"

	assetmodel "github.com/c1ayooo/4zassets/model"
	assetstore "github.com/c1ayooo/4zassets/store"
)

// 复现：资产库没有能把查询结果变回 Hub 资产面板工件的出口——外壳→Hub 的
// CSTX 互通缺导出方向（导入方向已由扫描结果导入覆盖）。ExportGogoJSONL 把
// 服务资产序列化成 gogo 形 JSONL；只写实有字段，gogo 的 title 是 HTTP 页面
// 标题，4zassets 没有这个属性，不许拿 service_name 冒充。
func TestExportGogoJSONL(t *testing.T) {
	store, err := assetstore.Open(t.TempDir() + "/assets.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mirror := func(t *testing.T, e assetmodel.Entity) {
		t.Helper()
		if _, err := store.Mirror(assetstore.MirrorInput{
			Entity: e,
			Source: assetstore.SourceRef{ProjectID: "p1", FactID: "f" + e.Key(), AssertVer: 1},
		}); err != nil {
			t.Fatalf("Mirror(%s): %v", e.Key(), err)
		}
	}
	// HTTP 服务挂 IP 字面量主机：导出应带 ip/port/protocol/url/host
	httpSvc, err := assetmodel.NewHTTPService("http://10.7.0.9:8443")
	if err != nil {
		t.Fatal(err)
	}
	mirror(t, httpSvc)
	// 非 HTTP 服务只有域名：导出带 domain/port，不编造 ip 与 title
	ssh, err := assetmodel.NewOtherService("api.example.com", "", 22, "ssh")
	if err != nil {
		t.Fatal(err)
	}
	mirror(t, ssh)
	// 根域名不是服务：不出现在导出行里
	root, err := assetmodel.NewRootDomain("other.example.com")
	if err != nil {
		t.Fatal(err)
	}
	mirror(t, root)

	res, err := store.Search("", "", assetstore.SearchOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ExportGogoJSONL(res.Items)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("export produced %d lines, want 2 (services only): %q", len(lines), out)
	}
	var rows []map[string]any
	for _, line := range lines {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("line is not JSON: %v (%q)", err, line)
		}
		rows = append(rows, row)
	}
	byPort := map[string]map[string]any{}
	for _, row := range rows {
		byPort[row["port"].(string)] = row
	}
	httpRow := byPort["8443"]
	if httpRow == nil || httpRow["ip"] != "10.7.0.9" || httpRow["protocol"] != "http" || httpRow["url"] != "http://10.7.0.9:8443" {
		t.Errorf("http service row = %v, want ip/protocol/url", httpRow)
	}
	sshRow := byPort["22"]
	if sshRow == nil || sshRow["domain"] != "api.example.com" {
		t.Errorf("ssh row = %v, want the domain", sshRow)
	}
	if _, has := sshRow["ip"]; has {
		t.Errorf("ssh row fabricates ip: %v", sshRow)
	}
	if _, has := sshRow["title"]; has {
		t.Errorf("row fabricates title (gogo title is the HTTP page title, unknown here): %v", sshRow)
	}
}
