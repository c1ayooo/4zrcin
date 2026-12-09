// CSTX 互通的导出半边：把资产库的服务资产序列化成 Hub 资产面板（CSTX WASM
// 归一化器）能吃的 gogo 形工件 JSONL。导入方向不需要新代码——Hub 面板能吃
// 的 gogo 形文件，外壳的扫描结果导入（import.go）本来就能吃并镜像进库。
//
// 只写实有字段：gogo 的 title 是 HTTP 页面标题、status 是响应状态码，
// 4zassets 的服务实体没有这些属性，不拿别的字段冒充；域名主机的行没有 ip，
// 不编造——Hub 导入对话框对识别不出的文件让操作员手工选工件类型。
package assets

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"

	assetstore "github.com/c1ayooo/4zassets/store"
)

// ExportGogoJSONL serializes the service assets among items into gogo-shaped
// JSONL, one object per line. Non-service rows (root domains, subdomains,
// IPs themselves, endpoints, apps) have no line — the gogo artifact is a
// service/port observation.
func ExportGogoJSONL(items []assetstore.Asset) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// stable output: sort by key so a rerun yields byte-identical files
	sorted := make([]assetstore.Asset, len(items))
	copy(sorted, items)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	for _, a := range sorted {
		if a.Type != "service" {
			continue
		}
		row := map[string]string{}
		port, _ := a.Attrs["port"].(float64)
		row["port"] = fmt.Sprintf("%d", int64(port))
		if ip, ok := a.Attrs["ip"].(string); ok && ip != "" {
			row["ip"] = ip
		} else if host, ok := a.Attrs["host"].(string); ok && host != "" {
			if addr, err := netip.ParseAddr(host); err == nil && addr.IsValid() {
				// an HTTP service's IP-literal host is its address, re-labeled —
				// not a fabrication
				row["ip"] = host
			}
		}
		if scheme, ok := a.Attrs["scheme"].(string); ok && scheme != "" {
			row["protocol"] = scheme
		}
		if url, ok := a.Attrs["url"].(string); ok && url != "" {
			row["url"] = url
		}
		if host, ok := a.Attrs["host"].(string); ok && host != "" {
			row["host"] = host
		}
		if domain, ok := a.Attrs["domain"].(string); ok && domain != "" {
			row["domain"] = domain
		}
		if err := enc.Encode(row); err != nil {
			return nil, fmt.Errorf("导出行序列化失败：%v", err)
		}
	}
	return buf.Bytes(), nil
}
