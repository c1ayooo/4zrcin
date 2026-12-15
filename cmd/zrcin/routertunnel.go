// 4z product code (no upstream counterpart): the Hub access port published
// through a 4zrouter relay. Flags and the startup call are hooked from
// main.go; everything else lives here.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/executor"
)

// routerTunnel publishes the control plane's Hub access port on a public
// 4zrouter relay. The node is the active side (it dials the Hub), so the only
// way to reach a Hub behind NAT is a remote port forward: 4zrouter asks the
// relay to listen on the published port and forwards those connections back
// here. Executor join commands then name <relay>:<published port> instead of
// 127.0.0.1.
type routerTunnel struct {
	bin   string
	args  []string
	relay string
	// local is the Hub address the forward returns to. It is kept for the log
	// line: args carries the relay chain with its credentials, which must not
	// be printed.
	local string
	logf  func(string, ...any)
}

// routerTunnelBackoff separates reconnect attempts. A variable only so the
// supervision test can shorten it instead of sleeping for seconds.
var routerTunnelBackoff = 5 * time.Second

// routerRelayURL normalises the operator's relay address into a gost chain node
// URL and reports the host executors should dial. Remote port forwarding rides
// SOCKS5 BIND, so the relay itself must be a socks5 listener that answers BIND
// (4zrouter -L 'socks5://[user:pass@]:port?bind=true'): an http relay has no
// BIND and would silently forward to its own loopback instead, and since gost
// v3 a socks5 one refuses it unless bind is asked for. gost authenticates a
// chain node with URL userinfo.
func routerRelayURL(addr, auth string) (chain, host string, err error) {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return "", "", fmt.Errorf("缺少 4zrouter 中继地址")
	}
	if !strings.Contains(raw, "://") {
		raw = "socks5://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Scheme == "" || u.Port() == "" {
		return "", "", fmt.Errorf("4zrouter 中继地址无效 %q（需要 host:port）", addr)
	}
	if u.Scheme != "socks5" {
		return "", "", fmt.Errorf("4zrouter 中继必须是 socks5 代理（%s），远程端口转发依赖 SOCKS5 BIND；中继端用 -L 'socks5://…?bind=true' 启动", u.Scheme)
	}
	if auth = strings.TrimSpace(auth); auth != "" {
		user, pass, _ := strings.Cut(auth, ":")
		u.User = url.UserPassword(user, pass)
	}
	return u.String(), u.Hostname(), nil
}

// routerForwardArgs is the remote port forward that exposes localHostPort on
// the relay: the relay listens there and tunnels connections back to this Hub.
func routerForwardArgs(localAddr, port string) []string {
	return []string{"-L", "rtcp://:" + port + "/" + localAddr}
}

// startRouterTunnel resolves 4zrouter, renders the forwarding arguments and
// supervises the process. publishPort is the port the relay listens on for
// executors; empty means the Hub's own. The call returns the host:port
// executors should dial for the Hub's access port (the relay's address and the
// published port). A missing binary or an unusable port is a startup error:
// the operator asked for a tunnel, and without it every remote executor deploy
// is guaranteed to fail.
func startRouterTunnel(ctx context.Context, bin, relay, auth, publishPort, localEndpoint string, logf func(string, ...any)) (joinHost string, err error) {
	chain, relayHost, err := routerRelayURL(relay, auth)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(bin) == "" {
		return "", fmt.Errorf("配置了 -router-relay 但找不到 4zrouter：用 -router-bin 指定，或放到 zrcin 同目录 / PATH")
	}
	// The binary must exist and run before anything is published. A wrong path
	// would otherwise only show up as an endless retry in the log, while every
	// join command already names a relay port nothing is forwarding.
	if _, err := exec.LookPath(bin); err != nil {
		return "", fmt.Errorf("找不到可执行的 4zrouter %q：%w", bin, err)
	}
	u, err := url.Parse(localEndpoint)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("无法解析本机 Hub 地址 %q：%w", localEndpoint, err)
	}
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "", fmt.Errorf("无法解析本机 Hub 端口 %q：%w", u.Host, err)
	}
	publishPort, err = routerPublishPort(publishPort, port)
	if err != nil {
		return "", err
	}
	// The forward returns to the address the Hub listens on. A wildcard bind
	// has no address to dial, so that one dials loopback; a Hub bound to one
	// of this machine's addresses is dialed there, where it actually listens.
	host := u.Hostname()
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	localAddr := net.JoinHostPort(host, port)
	args := append(routerForwardArgs(localAddr, publishPort), "-F", chain)

	t := &routerTunnel{bin: bin, args: args, relay: relayHost, local: localAddr, logf: logf}
	go t.supervise(ctx)
	joinHost = net.JoinHostPort(relayHost, publishPort)
	go watchJoinHost(ctx, joinHost, logf)
	return joinHost, nil
}

// routerPublishPort is the port the relay publishes on: the one the operator
// named with -router-port, otherwise the Hub's own. The relay may only have
// some ports reachable — a security group that lets a few through, a number
// already taken on that machine — and the tunnel cannot work on any other, so
// the choice is theirs; an unusable value is refused before anything starts.
func routerPublishPort(configured, hubPort string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return hubPort, nil
	}
	n, err := strconv.Atoi(configured)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("-router-port 无效 %q（需要 1-65535 的端口号，留空则用 Hub 的端口）", configured)
	}
	return strconv.Itoa(n), nil
}

