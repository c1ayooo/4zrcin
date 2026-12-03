// Package rulesync delivers the control plane's instance rule library to the
// full-engine nodes (ticket 15). The control-plane library is the single
// source of truth: a node is queried when it comes online and before it takes
// a turn, pushed when its digest differs, and pushed again after every
// library write. A failed sync is recorded and reported, never a dispatch
// gate: rules are an enhancement, not an authorization boundary.
package rulesync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/chainreactors/cyber/aop/payloads"
	pb "github.com/chainreactors/cyber/exts/4zrulesync"
)

// SyncState is one node's rule sync outcome.
type SyncState string

const (
	// StateSynced: the node's digest equals the control plane's and the brick
	// applied every file.
	StateSynced SyncState = "synced"
	// StatePending: the bytes reached the node, but a scan was running; the
	// brick applies before the next scan call.
	StatePending SyncState = "pending"
	// StateFailed: the node answered with a refusal (a bad path, a file the
	// brick rejected, a digest that did not settle).
	StateFailed SyncState = "failed"
	// StateUnsupported: the node predates the binding (UNSUPPORTED_NAMESPACE).
	StateUnsupported SyncState = "unsupported"
	// StateUnanswered: the call never reached the node (transport break,
	// offline, no address); the next trigger retries.
	StateUnanswered SyncState = "unanswered"
	// StateSkipped: a capture-only node does not participate.
	StateSkipped SyncState = "skipped"
	// StateUnreported: no record yet (status view only).
	StateUnreported SyncState = "unreported"
)

// UnansweredError marks a sync call that never got an answer from the node.
// The transport adapter wraps its own failures with it; anything the node (or
// the Hub on its behalf) answered is a verdict and stays an answered failure.
type UnansweredError struct{ Err error }

func (e *UnansweredError) Error() string { return e.Err.Error() }
func (e *UnansweredError) Unwrap() error { return e.Err }

// Caller is the one egress the delivery uses to speak rules sync.
type Caller interface {
	SyncRules(ctx context.Context, agentID string, request *pb.ProtocolMessage) (*pb.ProtocolMessage, error)
}

// Library is the control-plane side: the digest and the bytes of every file a
// node must hold, plus the generated paths the control plane deleted.
type Library interface {
	Snapshot() (string, []rules.SnapshotFile, error)
	Removed() ([]string, error)
	// LandGenerated writes a node's pending <kind>/gen/ files into the
	// library, refusing anything the operator or another node changed since
	// the snapshot whose revisions are in base.
	LandGenerated(nodeID string, files []rules.PendingFile, base map[string]string) (rules.LandResult, error)
}

// Deps wires the delivery to its instance, mirroring the proxy delivery.
type Deps struct {
	Caller  Caller
	Library Library
	// AgentID resolves a Registry-level node id to the bare AOP agent id.
	AgentID func(nodeID string) (string, bool)
	// Capture reports a node that only proxies and has no scan engines.
	Capture func(nodeID string) bool
	// Instance reports the node's current scan process identity; a changed
	// value makes a sticky failure stale.
	Instance func(nodeID string) int32
	// Nodes lists the registry's node ids (online or not); PushAll filters
	// through AgentID/Capture per node.
	Nodes func() []string
	// Logf records automatic retries and control-plane read failures. nil
	// discards.
	Logf func(format string, args ...any)
}

// Record is one node's sync outcome. The digest is the control-plane
// snapshot the record describes; Instance names the scan process it belongs
// to, so a new process is tried again even when the library did not change.
type Record struct {
	Node     string
	Instance string
	Digest   string
	Applied  string
	State    SyncState
	Error    string
	// Conflicts lists the pending paths the landing refused because the
	// control plane (or another node) owns them; the node keeps its version.
	Conflicts []string
	At        time.Time
}

