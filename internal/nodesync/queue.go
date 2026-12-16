package nodesync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Command kinds the control plane hands a node.
const (
	// CmdPrepare has the node fetch a case and materialise it before a run.
	CmdPrepare = "prepare"
	// CmdFlush has the node send what it wrote under a case.
	CmdFlush = "flush"
	// CmdRules has the node fetch a revision of the rule library.
	CmdRules = "rules"
)

// Command is one thing a node is asked to do.
type Command struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"`
	Case  string   `json:"case,omitempty"` // absolute; the same path on both sides
	Paths []string `json:"paths,omitempty"`
	// Revision names a rule library revision for CmdRules.
	Revision string `json:"revision,omitempty"`
}

// Ack is a node's answer to a command. OK false carries the reason in Error.
type Ack struct {
	CommandID string `json:"command_id"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	// Files is how many files a prepare materialised or a flush sent.
	Files int `json:"files,omitempty"`
	// Bytes is how many bytes a flush sent.
	Bytes int64 `json:"bytes,omitempty"`
	// Missing names paths a flush was asked for that the node does not have.
	Missing []string `json:"missing,omitempty"`
}

// ErrNodeAway is a command that could not be delivered: the node has not
// asked for commands within the wait, or stopped asking.
var ErrNodeAway = errors.New("节点不在线或没有在取命令")

// ErrNodeFailed is a node that answered with a failure.
var ErrNodeFailed = errors.New("节点执行命令失败")

// ErrNoRecord is a node without a deployment record.
var ErrNoRecord = errors.New("节点没有部署记录")

// Queue hands commands to nodes and waits for their answers. A node takes a
// command by long-polling Next; the control plane waits for the matching Ack.
type Queue struct {
	mu    sync.Mutex
	nodes map[string]*nodeQueue
}

type nodeQueue struct {
	pending  []Command
	waiter   *waiter
	inflight map[string]chan Ack
	seen     time.Time
}

type waiter struct {
	ch     chan Command
	cancel context.CancelFunc
}

func NewQueue() *Queue { return &Queue{nodes: map[string]*nodeQueue{}} }

// Seen reports when the node last asked for commands; zero if it never did.
func (q *Queue) Seen(nodeID string) time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n := q.nodes[nodeID]; n != nil {
		return n.seen
	}
	return time.Time{}
}

// Deliver queues cmd for the node and waits for its Ack. The command is
// handed over when the node next asks; the wait covers both. The last known
// problem is returned when the wait runs out, so the caller can tell a node
// that is away from one that failed.
func (q *Queue) Deliver(ctx context.Context, nodeID string, cmd Command, ackWait time.Duration) (Ack, error) {
	if cmd.ID == "" {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return Ack{}, err
		}
		cmd.ID = hex.EncodeToString(b[:])
	}
	answer := make(chan Ack, 1)
	q.mu.Lock()
	n := q.nodes[nodeID]
	if n == nil {
		n = &nodeQueue{inflight: map[string]chan Ack{}}
		q.nodes[nodeID] = n
	}
	n.inflight[cmd.ID] = answer
	if n.waiter != nil {
		w := n.waiter
		n.waiter = nil
		n.seen = time.Now()
		q.mu.Unlock()
		w.ch <- cmd
	} else {
		n.pending = append(n.pending, cmd)
		q.mu.Unlock()
	}
	select {
	case ack := <-answer:
		if !ack.OK {
			return ack, fmt.Errorf("%w：%s", ErrNodeFailed, ack.Error)
		}
		return ack, nil
	case <-ctx.Done():
		q.drop(nodeID, cmd.ID)
		return Ack{}, ctx.Err()
	case <-time.After(ackWait):
		q.drop(nodeID, cmd.ID)
		return Ack{}, ErrNodeAway
	}
}

func (q *Queue) drop(nodeID, cmdID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n := q.nodes[nodeID]; n != nil {
		delete(n.inflight, cmdID)
		for i, c := range n.pending {
			if c.ID == cmdID {
				n.pending = append(n.pending[:i], n.pending[i+1:]...)
				break
			}
		}
	}
}

// Next is the node's long poll: it returns the next command at once, or
// waits up to wait for one, or reports that none came. The node asking is
// what tells the control plane it is there.
func (q *Queue) Next(ctx context.Context, nodeID string, wait time.Duration) (Command, bool) {
	q.mu.Lock()
	n := q.nodes[nodeID]
	if n == nil {
		n = &nodeQueue{inflight: map[string]chan Ack{}}
		q.nodes[nodeID] = n
	}
	n.seen = time.Now()
	if len(n.pending) > 0 {
		cmd := n.pending[0]
		n.pending = n.pending[1:]
		q.mu.Unlock()
		return cmd, true
	}
	wctx, cancel := context.WithCancel(ctx)
	w := &waiter{ch: make(chan Command, 1), cancel: cancel}
	n.waiter = w
	q.mu.Unlock()
	defer func() {
		cancel()
		q.mu.Lock()
		if n.waiter == w {
			n.waiter = nil
		}
		q.mu.Unlock()
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case cmd := <-w.ch:
		return cmd, true
	case <-wctx.Done():
		return Command{}, false
	case <-timer.C:
		return Command{}, false
	}
}

// Ack resolves the command the node answers. An unknown id is an error: the
// node answered something it was not given, or answered twice.
func (q *Queue) Ack(nodeID, cmdID string, ack Ack) error {
	q.mu.Lock()
	n := q.nodes[nodeID]
	if n == nil {
		q.mu.Unlock()
		return fmt.Errorf("节点没有在取命令")
	}
	answer, ok := n.inflight[cmdID]
	if !ok {
		q.mu.Unlock()
		return fmt.Errorf("没有编号为 %s 的待答命令", cmdID)
	}
	delete(n.inflight, cmdID)
	q.mu.Unlock()
	ack.CommandID = cmdID
	answer <- ack
	return nil
}
