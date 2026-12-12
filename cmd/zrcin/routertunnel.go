package main

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// routerTunnel publishes the control plane's Hub access port on a public
// 4zrouter relay. The node is the active side (it dials the Hub), so the only
// way to reach a Hub behind NAT is a remote port forward: 4zrouter asks the
// relay to listen on the access port and forwards those connections back here.
// Executor join commands then name <relay>:<access port> instead of 127.0.0.1.
type routerTunnel struct {
	bin   string
	args  []string
	relay string
	logf  func(string, ...any)
}

// routerRelayURL normalises the operator's relay address into a gost chain node
// URL and reports the host executors should dial. Remote port forwarding rides
// SOCKS5 BIND, so the relay itself must be a socks5 listener
// (4zrouter -L 'socks5://[user:pass@]:port'); an http relay has no BIND and
// would silently forward to its own loopback instead. gost authenticates a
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
		return "", "", fmt.Errorf("4zrouter 中继必须是 socks5 代理（%s），远程端口转发依赖 SOCKS5 BIND；中继端用 -L 'socks5://…' 启动", u.Scheme)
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
// supervises the process. It returns the host:port executors should dial for
// the Hub's access port (the relay's public address and the same port). A
// missing binary is a startup error: the operator asked for a tunnel, and
// without it every remote executor deploy is guaranteed to fail.
func startRouterTunnel(ctx context.Context, bin, relay, auth, localEndpoint string, logf func(string, ...any)) (joinHost string, err error) {
	chain, relayHost, err := routerRelayURL(relay, auth)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(bin) == "" {
		return "", fmt.Errorf("配置了 -router-relay 但找不到 4zrouter：用 -router-bin 指定，或放到 zrcin 同目录 / PATH")
	}
	u, err := url.Parse(localEndpoint)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("无法解析本机 Hub 地址 %q：%w", localEndpoint, err)
	}
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "", fmt.Errorf("无法解析本机 Hub 端口 %q：%w", u.Host, err)
	}
	localAddr := net.JoinHostPort("127.0.0.1", port)
	args := append(routerForwardArgs(localAddr, port), "-F", chain)

	t := &routerTunnel{bin: bin, args: args, relay: relayHost, logf: logf}
	go t.supervise(ctx)
	return net.JoinHostPort(relayHost, port), nil
}

// supervise keeps the tunnel up for the life of the process. A relay restart or
// a network drop ends the client; reconnecting is what makes the published
// port usable after one blip.
func (t *routerTunnel) supervise(ctx context.Context) {
	const backoff = 5 * time.Second
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, t.bin, t.args...)
		cmd.Stdout = tunnelLogWriter{t.logf}
		cmd.Stderr = tunnelLogWriter{t.logf}
		if err := cmd.Start(); err != nil {
			t.logf("4zrouter 中继：启动失败（%v），%s 后重试", err, backoff)
		} else {
			t.logf("4zrouter 中继：已连接到 %s，Hub 接入端口经中继发布（%s）", t.relay, strings.Join(t.args, " "))
			err := cmd.Wait()
			if ctx.Err() != nil {
				return
			}
			t.logf("4zrouter 中继：连接退出（%v），%s 后重连", err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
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