// Delivery keeps one record per node and runs the query-compare-push loop.
type Delivery struct {
	mu      sync.Mutex
	records map[string]*Record
	locks   map[string]*sync.Mutex
	caller  Caller
	library Library
	agentID func(string) (string, bool)
	capture func(string) bool
	inst    func(string) int32
	nodes   func() []string
	logf    func(string, ...any)
}

// callBudget bounds one node's query-plus-push wherever a caller does not
// bring its own deadline (the dispatch gate does not).
const callBudget = 90 * time.Second

// NewDelivery assembles the delivery.
func NewDelivery(deps Deps) *Delivery {
	if deps.Logf == nil {
		deps.Logf = func(string, ...any) {}
	}
	return &Delivery{
		records: map[string]*Record{}, locks: map[string]*sync.Mutex{},
		caller: deps.Caller, library: deps.Library, agentID: deps.AgentID,
		capture: deps.Capture, inst: deps.Instance, nodes: deps.Nodes, logf: deps.Logf,
	}
}

// Sync is the event-driven reconcile: query, compare, push when the digest
// differs, and record the node's answer. A cached record for the same instance
// and digest answers without a call, because the triggers are library writes
// and onboarding. A node-answered failure sticks for that digest; an
// unanswered attempt is retried by the next trigger.
func (d *Delivery) Sync(ctx context.Context, nodeID string) Record {
	return d.sync(ctx, nodeID, false)
}

func (d *Delivery) sync(ctx context.Context, nodeID string, force bool) Record {
	lock := d.lockFor(nodeID)
	lock.Lock()
	defer lock.Unlock()

	digest, files, err := d.library.Snapshot()
	if err != nil {
		d.logf("规则库摘要读取失败（%s）：%v", nodeID, err)
		return d.store(nodeID, "", Record{State: StateFailed, Error: "读取实例规则库失败：" + err.Error()})
	}
	removed, err := d.library.Removed()
	if err != nil {
		d.logf("删除墓碑读取失败（%s）：%v", nodeID, err)
		return d.store(nodeID, "", Record{State: StateFailed, Error: "读取规则删除墓碑失败：" + err.Error()})
	}
	if d.capture != nil && d.capture(nodeID) {
		return d.store(nodeID, digest, Record{Digest: digest, State: StateSkipped, Error: "capture 节点不参与规则同步"})
	}
	instance := d.instanceName(nodeID)
	existing, recorded := d.Record(nodeID)
	cached := recorded && existing.Instance == instance && existing.Digest == digest
	if cached && !force {
		switch existing.State {
		case StateSynced, StatePending, StateFailed, StateUnsupported, StateSkipped:
			return existing
		}
	}
	agent, addressable := d.agentID(nodeID)
	if !addressable {
		return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateUnanswered, Error: "节点当前不可寻址"})
	}

	reply, err := d.caller.SyncRules(ctx, agent, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Request{Request: &pb.Request{
		Message: &pb.Request_Query{Query: &pb.Query{}},
	}}})
	if err != nil {
		return d.failed(nodeID, instance, digest, err)
	}
	if text := reply.GetReply().GetError(); text != "" {
		return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed, Error: text})
	}
	verdict := reply.GetReply()
	if verdict.GetDigest() == digest && !needsReapply(force, cached, existing, verdict) {
		// The digest matches, but the reply can still carry pending files the
		// node generated (or a batch an interrupted push left): drain and land
		// them instead of settling and dropping them.
		pending, err := d.drainPending(ctx, agent, verdict)
		if err != nil {
			return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed, Error: err.Error()})
		}
		record := d.settled(nodeID, instance, digest, verdict)
		if len(pending) == 0 {
			return d.store(nodeID, digest, record)
		}
		conflicts, err := d.landPending(nodeID, files, pending)
		if err != nil {
			return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed,
				Error: "待回传文件落库失败：" + err.Error()})
		}
		record.Conflicts = append(record.Conflicts, conflicts...)
		return d.store(nodeID, digest, record)
	}
	for _, chunk := range buildPush(digest, files, removed) {
		reply, err = d.caller.SyncRules(ctx, agent, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Request{Request: &pb.Request{
			Message: &pb.Request_Push{Push: chunk},
		}}})
		if err != nil {
			return d.failed(nodeID, instance, digest, err)
		}
		if text := reply.GetReply().GetError(); text != "" {
			return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed, Error: text})
		}
	}
	final := reply.GetReply()
	if !final.GetComplete() {
		return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed, Error: "节点没有确认最后一块快照"})
	}
	// The node keeps generated files the control plane does not know yet (or
	// the remote executioner rewrote) and returns them in bounded batches.
	// Its on-disk digest is the union of the snapshot and those pending
	// files; that union is what must settle.
	pending, err := d.drainPending(ctx, agent, final)
	if err != nil {
		return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed, Error: err.Error()})
	}
	expected := digest
	if len(pending) > 0 {
		merged := make(map[string][]byte, len(files)+len(pending))
		for _, file := range files {
			merged[file.Path] = file.Data
		}
		for _, file := range pending {
			merged[file.Path] = file.Data
		}
		expected = payloads.RulesDigest(merged)
	}
	if final.GetDigest() != expected {
		return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed,
			Error: fmt.Sprintf("节点库摘要未回到控制面摘要：%s", final.GetDigest())})
	}
	conflicts, err := d.landPending(nodeID, files, pending)
	if err != nil {
		return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: StateFailed,
			Error: "待回传文件落库失败：" + err.Error()})
	}
	record := d.settled(nodeID, instance, digest, final)
	record.Conflicts = append(record.Conflicts, conflicts...)
	return d.store(nodeID, digest, record)
}