// startRouterTunnelForInstance is the startup hook main calls when
// -router-relay is set: resolve the binary, start the tunnel and publish the
// join host for the api package (router_join.go). Any failure is fatal: the
// operator asked for a tunnel, and without it every remote executor deploy is
// guaranteed to fail.
func startRouterTunnelForInstance(ctx context.Context, relay, auth, port, bin, localEndpoint string) {
	routerPath := strings.TrimSpace(bin)
	if routerPath == "" {
		routerPath = executor.ResolveBin("4zrouter")
	}
	joinHost, err := startRouterTunnel(ctx, routerPath, relay, auth, port, localEndpoint, log.Printf)
	if err != nil {
		log.Fatalf("4zrouter 中继: %v", err)
	}
	api.SetRouterJoinHost(joinHost)
	log.Printf("执行器接入地址 %s（4zrouter 中继 %s）", joinHost, relay)
}

// routerFlags registers the -router-* flags on fs. Called from main's flag
// setup — the one visible kernel hook line — so the definitions stay in
// product code.
func routerFlags(fs *flag.FlagSet) (relay, auth, port, bin *string) {
	relay = fs.String("router-relay", os.Getenv("ZRCIN_ROUTER_RELAY"),
		"4zrouter 中继地址 host:port（或 scheme://[user:pass@]host:port）；Hub 经它把接入端口反向映射到中继，留空时 join 命令只给本机接入地址")
	auth = fs.String("router-auth", os.Getenv("ZRCIN_ROUTER_AUTH"),
		"4zrouter 中继凭据 user:password（可选，按 URL userinfo 认证）")
	port = fs.String("router-port", os.Getenv("ZRCIN_ROUTER_PORT"),
		"发布到中继上的接入端口（1-65535）；留空时用 Hub 自己的端口号")
	bin = fs.String("router-bin", os.Getenv("ZRCIN_ROUTER_BIN"),
		"4zrouter 可执行文件（默认 zrcin 同目录及 PATH）；配置 -router-relay 时必需")
	return relay, auth, port, bin
}

// supervise keeps the tunnel up for the life of the process. A relay restart or
// a network drop ends the client; reconnecting is what makes the published
// port usable after one blip.
func (t *routerTunnel) supervise(ctx context.Context) {
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, t.bin, t.args...)
		cmd.Stdout = tunnelLogWriter{t.logf}
		cmd.Stderr = tunnelLogWriter{t.logf}
		if err := cmd.Start(); err != nil {
			t.logf("4zrouter 中继：启动失败（%v），%s 后重试", err, routerTunnelBackoff)
		} else {
			// Started is all the supervisor knows here: whether the relay
			// accepted the chain is the client's next line to say.
			t.logf("4zrouter 中继：进程已启动（中继 %s，本机 Hub %s）", t.relay, t.local)
			err := cmd.Wait()
			if ctx.Err() != nil {
				return
			}
			t.logf("4zrouter 中继：连接退出（%v），%s 后重连", err, routerTunnelBackoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(routerTunnelBackoff):
		}
	}
}

// routerProbeEvery is how often the published port is tried, and
// routerProbeGrace is how long an unpublished port goes unmentioned before the
// log says so. Variables so the tests can shorten them.
var (
	routerProbeEvery = time.Second
	routerProbeGrace = 15 * time.Second
)

// watchJoinHost reports the published access port as it comes and goes. A
// running 4zrouter says nothing about the relay: when the relay refuses the
// forward — a socks5 relay started without ?bind=true, wrong credentials, a
// wrong address — the process keeps running and retrying, and the reason is
// written on the relay only. The relay listens on the port exactly when the
// forward was accepted, so whether it takes connections is the fact worth a
// log line: when it is published, when it is lost, and — after a grace period
// without it — that it is not, with what to check.
func watchJoinHost(ctx context.Context, joinHost string, logf func(string, ...any)) {
	// The cadence is read once: it is a variable for the tests, and a later
	// read would race with the test restoring it.
	every, grace := routerProbeEvery, routerProbeGrace
	var (
		published  bool
		graceEnded bool
		started    = time.Now()
		dialer     = net.Dialer{Timeout: 2 * time.Second}
	)
	for ctx.Err() == nil {
		if reach := portReachable(ctx, &dialer, joinHost); reach != published {
			published = reach
			if reach {
				logf("4zrouter 中继：接入端口已发布 %s", joinHost)
			} else {
				logf("4zrouter 中继：接入端口不可达 %s；中继恢复后 4zrouter 会重新发布", joinHost)
			}
		}
		if !published && !graceEnded && time.Since(started) >= grace {
			graceEnded = true
			logf("4zrouter 中继：接入端口尚未发布 %s。中继需用 -L 'socks5://…?bind=true' 启动（gost v3 默认不响应反向发布），或中继地址、凭据有误；4zrouter 会继续重试", joinHost)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// portReachable reports whether something takes a TCP connection at addr.
func portReachable(ctx context.Context, dialer *net.Dialer, addr string) bool {
	c, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// tunnelLogWriter turns 4zrouter's output into instance log lines, one line at
// a time, so the relay's own error text is visible without a second log file.
type tunnelLogWriter struct{ logf func(string, ...any) }

func (w tunnelLogWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			w.logf("4zrouter: %s", line)
		}
	}
	return len(p), nil
}
