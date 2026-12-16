package api

import (
	"crypto/rand"
	"encoding/hex"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"net/http"
	"net/url"
)

// Only the operator explicitly opening setup receives the Hub shell credential.
// It never rides the general node list or a session's capability surface.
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
	// 4z: the 4zrouter relay replaces loopback; rewrite + note live in router_join.go
	note, err := rewriteJoinHost(u) // 4z
	if err != nil {                 // 4z
		writeErr(w, 500, err.Error()) // 4z
		return                        // 4z
	}
	u.User = url.User(token)
	var nodeID [16]byte
	if _, err := rand.Read(nodeID[:]); err != nil {
		writeErr(w, 500, "无法生成节点标识")
		return
	}
	// 4z: api_url is the console as a node on another machine reaches it — the
	// relay's address when one is published, otherwise this instance's own
	// API base. Remote sessions call the participant face there.
	apiURL := PublishedAPIBase() // 4z
	if apiURL == "" {
		apiURL = s.APIBase
	}
	w.Header().Set("Cache-Control", "no-store")
	// 4z: api_url rides with the relay addresses.
	writeJSON(w, 200, map[string]any{"server_url": u.String(), "api_url": apiURL, "args": []string{"agent", "--transport", "web", "--server-url", u.String(), "--node-id", hex.EncodeToString(nodeID[:]), "--node-name", "worker", "--observe", "http", "--timeout", "0"}, "workspace": s.CaseRoot, "note": note}) // 4z: note text lives with the relay rewrite (router_join.go)
}
