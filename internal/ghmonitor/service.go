package ghmonitor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zops/github"
)

const (
	initialDelay = 20 * time.Second
	tickInterval = 30 * time.Second
	// snippetCap is the notification field cap; the lead journal keeps the
	// rule's own excerpt, which is already capped at 500 bytes upstream.
	snippetCap = 500
)

var ErrQueryNotFound = errors.New("查询不存在")

// Notifier is the narrow seam the service needs. The notify engine may be
// absent in tests or when the instance has no notification config; nil means
// "no push", never "drop the lead".
type Notifier interface {
	EmitSnapshot(notify.Snapshot)
}

// Options carries the process-owned pieces. Base is empty in production and
// points at a local server in tests; Bin/Args/Timeout drive the audit gate.
type Options struct {
	Base     string
	Bin      string
	Args     []string
	Timeout  time.Duration
	Notifier Notifier
}

// Service is the instance-level monitor. Its state is instance state, never
// engagement state: a lead is a clue until an operator judges it.
type Service struct {
	dataDir string
	opts    Options

	mu           sync.RWMutex
	cfg          Config
	tokens       []github.Token
	pool         *github.Pool
	running      bool
	lastRun      time.Time
	lastError    string
	cancel       context.CancelFunc
	done         chan struct{}
	baseCtx      context.Context
	notifier     Notifier
	initialDelay time.Duration
	tickInterval time.Duration

	stateMu  sync.Mutex
	state    *github.State
	stateErr error

	rulesMu  sync.Mutex
	rules    *RuleSet
	rulesErr error

	storeMu sync.Mutex
}

// New opens the instance monitor. A corrupt state file is not a constructor
// failure: the service stays available so the console can name the problem,
// and the background loop is paused until the file is repaired.
func New(dataDir string, opts Options) (*Service, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("GitHub 监控数据目录为空")
	}
	dir := filepath.Join(dataDir, GitHubDir)
	if err := mkdirPrivate(dir); err != nil {
		return nil, err
	}
	cfg, err := LoadConfig(dataDir)
	if err != nil {
		return nil, err
	}
	state, stateErr := github.LoadState(statePath(dataDir))
	if stateErr != nil {
		// github.LoadState returns nil on a corrupt file. Keep an empty in-memory
		// state only so Status can project it; no pass is allowed to save it.
		state = &github.State{Version: github.StateVersion, Queries: map[string]github.QueryState{}}
	}
	tokens, _ := LoadTokens(dataDir)
	rules, rulesErr := LoadRules(dataDir)
	s := &Service{
		dataDir:      dataDir,
		opts:         opts,
		cfg:          cfg,
		tokens:       tokens,
		pool:         github.NewPool(tokens),
		state:        state,
		stateErr:     stateErr,
		rules:        rules,
		rulesErr:     rulesErr,
		notifier:     opts.Notifier,
		baseCtx:      context.Background(),
		initialDelay: initialDelay,
		tickInterval: tickInterval,
	}
	return s, nil
}

func mkdirPrivate(dir string) error {
	if err := mkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建 GitHub 数据目录失败：%w", err)
	}
	return nil
}

func statePath(dataDir string) string {
	return filepath.Join(dataDir, GitHubDir, "state.json")
}

// Config returns a copy. The background loop reads it on every tick, so a
// settings/query save takes effect without a restart.
func (s *Service) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConfig(s.cfg)
}

// UpdateSettings applies only the carried fields.
func (s *Service) UpdateSettings(enabled *bool, interval *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneConfig(s.cfg)
	if enabled != nil {
		next.Enabled = *enabled
	}
	if interval != nil {
		next.IntervalMinutes = *interval
	}
	return s.saveConfigLocked(next)
}

