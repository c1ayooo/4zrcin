package aop

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// GetConfig 的请求是空消息，回复按 protojson 解码后原样转发：控制台展示的就是
// 引擎自己的视图，字段名以 config.proto 为准（camelCase 的 protojson 拼写）。
func TestGetConfigRelaysTheEngineView(t *testing.T) {
	var request map[string]any
	body := `{"config":{"path":"/home/op/.cyber/cyber.yaml","loaded":true,
		"llm":{"activeProfile":"main","active":{"id":"main","provider":"openai","baseUrl":"http://gw.test/v1","apiKeyConfigured":true,"model":"m-1"},"providers":[{"id":"main","provider":"openai","baseUrl":"http://gw.test/v1","apiKeyConfigured":true,"model":"m-1"}]},
		"agent":{"tools":["browser","search"]}}}`
	srv, client := fakeConnectServer(t, []*connectRPC{{method: "GetConfig", in: &request, status: 200, body: body}})
	defer srv.Close()

	view, err := client.GetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(request) != 0 {
		t.Fatalf("GetConfig request carried fields: %v", request)
	}
	if !strings.Contains(string(view), `"apiKeyConfigured":true`) || !strings.Contains(string(view), `"baseUrl":"http://gw.test/v1"`) {
		t.Fatalf("view lost the engine's own field spellings: %s", string(view))
	}
	if !strings.Contains(string(view), `"loaded":true`) || !strings.Contains(string(view), `"activeProfile":"main"`) {
		t.Fatalf("view = %s", string(view))
	}
	if strings.Contains(string(view), `"apiKey":"`) {
		t.Fatalf("view carried the key itself: %s", string(view))
	}
}

// 拒绝按宿主自己的错误文本转发：配置服务没配好是 FailedPrecondition，不是
// 控制面编一个「已加载」。
func TestGetConfigSurfacesTheHostRejection(t *testing.T) {
	srv, client := fakeConnectServer(t, []*connectRPC{{method: "GetConfig", status: http.StatusBadRequest,
		body: `{"code":"failed_precondition","message":"config store is not configured"}`}})
	defer srv.Close()

	_, err := client.GetConfig(context.Background())
	if err == nil || !IsConnectCode(err, "failed_precondition") {
		t.Fatalf("err = %v, want a Connect rejection", err)
	}
	if !strings.Contains(err.Error(), "config store is not configured") {
		t.Fatalf("err text lost the host's message: %v", err)
	}
}

// TestConnection 空段名 + 空 config = 测宿主当前生效的外部依赖；回复的检查项
// 带 name/ok/latencyMs/detail/error。
func TestTestConnectionReadsChecks(t *testing.T) {
	var request map[string]any
	body := `{"checks":[{"name":"llm","ok":true,"latencyMs":420,"detail":"m-1"},
		{"name":"gateway.office","ok":false,"error":"dial tcp: refused"}]}`
	srv, client := fakeConnectServer(t, []*connectRPC{{method: "TestConnection", in: &request, status: 200, body: body}})
	defer srv.Close()

	checks, err := client.TestConnection(context.Background(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// protojson 省略零值：测当前生效配置就是段名缺省（宿主按空段处理）。
	if got, carried := request["section"]; carried && got != "" {
		t.Fatalf("section = %v, want the empty spelling (absent)", got)
	}
	if _, carried := request["config"]; carried {
		t.Fatalf("request carried an empty config: %v", request)
	}
	if len(checks) != 2 || checks[0].Name != "llm" || !checks[0].OK || checks[0].LatencyMS != 420 || checks[0].Detail != "m-1" {
		t.Fatalf("checks = %+v", checks)
	}
	if checks[1].OK || checks[1].Error != "dial tcp: refused" {
		t.Fatalf("failed check = %+v", checks[1])
	}
}

// 宿主对不认识的段名拒绝（invalid_argument），原文上抛。Connect unary 的拒绝
// 用真实的非 2xx 状态：这是 connect-go 的行为，也是 ConnectError 的解码路径。
func TestTestConnectionSurfacesTheHostRejection(t *testing.T) {
	srv, client := fakeConnectServer(t, []*connectRPC{{method: "TestConnection", status: http.StatusBadRequest,
		body: `{"code":"invalid_argument","message":"unknown section \"sniper\""}`}})
	defer srv.Close()

	_, err := client.TestConnection(context.Background(), "sniper", nil)
	if err == nil || !IsConnectCode(err, "invalid_argument") {
		t.Fatalf("err = %v, want a Connect rejection", err)
	}
}
