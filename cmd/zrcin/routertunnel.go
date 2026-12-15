// 4z product code (no upstream counterpart): the Hub access port and the
// console published through a relay, so a node on another machine reaches
// this instance behind NAT. Flags and the startup call are hooked from
// main.go; the supervision of the engine and the probing of the published
// ports live in 4zpier (pier/tunnel).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/c1ayooo/4zpier/pier/tunnel"
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/executor"
)

// routerOptions is what the -router-* flags said.
type routerOptions struct {
	relay, auth, port, consolePort, publishAddr, joinHost, bin string
}

// configured says whether a relay was asked for.
func (o routerOptions) configured() bool { return strings.TrimSpace(o.relay) != "" }

// routerPublication is what the relay publishes for this instance: the Hub
// and the console, each on a port of the relay.
type routerPublication struct {
	spec tunnel.Spec
	// hubHost is relay host : port, what a node's scan dials.
	hubHost string
	// apiBase is http://relay host : port, the console as a remote node's
	// sessions reach it.
	apiBase string
}

// routerRelay parses the relay address. Remote port forwarding rides SOCKS5
// BIND, so the relay must be a socks5 listener started with bind enabled
// (4zpier relay, or 4zrouter -L 'socks5://[user:pass@]:port?bind=true'); an
// http relay has no BIND and would silently forward to its own loopback.
func routerRelay(addr, auth string) (tunnel.Relay, error) {
	relay, err := tunnel.ParseRelay(addr, auth)
	if err != nil {
		return tunnel.Relay{}, fmt.Errorf("4zrouter 中继：%w", err)
	}
	return relay, nil
}

// routerPublishPort is the port the relay publishes on for one service: the
// one the operator named, otherwise the service's own. The relay may only
// have some ports reachable — a security group that lets a few through, a
// number already taken on that machine — and the tunnel cannot work on any
// other, so the choice is theirs; an unusable value is refused before
// anything starts.
func routerPublishPort(flag string, configured, own string) (int, error) {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return portNumber(own)
	}
	n, err := portNumber(configured)
	if err != nil {
		return 0, fmt.Errorf("%s 无效 %q（需要 1-65535 的端口号，留空则用本机端口）", flag, configured)
	}
	return n, nil
}

func portNumber(s string) (int, error) {
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("端口 %q 无效", s)
	}
	return n, nil
}

