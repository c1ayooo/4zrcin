package opsprobe

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/c1ayooo/4zops/ops/probe"
	"github.com/c1ayooo/4zrcin/internal/aop"
)

// TerminalHost is the slice of an executor that can open a shell on a node.
type TerminalHost interface {
	TerminalEndpoint(nodeID string) (baseURL, token, agent string, ok bool)
}

// TunnelRunner runs a probe over the enroll directive channel.
type TunnelRunner interface {
	RunOps(ctx context.Context, nodeID string, task probe.Task) (probe.Receipt, error)
	OpsDirectiveNode(nodeID string) bool
}

// controlSession is the label of the operator-only AOP session the console
// opens for one task. It is a label in the session list, not an authorization:
// the engine marks the direct command channel structurally.
const controlSession = "4zrcin ops"

// Runner sends one task to a node over the channel that node takes.
type Runner struct {
	caseRoot string
	host     TerminalHost
	tunnel   TunnelRunner
}

// New builds a runner over the project's case directory. host and tunnel may
// be nil: the matching node form then answers node_unsupported.
func New(caseRoot string, host TerminalHost, tunnel TunnelRunner) *Runner {
	return &Runner{caseRoot: caseRoot, host: host, tunnel: tunnel}
}

// Run sends one task and returns the node's receipt. A Go error means the
// channel itself failed; an executor failure is a receipt with an error code.
func (r *Runner) Run(ctx context.Context, nodeID string, task probe.Task) (probe.Receipt, error) {
	if nodeID == "" {
		return nodeUnsupported(task, "没有指定执行节点"), nil
	}
	if r == nil {
		return nodeUnsupported(task, "本实例没有远程操作执行通道"), nil
	}
	if r.tunnel != nil && r.tunnel.OpsDirectiveNode(nodeID) {
		return r.tunnel.RunOps(ctx, nodeID, task)
	}
	if r.host != nil {
		if base, token, agent, ok := r.host.TerminalEndpoint(nodeID); ok {
			return r.runCommand(ctx, base, token, agent, task)
		}
	}
	return nodeUnsupported(task, fmt.Sprintf("节点 %s 没有可用的执行通道", nodeID)), nil
}

// ---- command channel: local and direct AOP nodes. The console writes a
// one-time task file into the case directory (the node shares it), sends
// "!ops probe --task …" on a dedicated control session, and parses the one
// receipt JSON. The file is 0600 and deleted before the answer returns. ----

type sessionHost interface {
	NodeID(ctx context.Context, agent string) (string, error)
	OpenSession(ctx context.Context, nodeID, title, workDir string) (string, error)
	Watch(ctx context.Context, sessionID, afterCursor string) error
	Command(ctx context.Context, sessionID, line string) (string, error)
	CloseSession(ctx context.Context, sessionID, reason string) error
	Close() error
}

// newSessionHost dials the node's AOP host. Tests replace it with a fake node.
var newSessionHost = func(ctx context.Context, base, token string) (sessionHost, error) {
	conn, err := aop.New(base, token).Dial(ctx)
	if err != nil {
		return nil, err
	}
	return aopSessionHost{conn: conn, client: aop.New(base, token)}, nil
}

type aopSessionHost struct {
	conn   *aop.Conn
	client *aop.Client
}

func (h aopSessionHost) NodeID(ctx context.Context, agent string) (string, error) {
	return h.client.NodeID(ctx, agent)
}

func (h aopSessionHost) OpenSession(ctx context.Context, nodeID, title, workDir string) (string, error) {
	session, err := h.conn.OpenSession(ctx, nodeID, title, workDir)
	if err != nil {
		return "", err
	}
	return session.Id, nil
}

func (h aopSessionHost) Watch(ctx context.Context, sessionID, afterCursor string) error {
	return h.conn.Watch(ctx, sessionID, afterCursor)
}

func (h aopSessionHost) Command(ctx context.Context, sessionID, line string) (string, error) {
	return h.conn.Command(ctx, sessionID, line)
}

func (h aopSessionHost) CloseSession(ctx context.Context, sessionID, reason string) error {
	return h.conn.CloseSession(ctx, sessionID, reason)
}

func (h aopSessionHost) Close() error { return h.conn.Close() }

func (r *Runner) runCommand(ctx context.Context, base, token, agent string, task probe.Task) (probe.Receipt, error) {
	path, cleanup, err := WriteTicket(r.caseRoot, task)
	if err != nil {
		return probe.Receipt{}, err
	}
	defer cleanup()

	host, err := newSessionHost(ctx, base, token)
	if err != nil {
		return probe.Receipt{}, fmt.Errorf("节点宿主连接失败：%w", err)
	}
	defer host.Close()
	agentID, err := host.NodeID(ctx, agent)
	if err != nil {
		return probe.Receipt{}, fmt.Errorf("节点身份不可用：%w", err)
	}
	session, err := host.OpenSession(ctx, agentID, controlSession, r.caseRoot)
	if err != nil {
		return probe.Receipt{}, fmt.Errorf("本机宿主会话建立失败：%w", err)
	}
	defer host.CloseSession(context.Background(), session, "ops probe done")
	if err := host.Watch(ctx, session, ""); err != nil {
		return probe.Receipt{}, fmt.Errorf("本机宿主会话不可用：%w", err)
	}
	output, err := host.Command(ctx, session, "!ops "+string(task.Op)+" --task "+shellQuote(path))
	if err != nil {
		return probe.Receipt{}, fmt.Errorf("节点命令未确认（操作可能已执行）：%w", err)
	}
	var receipt probe.Receipt
	if err := json.Unmarshal([]byte(output), &receipt); err != nil {
		return nodeUnsupported(task, firstLine(output)), nil
	}
	return receipt, nil
}

func nodeUnsupported(task probe.Task, detail string) probe.Receipt {
	message := "节点没有装配 4zops 执行体"
	if detail = strings.TrimSpace(detail); detail != "" {
		message += "：" + probe.Clip(firstLine(detail), 200)
	}
	return probe.Receipt{
		RequestID: task.RequestID,
		Op:        task.Op,
		Error:     &probe.ReceiptError{Code: probe.CodeNodeUnsupported, Message: message},
	}
}

func firstLine(value string) string {
	if line, _, ok := strings.Cut(value, "\n"); ok {
		return strings.TrimSpace(line)
	}
	return strings.TrimSpace(value)
}

// shellQuote single-quotes one path for the node's bash interpreter.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
