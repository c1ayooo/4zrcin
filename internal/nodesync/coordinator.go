package nodesync

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"
)

// Coordinator is the control plane's side of a run on a deployed node: it
// has the node materialise a case before the session opens and send back
// what it wrote before anything here reads it.
type Coordinator struct {
	Registry *Registry
	Queue    *Queue
	// AckWait bounds a command: the node taking it plus answering it.
	AckWait time.Duration
	Logf    func(string, ...any)
}

func NewCoordinator(reg *Registry, q *Queue) *Coordinator {
	return &Coordinator{Registry: reg, Queue: q, AckWait: 60 * time.Second, Logf: log.Printf}
}

// deployed maps an execution node id to its deployment record. A deployed
// node is a discovered agent, listed as scan_<id> with the id it was told to
// join with; anything else — the local node, a node from nodes.json — is not
// deployed and runs the way it always did.
func (c *Coordinator) deployed(nodeID string) (*Node, bool) {
	if c.Registry == nil {
		return nil, false
	}
	return c.Registry.Get(strings.TrimPrefix(strings.TrimSpace(nodeID), "scan_"))
}

// Deployed says whether runs on this execution node go through file sync.
func (c *Coordinator) Deployed(nodeID string) bool {
	_, ok := c.deployed(nodeID)
	return ok
}

// BinFor is the path of zrcin on the node, as its heartbeat reported it;
// empty for a node that is not deployed or has not said.
func (c *Coordinator) BinFor(nodeID string) string {
	if c == nil {
		return ""
	}
	if n, ok := c.deployed(nodeID); ok {
		return n.Bin
	}
	return ""
}

// Prepare has the node fetch the case. A node that is deployed but does not
// answer is an error: without the files the run could not even start, and a
// session opened on an empty case would fail in ways that read as the
// model's fault.
func (c *Coordinator) Prepare(ctx context.Context, nodeID, caseDir string) error {
	return c.call(ctx, nodeID, Command{Kind: CmdPrepare, Case: caseDir})
}

// Flush has the node send what it wrote under the case — all of it, or the
// named paths only.
func (c *Coordinator) Flush(ctx context.Context, nodeID, caseDir string, paths ...string) error {
	return c.call(ctx, nodeID, Command{Kind: CmdFlush, Case: caseDir, Paths: paths})
}

// PushRules has the node fetch and swap in one revision of the rule library.
func (c *Coordinator) PushRules(ctx context.Context, nodeID, revision string) error {
	return c.call(ctx, nodeID, Command{Kind: CmdRules, Revision: revision})
}

func (c *Coordinator) call(ctx context.Context, nodeID string, cmd Command) error {
	n, ok := c.deployed(nodeID)
	if !ok {
		return fmt.Errorf("%w：%s", ErrNoRecord, nodeID)
	}
	ctx, cancel := context.WithTimeout(ctx, c.AckWait)
	defer cancel()
	ack, err := c.Queue.Deliver(ctx, n.ID, cmd, c.AckWait)
	if err != nil {
		return err
	}
	if len(ack.Missing) > 0 {
		return fmt.Errorf("节点上没有这些文件：%s", strings.Join(ack.Missing, "、"))
	}
	if c.Logf != nil {
		if cmd.Case != "" {
			c.Logf("node %s: %s %s 完成：%d 个文件，%d 字节", n.ID, cmd.Kind, caseName(cmd.Case), ack.Files, ack.Bytes)
		} else {
			c.Logf("node %s: %s %s 完成：%d 个文件，%d 字节", n.ID, cmd.Kind, cmd.Revision, ack.Files, ack.Bytes)
		}
	}
	return nil
}

// caseName keeps the case's name for the log rather than its whole path.
func caseName(caseDir string) string {
	if i := strings.LastIndexByte(strings.TrimRight(caseDir, "/\\"), filepath.Separator); i >= 0 {
		return caseDir[i+1:]
	}
	return caseDir
}
