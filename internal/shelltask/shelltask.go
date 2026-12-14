package shelltask

// The shell operation envelope shared by the console's execution paths
// (docs/webshell.md). The command channel writes one task to a one-time
// ticket file and hands it to the scan host; the directive channel (tunnel
// nodes) queues the same envelope for long-poll pickup. Credential carries
// the plaintext key or password: it rides an authenticated path only, lives
// in memory or a 0600 ticket that is deleted before execution, and is never
// logged or persisted.

import (
	"errors"
	"time"

	"github.com/c1ayooo/4zwebshell/webshell"
)

const (
	// OpShell is the directive that carries a shell operation.
	OpShell = "shell"
	// Wait is how long the platform waits for an executor to answer. It is
	// also the operation's lifetime: a node that picks the directive up later
	// does not run it, because the caller has already been told it timed out.
	Wait = 75 * time.Second
	// InFlightMax bounds the operations one node may hold at once, so a stuck
	// node cannot make the platform accumulate work forever.
	InFlightMax = 16
)

var (
	// ErrOffline reports a node that cannot take the operation.
	ErrOffline = errors.New("节点不在线，无法执行 shell 操作")
	// ErrBusy reports a node already holding InFlightMax operations.
	ErrBusy = errors.New("节点上的 shell 操作过多，请稍后再试")
	// ErrTimeout reports an operation nobody answered in time. It may still
	// have run.
	ErrTimeout = errors.New("节点未在限时内回执")
	// ErrNoSuchTask reports an answer nobody is waiting for.
	ErrNoSuchTask = errors.New("没有这个待回执的 shell 操作")
)

// Task is one operation the platform wants a node to run against a deployed
// shell.
type Task struct {
	RequestID  string              `json:"request_id"`
	URL        string              `json:"url"`
	Credential webshell.Credential `json:"credential"`
	Op         webshell.Op         `json:"op"`
	NotAfter   time.Time           `json:"not_after"`
}

// Result is the executor's answer to one Task: the operation's result when it
// ran, or why it did not.
type Result struct {
	RequestID string           `json:"request_id"`
	Result    *webshell.Result `json:"result,omitempty"`
	Error     string           `json:"error,omitempty"`
}
