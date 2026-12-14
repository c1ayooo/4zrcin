package api

// SSH terminal attached to a node's retained PTY session (4zrcin ticket
// 35-08). The browser WebSocket speaks the same frames as the existing node
// terminal: binary keystrokes in, binary output out, a text resize control.
// The session itself lives on the node; this file keeps the AOP stream open
// across browser detaches, so a refresh reattaches to the same session.
//
// Authentication is the project mux's existing WebSocket auth. The SSH
// credential never crosses this socket: the control plane writes a one-time
// 0600 ticket in the case directory and the node source dials with ops.Dial.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/opsprobe"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/ws"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zops/ops/probe"
)

const (
	opsTerminalBuffer = 64 << 10
	opsTerminalName   = "ops-terminal"
)

// opsTerminal is one live SSH terminal retained across browser detaches. The
// node owns the session; this object owns the AOP stream and the recent output
// used for a reattach snapshot.
type opsTerminal struct {
	server *Server
	key    string
	entry  opsledger.Entry
	nodeID string
	term   *aop.Terminal

	mu          sync.Mutex
	browser     *ws.Conn
	buffer      []byte
	outputBytes int64
	pending     string
	line        []byte
	escape      bool
	finishOnce  sync.Once
}

func (s *Server) opsTerminalWS(w http.ResponseWriter, r *http.Request) {
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	if entry.Connection.Kind() != ops.KindSSH {
		writeErr(w, http.StatusBadRequest, "这条连接不是 SSH 连接")
		return
	}
	nodeID := strings.TrimSpace(r.URL.Query().Get("node"))
	if nodeID == "" {
		nodeID = s.LocalNode
	}
	if nodeID == "" {
		writeErr(w, http.StatusBadRequest, "没有可用的执行节点：请指定 node")
		return
	}
	terminalNode, ok := s.Exec.(executor.TerminalNode)
	if !ok {
		writeErr(w, http.StatusBadRequest, "这个实例没有 AOP 节点，也就没有节点终端")
		return
	}
	base, token, agent, ok := terminalNode.TerminalEndpoint(nodeID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "节点没有 AOP 终端端点："+nodeID)
		return
	}
	cols, rows := terminalSize(r)
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		// A plain HTTP client gets a real status, not a silent 200.
		writeErr(w, http.StatusBadRequest, "不是 WebSocket 连接："+err.Error())
		return
	}
	defer conn.Close()

	key := entry.ID + "@" + nodeID
	if hub := s.lookupOpsTerminal(key); hub != nil {
		s.recordAction("ops_ssh_attach", entry.ID, opsTerminalSummary(entry, nodeID, "attach"))
		hub.attach(conn)
		_ = hub.term.Resize(cols, rows)
		defer hub.detach(conn)
		hub.readLoop(conn)
		return
	}

	ticket, cleanup, err := s.writeOpsTerminalTicket(entry, credential)
	if err != nil {
		_ = conn.WriteMessage(terminalExit(err, true))
		s.recordAction("ops_ssh_open", entry.ID, opsTerminalSummary(entry, nodeID, "failed:ticket"))
		return
	}
	defer cleanup()
	agentID, err := aop.New(base, token).NodeID(r.Context(), agent)
	if err != nil {
		_ = conn.WriteMessage(terminalExit(err, true))
		s.recordAction("ops_ssh_open", entry.ID, opsTerminalSummary(entry, nodeID, "failed:node"))
		return
	}
	term, err := aop.OpenTerminalKindArgs(r.Context(), base, token, agentID, cols, rows, "ssh", opsTerminalName+"-"+entry.ID, true, []string{ticket})
	if err != nil {
		_ = conn.WriteMessage(terminalExit(err, true))
		s.recordAction("ops_ssh_open", entry.ID, opsTerminalSummary(entry, nodeID, "failed:channel"))
		return
	}
	hub := &opsTerminal{server: s, key: key, entry: entry, nodeID: nodeID, term: term}
	if !s.addOpsTerminal(key, hub) {
		_ = term.Close()
		_ = conn.WriteMessage(terminalExit(fmt.Errorf("同一连接已有终端"), true))
		return
	}
	s.recordAction("ops_ssh_open", entry.ID, opsTerminalSummary(entry, nodeID, "open"))
	go hub.run()
	hub.attach(conn)
	defer hub.detach(conn)
	hub.readLoop(conn)
}

func (s *Server) writeOpsTerminalTicket(entry opsledger.Entry, credential ops.Credential) (string, func(), error) {
	return opsprobe.WriteTicket(s.CaseRoot, probe.Task{
		RequestID: store.NewID("opterm"), Op: probe.OpProbe,
		Connection: entry.Connection.Spec(),
		Credential: probe.Credential{
			Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
		},
	})
}

func (s *Server) lookupOpsTerminal(key string) *opsTerminal {
	s.ProductState().opsTermMu.Lock()
	defer s.ProductState().opsTermMu.Unlock()
	return s.ProductState().opsTerms[key]
}

func (s *Server) addOpsTerminal(key string, hub *opsTerminal) bool {
	s.ProductState().opsTermMu.Lock()
	defer s.ProductState().opsTermMu.Unlock()
	if s.ProductState().opsTerms == nil {
		s.ProductState().opsTerms = make(map[string]*opsTerminal)
	}
	if s.ProductState().opsTerms[key] != nil {
		return false
	}
	s.ProductState().opsTerms[key] = hub
	return true
}

