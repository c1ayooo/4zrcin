package pierdeploy

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zpier/pier/deploy"
	"github.com/c1ayooo/4zpier/pier/tunnel"
	"github.com/c1ayooo/4zrcin/internal/nodesync"
)

func TestJoinFileNamesPublishedEndpoints(t *testing.T) {
	j, err := JoinFile("http://127.0.0.1:18766", "hub-token", "http://127.0.0.1:18095",
		"relay.example:28095", "http://relay.example:28096", "n1", "lab", "node-token", "/data/projects/p1/cases", "/opt/rules")
	if err != nil {
		t.Fatal(err)
	}
	if j.ServerURL != "http://hub-token@relay.example:28095" {
		t.Fatalf("server_url = %q", j.ServerURL)
	}
	if j.APIURL != "http://relay.example:28096" || j.Workspace != "/data/projects/p1/cases" || j.RulesDir != "/opt/rules" {
		t.Fatalf("join = %+v", j)
	}
	// No relay: the control plane's own endpoints are named as given.
	j, err = JoinFile("http://127.0.0.1:18766", "tok", "http://127.0.0.1:18095", "", "", "n1", "lab", "t", "/w", "/r")
	if err != nil || j.ServerURL != "http://tok@127.0.0.1:18766" || j.APIURL != "http://127.0.0.1:18095" {
		t.Fatalf("no-relay join = %+v %v", j, err)
	}
	if _, _, err := JoinURLs("http://127.0.0.1:18766", "tok", "http://127.0.0.1:18095", "not-a-hostport", "http://x:1"); err == nil {
		t.Fatal("invalid published host should be refused")
	}
}

type fakeDeployer struct {
	t         *testing.T
	mu        sync.Mutex
	svcs      []deploy.Service
	joins     map[string]nodesync.JoinFile
	probeErr  error
	deployErr error
	onDeploy  func(svc deploy.Service, dir string)
}

func (f *fakeDeployer) Probe(ctx context.Context, h deploy.Host) (deploy.HostInfo, error) {
	if f.probeErr != nil {
		return deploy.HostInfo{}, f.probeErr
	}
	return deploy.HostInfo{OS: "linux", Arch: "x86_64", Systemd: true, Trusted: "new", Fingerprint: "aa:bb"}, nil
}

