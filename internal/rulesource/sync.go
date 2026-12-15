// The remote rule source's state machine (docs/rules.md). One pass checks the
// branch's newest commit, downloads and validates the tree when it changed,
// and applies it through the rule library's validated batch write. The
// automatic interval and the console's two buttons all enter through Sync, so
// only one pass can run at a time; Cancel stops the running one.
package rulesource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zops/github"
	"github.com/c1ayooo/4zrcin/internal/rules"
)

const (
	// Action is the operator-actions.jsonl action a sync writes.
	Action = "rules_source_sync"
	// stateFileName is the ownership manifest and last result, next to the
	// library but outside it: the node must never load it as a rule.
	stateFileName = "state.json"

	initialDelay = 20 * time.Second
	// tickInterval is how often Run looks at the clock and the saved settings:
	// the interval can be as short as one minute and a failed pass retries
	// after one, so the tick has to be well under that.
	tickInterval = 10 * time.Second
)

// ErrRunning means a pass is already in flight. The console answers it with
// the live status instead of pretending a second pass started.
var ErrRunning = errors.New("正在同步")

// ErrNoRollback means there is no previous successful commit to return to.
var ErrNoRollback = errors.New("没有可回退的提交：先成功同步两次")

// What a pass did.
const (
	StatusSynced    = "synced"
	StatusUnchanged = "unchanged"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
)

// Config is one pass's inputs, read fresh from the instance settings so a
// saved change applies to the next pass without a restart.
type Config struct {
	Repo  string
	Ref   string
	Token string
	Proxy string
	// Interval is the automatic check cadence; 0 disables the timer. A manual
	// trigger ignores it.
	Interval time.Duration
}

// Skip is one file the sync left alone and why.
type Skip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// File is one synced file in the ownership manifest.
type File struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
}

// Result is what one pass did.
type Result struct {
	At           time.Time `json:"at"`
	Commit       string    `json:"commit,omitempty"`
	Rollback     string    `json:"rollback,omitempty"`
	Status       string    `json:"status"`
	Added        int       `json:"added"`
	Updated      int       `json:"updated"`
	Deleted      int       `json:"deleted"`
	Skipped      int       `json:"skipped"`
	SkippedFiles []Skip    `json:"skipped_files,omitempty"`
	Error        string    `json:"error,omitempty"`
	AuditError   string    `json:"audit_error,omitempty"`
	Note         string    `json:"note,omitempty"`
}

// State is the manifest and the last pass's outcome. It is the only record of
// which instance files the sync owns, so it lives next to the library and is
// written atomically after every pass.
type State struct {
	Repo string `json:"repo,omitempty"`
	Ref  string `json:"ref,omitempty"`
	// Commit is the applied tree's commit; PreviousCommit is the one a
	// rollback returns to. Head is the newest remote commit last seen: the
	// automatic check compares against it, so rolling back to the previous
	// commit is not undone by the next check while the remote head is
	// unchanged.
	Commit         string    `json:"commit,omitempty"`
	PreviousCommit string    `json:"previous_commit,omitempty"`
	Head           string    `json:"head,omitempty"`
	SyncedAt       time.Time `json:"synced_at,omitempty"`
	LastCheckAt    time.Time `json:"last_check_at,omitempty"`
	Files          []File    `json:"files,omitempty"`
	LastResult     *Result   `json:"last_result,omitempty"`
	// ConsecutiveFailures counts failed passes since the last non-failed one;
	// the automatic check backs off on it (retryDelays).
	ConsecutiveFailures int `json:"consecutive_failures,omitempty"`
}