func (s *Server) removeOpsTerminal(key string, hub *opsTerminal) {
	s.ProductState().opsTermMu.Lock()
	if s.ProductState().opsTerms[key] == hub {
		delete(s.ProductState().opsTerms, key)
	}
	s.ProductState().opsTermMu.Unlock()
}

func (t *opsTerminal) run() {
	for {
		select {
		case data, ok := <-t.term.Output():
			if !ok {
				t.finish(nil)
				return
			}
			t.mu.Lock()
			t.buffer = append(t.buffer, data...)
			if len(t.buffer) > opsTerminalBuffer {
				t.buffer = t.buffer[len(t.buffer)-opsTerminalBuffer:]
			}
			t.outputBytes += int64(len(data))
			browser := t.browser
			if browser != nil {
				_ = browser.WriteBinary(data)
			}
			t.mu.Unlock()
		case <-t.term.Done():
			t.finish(terminalErr(t.term))
			return
		}
	}
}

func (t *opsTerminal) finish(reason error) {
	t.finishOnce.Do(func() {
		status := "closed"
		if reason != nil {
			status = "failed:" + probe.Clip(reason.Error(), 80)
		}
		t.mu.Lock()
		t.recordPendingLocked()
		t.server.recordAction("ops_ssh_close", t.entry.ID, opsTerminalSummary(t.entry, t.nodeID, status))
		if t.browser != nil {
			_ = t.browser.WriteMessage(terminalExit(reason, false))
			_ = t.browser.Close()
			t.browser = nil
		}
		t.mu.Unlock()
		t.server.removeOpsTerminal(t.key, t)
	})
}

func (t *opsTerminal) attach(conn *ws.Conn) {
	t.mu.Lock()
	old := t.browser
	t.browser = conn
	if len(t.buffer) > 0 {
		_ = conn.WriteBinary(t.buffer)
	}
	t.mu.Unlock()
	if old != nil && old != conn {
		_ = old.Close()
	}
}

func (t *opsTerminal) detach(conn *ws.Conn) {
	t.mu.Lock()
	if t.browser == conn {
		t.browser = nil
	}
	t.mu.Unlock()
	t.server.recordAction("ops_ssh_detach", t.entry.ID, opsTerminalSummary(t.entry, t.nodeID, "detach"))
}

func (t *opsTerminal) readLoop(conn *ws.Conn) {
	for {
		op, payload, err := conn.ReadMessageType()
		if err != nil {
			return
		}
		if op == ws.OpText {
			var control terminalControl
			if json.Unmarshal(payload, &control) == nil && control.Type == "resize" {
				_ = t.term.Resize(control.Cols, control.Rows)
			}
			continue
		}
		if err := t.input(payload); err != nil {
			return
		}
	}
}

func (t *opsTerminal) input(data []byte) error {
	if err := t.term.Write(data); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range data {
		if t.escape {
			if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '~' {
				t.escape = false
			}
			continue
		}
		switch {
		case b == 0x1b:
			t.escape = true
		case b == '\r' || b == '\n':
			t.finishCommandLocked()
		case b == 0x7f || b == 0x08:
			if len(t.line) > 0 {
				t.line = t.line[:len(t.line)-1]
			}
		case b >= 0x20 && b < 0x7f:
			t.line = append(t.line, b)
		}
	}
	return nil
}

func (t *opsTerminal) finishCommandLocked() {
	command := strings.TrimSpace(string(t.line))
	t.line = t.line[:0]
	if command == "" {
		// An empty Enter flushes the previous command's output.
		t.recordPendingLocked()
		return
	}
	t.recordPendingLocked()
	t.pending = command
	t.outputBytes = 0
}

func (t *opsTerminal) recordPendingLocked() {
	if t.pending == "" {
		return
	}
	command := t.pending
	t.pending = ""
	output := t.outputBytes
	t.outputBytes = 0
	t.server.recordAction("ops_ssh_command", t.entry.ID,
		fmt.Sprintf("%s @%s %s %s -> command %q output=%dB",
			collab.OperatorID, time.Now().Format(time.RFC3339), t.entry.Connection.Kind(), t.nodeID,
			probe.Clip(command, 80), output))
}

func opsTerminalSummary(entry opsledger.Entry, nodeID, status string) string {
	return fmt.Sprintf("%s @%s %s %s node=%s -> %s",
		collab.OperatorID, time.Now().Format(time.RFC3339),
		entry.Connection.Kind(), entry.Connection.Address(), nodeID, status)
}

// closeOpsTerminals ends retained control-plane streams (tests and shutdown).
// The node's singleton session survives the detach; it closes on its own idle
// timeout.
func (s *Server) closeOpsTerminals() {
	s.ProductState().opsTermMu.Lock()
	hubs := make([]*opsTerminal, 0, len(s.ProductState().opsTerms))
	for _, hub := range s.ProductState().opsTerms {
		hubs = append(hubs, hub)
	}
	s.ProductState().opsTerms = nil
	s.ProductState().opsTermMu.Unlock()
	for _, hub := range hubs {
		_ = hub.term.Close()
	}
}
