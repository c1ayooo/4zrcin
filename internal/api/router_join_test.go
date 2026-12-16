package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// publishJoinHost sets the process-wide published host and restores the
// unset state after the test: the value is global, and TestNodeJoin… in
// upgrade_regression_test.go asserts the untouched loopback URL.
func publishJoinHost(t *testing.T, host string) {
	t.Helper()
	SetRouterJoinHost(host, "")
	t.Cleanup(func() { SetRouterJoinHost("", "") })
}

// 复现：没有配置中继时 join 地址也被改写，操作员拿到一个不存在的"中继"地址，
// 本机能用的部署反而坏了。未发布时 URL 必须原样通过，说明文字保持口径不变。
func TestJoinURLUntouchedWithoutRelay(t *testing.T) {
	publishJoinHost(t, "")
	u, err := url.Parse("http://127.0.0.1:18766")
	if err != nil {
		t.Fatal(err)
	}
	note, err := rewriteJoinHost(u)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "127.0.0.1:18766" {
		t.Fatalf("未发布中继时主机被改写：%s", u.Host)
	}
	if note != joinNoteWithoutRelay {
		t.Fatalf("未发布中继时说明文字变了：%s", note)
	}
}

// 复现：中继发布后 join 命令仍指向 127.0.0.1，远程节点永远连不回 Hub——这正是
// 中继要解决的场景。发布后 u.Host 必须换成中继地址，凭据在改写后保留，
// 说明文字不得再让操作员去手改主机。
//
// 复现：中继按 gost v3 启动却没带 ?bind=true 时端口不会发布，而拒绝的原因只写在中继
// 自己的日志里。说明文字必须写明中继的启动方式，操作员在接入页就看得见。
func TestJoinURLRewrittenThroughRelay(t *testing.T) {
	publishJoinHost(t, "relay.example.com:18443")
	u, err := url.Parse("http://127.0.0.1:18766")
	if err != nil {
		t.Fatal(err)
	}
	note, err := rewriteJoinHost(u)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "relay.example.com:18443" {
		t.Fatalf("中继地址没有写进 URL：%s", u.Host)
	}
	u.User = url.User("tok")
	if got := u.String(); got != "http://tok@relay.example.com:18443" {
		t.Fatalf("改写后 URL 不对（凭据丢失？）：%s", got)
	}
	if note == joinNoteWithoutRelay || !strings.Contains(note, "中继") {
		t.Fatalf("已发布时说明文字仍是手改口径：%s", note)
	}
	if !strings.Contains(note, "?bind=true") {
		t.Fatalf("说明文字没写中继的启动方式：%s", note)
	}
}

// 复现：发布的接入地址缺端口时，join 命令会带出一个远程节点永远拨不通的
// 残缺 URL。这里必须报错拒绝，而不是猜测端口或悄悄回退到环回地址。
func TestJoinRejectsInvalidRelayHost(t *testing.T) {
	publishJoinHost(t, "relay.example.com")
	u, err := url.Parse("http://127.0.0.1:18766")
	if err != nil {
		t.Fatal(err)
	}
	if note, err := rewriteJoinHost(u); err == nil {
		t.Fatalf("缺端口的中继地址应被拒绝，返回了 %q", note)
	} else if u.Host != "127.0.0.1:18766" {
		t.Fatalf("拒绝时不得改写 URL：%s", u.Host)
	}
}

// joinResponse mirrors the fields nodeJoin writes.
type joinResponse struct {
	ServerURL string `json:"server_url"`
	APIURL    string `json:"api_url"`
	Note      string `json:"note"`
}

// 同一改写走真实的 /api/nodes/join 路由：发布后 server_url 指向中继且凭据
// 保留；发布值无效时整个请求失败，不发残缺命令。
func TestNodeJoinUsesPublishedRelay(t *testing.T) {
	s, _ := newBindingServer(t)
	s.APIBase = "http://127.0.0.1:18766"
	publishJoinHost(t, "relay.example.com:18443")
	rec := call(t, s, "GET", "/api/nodes/join", nil)
	if rec.Code != 200 {
		t.Fatalf("join: %d %s", rec.Code, rec.Body.String())
	}
	var resp joinResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ServerURL != "http://tok@relay.example.com:18443" {
		t.Fatalf("server_url 应指向中继并保留凭据：%s", resp.ServerURL)
	}
	if resp.APIURL != "http://127.0.0.1:18766" {
		t.Fatalf("没有发布控制台时 api_url 应是实例自己的地址：%s", resp.APIURL)
	}
	if !strings.Contains(resp.Note, "中继") || resp.Note == joinNoteWithoutRelay {
		t.Fatalf("已发布时说明文字不对：%s", resp.Note)
	}
	if !strings.Contains(resp.Note, "?bind=true") {
		t.Fatalf("接入页说明没写中继的启动方式：%s", resp.Note)
	}
}

func TestNodeJoinRejectsInvalidRelayHost(t *testing.T) {
	s, _ := newBindingServer(t)
	publishJoinHost(t, "relay.example.com")
	rec := call(t, s, "GET", "/api/nodes/join", nil)
	if rec.Code != 500 {
		t.Fatalf("无效中继地址应使 join 失败：%d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "server_url") {
		t.Fatalf("失败响应不得带出 server_url：%s", rec.Body.String())
	}
}

// 复现：中继发布后接入命令只给 Hub 的地址，远端节点上的执行者不知道控制台在哪，
// 读状态和声明都打不到。发布控制台后 api_url 必须给出中继上的地址；发布值无效时
// 整个请求失败。
func TestNodeJoinNamesThePublishedConsole(t *testing.T) {
	s, _ := newBindingServer(t)
	SetRouterJoinHost("relay.example.com:18443", "http://relay.example.com:18095")
	t.Cleanup(func() { SetRouterJoinHost("", "") })
	rec := call(t, s, "GET", "/api/nodes/join", nil)
	if rec.Code != 200 {
		t.Fatalf("join: %d %s", rec.Code, rec.Body.String())
	}
	var resp joinResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.APIURL != "http://relay.example.com:18095" {
		t.Fatalf("api_url 应是中继发布的控制台地址：%s", resp.APIURL)
	}
	if resp.ServerURL != "http://tok@relay.example.com:18443" {
		t.Fatalf("server_url 应仍是中继上的 Hub：%s", resp.ServerURL)
	}
	if PublishedAPIBase() != "http://relay.example.com:18095" {
		t.Fatalf("PublishedAPIBase = %s", PublishedAPIBase())
	}
}
