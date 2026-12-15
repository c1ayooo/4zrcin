// 4z product code (no upstream counterpart): the Hub access port and the
// console published through a 4zrouter relay. The tunnel itself lives in
// cmd/zrcin/routertunnel.go and is a property of the whole process, so the
// published addresses are process-wide state here instead of Server fields:
// main sets them once at startup, and every join command handed out
// afterwards names the relay.
package api

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
)

// publishedJoin holds the addresses nodes dial: the Hub's host:port on the
// relay, and the console's base URL on the relay. nil means no relay is
// configured and join URLs are handed out unchanged.
type publishedJoin struct {
	hub, apiBase string
}

var published atomic.Pointer[publishedJoin]

// SetRouterJoinHost records the addresses join commands should name; an
// empty host clears them. Called once from main right after the tunnel
// starts — a failed tunnel is fatal there, so a stale or half-open relay is
// never published.
func SetRouterJoinHost(hub, apiBase string) {
	hub, apiBase = strings.TrimSpace(hub), strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if hub == "" {
		published.Store(nil)
		return
	}
	published.Store(&publishedJoin{hub: hub, apiBase: apiBase})
}

// PublishedAPIBase is the console's base URL as a remote node reaches it, or
// "" when no relay is configured.
func PublishedAPIBase() string {
	if p := published.Load(); p != nil {
		return p.apiBase
	}
	return ""
}

// joinNoteWithoutRelay is the operator note while nothing is published: the
// Hub's address is this machine's, so a remote node only works after the
// operator replaces the host by hand.
const joinNoteWithoutRelay = "在共享数据目录启动 scan；跨机器时将 server-url 主机改成 Hub 可达地址，保留凭据和 node-id 供重连复用。Hub 需监听该地址；节点须共享项目文件，--agent-api-base 指定的控制面 API 也必须可达。"

// joinNoteThroughRelay names both published addresses and what the relay has
// to be started with.
const joinNoteThroughRelay = "server-url 是 4zrouter 中继发布的 Hub 接入地址，api_url 是中继发布的控制台地址；按原样使用，保留凭据和 node-id 供重连复用。节点须共享项目文件，或作为已部署节点由 zrcin node 同步文件。中继须以 -L 'socks5://…?bind=true' 启动，否则接入端口不会被发布。"

// rewriteJoinHost replaces u.Host with the published relay endpoint when one
// is set, and returns the operator note matching what was published — with a
// relay the address is already reachable, so the note must not tell the
// operator to replace it. The stored value is validated here, at the only
// place it is consumed: an invalid value fails the join request instead of
// producing a URL no remote node can reach (or silently falling back to the
// loopback address the relay was meant to replace).
func rewriteJoinHost(u *url.URL) (string, error) {
	p := published.Load()
	if p == nil {
		return joinNoteWithoutRelay, nil
	}
	if _, _, err := net.SplitHostPort(p.hub); err != nil {
		return "", fmt.Errorf("4zrouter 中继接入地址无效 %q：%w", p.hub, err)
	}
	u.Host = p.hub
	return joinNoteThroughRelay, nil
}
