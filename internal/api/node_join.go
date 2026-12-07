package api

import (
	"crypto/rand"
	"encoding/hex"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"net/http"
	"net/url"
	"strings"
)

// Only the operator explicitly opening setup receives the Hub shell credential.
// It never rides the general node list or a session's capability surface.
//
// shared=false answers for a node that will be declared without a shared case
// directory: the start command carries --evidence, because without a shared
// filesystem nothing the executor writes would reach the control plane — the
// flag is what ships changed case files back as evidence sidecars. The inputs
// themselves travel per turn (CaseSeed), so no mount is needed.
func (s *Server) nodeJoin(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, 404, "not found")
		return
	}
	provider, ok := s.Exec.(executor.TerminalNode)
	if !ok {
		writeErr(w, 409, "没有 Hub")
		return
	}
	base, token, _, ok := provider.TerminalEndpoint(s.localNode())
	if !ok {
		writeErr(w, 409, "没有本机 Hub")
		return
	}
	u, err := url.Parse(base)
	if err != nil {
		writeErr(w, 500, "Hub 地址无效")
		return
	}
	u.User = url.User(token)
	var nodeID [16]byte
	if _, err := rand.Read(nodeID[:]); err != nil {
		writeErr(w, 500, "无法生成节点标识")
		return
	}
	// IOA 跟随 Hub 内嵌服务端：与 server-url 同源推出，CLI 压过机器级配置
	// 里的 ioa.client.url；跨机器改主机时两处地址一起改。
	ioa := *u
	ioa.Path = strings.TrimRight(ioa.Path, "/") + "/ioa"
	args := []string{"agent", "--transport", "web", "--server-url", u.String(), "--ioa-url", ioa.String(), "--node-id", hex.EncodeToString(nodeID[:]), "--node-name", "worker", "--observe", "http", "--timeout", "0"}
	note := "在共享数据目录启动 scan；跨机器时将 server-url 与 ioa-url 的主机一起改成 Hub 可达地址，保留凭据和 node-id 供重连复用。Hub 需监听该地址；节点须共享项目文件，--agent-api-base 指定的控制面 API 也必须可达。"
	if r.URL.Query().Get("shared") == "false" {
		args = append(args, "--evidence")
		note = "在不共享目录启动 scan：--evidence 让节点把案例目录里的改动回传控制面；开局输入随每轮回合自动播种，无需挂载共享目录，node-id 须为十六进制。跨机器时将 server-url 与 ioa-url 的主机一起改成 Hub 可达地址，保留凭据和 node-id 供重连复用，--agent-api-base 指定的控制面 API 也必须可达。"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"server_url": u.String(), "args": args, "workspace": s.CaseRoot, "note": note})
}
