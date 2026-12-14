package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/host"
)

// 本机 scan 的 IOA 必须跟随 Hub 内嵌的服务端：机器级 cyber.yaml 里的
// `ioa.client.url` 指向一个没人启动的独立 IOA 时（这里用一个先监听再关闭
// 的端口模拟），scan 一启动就拨那个地址、超时退出，宿主被同生共死逻辑
// 一并拆掉。nodeArgs 带上 `--ioa-url <server>/ioa`（CLI 压过配置文件）后，
// 配置文件里的独立地址不再影响控制面拉起的节点。真实二进制，合成模型；
// 用 ZRCIN_HARNESS_BIN / ZRCIN_SCAN_BIN 选择性开启。
func TestHarnessScanNodeIOAFollowsTheHub(t *testing.T) {
	hubBin := os.Getenv("ZRCIN_HARNESS_BIN")
	if hubBin == "" {
		hubBin = os.Getenv("ZRCIN_AISCAN_BIN")
	}
	scanBin := os.Getenv("ZRCIN_SCAN_BIN")
	if hubBin == "" || scanBin == "" {
		t.Skip("set ZRCIN_HARNESS_BIN and ZRCIN_SCAN_BIN for the real IOA-follows-Hub check")
	}
	// 一个刚关掉的端口：拨它必然 connection refused。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"fixture","object":"chat.completion","model":"fixture-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer gateway.Close()

	dir := t.TempDir()
	// 生产形态的两份文档：scan 读全量（含操作员的 ioa.client.url），Hub 读
	// 共享投影（不声明 ioa 段，严格校验会拒绝）。
	llm := fmt.Sprintf("llm:\n  provider: openai\n  base_url: %s/v1\n  api_key: fixture-key\n  model: fixture-model\n", gateway.URL)
	scanConfig := filepath.Join(dir, "fixture-scan.yaml")
	// 段名是扁平顶层键 `ioa.client`（与机器级 cyber.yaml 同形）。
	if err := os.WriteFile(scanConfig, []byte(fmt.Sprintf("%sioa.client:\n  url: http://127.0.0.1:%d\n", llm, closedPort)), 0600); err != nil {
		t.Fatal(err)
	}
	hubConfig := filepath.Join(dir, "fixture-hub.yaml")
	if err := os.WriteFile(hubConfig, []byte(llm), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h, err := host.Start(ctx, host.Config{Bin: hubBin, NodeBin: scanBin, Dir: dir,
		HubArgs: []string{"--config", hubConfig}, Args: []string{"--config", scanConfig},
		DropEnvPrefixes: []string{"CYBER_"}, RequireProvider: true, ReadyTimeout: 30 * time.Second, Logf: t.Logf})
	if err != nil {
		t.Fatalf("宿主没有起来（scan 被 ioa.client.url 带走或其它原因）：%v", err)
	}
	defer h.Stop()
	if !h.Ready() {
		t.Fatalf("宿主未就绪：%+v", h.Status())
	}
	if calls.Load() == 0 {
		t.Fatal("provider 探测没有发生，夹具无效")
	}
}