// landPending writes the node's pending files into the library and returns the
// conflicts the landing refused, in the record's display form.
func (d *Delivery) landPending(nodeID string, files []rules.SnapshotFile, pending []rules.PendingFile) ([]string, error) {
	base := make(map[string]string, len(files))
	for _, file := range files {
		base[file.Path] = file.Revision
	}
	landing, err := d.library.LandGenerated(nodeID, pending, base)
	if err != nil {
		return nil, err
	}
	conflicts := make([]string, 0, len(landing.Conflicts))
	for _, conflict := range landing.Conflicts {
		conflicts = append(conflicts, conflict.Path+"："+conflict.Reason)
	}
	return conflicts, nil
}

// needsReapply reports whether a same-digest reply still needs a push: the
// cached record says the last push landed while a scan was running, or the
// node's own report now says pending. The dispatch gate pushes the identical
// snapshot again so the brick's idle hook runs before the turn.
func needsReapply(force, cached bool, existing Record, reply *pb.Reply) bool {
	if !force {
		return false
	}
	if cached && existing.State == StatePending {
		return true
	}
	var report struct {
		Pending bool `json:"pending"`
	}
	_ = json.Unmarshal(reply.GetState(), &report)
	return report.Pending
}

// drainPending collects the pending files from a push reply and every query
// the node marks more, then assembles offset-carrying parts into whole files.
func (d *Delivery) drainPending(ctx context.Context, agent string, reply *pb.Reply) ([]rules.PendingFile, error) {
	parts := map[string][]*pb.PendingFile{}
	collect := func(reply *pb.Reply) {
		for _, part := range reply.GetPending() {
			parts[part.GetPath()] = append(parts[part.GetPath()], part)
		}
	}
	collect(reply)
	for round := 0; reply.GetMore(); round++ {
		if round > 256 {
			return nil, fmt.Errorf("规则待回传批次超过上限")
		}
		next, err := d.caller.SyncRules(ctx, agent, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Request{Request: &pb.Request{
			Message: &pb.Request_Query{Query: &pb.Query{}},
		}}})
		if err != nil {
			return nil, err
		}
		if text := next.GetReply().GetError(); text != "" {
			return nil, errors.New(text)
		}
		reply = next.GetReply()
		collect(reply)
	}
	paths := make([]string, 0, len(parts))
	for path := range parts {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	out := make([]rules.PendingFile, 0, len(paths))
	for _, path := range paths {
		slices := parts[path]
		sort.Slice(slices, func(i, j int) bool { return slices[i].GetOffset() < slices[j].GetOffset() })
		var data []byte
		var total int64
		for _, part := range slices {
			if part.GetOffset() != total {
				return nil, fmt.Errorf("待回传文件 %s 在偏移 %d 处不连续", path, total)
			}
			total += int64(len(part.GetData()))
			data = append(data, part.GetData()...)
		}
		if expected := slices[0].GetTotalSize(); expected != total {
			return nil, fmt.Errorf("待回传文件 %s 长 %d 字节，节点声明 %d", path, total, expected)
		}
		out = append(out, rules.PendingFile{Path: path, Data: data})
	}
	return out, nil
}

