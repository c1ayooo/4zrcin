// 4z product code (no upstream counterpart): the Hub access port published
// through a 4zrouter relay. The tunnel itself lives in cmd/zrcin/routertunnel.go
// and is a property of the whole process, so the published join host is
// process-wide state here instead of a Server field: main sets it once at
// startup, and every join command handed out afterwards names the relay.
package api

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
)

// publishedJoinHost holds the relay host:port executors should dial. nil means
// no relay is configured and join URLs are handed out unchanged.
var publishedJoinHost atomic.Pointer[string]

// SetRouterJoinHost records the relay host:port join commands should name;
// an empty string clears it. Called once from main right after the tunnel
// starts — a failed tunnel is fatal there, so a stale or half-open relay is
// never published.
func SetRouterJoinHost(host string) {
	h := strings.TrimSpace(host)
	if h == "" {
		publishedJoinHost.Store(nil)
		return
	}
	publishedJoinHost.Store(&h)
}

// joinNoteWithoutRelay is the operator note while the access port is not
// published: the Hub address is this machine's, so a remote node only works
// after the operator replaces the host by hand.
const joinNoteWithoutRelay = "在共享数据目录启动 scan；跨机器时将 server-url 主机改成 Hub 可达地址，保留凭据和 node-id 供重连复用。Hub 需监听该地址；节点须共享项目文件，--agent-api-base 指定的控制面 API 也必须可达。"

// rewriteJoinHost replaces u.Host with the published relay endpoint when one
// is set, and returns the operator note matching what was published — with a
// relay the address is already reachable, so the note must not tell the
// operator to replace it. The stored value is validated here, at the only
// place it is consumed: an invalid value fails the join request instead of
// producing a URL no remote node can reach (or silently falling back to the
// loopback address the relay was meant to replace).
func rewriteJoinHost(u *url.URL) (string, error) {
	published := publishedJoinHost.Load()
	if published == nil {
		return joinNoteWithoutRelay, nil
	}
	if _, _, err := net.SplitHostPort(*published); err != nil {
		return "", fmt.Errorf("4zrouter 中继接入地址无效 %q：%w", *published, err)
	}
	u.Host = *published
	return "在共享数据目录启动 scan；server-url 已是 4zrouter 中继发布的 Hub 接入地址（中继把连接转回 Hub），按原样使用即可，保留凭据和 node-id 供重连复用；节点须共享项目文件，--agent-api-base 指定的控制面 API 也必须可达。中继须以 -L 'socks5://…?bind=true' 启动，否则接入端口不会被发布。", nil
}