// AddQuery validates and appends one query, minting an id when the caller
// did not supply one.
func (s *Service) AddQuery(in github.Query) (github.Query, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneConfig(s.cfg)
	q := normalizeQuery(in)
	if q.ID == "" {
		q.ID = newQueryID()
	}
	if err := validateQuery(q, true); err != nil {
		return github.Query{}, err
	}
	if len(next.Queries) >= maxQueries {
		return github.Query{}, fmt.Errorf("查询最多 %d 条", maxQueries)
	}
	for _, old := range next.Queries {
		if old.ID == q.ID {
			return github.Query{}, fmt.Errorf("查询 ID %s 已存在", q.ID)
		}
	}
	next.Queries = append(next.Queries, q)
	if err := s.saveConfigLocked(next); err != nil {
		return github.Query{}, err
	}
	return q, nil
}

// UpdateQuery replaces one saved query. Its id is fixed by the URL.
func (s *Service) UpdateQuery(id string, in github.Query) (github.Query, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneConfig(s.cfg)
	idx := -1
	for i, old := range next.Queries {
		if old.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return github.Query{}, ErrQueryNotFound
	}
	q := normalizeQuery(in)
	q.ID = id
	if err := validateQuery(q, true); err != nil {
		return github.Query{}, err
	}
	next.Queries[idx] = q
	if err := s.saveConfigLocked(next); err != nil {
		return github.Query{}, err
	}
	return q, nil
}

// RemoveQuery drops one query. Its seen keys stay in state: re-adding the
// same query must not silently re-notify every historical hit.
func (s *Service) RemoveQuery(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneConfig(s.cfg)
	idx := -1
	for i, old := range next.Queries {
		if old.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrQueryNotFound
	}
	next.Queries = append(next.Queries[:idx], next.Queries[idx+1:]...)
	return s.saveConfigLocked(next)
}

func (s *Service) saveConfigLocked(next Config) error {
	if err := SaveConfig(s.dataDir, next); err != nil {
		return err
	}
	s.cfg = next
	return nil
}

func cloneConfig(in Config) Config {
	out := in
	out.Queries = append([]github.Query(nil), in.Queries...)
	return out
}

func newQueryID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "q_" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("q_%d", time.Now().UnixNano())
}

// StatusView is the console's live/runtime projection.
type StatusView struct {
	Running    bool          `json:"running"`
	LastRun    time.Time     `json:"last_run,omitempty"`
	LastError  string        `json:"last_error,omitempty"`
	StateError string        `json:"state_error,omitempty"`
	RulesError string        `json:"rules_error,omitempty"`
	Queries    []QueryStatus `json:"queries"`
}

// QueryStatus is one query's saved fields plus its monitoring state. Hits is
// the size of the seen set; it is a workload number, not a finding count.
type QueryStatus struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Syntax    string      `json:"syntax"`
	Kind      github.Kind `json:"kind"`
	Limit     int         `json:"limit"`
	Notify    bool        `json:"notify"`
	Baseline  bool        `json:"baseline"`
	LastRun   time.Time   `json:"last_run,omitempty"`
	LastError string      `json:"last_error,omitempty"`
	Hits      int         `json:"hits"`
}

// Status folds the live pass, the last outcome and every query's state.
func (s *Service) Status() StatusView {
	s.mu.RLock()
	view := StatusView{
		Running: s.running, LastRun: s.lastRun, LastError: s.lastError,
		Queries: make([]QueryStatus, 0, len(s.cfg.Queries)),
	}
	queries := cloneConfig(s.cfg).Queries
	s.mu.RUnlock()
	s.stateMu.Lock()
	stateErr := s.stateErr
	states := s.state.Queries
	s.stateMu.Unlock()
	if stateErr != nil {
		view.StateError = stateErr.Error()
	}
	view.RulesError = s.RulesError()
	for _, q := range queries {
		qs := states[q.ID]
		view.Queries = append(view.Queries, QueryStatus{
			ID: q.ID, Name: q.Name, Syntax: q.Syntax, Kind: q.Kind, Limit: q.Limit,
			Notify: q.Notify, Baseline: qs.Baseline, LastRun: qs.LastRun,
			LastError: qs.LastError, Hits: len(qs.Seen),
		})
	}
	return view
}