// EnsureReady reconciles one node under the delivery's own budget and bypasses
// the cached record. The dispatch gate runs right before a turn, so a node-side
// write (a generated rule put on the node) must be queried for even when the
// control-plane digest did not change; the event-driven Sync keeps the cache.
// It returns the record for the caller's warning path and never blocks a
// dispatch: the failure is recorded, not returned as a refusal.
func (d *Delivery) EnsureReady(nodeID string) Record {
	ctx, cancel := context.WithTimeout(context.Background(), callBudget)
	defer cancel()
	return d.sync(ctx, nodeID, true)
}

// PushAll reconciles every node the registry lists; capture-only nodes are
// skipped inside Sync.
func (d *Delivery) PushAll(ctx context.Context) {
	if d.nodes == nil {
		return
	}
	for _, node := range d.nodes() {
		select {
		case <-ctx.Done():
			return
		default:
		}
		d.Sync(ctx, node)
	}
}

// Record returns a copy of one node's record.
func (d *Delivery) Record(nodeID string) (Record, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	record, ok := d.records[nodeID]
	if !ok {
		return Record{}, false
	}
	return *record, true
}

// Records lists every record, sorted by node, for the status endpoint.
func (d *Delivery) Records() []Record {
	d.mu.Lock()
	defer d.mu.Unlock()
	nodes := make([]string, 0, len(d.records))
	for node := range d.records {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	out := make([]Record, 0, len(nodes))
	for _, node := range nodes {
		out = append(out, *d.records[node])
	}
	return out
}

// RulesView projects one node's record for the node rows.
func (d *Delivery) RulesView(nodeID string) *executor.RulesSyncView {
	record, ok := d.Record(nodeID)
	if !ok {
		return &executor.RulesSyncView{State: string(StateUnreported)}
	}
	return &executor.RulesSyncView{
		State: string(record.State), Digest: record.Digest, Error: record.Error,
		Conflicts: record.Conflicts, At: record.At.Format(time.RFC3339),
	}
}

// Warning is the run warning text for a node that did not settle; empty when
// there is nothing to report. The key `rules_sync_failed` is the console's
// searchable marker.
func (d *Delivery) Warning(nodeID string) string {
	record, ok := d.Record(nodeID)
	if !ok {
		return ""
	}
	switch record.State {
	case StateSynced, StatePending, StateSkipped, StateUnreported:
		return ""
	}
	return fmt.Sprintf("rules_sync_failed：节点 %s 的实例规则未同步（%s）：%s", nodeID, record.State, record.Error)
}

func (d *Delivery) failed(nodeID, instance, digest string, err error) Record {
	state := StateFailed
	var miss *UnansweredError
	switch {
	case errors.As(err, &miss):
		state = StateUnanswered
	case strings.Contains(err.Error(), "UNSUPPORTED_NAMESPACE"):
		state = StateUnsupported
	case retryable(err):
		state = StateUnanswered
	}
	return d.store(nodeID, digest, Record{Instance: instance, Digest: digest, State: state, Error: err.Error()})
}

// retryable names the Hub texts that mean the request never reached the node:
// the request is an attempt, not the node's verdict, so the next trigger
// retries it instead of reading a sticky failure.
func retryable(err error) bool {
	text := err.Error()
	for _, marker := range []string{
		"not connected", "disconnected during rules sync", "agent pool unavailable",
		"context deadline exceeded", "node id is required",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// settled turns a node reply whose digest matches into a record: the brick's
// own per-file states decide applied versus pending versus failed.
func (d *Delivery) settled(nodeID, instance, digest string, reply *pb.Reply) Record {
	var report struct {
		Pending bool   `json:"pending"`
		Error   string `json:"error"`
		Files   []struct {
			Path   string `json:"path"`
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"files"`
	}
	_ = json.Unmarshal(reply.GetState(), &report)
	var failures []string
	for _, file := range report.Files {
		if file.State != "failed" {
			continue
		}
		failures = append(failures, file.Path+"："+file.Reason)
		if len(failures) == 3 {
			break
		}
	}
	record := Record{Instance: instance, Digest: digest, Applied: reply.GetDigest(), At: time.Now().UTC()}
	switch {
	case len(failures) > 0:
		record.State, record.Error = StateFailed, "规则应用失败："+strings.Join(failures, "；")
	case report.Error != "":
		record.State, record.Error = StateFailed, report.Error
	case report.Pending:
		record.State = StatePending
	default:
		record.State = StateSynced
	}
	return d.store(nodeID, digest, record)
}

func (d *Delivery) store(nodeID, digest string, record Record) Record {
	record.Node, record.Digest = nodeID, digest
	record.At = time.Now().UTC()
	d.mu.Lock()
	copied := record
	d.records[nodeID] = &copied
	d.mu.Unlock()
	return record
}

func (d *Delivery) instanceName(nodeID string) string {
	if d.inst == nil {
		return "unknown"
	}
	if pid := d.inst(nodeID); pid != 0 {
		return strconv.FormatInt(int64(pid), 10)
	}
	return "unknown"
}

func (d *Delivery) lockFor(nodeID string) *sync.Mutex {
	d.mu.Lock()
	defer d.mu.Unlock()
	lock := d.locks[nodeID]
	if lock == nil {
		lock = &sync.Mutex{}
		d.locks[nodeID] = lock
	}
	return lock
}

// buildPush splits the snapshot into messages under the engine's MaxMessage
// budget. A file larger than one message is sliced; every slice carries the
// complete file size so the node can catch a truncated stream before the
// digest check.
func buildPush(digest string, files []rules.SnapshotFile, removed []string) []*pb.Push {
	const sliceBytes = 1 << 20
	id := pushID()
	var slices []*pb.FileSlice
	for _, file := range files {
		data := file.Data
		if len(data) == 0 {
			slices = append(slices, &pb.FileSlice{Path: file.Path, TotalSize: 0})
			continue
		}
		for offset := 0; offset < len(data); offset += sliceBytes {
			end := offset + sliceBytes
			if end > len(data) {
				end = len(data)
			}
			slices = append(slices, &pb.FileSlice{
				Path: file.Path, Offset: int64(offset), Data: data[offset:end], TotalSize: int64(len(data)),
			})
		}
	}
	var pushes []*pb.Push
	current := &pb.Push{PushId: id, Digest: digest, Replace: true, Removed: append([]string(nil), removed...)}
	for _, slice := range slices {
		current.Files = append(current.Files, slice)
		if proto.Size(current) <= pb.MaxMessage {
			continue
		}
		current.Files = current.Files[:len(current.Files)-1]
		if len(current.Files) > 0 {
			pushes = append(pushes, current)
		}
		current = &pb.Push{PushId: id, Digest: digest, Replace: true, Removed: append([]string(nil), removed...), Files: []*pb.FileSlice{slice}}
	}
	if len(current.Files) > 0 || len(pushes) == 0 {
		pushes = append(pushes, current)
	}
	for index, push := range pushes {
		push.Chunk = int32(index)
		push.Chunks = int32(len(pushes))
	}
	return pushes
}

func pushID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return hex.EncodeToString(raw[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}
