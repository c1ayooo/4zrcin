package api

// 执行器舰队（executorctl）：远程机器的登记、接入命令预览、SSH 一键部署与移除。
//
// 这些路由是操作员面：登记一台机器、把它拉到 Hub 上，和登记 ops 连接同类，
// 会话不得调用。凭据在 Store 里封存，列出/详情从不回明文；只有 deploy 在内存
// 里短暂打开凭据拨号。命令接入（Access=command）不拨号，只回可复制的命令。

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/executorctl"
	"github.com/c1ayooo/4zrcin/internal/hoststat"
)

// executorView is one row of the fleet list. The stored spec is embedded flat;
// resources only exist for the built-in local entry (a remote machine's usage
// comes from its own node, never from the control plane).
type executorView struct {
	executorctl.Spec
	Resources *hoststat.Stats `json:"resources,omitempty"`
}

func hostOS() executorctl.OS {
	switch runtime.GOOS {
	case "linux":
		return executorctl.OSLinux
	case "windows":
		return executorctl.OSWindows
	case "darwin":
		return executorctl.OSMacOS
	}
	return executorctl.OS(runtime.GOOS)
}

func hostArch() executorctl.Arch {
	switch runtime.GOARCH {
	case "amd64":
		return executorctl.ArchAMD64
	case "arm64":
		return executorctl.ArchARM64
	}
	return executorctl.Arch(runtime.GOARCH)
}

// localExecutorView synthesises the control-plane host. It is always online by
// construction (the console is served by it), so its status is not a heartbeat
// claim about a remote node.
func localExecutorView(s *hoststat.Sampler) executorView {
	stats := s.Sample()
	return executorView{
		Spec: executorctl.Spec{
			ID:      executorctl.LocalID,
			Name:    "本机",
			OS:      hostOS(),
			Arch:    hostArch(),
			RunMode: executorctl.RunForeground,
			Access:  executorctl.AccessLocal,
			Status:  executorctl.StatusOnline,
			Local:   true,
		},
		Resources: &stats,
	}
}

type executorInput struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	RunMode    string `json:"run_mode"`
	Access     string `json:"access"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	Proxy      string `json:"proxy"`
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase"`
}

func (in executorInput) spec() executorctl.Spec {
	return executorctl.Spec{
		ID: in.ID, Name: in.Name,
		OS: executorctl.OS(in.OS), Arch: executorctl.Arch(in.Arch),
		RunMode: executorctl.RunMode(in.RunMode), Access: executorctl.Access(in.Access),
		Host: in.Host, Port: in.Port, Username: in.Username,
		Proxy: in.Proxy,
	}
}

func (in executorInput) credential() executorctl.Credential {
	return executorctl.Credential{Password: in.Password, PrivateKey: in.PrivateKey, Passphrase: in.Passphrase}
}

func (s *Server) executorReady() bool { return s.ExecutorStore != nil }

func (s *Server) listExecutors(w http.ResponseWriter, r *http.Request) {
	if !s.executorReady() {
		writeErr(w, http.StatusServiceUnavailable, "执行器台账未启用")
		return
	}
	specs, err := s.ExecutorStore.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]executorView, 0, len(specs)+1)
	if s.ExecutorLocal != nil {
		views = append(views, localExecutorView(s.ExecutorLocal))
	}
	live := s.liveExecutorNodes(r.Context())
	for _, spec := range specs {
		// 旧台账里若有人手工登记过 local，合成行优先：同一台机器只出现一次。
		if spec.ID == executorctl.LocalID {
			continue
		}
		view := executorView{Spec: spec}
		// The ledger stores what the last deploy did; a node that connected back
		// afterwards is online now. The nodes snapshot is the same truth the
		// nodes page shows, so the fleet page reads it instead of inventing a
		// heartbeat of its own.
		if live[spec.NodeID] {
			view.Status = executorctl.StatusOnline
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"executors": views})
}

// liveExecutorNodes maps scan node ids currently connected to the Hub. The
// registry refresh is the same call the nodes page makes; a failure leaves the
// stored statuses untouched rather than flipping everything offline.
func (s *Server) liveExecutorNodes(ctx context.Context) map[string]bool {
	aware, ok := s.Exec.(executor.NodeAware)
	if !ok {
		return nil
	}
	if discovery, ok := s.Exec.(executor.NodeDiscovery); ok {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = discovery.RefreshNodes(ctx)
		cancel()
	}
	live := make(map[string]bool)
	for _, n := range aware.Nodes() {
		if n.Online == nil || !*n.Online {
			continue
		}
		if n.Agent != "" {
			live[n.Agent] = true
		}
		live[strings.TrimPrefix(n.ID, "scan_")] = true
	}
	return live
}