// Start checks the saved interval every 30s. Like kbsource, the automatic
// pass is single-flight and reads the settings fresh on every tick.
func (s *Service) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	s.baseCtx = ctx
	delay, tick := s.initialDelay, s.tickInterval
	s.mu.Unlock()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		cfg := s.Config()
		if cfg.Enabled && due(s.LastRun(), time.Duration(cfg.IntervalMinutes)*time.Minute, time.Now()) {
			s.RunNow()
		}
		timer.Reset(tick)
	}
}

// LastRun is the last pass's start time, including a pass that failed. It is
// used for due so a failed pass does not spin every 30 seconds.
func (s *Service) LastRun() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastRun
}

// RunNow starts one pass and returns false when one is already in flight. It
// never waits for the network work, so an HTTP handler cannot be held by a
// slow GitHub response.
func (s *Service) RunNow() bool {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.running = true
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	s.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			cancel()
			s.mu.Lock()
			s.running, s.cancel = false, nil
			s.mu.Unlock()
		}()
		s.run(ctx)
	}()
	return true
}

// Cancel stops the current pass. Nothing is retried on its behalf.
func (s *Service) Cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || s.cancel == nil {
		return false
	}
	s.cancel()
	return true
}

// Running reports whether a pass is in flight.
func (s *Service) Running() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

// Wait blocks until the current pass finishes. Tests use it; the console
// polls Status instead.
func (s *Service) Wait() {
	s.mu.RLock()
	done := s.done
	s.mu.RUnlock()
	if done != nil {
		<-done
	}
}

func (s *Service) run(ctx context.Context) {
	started := time.Now()
	err := s.runPass(ctx, s.Config())
	s.mu.Lock()
	s.lastRun = started
	s.lastError = ""
	if err != nil {
		s.lastError = err.Error()
	}
	s.mu.Unlock()
}

func (s *Service) runPass(ctx context.Context, cfg Config) error {
	s.stateMu.Lock()
	stateErr := s.stateErr
	working := cloneState(s.state)
	s.stateMu.Unlock()
	if stateErr != nil {
		return fmt.Errorf("GitHub 监控状态文件损坏，监控已暂停：%w", stateErr)
	}

	tokens, err := LoadTokens(s.dataDir)
	if err != nil {
		return err
	}
	if len(tokens) == 0 {
		return errors.New("未配置 GitHub 令牌：先在令牌页添加至少一个令牌")
	}
	pool := github.NewPool(tokens)
	client, err := github.New(github.Config{Base: s.opts.Base, Proxy: cfg.Proxy, Pool: pool})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.tokens, s.pool = tokens, pool
	s.mu.Unlock()

	// The console edits rules while a pass may be in flight; take the enabled
	// set once per pass so a save never tears the run mid-query.
	rules, err := s.EffectiveRules()
	if err != nil {
		return err
	}

	mon := &github.Monitor{
		Client: client,
		Rules:  rules,
		State:  &working,
	}
	var errs []string
	for _, q := range cfg.Queries {
		if err := ctx.Err(); err != nil {
			errs = append(errs, "巡检已取消")
			break
		}
		res, err := mon.Run(ctx, q)
		if err != nil {
			errs = append(errs, fmt.Sprintf("查询 %s：%v", q.Name, err))
			continue
		}
		for _, f := range res.New {
			if err := s.Record(f); err != nil {
				errs = append(errs, fmt.Sprintf("记录线索 %s 失败：%v", f.ID, err))
			}
			s.notifyFinding(f, q)
		}
	}
	s.stateMu.Lock()
	s.state = &working
	saveErr := working.Save(statePath(s.dataDir))
	s.stateMu.Unlock()
	if saveErr != nil {
		errs = append(errs, saveErr.Error())
	}
	return joinMessage(errs...)
}

