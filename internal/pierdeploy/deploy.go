package pierdeploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zpier/pier/deploy"
	"github.com/c1ayooo/4zpier/pier/tunnel"
	"github.com/c1ayooo/4zrcin/internal/nodesync"
)

// RelayPlan is how a node reaches the control plane.
type RelayPlan struct {
	// Mode: "deploy" puts a relay on the host (4zrouter with BIND enabled),
	// "existing" uses a relay already running there, "none" publishes nothing
	// and the join file names the control plane's own endpoints.
	Mode string `json:"mode,omitempty"`
	// Addr and Auth are the existing relay's address (host:port) and user:pass.
	Addr string `json:"addr,omitempty"`
	Auth string `json:"auth,omitempty"`
	// ListenPort, User and Password are used when Mode is "deploy".
	ListenPort int    `json:"listen_port,omitempty"`
	User       string `json:"user,omitempty"`
	Password   string `json:"password,omitempty"`
	// HubPort and ConsolePort are the ports published on the relay; zero uses
	// the services' own ports. PublishAddr is the relay-side bind address;
	// JoinHost is the host nodes dial (default: the relay's host).
	HubPort     int    `json:"hub_port,omitempty"`
	ConsolePort int    `json:"console_port,omitempty"`
	PublishAddr string `json:"publish_addr,omitempty"`
	JoinHost    string `json:"join_host,omitempty"`
}

// Tunneler is what the caller keeps alive for the deployment: the running
// publication of the Hub and console on the relay.
type Tunneler interface {
	Host(i int) string
	Status() []tunnel.ForwardStatus
	Close()
}

// HostDeployer is the host operations the orchestrator needs: 4zpier's
// Deployer in production, a stub in tests.
type HostDeployer interface {
	Probe(ctx context.Context, h deploy.Host) (deploy.HostInfo, error)
	Deploy(ctx context.Context, h deploy.Host, svc deploy.Service) (deploy.Status, error)
}

// Options is one deployment. Everything the control plane contributes is
// passed in; the host password is only in Host and never persisted.
type Options struct {
	Host       deploy.Host
	Name       string
	ProjectID  string
	Workspace  string
	Relay      RelayPlan
	KnownHosts string

	// The control plane's endpoints and data directory. ConsoleEndpoint is
	// where the console listens on this machine (a dialable URL); ConsoleBase
	// is the base URL sessions are told to use (possibly a published one).
	HubEndpoint     string
	HubToken        string
	ConsoleEndpoint string
	ConsoleBase     string
	DataDir         string

	// Binaries to upload.
	ZrcinBin  string
	ScanBin   string
	RouterBin string

	// ServiceDirBase is where services are installed; default /opt/4zpier.
	ServiceDirBase string
	// Registry issues the node record and token.
	Registry *nodesync.Registry
	// Deployer runs the host operations; nil uses 4zpier's Deployer with
	// KnownHosts.
	Deployer HostDeployer
	// ReuseNodeID redeploys an existing record instead of issuing a new one.
	ReuseNodeID string
	// Tunnel publishes the ports; default tunnel.Publish. It gets the relay
	// record that goes with the spec so a caller can reuse a running tunnel
	// for the same relay instead of restarting it.
	Tunnel func(ctx context.Context, spec tunnel.Spec, rec RelayRecord, logf func(string, ...any)) (Tunneler, error)
	// Bind binds scan_<id> to the project; nil skips binding.
	Bind func(projectID, scanNodeID string) error
	Logf func(string, ...any)
	// Wait bounds the wait for the first heartbeat; default 90s.
	Wait time.Duration
	Poll time.Duration
}

// Step is one step's outcome.
type Step struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Result is what the deployment did, step by step.
type Result struct {
	OK        bool           `json:"ok"`
	NodeID    string         `json:"node_id,omitempty"`
	NodeName  string         `json:"node_name,omitempty"`
	ScanNode  string         `json:"scan_node,omitempty"`
	Workspace string         `json:"workspace,omitempty"`
	Project   string         `json:"project,omitempty"`
	Relay     *RelayRecord   `json:"relay,omitempty"`
	Service   *deploy.Status `json:"service,omitempty"`
	Tunnel    Tunneler       `json:"-"`
	Steps     []Step         `json:"steps"`
}

