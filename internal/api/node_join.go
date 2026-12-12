package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"net/http"
	"net/url"
	"strings"
)

var (
	errNoHub         = errors.New("没有 Hub")
	errNoLocalHub    = errors.New("没有本机 Hub")
	errInvalidHubURL = errors.New("Hub 地址无效")
	errNoNodeID      = errors.New("无法生成节点标识")
)

// JoinShellCommand renders the scan node's Hub-join as one shell line, used by
// the executor deploy path. The binary is the scan executable the operator's
// Hub ships; the args come from the same joinCommand the console shows. When
// the instance publishes its access port through 4zrouter, the address is
// rewritten to that relay endpoint: a remote target cannot dial 127.0.0.1.
func (s *Server) JoinShellCommand(nodeID string) (string, error) {
	join, err := s.joinCommand(nodeID, false, s.ExecutorJoinHost)
	if err != nil {
		return "", err
	}
	return "cyber-scan " + strings.Join(join.args, " "), nil
}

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
	// Shared case directory is the default: only an explicit shared=false asks
	// for the separate-case command that carries --evidence.
	join, err := s.joinCommand("", r.URL.Query().Get("shared") != "false", "")
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"server_url": join.serverURL, "args": join.args, "workspace": s.CaseRoot, "note": join.note})
}

// joinCommand builds the scan node's Hub-join command. nodeID is honoured when
// given (the executor page pins one per executor so reconnect reuses it); empty
// generates a random one. Shared with the executor deploy path so the command a
// node runs is exactly the one the operator would copy by hand.
type joinResult struct {
	serverURL string
	args      []string
	note      string
}

func (s *Server) joinCommand(nodeID string, shared bool, hostOverride string) (joinResult, error) {
	provider, ok := s.Exec.(executor.TerminalNode)
	if !ok {
		return joinResult{}, errNoHub
	}
	base, token, _, ok := provider.TerminalEndpoint(s.localNode())
	if !ok {
		return joinResult{}, errNoLocalHub
	}
	u, err := url.Parse(base)
	if err != nil {
		return joinResult{}, errInvalidHubURL
	}
	if h := strings.TrimSpace(hostOverride); h != "" {
		u.Host = h
	}
	u.User = url.User(token)
	if nodeID == "" {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return joinResult{}, errNoNodeID
		}
		nodeID = hex.EncodeToString(raw[:])
	}
	// IOA 跟随 Hub 内嵌服务端：与 server-url 同源推出，CLI 压过机器级配置
	// 里的 ioa.client.url；跨机器改主机时两处地址一起改。
	ioa := *u
	ioa.Path = strings.TrimRight(ioa.Path, "/") + "/ioa"
	args := []string{"agent", "--transport", "web", "--server-url", u.String(), "--ioa-url", ioa.String(), "--node-id", nodeID, "--node-name", "worker", "--observe", "http", "--timeout", "0"}
	note := "在共享数据目录启动 scan；跨机器时将 server-url 与 ioa-url 的主机一起改成 Hub 可达地址，保留凭据和 node-id 供重连复用。Hub 需监听该地址；节点须共享项目文件，--agent-api-base 指定的控制面 API 也必须可达。"
	if !shared {
		args = append(args, "--evidence")
		note = "在不共享目录启动 scan：--evidence 让节点把案例目录里的改动回传控制面；开局输入随每轮回合自动播种，无需挂载共享目录，node-id 须为十六进制。跨机器时将 server-url 与 ioa-url 的主机一起改成 Hub 可达地址，保留凭据和 node-id 供重连复用，--agent-api-base 指定的控制面 API 也必须可达。"
	}
	return joinResult{serverURL: u.String(), args: args, note: note}, nil
}
