package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/executorctl"
	"github.com/c1ayooo/4zrcin/internal/hoststat"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
)

// 复现：执行器页的四个操作必须经真实处理链——登记、列出、命令接入预览、SSH 部署。
// 失败原因：若把凭据回给列表、或命令接入也去拨号，操作员看到的就不是"可复制的
// 命令"而是无意义的失败；SSH 部署必须只在 deploy 时拨号一次。

func executorServer(t *testing.T, deploy executorctl.Deployer) *Server {
	t.Helper()
	s, _ := newBindingServer(t)
	s.ExecutorStore = executorctl.NewStore(filepath.Join(t.TempDir(), "executors.json"), opsledger.NewWebShellSealer([]byte("k")))
	s.ExecutorDeploy = deploy
	// Fixture default: a relay-configured instance, so join commands name a
	// reachable host; tests that need "no relay" clear both fields.
	s.ExecutorJoinHost = "hub:8443"
	s.ExecutorConfig = executorctl.DeployConfig{
		RelayAddr:   "hub:8443",
		JoinCommand: func(nodeID string) (string, error) { return "cyber-scan agent --node-id " + nodeID, nil },
	}
	return s
}

func doJSON(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestExecutorCreateListDelete(t *testing.T) {
	s := executorServer(t, nil)
	rec := doJSON(t, s, "POST", "/api/executors", `{"id":"e1","name":"box","os":"linux","arch":"x86_64","run_mode":"background","access":"command"}`)
	if rec.Code != 200 {
		t.Fatalf("登记失败 %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, s, "GET", "/api/executors", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"e1"`) {
		t.Fatalf("列表失败 %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, s, "DELETE", "/api/executors/e1", "")
	if rec.Code != 200 {
		t.Fatalf("删除失败 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestExecutorCommandAccessDoesNotDial(t *testing.T) {
	fake := &countingDeployer{}
	s := executorServer(t, fake)
	doJSON(t, s, "POST", "/api/executors", `{"id":"c1","os":"linux","arch":"x86_64","run_mode":"foreground","access":"command"}`)
	rec := doJSON(t, s, "POST", "/api/executors/c1/deploy", "")
	if rec.Code != 200 {
		t.Fatalf("命令接入部署 %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct{ Command, Mode, Tunnel string }
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Mode != "command" || !strings.Contains(resp.Command, "cyber-scan agent") {
		t.Fatalf("命令接入应只回命令：%+v", resp)
	}
	if resp.Tunnel != "relay" {
		t.Fatalf("已配置中继时应报 relay：%+v", resp)
	}
	if fake.calls != 0 {
		t.Fatal("命令接入不应拨号")
	}
}

// 未配置中继时预览仍是 direct：命令里不出现 4zrouter 安装段，但补了上传目录
// 与存活检查。
func TestExecutorPreviewDirectWithoutRelay(t *testing.T) {
	s := executorServer(t, nil)
	s.ExecutorConfig.RelayAddr = ""
	s.ExecutorJoinHost = ""
	rec := doJSON(t, s, "GET", "/api/executors/preview?id=n1&os=linux&arch=x86_64&run_mode=background", "")
	if rec.Code != 200 {
		t.Fatalf("预览失败 %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct{ Command, Tunnel string }
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Tunnel != "direct" {
		t.Fatalf("未配置中继时应报 direct：%+v", resp)
	}
	if strings.Contains(resp.Command, "4zrouter") || strings.Contains(resp.Command, "18080") {
		t.Fatalf("预览不应出现目标机中继安装：%s", resp.Command)
	}
	if !strings.Contains(resp.Command, "$HOME/.4z/bin") || !strings.Contains(resp.Command, "kill -0") {
		t.Fatalf("预览缺少上传目录或存活检查：%s", resp.Command)
	}
}

func TestExecutorSSHDeployDialsOnce(t *testing.T) {
	fake := &countingDeployer{out: "节点已启动（pid=1）"}
	s := executorServer(t, fake)
	s.ExecutorConfig.NodeBin = "/opt/zrcin/bin/cyber-scan"
	doJSON(t, s, "POST", "/api/executors", `{"id":"s1","os":"linux","arch":"x86_64","run_mode":"background","access":"ssh","host":"10.0.0.9","port":22,"username":"root","password":"pw"}`)
	rec := doJSON(t, s, "POST", "/api/executors/s1/deploy", "")
	if rec.Code != 200 {
		t.Fatalf("SSH 部署 %d: %s", rec.Code, rec.Body.String())
	}
	if fake.calls != 1 {
		t.Fatalf("SSH 部署应拨号一次，实际 %d", fake.calls)
	}
	if fake.req.NodeBin != "/opt/zrcin/bin/cyber-scan" {
		t.Fatalf("部署未带上要上传的节点程序：%+v", fake.req)
	}
}

// 复现：中继配置后 join 命令仍写 127.0.0.1（2026-12-12 实测），目标机连不回来。
// Hub 发布接入端口后，命令里的 server-url / ioa-url 主机必须换成中继地址。
func TestExecutorJoinCommandRewritesHubHost(t *testing.T) {
	s := executorServer(t, nil)
	s.ExecutorConfig.JoinCommand = s.JoinShellCommand
	s.ExecutorJoinHost = ""

	rec := doJSON(t, s, "GET", "/api/executors/preview?id=n1&os=linux&arch=x86_64&run_mode=background", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `127.0.0.1:18766`) {
		t.Fatalf("未配置中继时应保留本机地址：%d %s", rec.Code, rec.Body.String())
	}

	s.ExecutorJoinHost = "relay.example.com:18000"
	rec = doJSON(t, s, "GET", "/api/executors/preview?id=n1&os=linux&arch=x86_64&run_mode=background", "")
	if rec.Code != 200 {
		t.Fatalf("预览失败 %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct{ Command string }
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if !strings.Contains(resp.Command, "--server-url http://tok@relay.example.com:18000") ||
		!strings.Contains(resp.Command, "--ioa-url http://tok@relay.example.com:18000/ioa") {
		t.Fatalf("未把 Hub 地址换到中继：%s", resp.Command)
	}
	if strings.Contains(resp.Command, "127.0.0.1:18766") {
		t.Fatalf("中继模式下仍带本机地址：%s", resp.Command)
	}
}

func TestExecutorListNeverLeaksCredential(t *testing.T) {
	s := executorServer(t, nil)
	doJSON(t, s, "POST", "/api/executors", `{"id":"s2","os":"linux","arch":"x86_64","run_mode":"background","access":"ssh","host":"10.0.0.9","port":22,"username":"root","password":"topsecret"}`)
	rec := doJSON(t, s, "GET", "/api/executors", "")
	if strings.Contains(rec.Body.String(), "topsecret") {
		t.Fatal("列表泄露了明文密码")
	}
}

func TestExecutorInvalidSpecRejected(t *testing.T) {
	s := executorServer(t, nil)
	rec := doJSON(t, s, "POST", "/api/executors", `{"id":"bad","os":"plan9","arch":"x86_64","run_mode":"background","access":"command"}`)
	if rec.Code != 400 {
		t.Fatalf("非法 OS 应 400，实际 %d", rec.Code)
	}
}

// 复现：本机执行器是合成的第一行，带资源读数；它不是台账记录，不能按远程机
// 器那样登记、部署或移除。失败原因：若 local 落进台账，删掉后本机就从页面上
// 消失；若删除/部署不单独拒绝，操作员会收到误导性的 404。
func TestExecutorLocalEntry(t *testing.T) {
	s := executorServer(t, nil)
	s.ExecutorLocal = hoststat.NewSampler(t.TempDir())

	rec := doJSON(t, s, "GET", "/api/executors", "")
	if rec.Code != 200 {
		t.Fatalf("列表失败 %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Executors []executorView `json:"executors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析列表失败：%v", err)
	}
	if len(resp.Executors) != 1 {
		t.Fatalf("应只有本机一行，实际 %+v", resp.Executors)
	}
	local := resp.Executors[0]
	if local.ID != executorctl.LocalID || !local.Local || local.Access != executorctl.AccessLocal {
		t.Fatalf("本机行标识不对：%+v", local.Spec)
	}
	if local.Resources == nil {
		t.Fatal("本机行必须带资源读数")
	}
	if runtime.GOOS == "linux" && !local.Resources.Available {
		t.Fatalf("Linux 上资源应可用：%s", local.Resources.Reason)
	}

	if rec := doJSON(t, s, "DELETE", "/api/executors/local", ""); rec.Code != 409 {
		t.Fatalf("删除本机应 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, s, "POST", "/api/executors/local/deploy", ""); rec.Code != 409 {
		t.Fatalf("部署本机应 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, s, "POST", "/api/executors", `{"id":"local","os":"linux","arch":"x86_64","run_mode":"background","access":"command"}`); rec.Code != 400 {
		t.Fatalf("重复登记 local 应 400，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// 没有采样器时列表不伪造本机行——0% 的表盘比缺失更糟。
func TestExecutorLocalOmittedWithoutSampler(t *testing.T) {
	s := executorServer(t, nil)
	rec := doJSON(t, s, "GET", "/api/executors", "")
	if strings.Contains(rec.Body.String(), `"id":"local"`) {
		t.Fatal("未接采样器时不应出现本机行")
	}
}

// 复现：未配置中继时，远端执行器的接入命令仍是 127.0.0.1，SSH 部署会在目标机
// 上把节点指向它自己；接口却返回成功（2026-12-12 实测首尔机器）。远端目标必须
// 有可达的 join 地址，本机目标（环回主机）仍允许直连部署。
func TestExecutorRemoteDeployRequiresJoinHost(t *testing.T) {
	fake := &countingDeployer{out: "ok"}
	s := executorServer(t, fake)
	s.ExecutorConfig.RelayAddr = ""
	s.ExecutorJoinHost = ""
	doJSON(t, s, "POST", "/api/executors", `{"id":"r1","os":"linux","arch":"x86_64","run_mode":"background","access":"ssh","host":"10.0.0.9","port":22,"username":"root","password":"pw"}`)
	rec := doJSON(t, s, "POST", "/api/executors/r1/deploy", "")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "router-relay") {
		t.Fatalf("远端无中继应被拒绝：%d %s", rec.Code, rec.Body.String())
	}
	if fake.calls != 0 {
		t.Fatal("被拒绝的部署不应拨号")
	}

	doJSON(t, s, "POST", "/api/executors", `{"id":"l1","os":"linux","arch":"x86_64","run_mode":"background","access":"ssh","host":"127.0.0.1","port":22,"username":"root","password":"pw"}`)
	if rec := doJSON(t, s, "POST", "/api/executors/l1/deploy", ""); rec.Code != 200 {
		t.Fatalf("本机目标应允许部署：%d %s", rec.Code, rec.Body.String())
	}

	s.ExecutorJoinHost = "relay.example.com:18000"
	if rec := doJSON(t, s, "POST", "/api/executors/r1/deploy", ""); rec.Code != 200 {
		t.Fatalf("配置中继后远端应允许部署：%d %s", rec.Code, rec.Body.String())
	}
	if fake.calls != 2 {
		t.Fatalf("应拨号两次，实际 %d", fake.calls)
	}
}

// 复现：节点连回 Hub 后执行器页仍显示「已部署」（2026-12-12 实测首尔机器）。
// 列表按节点快照回填 online；节点不在快照里时保持台账里的状态，不臆造在线。
func TestExecutorListReflectsLiveNode(t *testing.T) {
	s := executorServer(t, nil)
	spec, err := s.ExecutorStore.Add(executorctl.Spec{
		ID: "live1", Name: "live1", OS: executorctl.OSLinux, Arch: executorctl.ArchAMD64,
		RunMode: executorctl.RunBackground, Access: executorctl.AccessCommand, Status: executorctl.StatusPending,
	}, executorctl.Credential{})
	if err != nil {
		t.Fatal(err)
	}

	s.Exec = nodeOnlineExec{nodeID: spec.NodeID, online: true}
	rec := doJSON(t, s, "GET", "/api/executors", "")
	var live struct{ Executors []executorView }
	if err := json.Unmarshal(rec.Body.Bytes(), &live); err != nil {
		t.Fatal(err)
	}
	if len(live.Executors) != 1 || live.Executors[0].Status != executorctl.StatusOnline {
		t.Fatalf("在线的节点应回填 online：%+v", live.Executors)
	}

	s.Exec = nodeOnlineExec{nodeID: spec.NodeID, online: false}
	rec = doJSON(t, s, "GET", "/api/executors", "")
	var offline struct{ Executors []executorView }
	json.Unmarshal(rec.Body.Bytes(), &offline)
	if len(offline.Executors) != 1 || offline.Executors[0].Status != executorctl.StatusPending {
		t.Fatalf("离线节点不应保留 online：%+v", offline.Executors)
	}
}

// nodeOnlineExec reports one scan node as connected (or not) so the fleet list
// can be tested against the same snapshot shape the nodes page reads.
type nodeOnlineExec struct {
	nodeExec
	nodeID string
	online bool
}

func (e nodeOnlineExec) Nodes() []executor.NodeInfo {
	online := e.online
	return append(nodeExec{}.Nodes(), executor.NodeInfo{
		ID: "scan_" + e.nodeID, Agent: e.nodeID, Online: &online, Ready: &online, Transport: "aop",
	})
}

func (nodeOnlineExec) RefreshNodes(context.Context) error { return nil }

type countingDeployer struct {
	calls int
	out   string
	req   executorctl.DeployRequest
}

func (c *countingDeployer) Deploy(_ context.Context, _ executorctl.Spec, _ executorctl.Credential, req executorctl.DeployRequest) (string, error) {
	c.calls++
	c.req = req
	return c.out, nil
}