func (o *Options) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// Deploy runs one deployment in order: probe, relay, tunnel, node record,
// service, heartbeat, bind. On the first failure it stops and returns the
// steps so far with the error; a tunnel that was already started is still
// returned so the caller can keep it for the next attempt.
func Deploy(ctx context.Context, opts Options) (Result, error) {
	res := Result{Project: opts.ProjectID}
	if opts.Wait <= 0 {
		opts.Wait = 90 * time.Second
	}
	if opts.Poll <= 0 {
		opts.Poll = 500 * time.Millisecond
	}
	if opts.ServiceDirBase == "" {
		opts.ServiceDirBase = "/opt/4zpier"
	}
	if opts.Tunnel == nil {
		opts.Tunnel = func(ctx context.Context, spec tunnel.Spec, rec RelayRecord, logf func(string, ...any)) (Tunneler, error) {
			t, err := tunnel.Publish(ctx, spec, logf)
			if err != nil {
				return nil, err
			}
			return t, nil
		}
	}
	fail := func(name string, err error) (Result, error) {
		res.Steps = append(res.Steps, Step{Name: name, OK: false, Error: err.Error()})
		opts.logf("pierdeploy: %s 失败：%v", name, err)
		return res, fmt.Errorf("%s：%w", name, err)
	}
	ok := func(name, detail string) {
		res.Steps = append(res.Steps, Step{Name: name, OK: true, Detail: detail})
		opts.logf("pierdeploy: %s：%s", name, detail)
	}

	// Validate what the steps need before touching the host.
	if opts.Registry == nil {
		return fail("配置", errors.New("没有已部署节点登记"))
	}
	if strings.TrimSpace(opts.Host.Addr) == "" || strings.TrimSpace(opts.Host.User) == "" {
		return fail("配置", errors.New("主机地址与用户必填"))
	}
	for name, p := range map[string]string{"zrcin": opts.ZrcinBin, "cyber-scan": opts.ScanBin} {
		if strings.TrimSpace(p) == "" {
			return fail("配置", fmt.Errorf("找不到 %s 可执行文件", name))
		}
		if _, err := os.Stat(p); err != nil {
			return fail("配置", fmt.Errorf("找不到 %s 可执行文件 %s：%w", name, p, err))
		}
	}
	relayHost, _, err := net.SplitHostPort(opts.Host.Addr)
	if err != nil {
		return fail("配置", fmt.Errorf("主机地址 %q 无效（需要 host:port）：%w", opts.Host.Addr, err))
	}

	dep := opts.Deployer
	if dep == nil {
		keys, err := deploy.OpenHostKeys(opts.KnownHosts)
		if err != nil {
			return fail("配置", fmt.Errorf("打开主机指纹记录：%w", err))
		}
		dep = &deploy.Deployer{Keys: keys, Logf: opts.Logf}
	}

	// Probe: reachability and host key trust, before anything is installed
	// or a node record is issued.
	info, err := dep.Probe(ctx, opts.Host)
	if err != nil {
		return fail("probe", err)
	}
	ok("probe", fmt.Sprintf("%s/%s systemd=%v 主机指纹 %s（%s）", info.OS, info.Arch, info.Systemd, info.Trusted, info.Fingerprint))

	// Relay, if asked.
	relay := opts.Relay
	if strings.TrimSpace(relay.Mode) == "" {
		relay.Mode = "deploy"
	}
	var rec *RelayRecord
	switch relay.Mode {
	case "deploy":
		if strings.TrimSpace(opts.RouterBin) == "" {
			return fail("配置", errors.New("部署中继需要 4zrouter 可执行文件"))
		}
		if _, err := os.Stat(opts.RouterBin); err != nil {
			return fail("配置", fmt.Errorf("找不到 4zrouter 可执行文件 %s：%w", opts.RouterBin, err))
		}
		listen := relay.ListenPort
		if listen == 0 {
			listen = 18443
		}
		user, pass := strings.TrimSpace(relay.User), relay.Password
		if user == "" {
			user = "pier"
		}
		if pass == "" {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return fail("relay", err)
			}
			pass = hex.EncodeToString(b[:])
		}
		svc := deploy.Service{
			Name:    "pier-relay",
			Dir:     filepath.Join(opts.ServiceDirBase, "relay"),
			Files:   []deploy.File{{Remote: "4zrouter", Local: opts.RouterBin, Mode: 0o755}},
			Argv:    []string{"./4zrouter", "-L", fmt.Sprintf("socks5://%s:%s@:%d?bind=true", user, pass, listen)},
			Restart: deploy.RestartAlways,
			Health:  &deploy.Health{TCP: fmt.Sprintf("127.0.0.1:%d", listen), Wait: 30 * time.Second},
		}
		st, err := dep.Deploy(ctx, opts.Host, svc)
		if err != nil {
			return fail("relay", err)
		}
		ok("relay", fmt.Sprintf("4zrouter 中继监听 :%d（%s，%s）", listen, st.Mode, st.Trusted))
		rec = &RelayRecord{Addr: net.JoinHostPort(relayHost, fmt.Sprint(listen)), Auth: user + ":" + pass}
	case "existing":
		if _, err := tunnel.ParseRelay(relay.Addr, relay.Auth); err != nil {
			return fail("relay", err)
		}
		rec = &RelayRecord{Addr: strings.TrimSpace(relay.Addr), Auth: strings.TrimSpace(relay.Auth)}
		ok("relay", "使用已运行的中继 "+rec.Addr)
	case "none":
		ok("relay", "不发布中继，接入地址用控制面自己的")
	default:
		return fail("relay", fmt.Errorf("中继模式 %q 无效：只能是 deploy、existing 或 none", relay.Mode))
	}

	// Tunnel: publish the Hub and the console on the relay.
	var tunnelHost, apiBase string
	if relay.Mode != "none" {
		hubLocal, err := LocalDialable(opts.HubEndpoint)
		if err != nil {
			return fail("tunnel", fmt.Errorf("本机 Hub：%w", err))
		}
		consoleLocal, err := LocalDialable(opts.ConsoleEndpoint)
		if err != nil {
			return fail("tunnel", fmt.Errorf("本机控制台：%w", err))
		}
		_, hubOwn, _ := net.SplitHostPort(hubLocal)
		_, consoleOwn, _ := net.SplitHostPort(consoleLocal)
		hubPort, consolePort := relay.HubPort, relay.ConsolePort
		if hubPort == 0 {
			hubPort = atoiPort(hubOwn)
		}
		if consolePort == 0 {
			consolePort = atoiPort(consoleOwn)
		}
		if hubPort < 1 || hubPort > 65535 || consolePort < 1 || consolePort > 65535 {
			return fail("tunnel", fmt.Errorf("发布端口无效：Hub %d，控制台 %d", hubPort, consolePort))
		}
		if hubPort == consolePort {
			return fail("tunnel", fmt.Errorf("Hub 与控制台不能发布在同一个端口 %d 上", hubPort))
		}
		bind := strings.TrimSpace(relay.PublishAddr)
		if bind != "" && net.ParseIP(bind) == nil {
			return fail("tunnel", fmt.Errorf("发布绑定地址 %q 不是 IP 地址", bind))
		}
		joinHost := strings.TrimSpace(relay.JoinHost)
		if joinHost == "" {
			joinHost = relayHost
		}
		parsed, err := tunnel.ParseRelay(rec.Addr, rec.Auth)
		if err != nil {
			return fail("tunnel", err)
		}
		if opts.RouterBin == "" {
			return fail("tunnel", errors.New("没有隧道引擎 4zrouter"))
		}
		spec := tunnel.Spec{Relay: parsed, Bin: opts.RouterBin, Forwards: []tunnel.Forward{
			{PublishPort: hubPort, Local: hubLocal, Bind: bind},
			{PublishPort: consolePort, Local: consoleLocal, Bind: bind},
		}}
		if _, err := tunnel.Args(spec); err != nil {
			return fail("tunnel", err)
		}
		rec.HubPort, rec.ConsolePort, rec.PublishAddr, rec.JoinHost = hubPort, consolePort, bind, joinHost
		tun, err := opts.Tunnel(ctx, spec, *rec, opts.Logf)
		if err != nil {
			return fail("tunnel", err)
		}
		res.Tunnel = tun
		tunnelHost = net.JoinHostPort(joinHost, fmt.Sprint(hubPort))
		apiBase = "http://" + net.JoinHostPort(joinHost, fmt.Sprint(consolePort))
		ok("tunnel", fmt.Sprintf("Hub→%s，控制台→%s（中继 %s）", tunnelHost, apiBase, rec.Addr))
	}
	if rec != nil {
		res.Relay = rec
	}

	// Node record and token.
	var node *nodesync.Node
	var token string
	if opts.ReuseNodeID != "" {
		existing, found := opts.Registry.Get(opts.ReuseNodeID)
		if !found {
			return fail("node-record", fmt.Errorf("节点 %s 没有部署记录", opts.ReuseNodeID))
		}
		node = existing
		if token, err = opts.Registry.Reissue(node.ID); err != nil {
			return fail("node-record", err)
		}
		ok("node-record", "重发节点 "+node.ID+" 的令牌")
	} else {
		node, token, err = opts.Registry.Issue(opts.Name, relayHost)
		if err != nil {
			return fail("node-record", err)
		}
		ok("node-record", fmt.Sprintf("节点 %s（%s）", node.ID, node.Name))
	}
	res.NodeID, res.NodeName, res.ScanNode = node.ID, node.Name, "scan_"+node.ID
	res.Workspace = opts.Workspace
	if res.Workspace == "" {
		res.Workspace = filepath.Join(opts.DataDir, "projects")
	}

	dir := filepath.Join(opts.ServiceDirBase, "node-"+node.ID[:8])
	service := "zrcin-node-" + node.ID[:8]

	// Node package: zrcin, cyber-scan and the join file. The rule library
	// travels by the rule pusher once the node is online (one archive, not a
	// file per rule over SSH).
	rulesDir := filepath.Join(dir, "rules")
	join, err := JoinFile(opts.HubEndpoint, opts.HubToken, opts.ConsoleBase, tunnelHost, apiBase,
		node.ID, node.Name, token, res.Workspace, rulesDir)
	if err != nil {
		return fail("node-package", err)
	}
	joinData, err := json.MarshalIndent(join, "", "  ")
	if err != nil {
		return fail("node-package", err)
	}
	scratch, err := os.MkdirTemp("", "pier-join-*")
	if err != nil {
		return fail("node-package", err)
	}
	defer os.RemoveAll(scratch)
	joinPath := filepath.Join(scratch, "join.json")
	if err := os.WriteFile(joinPath, append(joinData, '\n'), 0o600); err != nil {
		return fail("node-package", err)
	}
	files := []deploy.File{
		{Remote: "zrcin", Local: opts.ZrcinBin, Mode: 0o755},
		{Remote: "cyber-scan", Local: opts.ScanBin, Mode: 0o755},
		{Remote: "join.json", Local: joinPath, Mode: 0o600},
	}
	// The tunnel engine rides along when it is available, so the pier_tunnel
	// tool finds 4zrouter beside cyber-scan and can publish without a bin path.
	if bin := strings.TrimSpace(opts.RouterBin); bin != "" {
		if _, err := os.Stat(bin); err == nil {
			files = append(files, deploy.File{Remote: "4zrouter", Local: bin, Mode: 0o755})
		}
	}
	svc := deploy.Service{
		Name:    service,
		Dir:     dir,
		Files:   files,
		Argv:    []string{"./zrcin", "node", "run", "--join", dir + "/join.json", "--scan", dir + "/cyber-scan"},
		Restart: deploy.RestartAlways,
	}
	st, err := dep.Deploy(ctx, opts.Host, svc)
	if err != nil {
		return fail("service", err)
	}
	deployedAt := time.Now()
	res.Service = &st
	ok("service", fmt.Sprintf("%s 在 %s 上运行（%s，pid %d）", service, dir, st.Mode, st.PID))

	// Wait for the node's first heartbeat after this deployment started.
	deadline := time.Now().Add(opts.Wait)
	for {
		got, found := opts.Registry.Get(node.ID)
		if found && got.LastSeen.After(deployedAt) && got.ScanRunning && strings.TrimSpace(got.Version) != "" {
			ok("heartbeat", fmt.Sprintf("节点上线（%s/%s，scan 在跑）", got.OS, got.Arch))
			break
		}
		if time.Now().After(deadline) {
			last := "没有任何心跳"
			if found && !got.LastSeen.IsZero() {
				last = fmt.Sprintf("最后心跳 %s，scan_running=%v，版本 %q", got.LastSeen.Format(time.RFC3339), got.ScanRunning, got.Version)
			}
			return fail("heartbeat", fmt.Errorf("%s 内没等到节点上线：%s", opts.Wait, last))
		}
		select {
		case <-ctx.Done():
			return fail("heartbeat", ctx.Err())
		case <-time.After(opts.Poll):
		}
	}

	// Bind to a project, if asked.
	if opts.Bind != nil && opts.ProjectID != "" {
		if err := opts.Bind(opts.ProjectID, res.ScanNode); err != nil {
			return fail("bind", err)
		}
		ok("bind", opts.ProjectID+" ← "+res.ScanNode)
	}
	res.OK = true
	return res, nil
}

// LocalDialable is the address on this machine a forward returns to: a
// wildcard bind dials loopback, a specific address is dialed where it
// actually listens.
func LocalDialable(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("无法解析本机地址 %q", endpoint)
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "", fmt.Errorf("无法解析本机地址 %q 的端口：%w", endpoint, err)
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port), nil
}

func atoiPort(s string) int {
	var n int
	_, _ = fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n
}
