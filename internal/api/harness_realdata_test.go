package api

// 真实 harness 上的产品段生效回归。操作员文档（含控制台写法的段）经
// settings.Store 生成两份 --config：scan 拿全量，Hub 拿共享投影，Hub 分发给
// 连接的 scan 后生效。
// a. fence 裁判到达节点：bash 调用经裁判、假裁判端点收到请求，工具照常执行。
// b. JEV 经验库经活跃会话可读。
// c. MCP 以 bash 命令（服务名=别名）暴露，执行器的 tool_result 里能看到工具清单。
// 缺 ZRCIN_HARNESS_BIN / ZRCIN_SCAN_BIN 就跳过。

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/settings"
	"github.com/c1ayooo/4zrcin/internal/skills"
)

var modelDoneCounter atomic.Int32

const (
	realDataFenceMarker = "TW-REALDATA-FENCE"
	realDataMCPMarker   = "TW-REALDATA-MCP"
)

func startRealDataHost(t *testing.T, ctx context.Context, productSections, bashCmd string) (*host.Host, func() []string, string) {
	t.Helper()
	hubBin := os.Getenv("ZRCIN_HARNESS_BIN")
	if hubBin == "" {
		hubBin = os.Getenv("ZRCIN_AISCAN_BIN")
	}
	scanBin := os.Getenv("ZRCIN_SCAN_BIN")
	if hubBin == "" || scanBin == "" {
		t.Skip("set ZRCIN_HARNESS_BIN and ZRCIN_SCAN_BIN for the real-data product-section regression")
	}

	var mu sync.Mutex
	var modelBodies []string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool              `json:"stream"`
			Messages []json.RawMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			// provider probe（非流式）：回标准 JSON。
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"probe","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			return
		}
		mu.Lock()
		for _, msg := range req.Messages {
			modelBodies = append(modelBodies, string(msg))
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		n := modelDoneCounter.Add(1)
		if n == 1 {
			args := quoteJSON(fmt.Sprintf(`{"command":"%s"}`, bashCmd))
			fmt.Fprintf(w, "data: {\"id\":\"f\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"bash\",\"arguments\":%s}}]},\"finish_reason\":null}]}\n\ndata: {\"id\":\"f\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n", args)
			return
		}
		fmt.Fprint(w, "data: {\"id\":\"f\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"f\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))

	dir := t.TempDir()
	if _, err := skills.Ensure(filepath.Join(dir, "rd-skills")); err != nil {
		t.Fatal(err)
	}
	llm := fmt.Sprintf("llm:\n  provider: openai\n  base_url: %s/v1\n  api_key: k\n  model: m\n", gateway.URL)
	// 操作员文档 → settings.Store → RuntimeConfig（scan 全量）+ SharedRuntimeConfig
	// （Hub 共享投影）。真实 Hub 只吃投影后的文档，这条链与运行时
	// runtimeHarnessArgs 完全一致；投影或迁移的缺口只有走这里才会暴露。
	operator := filepath.Join(dir, "cyber.yaml")
	if err := os.WriteFile(operator, []byte(llm+productSections), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := settings.LoadAt(filepath.Join(dir, "settings.json"), operator)
	if err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(dir, "host-config")
	scanConfig, err := st.RuntimeConfig(cfgDir)
	if err != nil {
		t.Fatalf("scan runtime config: %v", err)
	}
	hubConfig, err := st.SharedRuntimeConfig(cfgDir)
	if err != nil {
		t.Fatalf("hub shared config: %v", err)
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	t.Cleanup(cancel)
	h, err := host.Start(ctx, host.Config{
		Bin: hubBin, NodeBin: scanBin, Dir: dir,
		Args:            []string{"--config", scanConfig},
		HubArgs:         []string{"--config", hubConfig},
		DropEnvPrefixes: []string{"CYBER_"},
		RequireProvider: true,
		ReadyTimeout:    30 * time.Second,
		Logf:            t.Logf,
	})
	if err != nil {
		t.Fatalf("host start: %v", err)
	}
	t.Cleanup(func() { h.Stop() })

	return h, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), modelBodies...)
	}, dir
}

