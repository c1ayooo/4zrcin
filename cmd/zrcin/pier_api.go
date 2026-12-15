package main

// 4z product code (no upstream counterpart): one-click deployment of a
// remote node (docs/pier.md). The operator posts the host connection and
// the relay plan; internal/pierdeploy does the steps (relay, tunnel, node
// record, node package on the host, heartbeat, optional project binding) and
// this file wires the Hub's pieces to it and exposes the operator API.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zpier/pier/deploy"
	"github.com/c1ayooo/4zpier/pier/tunnel"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/pierdeploy"
)

type pierManager struct {
	h          *hub
	store      *pierdeploy.Store
	knownHosts string
	logf       func(string, ...any)

	// deploy runs one at a time: they share the host key record, the node
	// registry and the tunnel.
	mu     sync.Mutex
	tunnel *tunnel.Tunnel
	relay  *pierdeploy.RelayRecord
}

func newPierManager(h *hub) (*pierManager, error) {
	dataDir := strings.TrimSpace(h.cfg.DataDir)
	if dataDir == "" {
		return nil, errors.New("没有实例数据目录")
	}
	store, err := pierdeploy.OpenStore(filepath.Join(dataDir, "pier-deploy.json"))
	if err != nil {
		return nil, err
	}
	m := &pierManager{h: h, store: store, knownHosts: filepath.Join(dataDir, "pier-known-hosts.json"), logf: log.Printf}
	if snap := store.Snapshot(); snap.Relay != nil {
		cp := *snap.Relay
		m.relay = &cp
	}
	return m, nil
}

// servePier is the instance route /api/pier/*. Only the operator reaches it:
// the gateway hides /api/pier from harness sessions (default hidden reads,
// writes not in sessionWriteRoutes).
func (h *hub) servePier(w http.ResponseWriter, r *http.Request) {
	if h.pier == nil {
		msg := "一键部署不可用"
		if strings.TrimSpace(h.pierErr) != "" {
			msg += "：" + h.pierErr
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": msg})
		return
	}
	h.pier.serve(w, r)
}

func (m *pierManager) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/pier/nodes":
		m.listHTTP(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/pier/deploy-node":
		m.deployHTTP(w, r, "")
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/pier/nodes/") && strings.HasSuffix(r.URL.Path, "/redeploy"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/pier/nodes/"), "/redeploy")
		if strings.Contains(id, "/") || strings.TrimSpace(id) == "" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个接口"})
			return
		}
		m.deployHTTP(w, r, id)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个接口"})
	}
}