// Status is the console's read: the live pass plus the persisted state.
type Status struct {
	Running    bool       `json:"running"`
	Phase      string     `json:"phase,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	State      State      `json:"state"`
	StateError string     `json:"state_error,omitempty"`
}

// Manager owns the source's runtime: at most one pass, its cancellation, and
// the persisted manifest. It is safe for concurrent status reads.
type Manager struct {
	ctx      context.Context
	lib      *rules.Store
	stateDir string
	audit    func(action, note string) error
	now      func() time.Time
	// sleep is the rate-limit wait seam. Production leaves it nil (the client
	// sleeps on ctx); tests make the wait immediate.
	sleep func(context.Context, time.Duration) error
	// APIBase is the GitHub API root. Production leaves it empty (the default);
	// tests point it at a local server.
	APIBase string

	mu        sync.Mutex
	running   bool
	phase     string
	startedAt time.Time
	cancel    context.CancelFunc
	done      chan struct{}
	state     State
	stateErr  error
}

// New loads the manifest. A corrupt manifest is returned as an error but does
// not disable the manager: every pass then refuses with that error until the
// file is repaired or removed, instead of silently treating owned files as
// handwritten ones.
func New(ctx context.Context, lib *rules.Store, stateDir string, audit func(action, note string) error) (*Manager, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m := &Manager{ctx: ctx, lib: lib, stateDir: stateDir, audit: audit, now: time.Now}
	data, err := os.ReadFile(filepath.Join(stateDir, stateFileName))
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &m.state); err != nil {
			m.stateErr = fmt.Errorf("同步清单无法读取：%v（%s）", err, filepath.Join(stateDir, stateFileName))
			return m, m.stateErr
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		m.stateErr = fmt.Errorf("同步清单无法读取：%v", err)
		return m, m.stateErr
	}
	return m, nil
}

// Run drives the automatic checks. It reads the settings on every tick, so an
// interval change needs no restart. The first tick is delayed to let the node
// and host start.
func (m *Manager) Run(ctx context.Context, cfg func() Config) {
	timer := time.NewTimer(initialDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		current := cfg()
		if due(m.Status().State, current.Interval, m.now()) {
			if err := m.Sync(current, ""); err != nil && !errors.Is(err, ErrRunning) {
				log.Printf("rules-source: 自动检查没有启动：%v", err)
			}
		}
		timer.Reset(tickInterval)
	}
}

// Sync starts one pass. rollback is a commit SHA for a rollback, empty for the
// configured ref's newest commit. It returns ErrRunning when a pass is already
// in flight; the caller answers with the live status.
func (m *Manager) Sync(cfg Config, rollback string) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return ErrRunning
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.running = true
	m.phase = "检查远端提交"
	m.startedAt = m.now()
	m.cancel = cancel
	m.done = make(chan struct{})
	done := m.done
	m.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			cancel()
			m.mu.Lock()
			m.running, m.phase, m.cancel = false, "", nil
			m.mu.Unlock()
		}()
		m.run(ctx, cfg, rollback)
	}()
	return nil
}

// Rollback starts a pass at the previous successful commit. It returns
// ErrNoRollback when there is none and ErrRunning when a pass is in flight.
func (m *Manager) Rollback(cfg Config) (string, error) {
	state := m.snapshot()
	previous := state.PreviousCommit
	if previous == "" || previous == state.Commit {
		return "", ErrNoRollback
	}
	return previous, m.Sync(cfg, previous)
}

// Cancel stops the running pass. The pass reports itself as canceled; nothing
// is retried on its behalf.
func (m *Manager) Cancel() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running || m.cancel == nil {
		return false
	}
	m.phase = "取消中"
	m.cancel()
	return true
}

// Wait blocks until the current pass (if any) finished. Tests use it; the
// console polls Status instead.
func (m *Manager) Wait() {
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Status is the console's read of the manager.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := Status{Running: m.running, Phase: m.phase, State: m.state}
	if m.stateErr != nil {
		status.StateError = m.stateErr.Error()
	}
	if m.running {
		started := m.startedAt
		status.StartedAt = &started
	}
	return status
}

func (m *Manager) run(ctx context.Context, cfg Config, rollback string) {
	res, next := m.syncOnce(ctx, cfg, rollback)

	m.mu.Lock()
	next.LastCheckAt = m.now()
	next.LastResult = res
	if res.Status == StatusFailed {
		next.ConsecutiveFailures++
	} else {
		next.ConsecutiveFailures = 0
	}
	m.state = next
	snapshot := m.state
	m.mu.Unlock()

	if err := m.persist(snapshot); err != nil {
		res.Error = joinMessage(res.Error, "同步状态保存失败："+err.Error())
		if res.Status == StatusSynced {
			// The rules landed but their ownership record did not. Saying
			// "failed" is the honest answer; the next pass will see the files
			// as unowned and skip them rather than overwrite them.
			res.Status = StatusFailed
		}
	}
	if m.audit != nil {
		if err := m.audit(Action, auditNote(cfg, res)); err != nil {
			res.AuditError = "操作员审计写入失败：" + err.Error()
			m.mu.Lock()
			m.state.LastResult = res
			snapshot = m.state
			m.mu.Unlock()
			_ = m.persist(snapshot)
		}
	}
}

// syncOnce is one pass without persistence or auditing. It returns the result
// and the next state; only a successful pass changes the manifest.
func (m *Manager) syncOnce(ctx context.Context, cfg Config, rollback string) (*Result, State) {
	res := &Result{At: m.now(), Status: StatusFailed, Rollback: rollback}
	state := m.snapshot()
	if m.stateErr != nil {
		res.Error = m.stateErr.Error()
		return res, state
	}

	client, err := github.New(github.Config{Base: m.APIBase, Token: cfg.Token, Proxy: cfg.Proxy})
	if err != nil {
		res.Error = err.Error()
		return res, state
	}
	if m.sleep != nil {
		client.Sleep = m.sleep
	}

	commit := strings.TrimSpace(rollback)
	if commit == "" {
		commit, err = client.LatestCommit(ctx, cfg.Repo, cfg.Ref)
		if err != nil {
			m.fail(ctx, res, err)
			res.Note = client.RateLimitNote()
			return res, state
		}
	}
	res.Commit = commit

	sameRepo := state.Repo != "" && state.Repo == cfg.Repo
	head := state.Head
	if head == "" {
		// A manifest written before Head existed: the applied commit was the
		// head then.
		head = state.Commit
	}
	if rollback == "" && sameRepo && commit == head {
		res.Status = StatusUnchanged
		res.Note = client.RateLimitNote()
		return res, state
	}

	m.setPhase("下载规则包")
	archive, err := client.Tarball(ctx, cfg.Repo, commit)
	if err != nil {
		m.fail(ctx, res, err)
		res.Note = client.RateLimitNote()
		return res, state
	}

	m.setPhase("校验规则")
	targets, err := mapTree(archive)
	if err != nil {
		m.fail(ctx, res, err)
		return res, state
	}

	m.setPhase("比对归属")
	repoChanged := state.Repo != "" && state.Repo != cfg.Repo
	plan, err := planApply(m.lib, state, targets, repoChanged)
	if err != nil {
		m.fail(ctx, res, err)
		return res, state
	}

	if ctx.Err() != nil {
		m.fail(ctx, res, ctx.Err())
		return res, state
	}
	m.setPhase("写入规则库")
	if err := m.lib.ApplyRemote(plan.writes, plan.removes); err != nil {
		m.fail(ctx, res, err)
		return res, state
	}

	res.Status = StatusSynced
	res.Added, res.Updated, res.Deleted, res.Skipped = plan.added, plan.updated, plan.deleted, plan.skipped
	res.SkippedFiles = plan.skips
	res.Note = client.RateLimitNote()

	oldHead := state.Head
	if oldHead == "" {
		oldHead = state.Commit
	}
	if sameRepo {
		state.PreviousCommit = state.Commit
	} else {
		if plan.released > 0 {
			res.Note = joinMessage(res.Note, fmt.Sprintf("规则源仓库已更换：%d 个旧同步文件保留为普通实例文件", plan.released))
		}
		state.PreviousCommit = ""
	}
	state.Repo, state.Ref, state.Commit = cfg.Repo, cfg.Ref, commit
	if rollback == "" {
		// A normal pass applies the head it just fetched.
		state.Head = commit
	} else {
		// A rollback applies an older commit; the head stays what the last
		// check saw, so the same head does not re-apply it.
		state.Head = oldHead
	}
	state.Files = plan.final
	state.SyncedAt = m.now()
	if state.PreviousCommit == state.Commit {
		state.PreviousCommit = ""
	}
	return res, state
}

func (m *Manager) snapshot() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.state
	state.Files = append([]File(nil), m.state.Files...)
	return state
}

func (m *Manager) setPhase(phase string) {
	m.mu.Lock()
	if m.running {
		m.phase = phase
	}
	m.mu.Unlock()
}

// fail records a pass error, or marks the pass canceled when the context was
// the cause. A cancellation is never reported as a GitHub failure.
func (m *Manager) fail(ctx context.Context, res *Result, err error) {
	if ctx.Err() != nil {
		res.Status = StatusCanceled
		res.Error = "已取消"
		return
	}
	res.Error = err.Error()
}

func (m *Manager) persist(state State) error {
	if err := os.MkdirAll(m.stateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.stateDir, ".state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(m.stateDir, stateFileName))
}

// retryDelays is the automatic check's backoff after consecutive failed
// passes, in minutes: 1, 2, 5, 10, then every 15. A failure should not wait a
// full interval to be retried, and should not hammer the remote either.
var retryDelays = []time.Duration{
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute,
}

// retryDelay is the wait after failures consecutive failed passes (1-based).
func retryDelay(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	i := failures - 1
	if i >= len(retryDelays) {
		i = len(retryDelays) - 1
	}
	return retryDelays[i]
}

// due says whether the automatic check should run: never when the interval is
// off; after a failed pass it retries on the backoff schedule; otherwise once
// the last check is older than the interval.
func due(state State, interval time.Duration, now time.Time) bool {
	if interval <= 0 {
		return false
	}
	last := state.LastCheckAt
	if last.IsZero() {
		return true
	}
	wait := interval
	if state.LastResult != nil && state.LastResult.Status == StatusFailed && state.ConsecutiveFailures > 0 {
		wait = retryDelay(state.ConsecutiveFailures)
	}
	return !now.Before(last.Add(wait))
}

func auditNote(cfg Config, res *Result) string {
	commit := shortCommit(res.Commit)
	switch res.Status {
	case StatusSynced:
		note := fmt.Sprintf("%s@%s：新增 %d，更新 %d，删除 %d，跳过 %d", cfg.Repo, commit, res.Added, res.Updated, res.Deleted, res.Skipped)
		if res.Rollback != "" {
			note = fmt.Sprintf("%s@%s（回退）：新增 %d，更新 %d，删除 %d，跳过 %d", cfg.Repo, commit, res.Added, res.Updated, res.Deleted, res.Skipped)
		}
		if res.Note != "" {
			note += "；" + res.Note
		}
		return note
	case StatusUnchanged:
		return fmt.Sprintf("%s@%s：无变化", cfg.Repo, commit)
	case StatusCanceled:
		return fmt.Sprintf("%s：同步已取消", cfg.Repo)
	default:
		return fmt.Sprintf("%s：同步失败：%s", cfg.Repo, res.Error)
	}
}

func shortCommit(commit string) string {
	if len(commit) > 8 {
		return commit[:8]
	}
	return commit
}

func joinMessage(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "；" + b
	}
}