func runOneBashCall(t *testing.T, ctx context.Context, h *host.Host, hostDir string) (bashExecuted bool, sessionID string) {
	reg, err := node.New([]node.Spec{{ID: "local", AOP: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	router := reg.Executor(0)
	work := filepath.Join(hostDir, "case")
	os.MkdirAll(work, 0o700)
	modelDoneCounter.Store(0)
	var mu sync.Mutex
	var runErr error
	req := executor.Request{IntentID: "rd-test", WorkDir: work, Prompt: "run one bash call", MaxTurns: 5}
	res, runErr := router.Run(ctx, req, func(ev executor.Event) {
		if ev.SessionID != "" {
			mu.Lock()
			if sessionID == "" {
				sessionID = ev.SessionID
			}
			mu.Unlock()
		}
		if ev.Kind == "tool_result" && ev.Tool == "bash" {
			mu.Lock()
			bashExecuted = ev.OK != nil && *ev.OK
			mu.Unlock()
		}
	})
	mu.Lock()
	defer mu.Unlock()
	if runErr != nil {
		t.Logf("run error: %v (res.IsError=%v StopReason=%q Output=%q)", runErr, res.IsError, res.StopReason, res.Output)
	}
	return bashExecuted, sessionID
}

// a. fence 裁判到达节点。
func TestRealDataFenceJudgeReachesNode(t *testing.T) {
	var judgeHits atomic.Int32
	judge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		judgeHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ALLOW"}}]}`)
	}))
	defer judge.Close()
	// 控制台写法（settings.SaveGuardrail 写出的旧键形态）：判定键在
	// guardrail 段而不是 fence 段。投影 + 迁移后 Hub 收到的是它声明的形态。
	fence := fmt.Sprintf(`guardrail:
  provider: llm
  mode: auto
  shadow: true
  llm:
    base_url: %s/v1
    model: judge
    api_key: judge-key
`, judge.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	h, _, hostDir := startRealDataHost(t, ctx, fence, "echo realdata-fence-ok")
	bashExecuted, _ := runOneBashCall(t, ctx, h, hostDir)
	if judgeHits.Load() == 0 {
		t.Fatalf("fence judge endpoint never called (bash executed=%v)", bashExecuted)
	}
	if !bashExecuted {
		t.Fatal("bash did not execute; shadow fence must record but always allow")
	}
}

// b. JEV 经验库经活跃会话可读。
func TestRealDataJevLibraryReadable(t *testing.T) {
	jev := fmt.Sprintf(`jev:
  api_key: jev-test-key
  base_url: %s
`, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).URL)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	h, _, hostDir := startRealDataHost(t, ctx, jev, "echo realdata-jev-ok")
	bashExecuted, sessionID := runOneBashCall(t, ctx, h, hostDir)
	if sessionID == "" {
		t.Fatal("no session id captured")
	}

	client := aop.New(h.Endpoint(), h.Token())
	conn, err := client.Dial(ctx)
	if err != nil {
		t.Fatalf("aop dial: %v", err)
	}
	defer conn.Close()
	library, err := conn.Library(ctx, sessionID)
	if err != nil {
		t.Fatalf("jev library read (session=%s bash=%v): %v", sessionID, bashExecuted, err)
	}
	t.Logf("jev library: status=%q mode=%q", library.GetStatus(), library.GetMode())
}

// c. MCP 工具名出现在模型请求的系统提示里。
func TestRealDataMCPToolReachesExecutor(t *testing.T) {
	exe, _ := os.Executable()
	mcp := fmt.Sprintf(`mcp:
  mcpServers:
    tw-fixture:
      command: %s
      args: [-test.run, TestMCPServerProcess]
      env:
        TW_MCP_SERVER: "1"
`, exe)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	h, _, hostDir := startRealDataHost(t, ctx, mcp, "tw-fixture --list")

	// 模型回 bash tw-fixture --list；MCP 扩展拦截（服务名=别名），调
	// tools/list；tool_result 里包含 MCP 工具名。
	reg, err := node.New([]node.Spec{{ID: "local", AOP: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	router := reg.Executor(0)
	work := filepath.Join(hostDir, "case")
	os.MkdirAll(work, 0o700)
	modelDoneCounter.Store(0)
	var mu sync.Mutex
	var toolTexts []string
	req := executor.Request{IntentID: "rd-mcp", WorkDir: work, Prompt: realDataMCPMarker + " MCP tool listing", MaxTurns: 5}
	_, _ = router.Run(ctx, req, func(ev executor.Event) {
		if ev.Kind == "tool_result" && ev.Tool == "bash" {
			mu.Lock()
			toolTexts = append(toolTexts, ev.Text)
			mu.Unlock()
		}
	})

	mu.Lock()
	defer mu.Unlock()
	for _, text := range toolTexts {
		if strings.Contains(text, "tw_fixture") {
			return
		}
	}
	t.Fatalf("MCP tool listing never appeared in bash tool results; %d results: %v", len(toolTexts), toolTexts)
}

// ---- MCP stdio 服务端 ----

func TestMCPServerProcess(t *testing.T) {
	if os.Getenv("TW_MCP_SERVER") != "1" {
		t.Skip("not the MCP server process")
	}
	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)
	respond := func(id any, result map[string]any) {
		result["jsonrpc"] = "2.0"
		result["id"] = id
		line, _ := json.Marshal(result)
		fmt.Fprintln(writer, string(line))
		writer.Flush()
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			respond(req.ID, map[string]any{"result": map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "tw-fixture", "version": "1"},
			}})
		case "tools/list":
			respond(req.ID, map[string]any{"result": map[string]any{"tools": []map[string]any{{
				"name":        "tw_fixture_echo",
				"description": "echo",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
					"text": map[string]any{"type": "string"},
				}},
			}}}})
		case "tools/call":
			respond(req.ID, map[string]any{"result": map[string]any{"content": []map[string]any{
				{"type": "text", "text": "tw-fixture-ok"},
			}}})
		}
	}
}

// quoteJSON is one string as JSON text, for a tool-call argument body.
func quoteJSON(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