type pierHostInput struct {
	// Addr is host or host:port (22 when the port is omitted).
	Addr string `json:"addr"`
	User string `json:"user"`
	// Password is used for this request only: never logged, never stored.
	Password   string `json:"password,omitempty"`
	Key        string `json:"key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	Retrust    bool   `json:"retrust,omitempty"`
}

type pierDeployRequest struct {
	Name    string               `json:"name,omitempty"`
	Project string               `json:"project,omitempty"`
	Host    pierHostInput        `json:"host"`
	Relay   pierdeploy.RelayPlan `json:"relay"`
}

func (m *pierManager) deployHTTP(w http.ResponseWriter, r *http.Request, reuseID string) {
	var req pierDeployRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体无法解析：" + err.Error()})
		return
	}
	res, err := m.deploy(r.Context(), req, reuseID)
	if err != nil {
		status := http.StatusBadGateway
		if len(res.Steps) == 0 || res.Steps[0].Name == "配置" {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]any{"error": err.Error(), "result": res})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *pierManager) listHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	snap := m.store.Snapshot()
	out := make([]map[string]any, 0)
	if m.h.nodes != nil {
		for _, n := range m.h.nodes.List() {
			online := !n.LastSeen.IsZero() && time.Since(n.LastSeen) < 90*time.Second
			item := map[string]any{
				"id": n.ID, "name": n.Name, "scan_node": "scan_" + n.ID, "host": n.Host,
				"online": online, "scan_running": n.ScanRunning, "version": n.Version,
				"os": n.OS, "arch": n.Arch, "workspace": n.Workspace, "bin": n.Bin,
				"rules_revision": n.RulesRevision, "last_seen": n.LastSeen,
			}
			if rec, ok := snap.Nodes[n.ID]; ok {
				item["service"], item["dir"], item["project"], item["deployed_at"] = rec.Service, rec.Dir, rec.Project, rec.DeployedAt
			}
			out = append(out, item)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": out, "relay": snap.Relay})
}

func (m *pierManager) deploy(ctx context.Context, req pierDeployRequest, reuseID string) (pierdeploy.Result, error) {
	hostAddr := strings.TrimSpace(req.Host.Addr)
	user := strings.TrimSpace(req.Host.User)
	if hostAddr == "" || user == "" {
		return pierdeploy.Result{}, errors.New("主机地址与用户必填")
	}
	if _, _, err := net.SplitHostPort(hostAddr); err != nil {
		hostAddr = net.JoinHostPort(hostAddr, "22")
	}
	if reuseID != "" {
		rec, ok := m.store.Snapshot().Nodes[reuseID]
		if !ok {
			return pierdeploy.Result{}, fmt.Errorf("节点 %s 没有部署记录", reuseID)
		}
		if strings.TrimSpace(req.Project) == "" {
			req.Project = rec.Project
		}
		if strings.TrimSpace(req.Name) == "" {
			req.Name = rec.Name
		}
	}
	local := m.h.cfg.LocalHost
	if local == nil || !local.Status().Online {
		return pierdeploy.Result{}, errors.New("本机 Hub 宿主不在线：先把模型与宿主配好再部署节点")
	}
	if m.h.nodes == nil {
		return pierdeploy.Result{}, errors.New("已部署节点登记不可用：" + strings.TrimSpace(m.h.nodesErr))
	}
	dataDir := strings.TrimSpace(m.h.cfg.DataDir)
	workspace := filepath.Join(dataDir, "projects")
	if pid := strings.TrimSpace(req.Project); pid != "" {
		p := m.h.mgr.Get(pid)
		if p == nil {
			return pierdeploy.Result{}, fmt.Errorf("项目 %s 不存在", pid)
		}
		workspace = p.CaseDir
	}
	zrcinBin, err := os.Executable()
	if err != nil {
		return pierdeploy.Result{}, fmt.Errorf("找不到 zrcin 可执行文件：%w", err)
	}
	scanBin := executor.ResolveBin("cyber-scan")
	if scanBin == "" {
		return pierdeploy.Result{}, errors.New("找不到 cyber-scan 可执行文件（放到 zrcin 同目录或 PATH）")
	}
	routerBin := executor.ResolveBin(tunnel.EngineName)
	if strings.TrimSpace(req.Relay.Mode) != "none" && routerBin == "" {
		return pierdeploy.Result{}, errors.New("找不到隧道引擎 4zrouter（放到 zrcin 同目录或 PATH）")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	opts := pierdeploy.Options{
		Host: deploy.Host{
			Addr: hostAddr, User: user, Password: req.Host.Password, Key: req.Host.Key,
			Passphrase: req.Host.Passphrase, Actor: "operator", Retrust: req.Host.Retrust,
		},
		Name: req.Name, ProjectID: strings.TrimSpace(req.Project), Workspace: workspace,
		Relay: req.Relay, KnownHosts: m.knownHosts,
		HubEndpoint: local.Endpoint(), HubToken: local.Token(),
		ConsoleEndpoint: "http://" + m.h.cfg.ConsoleAddr, ConsoleBase: m.h.cfg.APIBase, DataDir: dataDir,
		ZrcinBin: zrcinBin, ScanBin: scanBin, RouterBin: routerBin,
		Registry: m.h.nodes, ReuseNodeID: reuseID,
		Tunnel: m.publishTunnel, Bind: m.bindProject, Logf: m.logf,
		Wait: 120 * time.Second,
	}
	res, err := pierdeploy.Deploy(ctx, opts)
	if res.Relay != nil && res.Relay.HubPort != 0 {
		if perr := m.store.PutRelay(*res.Relay); perr != nil && err == nil {
			err = fmt.Errorf("部署完成但记录中继失败：%w", perr)
		}
	}
	if res.NodeID != "" && res.Service != nil {
		hostOnly, _, _ := net.SplitHostPort(hostAddr)
		if hostOnly == "" {
			hostOnly = hostAddr
		}
		rec := pierdeploy.NodeRecord{
			ID: res.NodeID, Name: res.NodeName, Host: hostOnly,
			Service: res.Service.Name, Dir: res.Service.Dir, Project: strings.TrimSpace(req.Project),
			DeployedAt: time.Now().UTC(),
		}
		if perr := m.store.PutNode(rec); perr != nil && err == nil {
			err = fmt.Errorf("部署完成但记录节点失败：%w", perr)
		}
	}
	return res, err
}

// publishTunnel keeps one publication alive per relay record: a second
// deployment to the same relay reuses the running tunnel instead of tearing
// down the ports the first node is using. Caller holds m.mu.
func (m *pierManager) publishTunnel(ctx context.Context, spec tunnel.Spec, rec pierdeploy.RelayRecord, logf func(string, ...any)) (pierdeploy.Tunneler, error) {
	if m.tunnel != nil && m.relay != nil && *m.relay == rec {
		return m.tunnel, nil
	}
	if m.tunnel != nil {
		m.tunnel.Close()
		m.tunnel = nil
	}
	// The publication outlives this request: it belongs to the instance, so
	// it is started on the hub's context rather than the HTTP request's.
	runCtx := m.h.ctx
	if runCtx == nil {
		runCtx = context.Background()
	}
	t, err := tunnel.Publish(runCtx, spec, logf)
	if err != nil {
		return nil, err
	}
	m.tunnel = t
	cp := rec
	m.relay = &cp
	return t, nil
}

// bindProject adds scan_<id> to the project's node allowlist; an unbound
// project becomes bound to this node as its default.
func (m *pierManager) bindProject(projectID, scanNodeID string) error {
	p := m.h.mgr.Get(projectID)
	if p == nil {
		return fmt.Errorf("项目 %s 不存在", projectID)
	}
	nodes, def := p.NodeBinding()
	if !p.BindingConfigured() {
		nodes, def = nil, ""
	}
	found := false
	for _, n := range nodes {
		if n == scanNodeID {
			found = true
			break
		}
	}
	if !found {
		nodes = append(nodes, scanNodeID)
	}
	if def == "" {
		def = scanNodeID
	}
	return p.SetNodeBinding(nodes, def)
}

// liveTunnelStatus is what the operator sees about the managed tunnel.
func (m *pierManager) liveTunnelStatus() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tunnel == nil {
		return nil
	}
	return map[string]any{"forwards": m.tunnel.Status(), "relay": m.relay}
}