func (f *fakeDeployer) Deploy(ctx context.Context, h deploy.Host, svc deploy.Service) (deploy.Status, error) {
	if f.deployErr != nil {
		return deploy.Status{Name: svc.Name, Dir: svc.Dir, Error: f.deployErr.Error()}, f.deployErr
	}
	f.mu.Lock()
	f.svcs = append(f.svcs, svc)
	var join nodesync.JoinFile
	for _, file := range svc.Files {
		if file.Remote == "join.json" {
			data, err := os.ReadFile(file.Local)
			if err != nil {
				f.t.Fatalf("join.json is gone when the service is deployed: %v", err)
			}
			if err := json.Unmarshal(data, &join); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	if f.joins == nil {
		f.joins = map[string]nodesync.JoinFile{}
	}
	f.joins[svc.Name] = join
	f.mu.Unlock()
	if f.onDeploy != nil {
		f.onDeploy(svc, svc.Dir)
	}
	return deploy.Status{Name: svc.Name, Dir: svc.Dir, Mode: "systemd", Running: true, PID: 4321, OS: "linux", Arch: "x86_64"}, nil
}

type fakeTunnel struct {
	spec   tunnel.Spec
	closed bool
}

func (f *fakeTunnel) Host(i int) string              { return f.spec.Relay.Host() }
func (f *fakeTunnel) Status() []tunnel.ForwardStatus { return nil }
func (f *fakeTunnel) Close()                         { f.closed = true }

func testBins(t *testing.T) (zrcin, scan, router string) {
	dir := t.TempDir()
	for _, name := range []string{"zrcin", "cyber-scan", "4zrouter"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		switch name {
		case "zrcin":
			zrcin = p
		case "cyber-scan":
			scan = p
		case "4zrouter":
			router = p
		}
	}
	return
}

// 复现：一键部署按顺序完成探测主机、起中继、发布端口、签发节点、装服务、等心跳、
// 绑定项目；节点包里的接入文件带着中继上的两个地址和工作目录，规则库不随包上传。
func TestDeployOrchestratesRelayTunnelNodeAndBinding(t *testing.T) {
	zrcin, scan, router := testBins(t)
	reg, _ := nodesync.OpenRegistry("")
	fd := &fakeDeployer{t: t}
	fd.onDeploy = func(svc deploy.Service, dir string) {
		if !strings.HasPrefix(svc.Name, "zrcin-node-") {
			return
		}
		fd.mu.Lock()
		join := fd.joins[svc.Name]
		fd.mu.Unlock()
		go func() {
			time.Sleep(20 * time.Millisecond)
			_ = reg.Update(join.NodeID, func(n *nodesync.Node) *nodesync.Node {
				n.LastSeen = time.Now()
				n.ScanRunning = true
				n.Version = "dev"
				n.OS, n.Arch = "linux", "amd64"
				return n
			})
		}()
	}
	var tun *fakeTunnel
	var boundProject, boundNode string
	res, err := Deploy(context.Background(), Options{
		Host: deploy.Host{Addr: "203.0.113.5:22", User: "root", Password: "secret"},
		Name: "lab", ProjectID: "p1", Workspace: "/data/projects/p1/cases",
		Relay:       RelayPlan{Mode: "deploy", ListenPort: 18443, PublishAddr: "127.0.0.1", JoinHost: "127.0.0.1", HubPort: 28095, ConsolePort: 28096},
		HubEndpoint: "http://127.0.0.1:18766", HubToken: "hub-tok", ConsoleEndpoint: "http://127.0.0.1:18095", ConsoleBase: "http://127.0.0.1:28096", DataDir: "/data",
		ZrcinBin: zrcin, ScanBin: scan, RouterBin: router, ServiceDirBase: "/opt/4zpier",
		Registry: reg, Deployer: fd, Wait: 3 * time.Second, Poll: 10 * time.Millisecond,
		Tunnel: func(ctx context.Context, spec tunnel.Spec, rec RelayRecord, logf func(string, ...any)) (Tunneler, error) {
			tun = &fakeTunnel{spec: spec}
			return tun, nil
		},
		Bind: func(projectID, scanNodeID string) error { boundProject, boundNode = projectID, scanNodeID; return nil },
	})
	if err != nil || !res.OK {
		t.Fatalf("deploy failed: %v steps=%+v", err, res.Steps)
	}
	var names []string
	for _, s := range res.Steps {
		if !s.OK {
			t.Fatalf("step %s failed: %+v", s.Name, s)
		}
		names = append(names, s.Name)
	}
	want := []string{"probe", "relay", "tunnel", "node-record", "service", "heartbeat", "bind"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("steps = %v, want %v", names, want)
	}
	if tun == nil || len(tun.spec.Forwards) != 2 {
		t.Fatalf("tunnel spec = %+v", tun)
	}
	if tun.spec.Relay.Host() != "203.0.113.5" {
		t.Fatalf("relay host = %q", tun.spec.Relay.Host())
	}
	if tun.spec.Forwards[0].PublishPort != 28095 || tun.spec.Forwards[0].Bind != "127.0.0.1" || tun.spec.Forwards[1].PublishPort != 28096 {
		t.Fatalf("forwards = %+v", tun.spec.Forwards)
	}
	// The published console port forwards to the console's local listener,
	// never to the published address sessions are told to use (that would be
	// a loop through the relay back into itself).
	if tun.spec.Forwards[1].Local != "127.0.0.1:18095" {
		t.Fatalf("console forward local = %q, want the local listener", tun.spec.Forwards[1].Local)
	}
	if res.Relay == nil || res.Relay.Addr != "203.0.113.5:18443" || !strings.HasPrefix(res.Relay.Auth, "pier:") {
		t.Fatalf("relay record = %+v", res.Relay)
	}
	if res.ScanNode != "scan_"+res.NodeID || boundProject != "p1" || boundNode != res.ScanNode {
		t.Fatalf("bound %q %q, node %+v", boundProject, boundNode, res)
	}
	// Two services on the host: relay then node.
	if len(fd.svcs) != 2 || fd.svcs[0].Name != "pier-relay" || !strings.HasPrefix(fd.svcs[1].Name, "zrcin-node-") {
		t.Fatalf("services = %+v", fd.svcs)
	}
	relaySvc := fd.svcs[0]
	cmd := strings.Join(relaySvc.Argv, " ")
	if !strings.Contains(cmd, "socks5://pier:") || !strings.Contains(cmd, "@:18443?bind=true") {
		t.Fatalf("relay argv = %v", relaySvc.Argv)
	}
	nodeSvc := fd.svcs[1]
	files := map[string]deploy.File{}
	for _, f := range nodeSvc.Files {
		files[f.Remote] = f
	}
	if files["zrcin"].Mode != 0o755 || files["cyber-scan"].Mode != 0o755 || files["join.json"].Mode != 0o600 || files["4zrouter"].Mode != 0o755 {
		t.Fatalf("node files = %+v", nodeSvc.Files)
	}
	join := fd.joins[nodeSvc.Name]
	if join.ServerURL != "http://hub-tok@127.0.0.1:28095" || join.APIURL != "http://127.0.0.1:28096" {
		t.Fatalf("join urls = %+v", join)
	}
	if join.Workspace != "/data/projects/p1/cases" || join.RulesDir != nodeSvc.Dir+"/rules" {
		t.Fatalf("join dirs = %+v", join)
	}
	if _, ok := reg.Lookup(join.NodeToken); !ok {
		t.Fatal("the join token is not the record's token")
	}
	// The host password is nowhere in the result.
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("result leaked the host password: %s", raw)
	}
}

// 复现：隧道没有起来时不签节点记录；主机连不上时也不签。失败不偷偷回滚已完成的部分。
func TestADeployThatFailsEarlyLeavesNoNodeRecord(t *testing.T) {
	zrcin, scan, router := testBins(t)
	reg, _ := nodesync.OpenRegistry("")
	fd := &fakeDeployer{t: t}
	_, err := Deploy(context.Background(), Options{
		Host: deploy.Host{Addr: "203.0.113.5:22", User: "root"}, Name: "lab",
		Relay:       RelayPlan{Mode: "deploy", HubPort: 28095, ConsolePort: 28096},
		HubEndpoint: "http://127.0.0.1:18766", HubToken: "t", ConsoleBase: "http://127.0.0.1:18095", DataDir: "/d",
		ZrcinBin: zrcin, ScanBin: scan, RouterBin: router, Registry: reg, Deployer: fd,
		Tunnel: func(ctx context.Context, spec tunnel.Spec, rec RelayRecord, logf func(string, ...any)) (Tunneler, error) {
			return nil, errors.New("中继拒绝 BIND")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "tunnel") {
		t.Fatalf("tunnel failure not reported: %v", err)
	}
	if len(reg.List()) != 0 {
		t.Fatalf("a node record was issued before the tunnel existed: %+v", reg.List())
	}

	fd.probeErr = errors.New("dial tcp: i/o timeout")
	_, err = Deploy(context.Background(), Options{
		Host: deploy.Host{Addr: "203.0.113.5:22", User: "root"}, Name: "lab", Relay: RelayPlan{Mode: "none"},
		HubEndpoint: "http://127.0.0.1:18766", HubToken: "t", ConsoleBase: "http://127.0.0.1:18095", DataDir: "/d",
		ZrcinBin: zrcin, ScanBin: scan, Registry: reg, Deployer: fd,
	})
	if err == nil || !strings.Contains(err.Error(), "probe") {
		t.Fatalf("probe failure not reported: %v", err)
	}
	if len(reg.List()) != 0 {
		t.Fatalf("a node record was issued for an unreachable host: %+v", reg.List())
	}
}

// 复现：心跳等不到时如实报失败并带着最后的心跳信息；已装好的节点记录与返回的
// 服务状态保留，再部署一次会用同一个记录重发令牌收敛。
func TestMissingHeartbeatIsReportedAndRedeployRotatesTheToken(t *testing.T) {
	zrcin, scan, _ := testBins(t)
	reg, _ := nodesync.OpenRegistry("")
	fd := &fakeDeployer{t: t}
	opts := Options{
		Host: deploy.Host{Addr: "203.0.113.5:22", User: "root"}, Name: "lab",
		Relay:       RelayPlan{Mode: "none"},
		HubEndpoint: "http://127.0.0.1:18766", HubToken: "t", ConsoleBase: "http://127.0.0.1:18095", DataDir: "/d",
		ZrcinBin: zrcin, ScanBin: scan, Registry: reg, Deployer: fd,
		Wait: 80 * time.Millisecond, Poll: 10 * time.Millisecond,
	}
	res, err := Deploy(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "heartbeat") {
		t.Fatalf("missing heartbeat not reported: %v", err)
	}
	if res.NodeID == "" || len(reg.List()) != 1 || res.Service == nil {
		t.Fatalf("deployed node state was lost: %+v", res)
	}
	first := reg.List()[0]
	firstToken := lastJoinToken(t, fd)
	if _, ok := reg.Lookup(firstToken); !ok {
		t.Fatal("first token does not open the record")
	}
	if len(fd.svcs) != 1 {
		t.Fatalf("mode none deployed more than the node service: %+v", fd.svcs)
	}
	// Redeploy the same record: a new token is issued and the old one stops working.
	newID := first.ID
	deployed := false
	mu := sync.Mutex{}
	fd.onDeploy = func(svc deploy.Service, dir string) {
		mu.Lock()
		if !deployed {
			deployed = true
			mu.Unlock()
			go func() {
				time.Sleep(20 * time.Millisecond)
				_ = reg.Update(newID, func(n *nodesync.Node) *nodesync.Node {
					n.LastSeen = time.Now()
					n.ScanRunning = true
					n.Version = "dev"
					return n
				})
			}()
			return
		}
		mu.Unlock()
	}
	opts.ReuseNodeID = newID
	res2, err := Deploy(context.Background(), opts)
	if err != nil || !res2.OK || res2.NodeID != newID {
		t.Fatalf("redeploy failed: %v %+v", err, res2)
	}
	secondToken := lastJoinToken(t, fd)
	if secondToken == firstToken {
		t.Fatal("redeploy reused the old token")
	}
	if _, ok := reg.Lookup(firstToken); ok {
		t.Fatal("the old token still opens the node face")
	}
	if _, ok := reg.Lookup(secondToken); !ok {
		t.Fatal("the new token does not open the node face")
	}
}

func lastJoinToken(t *testing.T, fd *fakeDeployer) string {
	t.Helper()
	fd.mu.Lock()
	defer fd.mu.Unlock()
	var last nodesync.JoinFile
	for _, j := range fd.joins {
		last = j
	}
	if last.NodeToken == "" {
		t.Fatal("no join file was deployed")
	}
	return last.NodeToken
}

// The deployment record persists and never holds the host password; a
// corrupt record is refused, not treated as empty.
func TestDeploymentStorePersistsWithoutCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pier-deploy.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Relay != nil || len(s.Snapshot().Nodes) != 0 {
		t.Fatal("missing record should be empty")
	}
	if err := s.PutRelay(RelayRecord{Addr: "203.0.113.5:18443", Auth: "pier:pw", HubPort: 28095, ConsolePort: 28096, JoinHost: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutNode(NodeRecord{ID: "n1", Name: "lab", Host: "203.0.113.5", Service: "zrcin-node-n1", Dir: "/opt/4zpier/node-n1", Project: "p1"}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("record file mode = %v", info.Mode())
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	st := again.Snapshot()
	if st.Relay == nil || st.Relay.HubPort != 28095 || st.Relay.JoinHost != "127.0.0.1" || st.Nodes["n1"].Project != "p1" {
		t.Fatalf("reloaded = %+v", st)
	}
	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Fatal("corrupt record should be refused")
	}
}

// Compile-time check that the real tunnel type satisfies Tunneler.
var _ Tunneler = (*tunnel.Tunnel)(nil)

var _ = net.JoinHostPort