// RebuildBaseline clears the baseline flag for one query (empty = all) and
// saves state. The next pass repopulates seen keys without pushing anything;
// already-seen keys are deliberately kept.
func (s *Service) RebuildBaseline(queryID string) error {
	if s.Running() {
		return errors.New("巡检进行中，稍后再重置基线")
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.stateErr != nil {
		return fmt.Errorf("GitHub 监控状态文件损坏，无法重置基线：%w", s.stateErr)
	}
	if queryID != "" {
		known := false
		for _, q := range s.Config().Queries {
			if q.ID == queryID {
				known = true
				break
			}
		}
		if !known {
			return ErrQueryNotFound
		}
	}
	for id, qs := range s.state.Queries {
		if queryID != "" && id != queryID {
			continue
		}
		qs.Baseline = false
		qs.LastError = ""
		s.state.Queries[id] = qs
	}
	return s.state.Save(statePath(s.dataDir))
}

func cloneState(in *github.State) github.State {
	out := github.State{Version: in.Version, Queries: map[string]github.QueryState{}}
	for id, qs := range in.Queries {
		next := github.QueryState{
			Baseline: qs.Baseline, LastRun: qs.LastRun, LastError: qs.LastError,
			Seen: make(map[string]time.Time, len(qs.Seen)),
		}
		for key, at := range qs.Seen {
			next.Seen[key] = at
		}
		out.Queries[id] = next
	}
	return out
}

// notifyFinding is the single decision point for the github_finding event.
// The passing baseline produces no findings; an operator-disabled query
// never pushes even when the monitor records a new lead.
func (s *Service) notifyFinding(f github.Finding, q github.Query) {
	notifier := s.notifier
	if notifier == nil || !shouldNotify(f, q) {
		return
	}
	notifier.EmitSnapshot(findingSnapshot(f))
}

func shouldNotify(f github.Finding, q github.Query) bool {
	return q.Notify && f.Status == github.StatusNew
}

func findingSnapshot(f github.Finding) notify.Snapshot {
	return notify.Snapshot{
		Kind:      notify.EventGitHubFinding,
		RefID:     f.ID,
		ProjectID: "",
		Title:     f.Repo + " · " + f.Path,
		Summary:   f.RuleName + " · 第 " + fmt.Sprint(f.Line) + " 行",
		Severity:  f.Severity,
		Details: []notify.Detail{
			{Key: "category", Label: "类别", Value: f.Category},
			{Key: "rule", Label: "规则", Value: f.RuleName},
			{Key: "severity", Label: "级别", Value: f.Severity},
			{Key: "repo", Label: "仓库", Value: f.Repo},
			{Key: "path", Label: "路径", Value: f.Path},
			{Key: "commit", Label: "提交", Value: f.SHA},
			{Key: "url", Label: "链接", Value: f.URL},
			{Key: "snippet", Label: "命中片段", Value: clipUTF8(f.Context, snippetCap)},
			{Key: "secret", Label: "原值", Value: f.Secret},
			{Key: "audit", Label: "审计结论", Value: ""},
		},
	}
}

func clipUTF8(value string, max int) string {
	if max <= 0 || len(value) <= max {
		if max <= 0 {
			return ""
		}
		return value
	}
	cut := max
	for cut > 0 && !utf8Start(value[cut]) {
		cut--
	}
	return value[:cut]
}

func utf8Start(b byte) bool { return b&0xc0 != 0x80 }

func due(last time.Time, interval time.Duration, now time.Time) bool {
	if interval <= 0 {
		return false
	}
	return last.IsZero() || !now.Before(last.Add(interval))
}

func joinMessage(msgs ...string) error {
	parts := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		if strings.TrimSpace(msg) != "" {
			parts = append(parts, msg)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return errors.New(strings.Join(parts, "；"))
}