// executorDialError refuses a deploy that cannot connect: without a relay the
// join command names the Hub's loopback, and a remote machine dialing 127.0.0.1
// only reaches itself. An empty host stays allowed — command access may be run
// on this host by hand.
func (s *Server) executorDialError(spec executorctl.Spec) string {
	if strings.TrimSpace(s.ExecutorJoinHost) != "" || isLoopbackHost(spec.Host) {
		return ""
	}
	return "未配置 4zrouter 中继（-router-relay）：接入命令里的 Hub 地址是本机环回，远端目标连不回来；先在 Hub 配置中继，或改在本机执行命令接入"
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func (s *Server) createExecutor(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, http.StatusForbidden, "执行器由操作员管理")
		return
	}
	if !s.executorReady() {
		writeErr(w, http.StatusServiceUnavailable, "执行器台账未启用")
		return
	}
	var in executorInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if in.ID == "" {
		in.ID = "exec_" + time.Now().UTC().Format("20060102150405")
	}
	if in.Name == "" {
		in.Name = in.ID
	}
	spec, err := s.ExecutorStore.Add(in.spec(), in.credential())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"executor": spec})
}

func (s *Server) deleteExecutor(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, http.StatusForbidden, "执行器由操作员管理")
		return
	}
	if !s.executorReady() {
		writeErr(w, http.StatusServiceUnavailable, "执行器台账未启用")
		return
	}
	if r.PathValue("id") == executorctl.LocalID {
		writeErr(w, http.StatusConflict, "本机执行器始终在线，不能移除")
		return
	}
	if err := s.ExecutorStore.Remove(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("id")})
}

// deployExecutor dials an SSH executor and runs the generated command, or for a
// command-access executor returns the command for the operator to run by hand.
func (s *Server) deployExecutor(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, http.StatusForbidden, "执行器由操作员管理")
		return
	}
	if !s.executorReady() {
		writeErr(w, http.StatusServiceUnavailable, "执行器台账未启用")
		return
	}
	id := r.PathValue("id")
	if id == executorctl.LocalID {
		writeErr(w, http.StatusConflict, "本机执行器就在控制面上，无需部署")
		return
	}
	spec, cred, err := s.ExecutorStore.Get(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if blocked := s.executorDialError(spec); blocked != "" {
		writeErr(w, http.StatusConflict, blocked)
		return
	}
	command, err := executorctl.BuildCommand(s.ExecutorConfig, spec)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if spec.Access == executorctl.AccessCommand {
		// 命令接入：不需要拨号，把命令回给操作员。状态停在 pending 直到节点自己连回。
		writeJSON(w, http.StatusOK, map[string]any{
			"command": command, "mode": "command",
			"tunnel": executorctl.TunnelMode(s.ExecutorConfig.RelayAddr),
		})
		return
	}
	if s.ExecutorDeploy == nil {
		writeErr(w, http.StatusServiceUnavailable, "SSH 部署器未启用")
		return
	}
	// An SSH deploy streams the scan build (~200MB) before the join command; a
	// minute is not enough on a WAN link, and a stalled upload must still end.
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	out, err := s.ExecutorDeploy.Deploy(ctx, spec, cred, executorctl.DeployRequest{
		Command: command, NodeBin: s.ExecutorConfig.NodeBin,
	})
	if err != nil {
		_ = s.ExecutorStore.UpdateNote(id, executorctl.StatusFailed, err.Error())
		writeErr(w, http.StatusBadGateway, "部署失败："+err.Error())
		return
	}
	_ = s.ExecutorStore.UpdateNote(id, executorctl.StatusDeployed, out)
	writeJSON(w, http.StatusOK, map[string]any{
		"command": command, "output": out, "mode": "ssh",
		"tunnel": executorctl.TunnelMode(s.ExecutorConfig.RelayAddr),
	})
}

// previewExecutorCommand renders the接入 command without persisting an executor
// or dialing: the add dialog shows the exact command an executor would run.
func (s *Server) previewExecutorCommand(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	spec := executorctl.Spec{
		ID: q.Get("id"), OS: executorctl.OS(q.Get("os")), Arch: executorctl.Arch(q.Get("arch")),
		RunMode: executorctl.RunMode(q.Get("run_mode")), NodeID: q.Get("node_id"),
	}
	if spec.OS == "" {
		spec.OS = executorctl.OSLinux
	}
	if spec.Arch == "" {
		spec.Arch = executorctl.ArchAMD64
	}
	if spec.RunMode == "" {
		spec.RunMode = executorctl.RunBackground
	}
	if s.ExecutorConfig.JoinCommand != nil && spec.NodeID == "" && spec.ID != "" {
		// Same derivation the ledger uses, so the preview names the node a deploy
		// will actually register.
		spec.NodeID = executorctl.NodeIDFor(spec.ID)
	}
	command, err := executorctl.BuildCommand(s.ExecutorConfig, spec)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"command": command,
		"tunnel":  executorctl.TunnelMode(s.ExecutorConfig.RelayAddr),
	})
}