// localDialable is the address on this machine a forward returns to, taken
// from a listener's endpoint. A wildcard bind has no address to dial, so that
// one dials loopback; a service bound to one of this machine's addresses is
// dialed there, where it actually listens.
func localDialable(endpoint string) (string, error) {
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

// routerPublicationFor works out what to publish. The published ports default
// to the services' own; publishAddr is the address the relay binds them to
// (empty is every address, a loopback address keeps them off the public
// Internet); joinHost is the host nodes dial, defaulting to the relay's.
func routerPublicationFor(o routerOptions, hubEndpoint, consoleEndpoint string) (routerPublication, error) {
	var pub routerPublication
	relay, err := routerRelay(o.relay, o.auth)
	if err != nil {
		return pub, err
	}
	hubLocal, err := localDialable(hubEndpoint)
	if err != nil {
		return pub, fmt.Errorf("本机 Hub：%w", err)
	}
	consoleLocal, err := localDialable(consoleEndpoint)
	if err != nil {
		return pub, fmt.Errorf("本机控制台：%w", err)
	}
	_, hubPort, _ := net.SplitHostPort(hubLocal)
	_, consolePort, _ := net.SplitHostPort(consoleLocal)
	hubPublish, err := routerPublishPort("-router-port", o.port, hubPort)
	if err != nil {
		return pub, err
	}
	consolePublish, err := routerPublishPort("-router-console-port", o.consolePort, consolePort)
	if err != nil {
		return pub, err
	}
	if hubPublish == consolePublish {
		return pub, fmt.Errorf("Hub 与控制台不能发布在同一个端口 %d 上：用 -router-port 或 -router-console-port 错开", hubPublish)
	}
	bind := strings.TrimSpace(o.publishAddr)
	if bind != "" && net.ParseIP(bind) == nil {
		return pub, fmt.Errorf("-router-publish-addr %q 无效：需要是一个 IP 地址", bind)
	}
	joinHost := strings.TrimSpace(o.joinHost)
	if joinHost == "" {
		joinHost = relay.Host()
	}
	pub.spec = tunnel.Spec{Relay: relay, Bin: strings.TrimSpace(o.bin), Forwards: []tunnel.Forward{
		{PublishPort: hubPublish, Local: hubLocal, Bind: bind},
		{PublishPort: consolePublish, Local: consoleLocal, Bind: bind},
	}}
	// The same validation the engine's arguments go through, before anything
	// is started.
	if _, err := tunnel.Args(pub.spec); err != nil {
		return pub, fmt.Errorf("4zrouter 中继：%w", err)
	}
	pub.hubHost = net.JoinHostPort(joinHost, fmt.Sprint(hubPublish))
	pub.apiBase = "http://" + net.JoinHostPort(joinHost, fmt.Sprint(consolePublish))
	return pub, nil
}

// startRouterTunnel publishes the Hub and the console on the relay and
// returns what nodes dial. A missing engine or an unusable port is a startup
// error: the operator asked for a tunnel, and without it every remote node
// deploy is guaranteed to fail.
func startRouterTunnel(ctx context.Context, o routerOptions, bin, hubEndpoint, consoleEndpoint string, logf func(string, ...any)) (routerPublication, error) {
	pub, err := routerPublicationFor(o, hubEndpoint, consoleEndpoint)
	if err != nil {
		return pub, err
	}
	pub.spec.Bin = strings.TrimSpace(bin)
	if _, err := tunnel.Publish(ctx, pub.spec, logf); err != nil {
		return pub, fmt.Errorf("4zrouter 中继：%w", err)
	}
	return pub, nil
}

// startRouterTunnelForInstance is the startup hook main calls when
// -router-relay is set: resolve the engine, publish both services and hand
// the addresses to the api package (router_join.go). Any failure is fatal.
func startRouterTunnelForInstance(ctx context.Context, opts *routerOptions, hubEndpoint, consoleEndpoint, apiBase string) {
	o := *opts
	if strings.TrimSpace(o.bin) == "" {
		o.bin = executor.ResolveBin(tunnel.EngineName)
	}
	pub, err := startRouterTunnel(ctx, o, o.bin, hubEndpoint, consoleEndpoint, log.Printf)
	if err != nil {
		log.Fatalf("4zrouter 中继: %v", err)
	}
	api.SetRouterJoinHost(pub.hubHost, pub.apiBase)
	log.Printf("执行器接入地址 %s，控制台接入地址 %s（4zrouter 中继 %s）", pub.hubHost, pub.apiBase, o.relay)
	if w := routerAPIBaseWarning(apiBase, pub); w != "" {
		log.Print(w)
	}
}

// routerAPIBaseWarning says, when the console is published but sessions
// still carry a loopback API base, that a remote node's model cannot reach
// the console and which address to name instead. Empty when there is nothing
// to warn about.
func routerAPIBaseWarning(apiBase string, pub routerPublication) string {
	u, err := url.Parse(apiBase)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	return fmt.Sprintf("控制台已发布到 %s，但会话用的控制面地址仍是 %s：远端节点的执行者访问不到控制台，请用 --agent-api-base 指定节点可达的地址（例如 %s）",
		pub.apiBase, apiBase, pub.apiBase)
}

// routerFlags registers the -router-* flags on fs and returns the options
// they fill. Called from main's flag setup — the one visible kernel hook
// line — so the definitions stay in product code. It returns a pointer:
// flag.Parse writes through the registered pointers after this call has
// returned, so a value copy would never see what was parsed.
func routerFlags(fs *flag.FlagSet) *routerOptions {
	o := &routerOptions{}
	fs.StringVar(&o.relay, "router-relay", os.Getenv("ZRCIN_ROUTER_RELAY"),
		"4zrouter 中继地址 host:port（或 socks5://[user:pass@]host:port）；Hub 与控制台经它反向发布到中继，留空时 join 命令只给本机接入地址")
	fs.StringVar(&o.auth, "router-auth", os.Getenv("ZRCIN_ROUTER_AUTH"),
		"4zrouter 中继凭据 user:password（可选，按 URL userinfo 认证）")
	fs.StringVar(&o.port, "router-port", os.Getenv("ZRCIN_ROUTER_PORT"),
		"Hub 发布到中继上的端口（1-65535）；留空时用 Hub 自己的端口号")
	fs.StringVar(&o.consolePort, "router-console-port", os.Getenv("ZRCIN_ROUTER_CONSOLE_PORT"),
		"控制台发布到中继上的端口（1-65535）；留空时用控制台自己的端口号")
	fs.StringVar(&o.publishAddr, "router-publish-addr", os.Getenv("ZRCIN_ROUTER_PUBLISH_ADDR"),
		"发布端口在中继上绑定的地址；留空绑所有地址，填中继的回环地址则只有中继本机的节点可达")
	fs.StringVar(&o.joinHost, "router-join-host", os.Getenv("ZRCIN_ROUTER_JOIN_HOST"),
		"节点拨的中继主机；留空用 -router-relay 里的主机")
	fs.StringVar(&o.bin, "router-bin", os.Getenv("ZRCIN_ROUTER_BIN"),
		"隧道引擎可执行文件（4zrouter，默认 zrcin 同目录及 PATH）；配置 -router-relay 时必需")
	return o
}
