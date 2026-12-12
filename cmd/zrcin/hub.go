// The hub is the instance: it owns the open projects, builds one API server and
// one decider per project, and routes /p/<id>/ to the right one.
//
// Routing is a plain handler rather than a registered ServeMux tree so that a
// project created at runtime is reachable immediately, without mutating a live
// mux.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zrcin/internal/aopexec"
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	"github.com/c1ayooo/4zrcin/internal/bundle"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/decider"
	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/fleet"
	"github.com/c1ayooo/4zrcin/internal/ghmonitor"
	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/imhub"
	"github.com/c1ayooo/4zrcin/internal/ioa"
	"github.com/c1ayooo/4zrcin/internal/kb"
	"github.com/c1ayooo/4zrcin/internal/kbsource"
	"github.com/c1ayooo/4zrcin/internal/llmroute"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/planner"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/report"
	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/c1ayooo/4zrcin/internal/rulesource"
	"github.com/c1ayooo/4zrcin/internal/rulesync"
	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/c1ayooo/4zrcin/internal/settings"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/verifier"
	"github.com/c1ayooo/4zrcin/internal/vulnlib"
	"github.com/c1ayooo/4zrcin/internal/web"
	"github.com/chainreactors/cyber/exts/4zfence/globalfence"
	"google.golang.org/protobuf/types/known/anypb"
)

type hubConfig struct {
	DataDir string
	Nodes   *node.Registry
	// APIBase is this console's own URL. The commander session calls the
	// control-plane API with it (D78).
	APIBase string
	// InstanceSecret is the instance's JWT signing key. The local host does
	// not get the operator's session credential: zrcin derives the scoped
	// agent token from the secret and puts that in the host environment
	// instead, so no harness session (commander or executor) can reach the
	// operator-only routes (D109).
	InstanceSecret string
	// RouterRelay is the 4zrouter relay the control plane publishes the Hub
	// access port on; RouterJoinHost is the relay-visible host:port executors
	// dial (empty when no relay is configured).
	RouterRelay    string
	RouterJoinHost string
	// NodeBin is this instance's cyber-scan build, uploaded to a target before
	// an SSH deploy runs its join command.
	NodeBin string
	// Collab issues the per-run participant tokens. It is process-local: a
	// token belongs to a live run, and a restart ends that run.
	Collab *collab.Registry
	// SessionEnv is the path to the shell init the host sessions source
	// (BASH_ENV/ENV). It has no credential: it exports the caller's own token
	// from its case directory at shell start.
	SessionEnv string
	// LocalHost is the `aiscan web` this process started. A settings change
	// restarts it so the local node picks up the new model without a zrcin restart.
	LocalHost *host.Host

	// ReportEval mounts the report-eval command's operator-only endpoints
	// (POST /api/eval/seed, POST /api/eval/report) on every project. It is
	// the -report-eval startup flag and belongs on an isolated
	// temporary-data-dir instance only: with it on, the command can seed
	// synthetic facts and spend the instance's model budget.
	ReportEval bool

	// IOA tails the local host's IOA space and stores v1 application records
	// for the console. It is read-only and optional (nil when not started).
	IOA *ioa.Observer
	// GitHub carries the audit gate settings from main into the instance-level
	// monitor. No token or credential is part of this struct.
	GitHub      ghmonitor.Options
	Timeout     time.Duration
	MaxEvidence int
	Scope       string
	Skills      []string
	SkillsDir   string
	MaxRuns     int
	// MaxWorkers caps live intent runs across all projects (0 = uncapped):
	// the instance-wide counterpart of a per-project run cap (docs/17 §3.5).
	MaxWorkers  int
	IdleTimeout time.Duration
	KB          *kb.Library
	KBDir       string
	Debounce    time.Duration
	Heartbeat   time.Duration
	// RoundTimeout bounds one commander round's wall clock (0 = unbounded): the
	// wake loop serves rounds one at a time, so a round that never ends queues
	// every decision behind it (D91).
	RoundTimeout   time.Duration
	NoDecider      bool
	DefaultProject string
}

// kit is one project's runtime: its server, its routes, its decider and the
// switch that stops all of them when the project is deleted.
type kit struct {
	recoveryErr error
	proj        *project.Project
	srv         *api.Server
	mux         *http.ServeMux
	dec         *decider.Runner
	cancel      context.CancelFunc
	// ctx is the project's own context: the run-window watcher and the other
	// per-project loops die with it (delete cancels, instance exit ends all).
	ctx context.Context
	// assets is the project's own asset library (docs/assets.md); nil on an
	// open failure. Delete closes it before removing the directory — an open
	// SQLite handle keeps the tree alive on Windows.
	assets *assetsmirror.Service
	// assetBackfillDone closes when the boot backfill goroutine returns; nil
	// when no pass was armed. Teardown waits on it before closing the library
	// or removing the project directory.
	assetBackfillDone <-chan struct{}
}

type hub struct {
	auxiliaryGate *executor.Gate
	cfg           hubConfig
	// herald is the release beacon adapter. It reports current/latest version
	// and prepares a verified artifact; it never replaces the running binary.
	herald   *updateService
	mgr      *project.Manager
	ctx      context.Context
	settings *settings.Store
	rules    *rules.Store
	// ruleSource is the remote rule source manager (rules_source_api.go); nil
	// when the library or the instance settings are unavailable.
	ruleSource *rulesource.Manager
	// kbSource is the remote world-knowledge source manager (kb_source_api.go);
	// nil when the knowledge library or the instance settings are unavailable.
	kbSource *kbsource.Manager
	// rulesSync mirrors the instance rule library into full-engine nodes and
	// keeps one result per node. nil when the instance has no registry or no
	// library (tests, fleet-only starts): the status projection then reports
	// every node as unreported, and the triggers in rules_sync_wiring.go stay
	// unregistered.
	rulesSync *rulesync.Delivery
	vulns     *vulnlib.Library
	// vulnQuarantine is the index this start moved aside because it could not be
	// parsed (startup, not a live failure). It is served with the project index
	// so the console can say it; nil means this start quarantined nothing.
	vulnQuarantine *vulnQuarantine
	static         http.Handler
	// probe answers "is this node actually reachable" for the 态势 page; it is
	// cached for a few seconds.
	probe *nodeProber
	// egress answers "can this machine still get out through the saved tool
	// egress" for the settings page. It runs a throwaway scan process with a
	// probe-only document and caches the result; nil means every probe is an
	// error the page reports, never a red light.
	egress *egressProber
	// route is the LLM account-chain switch manager (llm_route.go). nil in
	// tests and fleet-only starts: every route touch must nil-check it.
	route *routeManager

	mu         sync.RWMutex
	kits       map[string]*kit
	dispatchMu sync.Mutex
	// transferMu serialises export/import with project deletion. Export walks a
	// quiesced directory and deletion removes it; running both at once would let
	// each see a tree the other is changing.
	transferMu sync.Mutex
	// Runtime patches merge omitted fields with the last save. Keep the read,
	// persistence and live concurrency update in the same critical section.
	runtimeSettingsMu sync.Mutex
	settingsApplyMu   sync.Mutex

	// ioaClients are per host: the embedded IOA server is on the same endpoint
	// as AOP, but its space/sender/target ids are resolved lazily and cached.
	ioaMu      sync.Mutex
	ioaClients map[string]*ioa.Client
	ioaSources map[string]*ioa.Observer
	ioaChanges ioaChangeSignal

	// modelLimits is what the last /api/models probe learned about each model's
	// max_output_tokens. It exists so a saved max_tokens is clamped to what the
	// model actually accepts; an empty map simply means "not detected yet".
	modelLimitsMu sync.Mutex
	modelLimits   map[string]int
	// IM 通知：notifyStore 持通道配置（data/notify.json），notifier 是投递引擎。
	// 两者都可能为 nil（配置文件不可写时降级为无通知，控制台相应报错）。
	notifyStore *notify.Store
	deliveryLog *deliveryLog
	notifier    *notify.Engine
	// im 是双向 IM 网关：平台长连接/回调收消息，入站走项目的助手回合。
	im *imhub.Hub
	// gh 是实例级 GitHub 情报监控；ghErr 说明为什么这次启动没有它，接口据此
	// 回 503 而不是把一个未初始化的服务当成空数据。
	gh    *ghmonitor.Service
	ghErr string
}

func newHub(ctx context.Context, cfg hubConfig, mgr *project.Manager,
	st *settings.Store, lib *rules.Store, vulns *vulnlib.Library) *hub {
	// The review/report gate is instance-wide and its capacity is a persisted
	// runtime setting. It is created once here and only resized afterwards: the
	// verifier and report generators capture the pointer, so replacing it on a
	// settings save would keep routing new work through the old gate.
	auxCapacity := 1
	if st != nil {
		auxCapacity = st.RuntimeSettings().AuxiliaryConcurrency
	}
	// IM 通知（docs/notify.md）：配置在 data/notify.json，引擎是 hub 生命周期内的
	// 一个 goroutine。打不开配置只降级为无通知，不阻断控制台启动。
	var notifyStore *notify.Store
	var notifier *notify.Engine
	ns, notifyErr := notify.OpenStore(filepath.Join(cfg.DataDir, "notify.json"))
	if notifyErr != nil {
		log.Printf("notify: 通知配置不可用：%v（本次启动没有 IM 推送）", notifyErr)
	} else {
		notifyStore = ns
		names := func(projectID string) string {
			if p := mgr.Get(projectID); p != nil {
				return p.Name
			}
			return ""
		}
		notifier = notify.NewEngine(ns, names, notifyLink(cfg.APIBase))
		// 投递历史随项目落 JSONL（项目删除即消失；实例级事件落实例根），
		// 重启不再清空——历史是操作员要留的，不是引擎调度态。
		notifier.Sink = newDeliveryLog(
			filepath.Join(cfg.DataDir, "notify-deliveries.jsonl"),
			func(projectID string) string {
				if p := mgr.Get(projectID); p != nil {
					return p.Dir
				}
				return ""
			},
			func() []string {
				var dirs []string
				for _, p := range mgr.All() {
					dirs = append(dirs, p.Dir)
				}
				return dirs
			},
		)
		go notifier.Run(ctx, 3)
	}
	h := &hub{
		auxiliaryGate: executor.NewGate(auxCapacity),
		cfg:           cfg,
		herald:        newUpdateService(cfg.DataDir),
		mgr:           mgr,
		ctx:           ctx,
		settings:      st,
		rules:         lib,
		vulns:         vulns,
		static:        web.Static(),
		probe:         newNodeProber(cfg.Nodes),
		egress:        newEgressProber(egressBinary(cfg.LocalHost), egressDocument(st)),
		kits:          map[string]*kit{},
		ioaClients:    map[string]*ioa.Client{},
		modelLimits:   map[string]int{},
		notifyStore:   notifyStore,
		notifier:      notifier,
		deliveryLog:   notifier.Sink.(*deliveryLog),
	}
	// IM 双向网关：业务层调用项目的助手回合，配置沿用 notify.json 的 im_bot 段。
	h.im = imhub.New(ctx, notifyStore,
		func(projectID, text string) (imhub.TurnResult, error) {
			k := h.kit(projectID)
			if k == nil || k.srv == nil {
				return imhub.TurnResult{}, fmt.Errorf("项目 %s 未加载", projectID)
			}
			runID, err := k.srv.StartConsoleRound(text)
			if err != nil {
				return imhub.TurnResult{}, err
			}
			turn, err := k.srv.AwaitConsoleRound(runID, 3*time.Minute)
			if err != nil {
				return imhub.TurnResult{}, err
			}
			return imhub.TurnResult{Reply: turn.Reply, DraftIDs: turn.DraftIDs}, nil
		},
		func() []imhub.ProjectOption {
			out := make([]imhub.ProjectOption, 0)
			for _, p := range mgr.All() {
				out = append(out, imhub.ProjectOption{ID: p.ID, Name: p.Name})
			}
			return out
		},
		cfg.DataDir)
	// The rule mirror (internal/rulesync): library writes push to every
	// full-engine node, a node coming back online reconciles at once. nil
	// without a registry or library; the local node is excluded there — it
	// reads the library directory directly.
	h.rulesSync = assembleRulesSync(ctx, cfg, lib)
	// The remote rule source (docs/rules.md): the shell's own package, mounted
	// at /api/rules/source. It writes through the rule library's validated
	// batch, so the node's existing hot reload is the only consumer. The audit
	// line lands in the instance operator-actions.jsonl.
	if lib != nil && st != nil {
		m, err := rulesource.New(ctx, lib, filepath.Join(cfg.DataDir, "rules-source"),
			func(action, note string) error { return settings.RecordOperatorAction(cfg.DataDir, action, note) })
		if err != nil {
			log.Printf("rules-source: %v", err)
		} else {
			h.ruleSource = m
			go m.Run(ctx, h.ruleSourceConfig)
		}
	}
	// The remote knowledge source (docs/kb.md): mounted at /api/kb/source.
	// It writes through the knowledge library's validated remote-layer batch;
	// the merged snapshot (and every case copy) picks the entries up at once.
	// Audit lines land in the instance operator-actions.jsonl, like the rule
	// source. A nil library (tests, reduced starts) leaves it unavailable.
	if cfg.KB != nil && st != nil {
		m, err := kbsource.New(ctx, cfg.KB, filepath.Join(cfg.DataDir, "kb-source"),
			func(action, note string) error { return settings.RecordOperatorAction(cfg.DataDir, action, note) })
		if err != nil {
			log.Printf("kb-source: %v", err)
		} else {
			h.kbSource = m
			go m.Run(ctx, h.kbSourceConfig)
		}
	}
	// GitHub 情报（docs/gh.md）：实例级巡检、线索账与审计门。打不开配置只让
	// 这组接口回 503，不阻断控制台和项目启动；巡检循环由 main 在实例启动后拉起。
	if cfg.DataDir != "" && st != nil {
		opts := cfg.GitHub
		opts.Notifier = notifier
		m, err := ghmonitor.New(cfg.DataDir, opts)
		if err != nil {
			h.ghErr = err.Error()
			log.Printf("github: 监控不可用：%v", err)
		} else {
			h.gh = m
		}
	} else {
		h.ghErr = "GitHub 监控不可用：实例数据目录或设置存储未初始化"
	}
	// The account-chain switch manager. Its precondition and dormancy live in
	// llm_route.go; here it only gets the pieces the hub already owns: the
	// settings store, the model-label refresh, and the gateway-error
	// classifier (one table, internal/api).
	if st != nil {
		classify := func(text string) llmroute.Failure {
			return llmroute.FailureFromClass(api.ClassifyProviderErrorText(text).String())
		}
		pauseAll := func(class, reason string) {
			h.mu.RLock()
			for _, k := range h.kits {
				k.srv.PauseForGatewayFailure(class, reason)
			}
			h.mu.RUnlock()
		}
		h.route = newRouteManager(ctx, st, cfg, nil, classify, h.applyModelState, pauseAll, nil)
	}
	return h
}

// egressDocument guards the nil store: a hub built without settings (tests,
// fleet-only starts) still serves a page that reports the probe as unavailable.
func egressDocument(st *settings.Store) func() ([]byte, error) {
	if st == nil {
		return nil
	}
	return st.EgressProbeDocument
}

// rememberModelLimits merges one /models catalogue into the cache.
func (h *hub) rememberModelLimits(limits map[string]int) {
	if len(limits) == 0 {
		return
	}
	h.modelLimitsMu.Lock()
	if h.modelLimits == nil {
		h.modelLimits = map[string]int{}
	}
	for id, n := range limits {
		h.modelLimits[id] = n
	}
	h.modelLimitsMu.Unlock()
}

// modelOutputLimit is the detected max_output_tokens for a model, or 0 when it
// has not been detected (Anthropic does not publish one).
func (h *hub) modelOutputLimit(model string) int {
	h.modelLimitsMu.Lock()
	defer h.modelLimitsMu.Unlock()
	return h.modelLimits[strings.TrimSpace(model)]
}

// clampMaxTokens applies the model's upper bound to an explicitly configured
// max_tokens. Zero means "not set" and stays zero: the harness/provider default
// then applies, which is already within the model's limit.
func (h *hub) clampMaxTokens(m settings.Model) settings.Model {
	limit := h.modelOutputLimit(m.Model)
	if limit > 0 && m.MaxTokens > limit {
		log.Printf("settings: max_tokens %d 超过模型 %s 的上限 %d，按上限使用", m.MaxTokens, m.Model, limit)
		m.MaxTokens = limit
	}
	return m
}

// start builds every project that exists at boot.
//
// A project that was running when the previous process died comes up paused: the
// crash sweep inside attachState must converge the dead runs before any work can
// start. Once that reconciliation is done, attachBoot hands the restart-caused
// pause to the watchdog recovery, which clears it and continues the project on its
// own; an explicit pause (operator, commander stop, completion stand-by, or a
// cause-less pause) is a decision and stays paused until the operator resumes it.
func (h *hub) start() {
	for _, p := range h.mgr.All() {
		h.attachBoot(p)
	}
	// IM 长连接在项目装配完成后才启动：入站消息随即能找到项目的助手回合。
	if h.im != nil {
		h.im.Start()
	}
}

// attachBoot is the boot path: it persists the default-paused state first, builds
// the runtime from it, then lets the recovery clear the pauses that a crash
// created.
func (h *hub) attachBoot(p *project.Project) *kit {
	// A cause persisted before the restart still owns the classification: the
	// forced boot pause must not rewrite "commander requested stop" into the
	// manual-pause default. A project that was running at boot gets the restart
	// cause, which is what actually happened — not a manual pause nobody made.
	wasPaused := p.IsPaused()
	if !wasPaused {
		if err := p.SetPausedWithKind(true, project.PauseKindRestart); err != nil {
			log.Printf("project %s: 无法持久化启动暂停状态：%v（本进程仍按暂停启动，恢复后重写）", p.ID, err)
		}
	}
	// The boot reason is the persisted cause's own sentence, not a fixed one: the
	// console shows this prose on the first screen ("why is it stopped"), so a
	// commander stop must not come back as a restart and a cause-less pause must
	// not come back as either. Only an empty kind — which this boot never writes
	// — falls back to "no recorded cause".
	kind := p.PauseKindOf()
	k := h.attachState(p, true, pauseKindReason(kind))
	// Re-apply the persisted cause to the runtime classifier: the console's pause
	// badge and append-and-continue both switch on the machine code.
	if kind != "" {
		k.srv.RestorePauseKind(kind)
	}
	// Recover ran inside attachState, so the orphan rows are already converged.
	// Only a project that was running (or carried last boot's restart marker) is
	// recovered by the watchdog; everything else keeps its pause. A failed boot
	// pause write leaves kind empty, but "it was running before this process
	// started" is itself the restart evidence, so classify the runtime first.
	if !wasPaused || kind == project.PauseKindRestart {
		k.srv.RestorePauseKind(project.PauseKindRestart)
		if k.recoveryErr == nil {
			k.srv.ResumeAfterRestart()
		}
	}
	// The recovery may have resumed the project; the mount check sees the
	// post-recovery state, so a project resumed outside its window starts
	// paused with the run_window cause instead of executing outside it.
	k.srv.CheckRunWindowMount()
	return k
}

// Persisted pause causes (internal/project.Manifest.PauseKind): the hub maps the
// stored machine code to the same operator-facing wording the live pause paths
// use; a restart must not change why the project says it is paused.
const (
	pauseKindCompletionStandby = project.PauseKindCompletionStandby
	pauseKindCommanderStandby  = project.PauseKindCommanderStandby
)

func pauseKindReason(kind string) string {
	switch kind {
	case pauseKindCommanderStandby:
		return "指挥官请求停止项目：操作员确认后点「继续项目」"
	case pauseKindCompletionStandby:
		return "目标已完成，项目待命：新增目标或点「继续项目」后恢复派发"
	case project.PauseKindRestart:
		// The recovery normally clears this pause before the console is served;
		// the sentence stays because a failed manifest write can leave it behind
		// for the operator to resolve.
		return "控制面重启：对账后自动恢复；若仍暂停，确认现场后点「继续项目」"
	case project.PauseKindNotStarted:
		// 只创建: nobody stopped a running engagement — it was chartered and
		// deliberately left dormant. The way out is the explicit start.
		return "新建项目尚未开始：点「继续项目」让指挥官跑第一轮"
	case project.PauseKindRunWindow:
		// The daily window closed while the project ran; the next window open
		// resumes it on its own (internal/api/run_window.go). The sentence is
		// the boot fallback: the live pause carries the exact next-start time.
		return "运行窗口已到暂停时间：到启动时间会自动恢复；也可以手动继续"
	case "", "unrecorded":
		// No stored cause: a manifest written before the codes existed. Saying
		// "the operator paused it" would invent the one fact we do not have.
		return "暂停原因未记录：确认现场后点「继续项目」"
	default:
		return "已暂停（原因码 " + kind + "）：确认现场后点「继续项目」"
	}
}

// attach builds a project's runtime from the manifest pause state. Runtime
// creation (create project, re-open after edits) keeps that state; only the
// boot path (attachBoot) forces a pause.
func (h *hub) attach(p *project.Project) *kit {
	paused := p.IsPaused()
	kind := ""
	reason := ""
	if paused {
		kind = p.PauseKindOf()
		reason = pauseKindReason(kind)
	}
	k := h.attachState(p, paused, reason)
	if paused {
		// Re-apply the persisted cause to the runtime classifier: the console's
		// pause badge and append-and-continue switch on it, never on the prose.
		k.srv.RestorePauseKind(kind)
	}
	// A project mounted outside its window starts paused (run_window); inside
	// the window this is a no-op.
	k.srv.CheckRunWindowMount()
	return k
}

func (h *hub) attachState(p *project.Project, paused bool, pauseReason string) *kit {
	// Each project gets its own context so a delete can stop its decider and
	// watchers without touching its siblings. A hub built without a parent
	// context (tests construct the struct directly) still needs a cancellable
	// child; nil would panic inside context.WithCancel.
	parent := h.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)

	srv := api.New(p.Store, h.cfg.Nodes.Executor(h.cfg.Timeout), p.Dir, p.CaseDir)
	srv.Ctx = ctx
	srv.Project = p
	srv.SetPaused(paused)
	if h.cfg.Nodes != nil {
		srv.LocalNode = h.cfg.Nodes.LocalID()
	}
	// Degraded start (D101): the console is allowed to run while the local
	// host's provider never initialized; dispatch to that host is refused until
	// it is ready (a settings save revives it).
	if h.cfg.LocalHost != nil {
		srv.LocalHostStatus = h.cfg.LocalHost.Status
		// One peak-memory record per settled run: the only way to name a
		// multi-GiB child process (a PoC interpreter) after the fact. Bookkeeping
		// only — nothing is capped or killed (internal/api/proc_peak.go).
		srv.ChildPeaks = h.cfg.LocalHost.ChildPeakRSS
	}
	srv.Collab = h.cfg.Collab
	srv.EvalMode = h.cfg.ReportEval
	if h.settings != nil {
		srv.ModelSettings = func() (string, string, int) { m := h.settings.Effective(); return m.Provider, m.Model, m.ContextWindow }
		// The console assistant round (docs/04) calls the configured model
		// directly, one detached streaming round per operator message. nil
		// (tests, no settings) makes the endpoint answer 503 model_not_configured.
		srv.ModelClient = func() (*modelclient.Client, error) {
			m := h.settings.Effective()
			if m.BaseURL == "" || m.APIKey == "" || m.Model == "" {
				return nil, fmt.Errorf("模型未配置：缺少 BaseURL / APIKey / Model")
			}
			return modelclient.NewWithProvider(m.BaseURL, m.APIKey, m.Model, m.Provider)
		}
		// The planner is a separate role from the commander: one model call
		// over the ledger, no tools, no target access. It exists so a project
		// with free slots and one long run does not leave its capacity unused.
		srv.Planner = &planner.Planner{
			Store: p.Store,
			Capacity: func() (int, int) {
				if srv.Lifecycle == nil {
					return 0, 0
				}
				return srv.Lifecycle.ProjectCapacity()
			},
			Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
				c, err := srv.ModelClient()
				if err != nil {
					return "", "", 0, err
				}
				r, err := c.Complete(ctx, system, user)
				if err != nil {
					return "", "", 0, err
				}
				return r.Content, r.Model, r.Usage.TotalTokens, nil
			},
		}
		// A healthy long run never settles, so pump() will not call the
		// planner again; this ticker is the idle-capacity clock. The planner
		// itself refuses to run while a direction is queued or every slot is
		// busy, and its cooldown bounds the spend.
		go func() {
			t := time.NewTicker(45 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					srv.PlannerTick()
				}
			}
		}()
	}
	// The account-chain manager answers gateway failures before the historic
	// pause path: a handled failure means the chain is switching accounts; an
	// exhausted chain hands the pause back with a truthful reason. nil route
	// (tests, no settings) keeps today's behaviour byte-identical.
	if h.route != nil {
		srv.RouteCurrentKey = h.route.CurrentKey
		srv.RouteFailure = func(keyID, class, msg string) (bool, string) {
			f := llmroute.FailureFromClass(class)
			handled := h.route.HandleFailure(keyID, f, msg)
			if !handled && (f == llmroute.FailureAuth || f == llmroute.FailureQuota || f == llmroute.FailureTimeout) && h.route.exhaustedActive() {
				return false, "账号链上全部可用账号均不可用"
			}
			return handled, ""
		}
		// The model-fault notification rides the same seam pattern: the API
		// layer has no notifier, so the hub delivers. Payload text is built
		// API-side and carries no provider error text.
		srv.ModelFaultPauseNotify = func(title, summary string) {
			if h.notifier == nil {
				return
			}
			h.notifier.Emit(notify.EventModelFaultPause, p.ID, p.ID, title, summary, "high")
		}
	}
	// The webshell ledger's sealer (docs/webshell.md): the key follows the
	// instance secret, so a restart opens what the previous process sealed.
	wireShells(srv, h.cfg.InstanceSecret)
	// The remote-connection ledger's sealer and probe runner (4zops): same
	// instance key, direct-node channel.
	wireOpsConnections(srv, h.cfg.InstanceSecret, h.cfg.RouterRelay, h.cfg.RouterJoinHost, h.cfg.NodeBin)

	// Secret redaction backstop: the gateway key, historic keys and
	// the console token are replaced with *** at the journal/pulse write points.
	// The harness reads provider config from the environment (host env is needed
	// for that), so the secret does reach the host process; the run journal and
	// ledger must not keep a copy of it.
	srv.Secrets = func() []string {
		var out []string
		if token := strings.TrimSpace(h.cfg.InstanceSecret); token != "" {
			// The instance secret is the signing credential; it stays out of
			// run journals. Harness sessions no longer inherit a derived token
			// (each gets its own per-run credential in its case), so there is
			// no second static secret to redact here.
			out = append(out, token)
		}
		if h.settings != nil {
			out = append(out, h.settings.SecretValues()...)
		}
		return out
	}
	srv.SetContextWindow(h.modelContext())
	srv.Timeout = h.cfg.Timeout
	srv.MaxRuns = h.cfg.MaxRuns
	srv.MaxWorkers = h.cfg.MaxWorkers
	// Live overrides: a console save changes these without a restart. A
	// project's own max_runs still wins over InstanceMaxRuns.
	srv.InstanceMaxRuns = h.effectiveMaxRuns
	srv.InstanceMaxWorkers = h.effectiveMaxWorkers
	srv.GlobalRunning = h.globalRunning
	srv.InstanceDispatch = &h.dispatchMu
	srv.IdleTimeout = h.cfg.IdleTimeout
	srv.KBDir = h.cfg.KBDir
	srv.KB = h.cfg.KB
	srv.Description = p.DescriptionText()
	srv.Scope = h.scopeOf(p)
	srv.APIBase = h.cfg.APIBase
	// say is a host-side delivery: the harness already has the inbox, IOA is
	// just its HTTP face. An audit-only or IOA-less host leaves this nil and
	// the API returns 503 instead of pretending it can interrupt.
	srv.Say = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, interrupt, "", false, nil, "", meta)
	}
	// SayEvent carries the message's stable event id into the v1 envelope, so
	// a retried delivery is deduped by identity instead of by retry count.
	srv.SayEvent = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID string, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, interrupt, eventID, false, nil, "", meta)
	}
	// SayEventReply adds the IOA reply edge (refs.messages) when the ledger can
	// name the IOA record this message answers. The edge is transport metadata,
	// so event-id dedupe and the v1 envelope are unchanged.
	srv.SayEventReply = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID, replyTo string, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, interrupt, eventID, false, nil, replyTo, meta)
	}
	// A result message with a chain becomes a task.result record instead of a
	// plain message: the chain is what lets the harness reject cycles and what
	// the observer uses for cross-restart dedupe.
	srv.SayResult = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text, eventID string, chain []string, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, false, eventID, true, chain, "", meta)
	}
	srv.Skills = h.cfg.Skills
	srv.SkillsDir = h.cfg.SkillsDir
	// The asset library is the project's own (docs/assets.md): opened with the
	// project, at <项目目录>/assets/assets.db. The handle is structurally
	// scoped — this server cannot reach another project's store. nil on an
	// open failure; this project's asset endpoints answer 503 then.
	assets, assetBackfillDone := attachAssetLibrary(p)
	srv.AssetLibrary = assets
	// The instance red-line Set for the candidate registration review: the
	// saved fence config through scope's WireSet, rebuilt per call so a
	// settings save applies to the next review without a restart.
	if h.settings != nil {
		srv.FenceSet = func() *globalfence.Set {
			if fence, ok := h.settings.Fence(); ok {
				set := fence.WireSet()
				return &set
			}
			return nil
		}
	}
	// Hub 配置视图拨同一条管理端点（设置 → 模型连接的「Hub 实际生效的值」）。
	srv.HubConfigLink = h.settingsOnlineLink
	// 旁路提问次数（每个执行 run 一个预算，docs/04「旁路提问」）：预算的唯一主人是外壳。
	// nil-safe：设置存储未初始化时 Store 侧回默认值，功能不静默关闭。
	srv.SideQuestionQuota = func() int { return h.settings.SideQuestionQuota() }
	if h.cfg.MaxEvidence > 0 {
		srv.Ingest.MaxEvidence = h.cfg.MaxEvidence
	}

	// The verifier and the report generator both re-run a harness in the
	// project's own workspace, so they are per project: a report must never
	// read another engagement's evidence (D7, D26). They go through the same
	// node router as intents — the run records Purpose, not a fake node id.
	if h.cfg.Nodes != nil {
		admitAuxiliary := func(ctx context.Context) (func(), error) {
			return h.auxiliaryGate.Acquire(ctx)
		}
		vExec := srv.DefaultModelExecutor(h.cfg.Nodes.Executor(h.cfg.Timeout))
		// The verifier handles operator-initiated verification runs on demand.
		vf := verifier.New(p.Store, vExec, p.CaseDir)
		vf.ScopeFor = srv.Constraints
		vf.Admit = admitAuxiliary
		vf.Scope = srv.Constraints()
		vf.Timeout = h.cfg.Timeout
		vf.Skills = h.cfg.Skills
		vf.Track = srv.TrackReviewRun
		// 复测是对外执行：窗口关闭与项目暂停都会取消它（与复核 D137 的豁免
		// 相反——复核是操作员触发的只读重证）。取消收口走「无法确认」路径。
		vf.TrackRetest = srv.TrackRetestRun
		// 登记之后再核一次发起闸：窗口恰好关在 202 与登记之间时，取消快照
		// 已经跑过，靠这次核对挡住对外执行。
		vf.RetestGate = srv.RetestGate
		// The review is a run like any other: it writes the same event journal,
		// so the console can show what it executed and what it cost (D138).
		vf.Log = srv.OpenPurposeRunLog
		// The reviewer's injection boundary gets the same journal anchor as the
		// dispatcher's and the commander's: section name plus byte count, never
		// the text, so an audit can tell which version of the paragraph that
		// review read.
		vf.NoteInjected = func(runID, section string, n int) {
			srv.NoteInjected(runID, "boundary", "", n, section)
		}
		// A review must run where the finding was seen; the default node is a
		// fallback for facts whose origin run is gone (docs/14).
		vf.NodeFor = func(f model.Fact) string { return h.factNode(p, f) }
		// A review runs in a fresh, empty directory, so the proof paths in its
		// brief point at bytes it cannot open. Give it the project's read-only
		// surface instead of copying evidence into the run: the registry mints a
		// credential bound to this project and this run, and the console gate
		// admits only facts/evidence/run-events reads with it (auth.go
		// verifierReadAllowed). Without a registry there is no credential, and the
		// reviewer falls back to the host's own tools — the same shape a project
		// with collaboration disabled already has.
		if h.cfg.Collab != nil {
			vf.IssueRead = func(runID string) (verifier.ReadCredential, error) {
				token, err := h.cfg.Collab.IssueReadOnly(p.ID, runID)
				if err != nil {
					return verifier.ReadCredential{}, err
				}
				return verifier.ReadCredential{APIBase: h.cfg.APIBase, ProjectID: p.ID, Token: token}, nil
			}
			vf.ReleaseRead = h.cfg.Collab.RevokeRun
		}
		// 重启收口：上一个进程留下的进行中复测行按「无法确认」结案。此时
		// 本项目还没有运行在跑，收口不会误伤；失败只记日志——一条遗留行
		// 不该挡住项目启动。
		if closed, err := vf.RestoreRetests(); err != nil {
			log.Printf("project %s：复测重启收口部分失败（已收 %d）：%v", p.ID, closed, err)
		} else if closed > 0 {
			log.Printf("project %s：重启收口 %d 条进行中的复测（无法确认）", p.ID, closed)
		}
		// Verifier is built for operator-triggered manual fact verification.
		srv.Verifier = vf
		srv.Reports = &report.Generator{
			ScopeFor: srv.ReportScope,
			Admit:    admitAuxiliary,
			Store:    p.Store,
			Exec:     srv.DefaultModelExecutor(h.cfg.Nodes.Executor(h.cfg.Timeout)),
			CaseRoot: p.CaseDir,
			Scope:    srv.Constraints(),
			Timeout:  h.cfg.Timeout,
			Track:    srv.TrackPurposeRun,
			// 标题由生成时代码拼装（<项目名> 渗透测试报告（日期））；项目名
			// 是唯一活值，来自项目清单。
			NameFor: func() string { return p.Name },
			// The writing pass is journaled too; it is the most expensive step of
			// delivery, so it deserves the same audit trail (D138).
			Log: srv.OpenPurposeRunLog,
			// Writing the report is a control-plane task; it follows the
			// project default rather than a single fact's origin.
			NodeFor: func() string {
				if h.cfg.Nodes == nil {
					return ""
				}
				if id := h.cfg.Nodes.LocalID(); id != "" {
					return id
				}
				return h.cfg.Nodes.Default()
			},
		}
	}

	// Every vuln fact is mirrored into the instance vuln library the moment it
	// is written (D34). Reviews are append-only records that no longer touch
	// the fact, so the same mirror runs from its own hook: a verdict still
	// reaches the library without a second write path.
	p.Store.OnFact(func(f model.Fact, uris []string) {
		h.recordVuln(p, srv, f, uris)
		// The asset mirror is the second consumer of this single hook slot:
		// it swallows its own failures (derived index), the fact is already
		// durable (internal/assetsmirror). The library is this project's own.
		if assets != nil {
			assets.MirrorFact(p.ID, f, uris)
		}
	})
	p.Store.OnReview(func(f model.Fact, _ model.Review) {
		uris := make([]string, 0, len(f.EvidenceIDs))
		for _, id := range f.EvidenceIDs {
			if e, ok := p.Store.EvidenceByID(id); ok {
				uris = append(uris, e.URI)
			}
		}
		h.recordVuln(p, srv, f, uris)
	})
	h.backfill(p)

	// The fence rides every harness turn this project发起：意图、复核、指挥官
	// 轮与报告。三份配置在保存时已各自校验过；这里再经 TurnExtensions 校验
	// 一次，手改坏的账本让派发以逐字段错误失败，而不是静默裸跑。
	fenceExts := func() ([]*anypb.Any, error) {
		in := scope.TurnInput{}
		if row, ok := p.Store.ScopeRules(); ok {
			set := row.Set
			in.ScopeRules = &set
		}
		if e, ok := p.Store.EgressProxy(); ok {
			cfg := e.Config
			in.Egress = &cfg
		}
		if h.settings != nil {
			if fence, ok := h.settings.Fence(); ok {
				in.Fence = &fence
			}
		}
		return scope.TurnExtensions(in)
	}
	srv.FenceExtensions = fenceExts
	if srv.Verifier != nil {
		srv.Verifier.FenceExtensions = fenceExts
	}
	if srv.Reports != nil {
		srv.Reports.FenceExtensions = fenceExts
		// 自动触发的报告走「暂停不取消」的登记通道：完成报告是目标达成的
		// 交付物，不能被达成触发的 AutoPause 杀掉（与复核运行同一语义——
		// 只有删除/停机会停它）。手动报告照旧可被暂停取消。
		srv.Reports.TrackAuto = srv.TrackReviewRun
		// 自动报告的落盘钩子：OnAutoReady 只在 StartVulnAuto/StartProjectAuto
		// 发起的运行上触发，操作员手动出稿不被连带推送（见 report.Generator）。
		if h.notifier != nil {
			srv.Reports.OnAutoReady = func(meta report.Meta) {
				h.publishAutoReady(p, srv.Reports, meta)
			}
		}
	}

	mux := http.NewServeMux()
	srv.Register(mux)
	mux.HandleFunc("GET /{$}", web.Index())

	k := &kit{proj: p, srv: srv, mux: mux, cancel: cancel, ctx: ctx, assets: assets, assetBackfillDone: assetBackfillDone}

	// IOA-native mail that was saved while a participant had no live run rides
	// that participant's next prompt. The closure binds this kit: participant
	// identity is project-scoped, and the hub may carry observations from
	// several hosts.
	srv.NativeInbox = func(participant, after string) ([]api.NativeMessage, error) {
		return h.nativeInbox(k, participant, after)
	}
	srv.NativeMessageLookup = func(id string) (api.NativeMessage, bool) {
		return h.lookupNativeMessage(k, id)
	}
	// Send-time IOA writes resolve the recipient through this project's session
	// markers and runs; a producer that switched off the ledger message service
	// needs exactly one transport. Only wired when this instance has the IOA
	// observer that makes the written record readable again (native inbox and
	// console projection both read it); without it the producer keeps the ledger
	// path instead of writing a record nobody can consume.
	if h.cfg.IOA != nil {
		srv.PostMessage = func(ctx context.Context, req api.PostMessageRequest) (string, error) {
			return h.postMessage(ctx, k, req)
		}
	}

	// One decider per project. It reads only its own ledger, so two
	// engagements cannot see each other's facts or intents (D33). Post-handoff
	// session rotation is built in (P0-8, D80): a valid handoff receipt closes
	// the pressure cycle and the next round opens a fresh commander session from
	// the note + board, so a long engagement never keeps paying for a 85-100%
	// context. There is no switch to turn it off.
	if !h.cfg.NoDecider {
		r := decider.NewRunner(p.Store, srv.State, p.DecisionsPath())
		// The documents are read live by every round (see decider.Runner.Docs):
		// a brief/constraint/goal edit reaches the next round without a restart,
		// and the commander reads the same source as the executor brief.
		r.Docs = srv.CommanderDocs
		r.ModelName = h.modelName()
		r.ContextWindow = srv.ModelContext()
		if name, window := srv.CommanderModelInfo(); name != "" {
			r.ModelName = name
			r.ContextWindow = window
		}
		r.Debounce = h.cfg.Debounce
		r.Heartbeat = h.cfg.Heartbeat
		r.RoundTimeout = h.commanderRoundTimeout(p)
		// Live headroom for the round prompt: the project's own max_runs (or the
		// runtime-settings default) and the running intent count are read at
		// prompt time, so a settings change reaches the next round untouched.
		if srv.Lifecycle != nil {
			r.Capacity = srv.Lifecycle.ProjectCapacity
		}
		r.DispatchReady = func() error {
			if h.cfg.Nodes == nil || h.cfg.Nodes.LocalID() == "" {
				return errors.New("本机执行宿主未配置，无法派发")
			}
			// A degraded local host (D101) would fail every run in
			// milliseconds; don't let the decider dispatch into it.
			return srv.CheckCommanderHost()
		}
		// The commander round runs inside the harness, in a session that keeps
		// its own context (D78). The round hands it the new board and how full
		// that session is; at 85% it becomes a handoff round (D80). The session
		// acts through the control-plane API.
		r.Commander = func(ctx context.Context, round string, resume bool) (decider.RoundResult, error) {
			res, acts, err := srv.StartCommander(ctx, round, resume)
			return decider.RoundResult{
				RunID:         res.LedgerRunID,
				Tokens:        res.Tokens,
				Actions:       acts,
				ContextTokens: res.FinalContextTokens,
				ContextWindow: res.ContextWindow,
				Compacted:     res.Compacted,
			}, err
		}
		// The runner cannot know whether the AOP session still exists; the API
		// answers with the same executor.CanResume StartCommander uses, so the
		// prompt only injects the whole note when the memory is really gone
		// (D89).
		r.Session = srv.CommanderRoundContext
		// A finished engagement pauses itself. Waiting for the operator to notice
		// an idle commander kept the header button on 「暂停项目」 after every goal
		// was met (and let heartbeats keep waking for nothing); this flips the
		// project to paused with a reason that says it was completion, not the
		// operator. New work still needs an explicit 「继续项目」.
		r.Settled = func() {
			// 先启动完成报告再 AutoPause：暂停会取消在跑的 purpose run，若先
			// 暂停，完成报告会撞上互斥窗口（真实发生过：同一秒里漏洞报告被
			// pause 取消、完成报告报「已有报告在生成中」）。完成报告经
			// TrackAuto 登记，随后的暂停取消不到它。
			h.onProjectCompleted(p, srv)
			srv.AutoPause("目标已完成：项目自动暂停；新增工作后点「继续项目」重新派发")
		}
		r.OnWake = func(reasons []string, heartbeat bool, promptBytes int) {
			if srv.Metrics != nil {
				srv.Metrics.Wake(reasons, heartbeat, promptBytes)
			}
		}
		srv.Decider = r
		if paused {
			if pauseReason == "" {
				pauseReason = "项目已暂停：等你点「继续项目」"
			}
			r.PauseFor(pauseReason)
		}
		k.dec = r
	}

	// Complete recovery before making the runtime available through hub routes.
	if n, err := srv.Recover(); err != nil {
		k.recoveryErr = err
		log.Printf("project %s: 对账失败，已处理 %d 条运行：%v", p.ID, n, err)
	} else if n > 0 {
		log.Printf("project %s: 对账已处理 %d 条运行", p.ID, n)
	}
	h.mu.Lock()
	h.kits[p.ID] = k
	h.mu.Unlock()
	go srv.Watch(ctx)
	if k.dec != nil {
		k.dec.Start(ctx)
	}
	armRunWindow(k, p)

	return k
}

// armRunWindow loads the manifest's run window into the runtime and starts
// the per-project watcher on the kit context. The settings API validates
// before storing, but a hand-edited manifest can still carry an invalid
// window: it is ignored with a log line instead of refusing the project, and
// an absent one arms nothing. The mount check itself runs in the attach
// paths, after the boot recovery had its say.
func armRunWindow(k *kit, p *project.Project) {
	var schedule *runwindow.Schedule
	if cfg := p.RunWindow; cfg != nil {
		sched, err := runwindow.Validate(*cfg)
		if err != nil {
			log.Printf("project %s: 运行窗口配置无效，按未配置处理：%v", p.ID, err)
		} else {
			schedule = &sched
		}
	}
	k.srv.SetRunWindow(schedule, nil)
	go k.srv.WatchRunWindow(k.ctx)
}

// factNode is where the fact was observed: the node of the run behind its
// evidence, else the intent's last run. Empty means the origin is unknown, and
// the verifier falls back to the default node.
func (h *hub) factNode(p *project.Project, f model.Fact) string {
	for _, id := range f.EvidenceIDs {
		e, ok := p.Store.EvidenceByID(id)
		if !ok || e.RunID == "" {
			continue
		}
		if r, ok := p.Store.GetRun(e.RunID); ok && r.Node != "" {
			return r.Node
		}
	}
	if in, ok := p.Store.GetIntent(f.IntentID); ok && in.RunID != "" {
		if r, ok := p.Store.GetRun(in.RunID); ok {
			return r.Node
		}
	}
	return ""
}

// recordVuln copies the evidence into the library and upserts the entry. It is
// called from the store hook, outside the store lock.
// srv 是本项目的报告生成器宿主；backfill 启动回填时传 nil——回填绝不触发
// 自动报告，否则库丢失后的每次重启都会为全部历史漏洞批量烧模型。
func (h *hub) recordVuln(p *project.Project, srv *api.Server, f model.Fact, uris []string) {
	if f.Kind != "vuln" {
		return
	}
	kept, dropped := h.vulns.KeepEvidence(p.ID, p.CaseDir, uris)
	// 首次申报才推送：同一事实的复核更新（unverified → verified）会再次
	// Upsert，但那不是「新漏洞」。判断必须在 Upsert 之前，之后已无旧键可查。
	firstSeen := !h.vulns.Has(p.ID, f.ID)
	in, _ := p.Store.GetIntent(f.IntentID)
	// The library outlives the project, so it carries the proof mode and the
	// latest review record: after a delete there is no ledger left to ask (D105).
	// Reviews are newest first; an entry with no review is left nil rather than
	// given an empty verdict.
	var review *vulnlib.Review
	if rs := p.Store.Reviews(f.ID); len(rs) > 0 {
		r := rs[0]
		review = &vulnlib.Review{
			Verdict:      r.Verdict,
			Notes:        r.Notes,
			VerifierRun:  r.VerifierRun,
			CreatedAt:    r.CreatedAt,
			ClaimVersion: r.ClaimVersion,
		}
	}
	// Step citations name the declared evidence path; the library copy lives
	// under its own layout. Build the explicit mapping from each evidence row's
	// recorded source (case-relative, "<intent id>/<declared path>") to the copy
	// that was kept, so the detail sheet resolves a citation into a previewable
	// file instead of matching by name. A citation that maps nowhere stays
	// plain text — the absence is honest, never guessed.
	keptByURI := make(map[string]string, len(kept))
	prefix := vulnlib.EvidenceDir + "/" + p.ID + "/"
	for _, rel := range kept {
		keptByURI[strings.TrimPrefix(rel, prefix)] = rel
	}
	bySource := make(map[string]string, len(f.EvidenceIDs))
	for _, id := range f.EvidenceIDs {
		e, ok := p.Store.EvidenceByID(id)
		if !ok {
			continue
		}
		if libPath, ok := keptByURI[e.URI]; ok {
			bySource[strings.TrimPrefix(e.SourceURI, f.IntentID+"/")] = libPath
		}
	}
	entry, err := h.vulns.Upsert(vulnlib.Entry{
		ProjectID:          p.ID,
		Project:            p.Name,
		SourceID:           f.ID,
		IntentID:           f.IntentID,
		Intent:             in.Title,
		Title:              f.Title,
		Summary:            f.Summary,
		Doc:                f.Doc,
		DeclaredConfidence: f.DeclaredConfidence,
		Severity:           f.Severity,
		SeverityNote:       f.SeverityNote,
		Profile:            f.Profile,
		Proof:              f.Proof,
		Withdrawn:          f.Withdrawn(),
		ClaimVersion:       f.ClaimVersion,
		Review:             review,
		Evidence:           kept,
		Dropped:            dropped,
		EvidenceBySource:   bySource,
		CreatedAt:          f.CreatedAt,
	})
	if err != nil {
		log.Printf("vulnlib: 记录 %s 失败：%v", f.ID, err)
		return
	}
	// 漏洞入库事件（docs/notify.md）：引擎盲插，通道勾选与级别门槛在 fan-out 过滤。
	if firstSeen && h.notifier != nil {
		title := f.Title
		if title == "" {
			title = "未命名漏洞"
		}
		summary := f.Summary
		if summary == "" && in.Title != "" {
			summary = "来源意图：" + in.Title
		}
		h.notifier.Emit(notify.EventVulnRecorded, entry.ID, p.ID, title, summary, f.Severity)
		// 同一条门槛下的自动出稿：达到通道级别门槛才启动单漏洞报告运行
		// （feishu_report.go）。
		h.maybeAutoVulnReport(p, srv, f.ID, f.Severity)
	}
}

// backfill mirrors vulns that were declared before the library existed (or
// before this process started). Upsert is idempotent, so running it at every
// start is safe.
func (h *hub) backfill(p *project.Project) {
	db := p.Store.Snapshot()
	for _, f := range db.Facts {
		if f.Kind != "vuln" {
			continue
		}
		uris := make([]string, 0, len(f.EvidenceIDs))
		for _, id := range f.EvidenceIDs {
			if e, ok := p.Store.EvidenceByID(id); ok {
				uris = append(uris, e.URI)
			}
		}
		h.recordVuln(p, nil, f, uris)
	}
}

// waitAssetBackfill waits until the project's boot backfill returns, bounded.
// A kit without an armed pass (or no kit) is immediately done. Callers wait
// before closing the asset library or removing the project directory: the pass
// writes assets.db, so tearing the tree down under it fails the cleanup or the
// write itself.
func waitAssetBackfill(k *kit, d time.Duration) bool {
	if k == nil || k.assetBackfillDone == nil {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-k.assetBackfillDone:
		return true
	case <-timer.C:
		return false
	}
}

func (h *hub) kit(id string) *kit {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.kits[id]
}

// globalRunning sums live intent runs across all projects for --max-workers.
// It snapshots the kit list under the hub lock and asks each server with its
// own store lock. Admission holds dispatchMu until the new run is durable, so
// another project cannot consume the same capacity between count and claim.
func (h *hub) globalRunning() int {
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()
	n := 0
	for _, k := range kits {
		if k != nil && k.srv != nil {
			n += k.srv.RunningIntentCount()
		}
	}
	return n
}

func (h *hub) scopeOf(p *project.Project) string {
	if scope := p.ScopeText(); scope != "" {
		return scope
	}
	return h.cfg.Scope
}

// say delivers one operator/commander message into the live AOP session of an
// intent. It refuses a marker that points at another host or agent: sending the
// note to the wrong machine is worse than failing loudly (D69).
//
// replyTo, when set, is the IOA message id this note answers; it becomes the
// record's refs.messages edge. The edge is optional metadata: the caller falls
// back to a plain event when it cannot prove one. meta is the sender
// attribution; the IOA record has no source session for a proxied message, so it
// rides in the record's non-protocol content fields for the projection.
func (h *hub) say(ctx context.Context, p *project.Project, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID string, taskResult bool, chain []string, replyTo string, meta api.DeliveryMeta) (string, error) {
	if h.cfg.Nodes == nil {
		return "", api.ErrSayUnavailable
	}
	attribution := ioa.MessageAttribution{From: meta.From, Kind: meta.Kind, FactRefs: meta.FactRefs, InReplyTo: meta.InReplyTo}
	// The envelope source is the sender participant's sentinel: without it a
	// harness reply targets the IOA node id and never reaches the commander or
	// operator. The display attribution in content is unchanged.
	projectID := ""
	if p != nil {
		projectID = p.ID
	}
	attribution.Source = senderSource(meta.From, projectID)
	// A result message with a chain is a task.result record; everything else is
	// a v1 message event.
	send := func(spec node.Spec) (string, error) {
		client := h.ioaFor(spec)
		if taskResult {
			return client.SendResultAttributed(ctx, sess.Session, text, eventID, chain, attribution)
		}
		return client.SendEventReplyAttributed(ctx, sess.Session, text, interrupt, eventID, replyTo, attribution)
	}
	nodeID := strings.TrimSpace(in.Node)
	if nodeID == "" && h.cfg.Nodes != nil {
		nodeID = h.cfg.Nodes.LocalID()
	}
	if nodeID == "" {
		nodeID = h.cfg.Nodes.Default()
	}
	spec, ok := h.cfg.Nodes.Spec(nodeID)
	if !ok {
		return "", fmt.Errorf("意图的节点 %s 不在清单里", nodeID)
	}
	if spec.Audit {
		return "", fmt.Errorf("意图跑在 audit 节点 %s，没有可插话的 AOP 会话", nodeID)
	}
	if spec.AOP == "" {
		return "", api.ErrSayUnavailable
	}
	if sess.URL != "" && !sameEndpoint(spec.AOP, sess.URL) {
		return "", fmt.Errorf("会话属于 %s，不是意图节点 %s", sess.URL, spec.AOP)
	}
	if spec.Agent != "" && sess.Agent != "" && spec.Agent != sess.Agent {
		return "", fmt.Errorf("会话跑在 agent %s 上，不是 %s", sess.Agent, spec.Agent)
	}
	msgID, err := send(spec)
	if err != nil {
		return "", fmt.Errorf("%w：%v", api.ErrSayUnavailable, err)
	}
	return msgID, nil
}

func (h *hub) ioaFor(spec node.Spec) *ioa.Client {
	key := spec.AOP + "\x00" + spec.Token + "\x00" + spec.Agent
	h.ioaMu.Lock()
	defer h.ioaMu.Unlock()
	if h.ioaClients == nil {
		h.ioaClients = map[string]*ioa.Client{}
	}
	if c := h.ioaClients[key]; c != nil {
		return c
	}
	c := ioa.New(spec.AOP, spec.Token, spec.Agent)
	h.ioaClients[key] = c
	return c
}

func sameEndpoint(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(a), "/"), strings.TrimRight(strings.TrimSpace(b), "/"))
}

// modelName is the console-visible model from the active profile. The client
// itself lives in the harness host; the control plane only needs the name.
func (h *hub) modelName() string {
	if h.settings != nil {
		return h.settings.Effective().Model
	}
	return ""
}

// modelContext is the context budget the console measures live progress
// against before the harness reports the model's resolved window: the active
// harness profile's context_window, or 0 when the profile does not name one.
// 0 means unknown, never a guessed default: readers that need a percentage
// render unknown instead of inventing pressure. Once a run reports
// usage.detail.context_window, the run's own value wins (D80).
func (h *hub) modelContext() int {
	if h.settings != nil {
		if n := h.settings.Effective().ContextWindow; n > 0 {
			return n
		}
	}
	return 0
}

// defaultID is where "/" sends the browser.
func (h *hub) defaultID() string {
	if h.cfg.DefaultProject != "" && h.mgr.Get(h.cfg.DefaultProject) != nil {
		return h.cfg.DefaultProject
	}
	if p := h.mgr.First(); p != nil {
		return p.ID
	}
	return ""
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/healthz":
		// Liveness only, no instance data: a probe must not leak the ledger or
		// the build. Version sits behind auth on /api/version.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/version":
		writeJSON(w, http.StatusOK, map[string]any{
			"version":    buildVersion,
			"commit":     buildCommit,
			"build_time": buildTime,
			"dirty":      buildDirty,
		})
	case r.URL.Path == "/api/update/check":
		h.serveUpdateCheck(w, r)
	case r.URL.Path == "/api/update/prepare":
		h.serveUpdatePrepare(w, r)
	case r.URL.Path == "/api/settings":
		h.serveSettings(w, r)
	case r.URL.Path == "/api/skills" || strings.HasPrefix(r.URL.Path, "/api/skills/"):
		// 技能库的实例面：设置页与全局可用的列表（项目面同规则见 skills_api.go）。
		api.ServeSkills(h.cfg.SkillsDir, w, r)
	case r.URL.Path == "/api/hub-config" || r.URL.Path == "/api/hub-config/test":
		// Hub 配置视图与连通性测试的实例面（设置 → 模型连接）。
		api.ServeHubConfig(h.settingsOnlineLink, w, r)
	case r.URL.Path == "/api/llm-route" || strings.HasPrefix(r.URL.Path, "/api/llm-route/"):
		h.serveRoute(w, r)
	case r.URL.Path == "/api/settings/guardrail":
		h.serveGuardrailSettings(w, r)
	case r.URL.Path == "/api/settings/gateway":
		h.serveGatewaySettings(w, r)
	case r.URL.Path == "/api/settings/redlines":
		h.serveRedlines(w, r)
	case r.URL.Path == "/api/settings/side-question":
		h.serveSideQuestionSettings(w, r)
	case r.URL.Path == imhub.WecomCallbackPath:
		// 企微回调自己验签，不带控制台会话（配置页回显回调 URL 用同一常量）。
		h.serveIMWecom(w, r)
	case r.URL.Path == "/api/notify" || strings.HasPrefix(r.URL.Path, "/api/notify/"):
		h.serveNotify(w, r)
	case r.URL.Path == "/api/github" || strings.HasPrefix(r.URL.Path, "/api/github/"):
		h.serveGitHub(w, r)
	case r.URL.Path == "/api/egress":
		h.serveEgress(w, r)
	case r.URL.Path == "/api/runtime-settings":
		h.serveRuntimeSettings(w, r)
	case r.URL.Path == "/api/models":
		h.serveModels(w, r)
	case r.URL.Path == "/api/settings/check":
		h.serveModelCheck(w, r)
	case r.URL.Path == "/api/fleet":
		h.serveFleet(w, r)
	case r.URL.Path == "/api/ioa/events":
		h.serveIOAEvents(w, r)
	case r.URL.Path == "/api/rules":
		h.serveRules(w, r)
	case r.URL.Path == "/api/rules/kinds":
		h.serveRuleKinds(w, r)
	case r.URL.Path == "/api/rules/content":
		h.serveRuleContent(w, r)
	case r.URL.Path == "/api/rules/file":
		h.serveRuleFile(w, r)
	case r.URL.Path == "/api/rules/upload":
		h.uploadRules(w, r)
	case r.URL.Path == "/api/rules/import":
		h.importRules(w, r)
	case r.URL.Path == "/api/rules/promote":
		h.serveRulePromote(w, r)
	case r.URL.Path == "/api/rules/status":
		h.serveRulesStatus(w, r)
	case r.URL.Path == "/api/rules/source":
		h.serveRuleSource(w, r)
	case r.URL.Path == "/api/rules/source/sync" || r.URL.Path == "/api/rules/source/check":
		h.syncRuleSource(w, r)
	case r.URL.Path == "/api/rules/source/cancel":
		h.cancelRuleSource(w, r)
	case r.URL.Path == "/api/rules/source/rollback":
		h.rollbackRuleSource(w, r)
	case r.URL.Path == "/api/kb":
		h.serveKB(w, r)
	case r.URL.Path == "/api/kb/source":
		h.serveKBSource(w, r)
	case r.URL.Path == "/api/kb/source/sync" || r.URL.Path == "/api/kb/source/check":
		h.syncKBSource(w, r)
	case r.URL.Path == "/api/kb/source/cancel":
		h.cancelKBSource(w, r)
	case r.URL.Path == "/api/kb/source/rollback":
		h.rollbackKBSource(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/kb/"):
		h.serveKBManagement(w, r)
	// The global shell: projects, the vulnerability library, the rule library and settings.
	// It is an instance view, so it lives outside /p/<id>/.
	case r.URL.Path == "/g" || strings.HasPrefix(r.URL.Path, "/g/"):
		web.Index()(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/agent/"):
		h.serveAgent(w, r)
	case strings.HasPrefix(r.URL.Path, "/p/"):
		h.serveProject(w, r)
	case r.URL.Path == "/api/projects":
		h.serveProjects(w, r)
	case r.URL.Path == "/api/projects/import":
		// Import is not a project id. It must be matched before the item route,
		// which otherwise reads "import" as the id and answers 405.
		h.importProject(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/projects/"):
		h.serveProjectItem(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/exports/"):
		h.serveExport(w, r)
	case r.URL.Path == "/api/vulns":
		h.serveVulns(w, r)
	// /api/vulns/evidence/ must be matched before the generic /api/vulns/{id}
	// prefix below, so a library evidence path never reads as an entry id.
	case strings.HasPrefix(r.URL.Path, "/api/vulns/evidence/"):
		h.serveVulnEvidence(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/vulns/") && strings.HasSuffix(r.URL.Path, "/vector"):
		h.serveVulnVector(w, r)
	case strings.HasPrefix(r.URL.Path, "/static/"):
		h.static.ServeHTTP(w, r)
	case r.URL.Path == "/":
		// The landing page is the instance view; a project is entered from it.
		http.Redirect(w, r, "/g/", http.StatusFound)
	default:
		// A project-scoped path reached the instance base. Naming the base beats
		// a bare 404 that reads like "missing project", but the hint only makes
		// sense for an /api/ path: an unknown page or asset is not a routing
		// mistake the caller fixes by adding /p/<id>.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "项目接口在 /p/<项目>/api/... 下；实例级接口有 /api/projects、/api/vulns、/api/settings、/api/fleet、/api/kb 等",
			})
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该路径"})
	}
}

// serveSettings is the instance-level model configuration. It edits the active
// profile of the harness's own file (~/.cyber/cyber.yaml), so the value the
// console shows is the value the harness, the REPL and every local run use.
func (h *hub) serveUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	st, err := h.herald.Check(r.Context(), r.URL.Query().Get("refresh") == "1")
	// A failed fresh check with a cached release is still a useful projection:
	// the UI shows the raw reason plus the stale tag, never invents "no update".
	if err != nil && st.Latest.Tag == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": st.Reason})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *hub) serveUpdatePrepare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	st, err := h.herald.Prepare(r.Context())
	if err != nil && st.Latest.Tag == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": st.Reason})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *hub) serveSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.settings.View())
	case http.MethodPut:
		h.settingsApplyMu.Lock()
		defer h.settingsApplyMu.Unlock()
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败"})
			return
		}
		var in settings.View
		if err := json.Unmarshal(body, &in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
			return
		}
		// With a multi-account route in charge the settings form is a read-only
		// projection: a model-field save here cannot say which key it means.
		// Product sections keep their own cards and stay writable.
		carried, err := settings.ModelFieldsIn(body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if h.routeManaged() && carried.Any() {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "模型连接由账号链托管：连接与账号改用 PUT /api/llm-route",
				"code":  "route_managed",
			})
			return
		}
		// Per-field merge: model fields the request didn't carry keep the
		// current effective values (a key from the environment survives a save
		// that leaves the field alone). ApplyView's api_key special case
		// already preserves the stored key on an empty carried value.
		next := settings.ApplyViewPerField(h.settings.Effective(), in, carried)
		next = h.clampMaxTokens(next)
		if err := next.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		// Product sections (MCP/search) are validated before anything is
		// persisted, so a bad alias cannot leave the model half of a combined
		// save applied.
		productIn := settings.ProductInput{SearchKey: in.SearchTavilyKey, ClearSearchKey: in.ClearSearchKey}
		if in.McpServers != nil {
			productIn.MCPServers = &in.McpServers
		}
		if err := h.settings.ValidateProduct(productIn); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		productChanged, err := h.settings.ProductChanged(productIn)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		// Validate the merged host document before persisting anything: a legacy
		// top-level product section would make the next host start fail with the
		// harness's own "unknown configuration field".
		if err := h.settings.ValidateRuntimeConfig(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "宿主运行配置不可用：" + err.Error()})
			return
		}
		// The scan capture retention budget is a startup setting too. Validate it
		// (and detect a real change) before anything is written, so a rejected
		// value cannot leave the model half of a combined save applied.
		var trafficChanged bool
		if in.TrafficBodyRetentionBytes != nil {
			if err := h.settings.ValidateTrafficBodyRetention(*in.TrafficBodyRetentionBytes); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			current := h.settings.TrafficRetention()
			desiredExplicit := *in.TrafficBodyRetentionBytes != 0
			trafficChanged = desiredExplicit != current.Explicit || (desiredExplicit && *in.TrafficBodyRetentionBytes != current.Bytes)
		}
		// The recon credentials (cyber.yaml recon) are validated before
		// anything is persisted, so a bad key cannot leave the model half of a
		// combined save applied.
		var reconChanged bool
		if in.ReconWrite != nil {
			if err := h.settings.ValidateRecon(*in.ReconWrite); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			var err error
			reconChanged, err = h.settings.ReconDiffers(*in.ReconWrite)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		// The OTLP export environment rides the same pre-validation: a foreign
		// key must not leave the model half of a combined save applied. Applied
		// at host start, so a real change always takes the restart path.
		otelEnv, otelCarried, err := settings.OtelEnvIn(body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		var otelChanged bool
		if otelCarried {
			if err := settings.ValidateOtelEnv(otelEnv); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			otelChanged = settings.OtelEnvDiffers(h.settings.OtelEnv(), otelEnv)
		}
		// 可选工具组（agent.tools）在 scan 启动时装配：与产品段一样只走重启路径。
		toolGroups, toolsCarried, err := settings.OptionalToolsIn(body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		var toolsChanged bool
		if toolsCarried {
			if err := settings.ValidateOptionalTools(toolGroups); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			sort.Strings(toolGroups)
			toolsChanged = settings.OptionalToolsChanged(h.settings.OptionalTools(), toolGroups)
		}
		before := h.settings.Effective()
		// Save fills the runtime block from the stored file under writeMu, so this
		// model-only save cannot clobber a concurrent PUT /api/runtime-settings
		// with a snapshot taken before it (the value is a separate instance knob).
		if err := h.settings.Save(settings.File{Model: next}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if in.ReconWrite != nil && reconChanged {
			if err := h.settings.SetRecon(*in.ReconWrite); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但测绘源凭据保存失败：" + err.Error()})
				return
			}
		}
		if in.McpServers != nil || strings.TrimSpace(in.SearchTavilyKey) != "" || in.ClearSearchKey {
			if err := h.settings.SaveProduct(productIn); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但产品配置保存失败：" + err.Error()})
				return
			}
		}
		if in.TrafficBodyRetentionBytes != nil {
			if err := h.settings.SetTrafficBodyRetention(*in.TrafficBodyRetentionBytes); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但 scan 节点捕获保留上限保存失败：" + err.Error()})
				return
			}
		}
		if otelCarried && otelChanged {
			if err := h.settings.SetOtelEnv(otelEnv); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但观测导出环境保存失败：" + err.Error()})
				return
			}
		}
		if toolsCarried && toolsChanged {
			if err := h.settings.SetOptionalTools(toolGroups); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但可选工具组保存失败：" + err.Error()})
				return
			}
		}
		// Apply only a real change. The runtime yaml is regenerated by
		// applyModelPath before any push, so the host's hot update and the file a
		// later restart reads carry the same model connection and the same scan
		// capture retention budget.
		applied, requiresRestart, restartReason := "saved", false, ""
		after := h.settings.Effective()
		// A recon save applies online by rebuilding the node profile. Clearing
		// a credential cannot: the Hub preserves an empty incoming secret, so
		// only a restart reads the document that no longer carries the key.
		// traffic.body_retention_bytes and the other startup-only sections keep
		// their restart path; a model change in the same save rides it instead
		// of applying online first.
		var restartParts []string
		if productChanged {
			restartParts = append(restartParts, "MCP/search 等产品配置只在 scan 启动时读取")
		}
		if trafficChanged {
			restartParts = append(restartParts, "scan 节点捕获保留上限只在 scan 启动时读取")
		}
		if reconChanged && in.ReconWrite != nil && settings.ReconClearsKeys(*in.ReconWrite) {
			restartParts = append(restartParts, "清空测绘源凭据需要重启本机宿主后生效")
		}
		if otelChanged {
			restartParts = append(restartParts, "观测导出环境只在宿主启动时注入")
		}
		if toolsChanged {
			restartParts = append(restartParts, "可选工具组只在 scan 启动时装配")
		}
		restartReasonText := ""
		if len(restartParts) > 0 {
			restartReasonText = strings.Join(restartParts, "，") + "，需要重启本机宿主后生效"
		}
		if after != before || productChanged || trafficChanged || reconChanged || otelChanged || toolsChanged {
			applied, requiresRestart, restartReason, err = h.applyModelPath(next, true, restartReasonText)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"error":    "设置已保存，准备宿主运行配置失败：" + err.Error(),
					"code":     "settings_saved_apply_failed",
					"settings": h.settings.View(),
				})
				return
			}
		}
		view := h.settings.View()
		view.Applied, view.RequiresRestart, view.RestartReason = applied, requiresRestart, restartReason
		writeJSON(w, http.StatusOK, view)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}

// runtimeSettingsView is the console's read of the instance runtime knobs.
// MaxAuxiliaryConcurrency is read-only metadata for the console's numeric input.
type runtimeSettingsView struct {
	AuxiliaryConcurrency    int `json:"auxiliary_concurrency"`
	MaxAuxiliaryConcurrency int `json:"max_auxiliary_concurrency"`
	// MaxRuns / MaxWorkers echo the stored instance override (nil = inherit the
	// startup flag); Effective is what admission is enforcing now. They are the
	// live defaults dispatch reads, not a project's own max_runs.
	MaxRuns             *int `json:"max_runs"`
	MaxRunsEffective    int  `json:"max_runs_effective"`
	MaxWorkers          *int `json:"max_workers"`
	MaxWorkersEffective int  `json:"max_workers_effective"`
}

// serveRuntimeSettings edits the instance-level knobs that live outside the
// harness profile (auxiliary concurrency). It sits on the operator surface, not
// under /p/<id>/: the gate is process-wide.
func (h *hub) serveRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil || h.auxiliaryGate == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "运行时设置不可用：设置存储或并发闸门未初始化"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.runtimeSettingsView())
	case http.MethodPut:
		var in struct {
			AuxiliaryConcurrency json.RawMessage `json:"auxiliary_concurrency"`
			MaxRuns              json.RawMessage `json:"max_runs"`
			MaxWorkers           json.RawMessage `json:"max_workers"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法的运行时设置：" + err.Error()})
			return
		}
		if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体只能包含一个 JSON 对象"})
			return
		}
		h.runtimeSettingsMu.Lock()
		defer h.runtimeSettingsMu.Unlock()
		next := h.settings.RuntimeSettings()
		changed := false
		if len(in.AuxiliaryConcurrency) > 0 {
			if strings.TrimSpace(string(in.AuxiliaryConcurrency)) == "null" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "auxiliary_concurrency 不能是 null：要给一个 1 到最大值的整数"})
				return
			}
			var n int
			if err := json.Unmarshal(in.AuxiliaryConcurrency, &n); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "auxiliary_concurrency 必须是整数"})
				return
			}
			next.AuxiliaryConcurrency = n
			changed = true
		}
		if len(in.MaxRuns) > 0 {
			v, err := parseOptionalInt(in.MaxRuns)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "max_runs " + err.Error()})
				return
			}
			next.MaxRuns = v
			changed = true
		}
		if len(in.MaxWorkers) > 0 {
			v, err := parseOptionalInt(in.MaxWorkers)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "max_workers " + err.Error()})
				return
			}
			next.MaxWorkers = v
			changed = true
		}
		if !changed {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少要修改的字段：auxiliary_concurrency、max_runs 或 max_workers"})
			return
		}
		if err := next.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := h.settings.SetRuntime(next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		h.auxiliaryGate.SetCapacity(next.AuxiliaryConcurrency)
		writeJSON(w, http.StatusOK, h.runtimeSettingsView())
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}

// runtimeSettingsView is the GET/PUT response: the effective values plus the
// maximum a PUT may set.
func (h *hub) runtimeSettingsView() runtimeSettingsView {
	rt := h.settings.RuntimeSettings()
	return runtimeSettingsView{
		AuxiliaryConcurrency:    rt.AuxiliaryConcurrency,
		MaxAuxiliaryConcurrency: settings.MaxAuxiliaryConcurrency,
		MaxRuns:                 rt.MaxRuns,
		MaxRunsEffective:        h.effectiveMaxRuns(),
		MaxWorkers:              rt.MaxWorkers,
		MaxWorkersEffective:     h.effectiveMaxWorkers(),
	}
}

// effectiveMaxRuns is the instance default dispatch uses: the runtime-settings
// override when set, else the --max-runs flag. A project's own max_runs still
// wins over this (maxRunsLimit reads it first).
func (h *hub) effectiveMaxRuns() int {
	if h.settings != nil {
		if v := h.settings.RuntimeSettings().MaxRuns; v != nil {
			return *v
		}
	}
	return h.cfg.MaxRuns
}

// effectiveMaxWorkers is the live instance-wide cap; it follows the same
// runtime-settings override as effectiveMaxRuns.
func (h *hub) effectiveMaxWorkers() int {
	if h.settings != nil {
		if v := h.settings.RuntimeSettings().MaxWorkers; v != nil {
			return *v
		}
	}
	return h.cfg.MaxWorkers
}

// parseOptionalInt decodes an integer or null. null clears the override
// (returns nil); a number must be non-negative.
func parseOptionalInt(raw json.RawMessage) (*int, error) {
	var p *int
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("必须是整数或 null")
	}
	if p != nil && *p < 0 {
		return nil, errors.New("不能是负数（0 = 不限）")
	}
	return p, nil
}

// serveIOAEvents returns the observer's append-only v1 record log. It is an
// instance view: IOA messages are addressed to sessions/tasks, not to a zrcin
// project. Runtime lifecycle records are observations, never project facts.
func (h *hub) serveIOAEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNoIOAObserver) {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	const limit = 500
	if len(records) > limit {
		records = records[len(records)-limit:]
	}
	cursor := ""
	if h.cfg.IOA != nil {
		cursor = h.cfg.IOA.Cursor()
	}
	// The instance view is exactly where a record from another project shows
	// up, so label every project's sessions; otherwise the console can only
	// print an opaque session id next to the message.
	sessions := make(map[string]string)
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()
	for _, k := range kits {
		for id, label := range sessionLabels(k) {
			sessions[id] = label
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cursor":   cursor,
		"records":  records,
		"sessions": sessions,
	})
}

// serveFleet is the 态势 page's single snapshot across every project. It is
// built from the kits the hub already owns, so the page never fans out one
// board request per project (and never shows N different "now"s).
func (h *hub) serveFleet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()

	sources := make([]fleet.Source, 0, len(kits))
	for _, k := range kits {
		st := decider.Status{Enabled: false}
		if k.dec != nil {
			st = k.dec.Status()
		}
		sources = append(sources, fleet.Source{
			ID: k.proj.ID, Name: k.proj.Name, Scope: h.scopeOf(k.proj),
			Store: k.srv.Store, Decider: st,
		})
	}
	writeJSON(w, http.StatusOK, fleet.Build(time.Now(), sources, h.cfg.Nodes.Infos(), h.probe.Health(r.Context())))
}

// applyModel rebuilds the decider's client, pushes the harness env/flags to the
// node registry, and restarts the local host so it reads the new model
// connection. A remote AOP host keeps its own host-side configuration. It is the
// restart path, used by callers that cannot use the online update (boot, tests).
//
// A restart is a window in which the local host has no provider yet. Dispatching
// a commander round into that window used to burn a failed round ("harness 报告
// 这一轮失败 / agent provider is nil"): the wake is deferred until the host is
// ready again, which AddOnReady reports (D111). A save that changes nothing does
// not restart and wakes immediately as before.
func (h *hub) applyModel(m settings.Model) error {
	_, _, _, err := h.applyModelPath(m, false, "")
	return err
}

// otelEnv is the settings page's OTLP export pairs for the host child. nil
// (no settings store) adds nothing, exactly like a deployment that never
// configured them.
func (h *hub) otelEnv() []string {
	if h.settings == nil {
		return nil
	}
	return h.settings.OtelEnvList()
}

// applyModelPath is the settings save's single apply decision.
//
// onlineFirst asks the running host to commit the shared document itself
// (ConfigService/UpdateConfig) and waits for its agents to report the new
// provider/model; the host then keeps every live session, which a restart would
// kill. A non-empty restartReason is a setting read only at scan process start
// (MCP/search product sections, the traffic capture retention budget, OTel
// environment, optional tools, or a recon save that clears a credential): it
// disables the hot path because a restart is the only way to apply it. A failed
// hot apply falls back to the restart — never to "applied" without evidence.
//
// It returns how the save reached the host ("online"|"restart"|"saved"),
// whether a restart is still needed, and the reason the console should show (the
// hot failure, or why a restart is required).
func (h *hub) applyModelPath(m settings.Model, onlineFirst bool, restartReason string) (string, bool, string, error) {
	m = h.clampMaxTokens(m)
	modelArgs := m.Args()
	hubArgs, args := modelArgs, modelArgs
	// Audit runs take their flags per run (SetLLM below); the scan document
	// would be rejected by cyber-audit at startup.
	auditArgs := auditArgsFor("", h.cfg.DataDir, modelArgs)
	if h.settings != nil && (h.cfg.Nodes != nil || h.cfg.LocalHost != nil) {
		var err error
		hubArgs, args, auditArgs, err = runtimeHarnessArgs(h.settings, h.cfg.DataDir, m)
		if err != nil {
			return "", false, "", err
		}
	}
	restartRequired := strings.TrimSpace(restartReason) != ""
	if onlineFirst && !restartRequired {
		if applied, reason := h.applyModelOnline(m, hubArgs, args, auditArgs); applied {
			h.applyModelState(m)
			h.wakeAll("settings")
			return "online", false, "", nil
		} else {
			restartReason = reason
			restartRequired = true
			log.Printf("settings: 在线应用未生效（%s），回退重启本机宿主", reason)
		}
	}
	if h.cfg.Nodes != nil {
		h.cfg.Nodes.SetLLM(m.Env(), auditArgs)
	}
	restarting := false
	if h.cfg.LocalHost != nil {
		// The host is a child process: it read the old connection at start. The
		// scoped agent token (never the operator's login token) rides along so
		// harness sessions keep their battlefield API access after a settings
		// save restarts the host (D109).
		env := h.githubHostEnv(hostEnv(m.Env(), h.cfg.SessionEnv, h.otelEnv()))
		restarting = h.cfg.LocalHost.Update(env, hubArgs, args)
	}
	h.applyModelState(m)
	if h.cfg.LocalHost == nil {
		// An audit instance (or a console without a managed local host) has
		// nothing to restart here; the saved values apply at the next launch.
		if restartRequired {
			return "saved", false, "配置已保存；本机没有运行中的宿主，下次启动时生效", nil
		}
		return "saved", false, "", nil
	}
	if restarting {
		log.Printf("settings: 本机宿主按新配置重启中；就绪后再唤醒各项目（避免在重启窗口开轮）")
		return "restart", restartRequired, restartReason, nil
	}
	h.wakeAll("settings")
	if restartRequired {
		// A startup-only setting always changes the generated runtime file's
		// content-addressed path, so reaching here means the diff did not reach
		// the file; report the restart rather than pretending it applied.
		return "saved", true, restartReason, nil
	}
	return "saved", false, "", nil
}

// applyModelState refreshes the live projections that do not need a restart:
// every project's context budget and the commander's model label.
func (h *hub) applyModelState(m settings.Model) {
	// The profile may not name a window. Pass 0 through as unknown instead of
	// inventing a default: the harness reports the resolved window with the
	// first usage, and the console must show unknown until then.
	cw := m.ContextWindow
	h.mu.RLock()
	for _, k := range h.kits {
		k.srv.SetContextWindow(cw)
		if k.dec != nil {
			name, window := k.srv.CommanderModelInfo()
			if name == "" {
				name, window = m.Model, cw
			}
			k.dec.SetModelName(name)
			k.dec.SetContextWindow(window)
		}
	}
	h.mu.RUnlock()
	if !m.Configured() {
		log.Printf("settings: 模型未配置，指挥官关闭")
	} else {
		log.Printf("settings: model=%s endpoint=%s context=%d max_tokens=%d",
			m.Model, m.BaseURL, m.ContextWindow, m.MaxTokens)
	}
}

// applyModelOnline commits the model connection and the recon/gateway product
// sections to the running local host and confirms its agent picked up the
// binding. On success the next launch's env/args are staged (not applied): the
// live child keeps its sessions, a crash restart still comes up on the saved
// connection. A recon section change rebuilds the node profile; the request is
// bounded by HotApplyTimeout like a model switch.
func (h *hub) applyModelOnline(m settings.Model, hubArgs, args, auditArgs []string) (bool, string) {
	local := h.cfg.LocalHost
	if local == nil {
		return false, "本机没有受管宿主"
	}
	status := local.Status()
	if !status.Online {
		return false, "本机宿主不在线"
	}
	if !m.Configured() {
		return false, "模型未配置，无法在线应用"
	}
	if _, _, _, ok := h.settingsOnlineLink(); !ok {
		return false, "本机宿主没有可拨号的管理端点"
	}
	config, err := h.settings.ReconConnectConfig(m)
	if err != nil {
		return false, "读取热更新配置失败：" + err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), host.HotApplyTimeout+5*time.Second)
	defer cancel()
	if err := host.PushRuntimeConfig(ctx, local.Endpoint(), local.Token(), config, local.Agent(), m.Provider, m.Model, host.HotApplyTimeout, ""); err != nil {
		return false, err.Error()
	}
	local.StageConfig(h.githubHostEnv(hostEnv(m.Env(), h.cfg.SessionEnv, h.otelEnv())), hubArgs, args)
	if h.cfg.Nodes != nil {
		h.cfg.Nodes.SetLLM(m.Env(), auditArgs)
	}
	return true, ""
}

func (h *hub) wakeAll(reason string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, k := range h.kits {
		if k.dec != nil {
			k.dec.Wake(reason)
		}
	}
}

// serveKB is the instance-level offline library: world knowledge shared by
// every project and read by both roles. The console reads it whole (a few
// hundred KB at most) and filters client-side, so a bare request returns every
// entry; q/tags/limit switch to the scored search, which is what the commander
// needs — pulling the whole library per lookup is tens of KB of context for one
// fact. The executor does not call this endpoint: it reads the case copy.
func (h *hub) serveKB(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	if h.cfg.KB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "知识库未配置"})
		return
	}
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	var tags []string
	for _, raw := range query["tags"] {
		for _, part := range strings.Split(raw, ",") {
			if tag := strings.TrimSpace(part); tag != "" {
				tags = append(tags, tag)
			}
		}
	}
	limit, _ := strconv.Atoi(query.Get("limit"))

	entries := h.cfg.KB.Entries()
	if q != "" || len(tags) > 0 || query.Has("limit") {
		entries = h.cfg.KB.Search(q, tags, limit)
	}
	if entries == nil {
		entries = []kb.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dir":               h.cfg.KBDir,
		"entries":           kbEntriesResponse(entries),
		"revisions":         kb.Revisions(entries),
		"deleted_revisions": h.cfg.KB.DeletedRevisions(),
	})
}

// serveAgent mounts the per-project participant API under
// /agent/<project>/api/. Authentication is the run's collab token, resolved to
// a project+participant+run; the console token is deliberately not accepted
// here, and the project in the URL must match the token.
//
// Scope: this answers how the participant face is mounted and authenticated. It
// owns neither the route list (internal/api/agent.go registerAgent) nor the
// project-face visibility rules (agentRouteHidden in cmd/zrcin/auth.go).
func (h *hub) serveAgent(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/agent/")
	projectID, tail, ok := strings.Cut(rest, "/")
	if !ok || strings.TrimSpace(projectID) == "" || !strings.HasPrefix(tail, "api/") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "协作接口路径是 /agent/<项目>/api/..."})
		return
	}
	if h.cfg.Collab == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "协作身份未启用"})
		return
	}
	token := ""
	if hdr := r.Header.Get("Authorization"); strings.HasPrefix(hdr, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	}
	ident, ok := h.cfg.Collab.Resolve(token)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "协作令牌无效或已过期"})
		return
	}
	if ident.ProjectID != projectID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "协作令牌不属于这个项目"})
		return
	}
	k := h.kit(projectID)
	if k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + projectID})
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + tail
	r2.URL.RawPath = ""
	r2 = r2.WithContext(api.WithIdentity(r2.Context(), ident))
	k.srv.AgentHandler().ServeHTTP(w, r2)
}

func (h *hub) serveProject(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/p/")
	id, tail, _ := strings.Cut(rest, "/")
	k := h.kit(id)
	if k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + tail
	r2.URL.RawPath = ""
	if r2.URL.Path == "/api/ioa/events" {
		h.serveProjectIOA(w, r2, k)
		return
	}
	if r2.URL.Path == "/api/ioa/stream" {
		h.serveProjectIOAStream(w, r2, k)
		return
	}
	k.mux.ServeHTTP(w, r2)
}

type projectInfo struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Scope       string    `json:"scope,omitempty"`
	Description string    `json:"description,omitempty"`
	Created     time.Time `json:"created"`
	Intents     int       `json:"intents"`
	Facts       int       `json:"facts"`
	Evidence    int       `json:"evidence"`
	Running     int       `json:"running"`
	// MaxRuns is this project's own override; null means "inherit the instance
	// default". MaxRunsEffective is what dispatch enforces tonight (0 = 不限).
	MaxRuns          *int `json:"max_runs"`
	MaxRunsEffective int  `json:"max_runs_effective"`
	// RoundTimeout is this project's own commander round wall clock (a duration
	// string like "15m"); empty means "inherit the instance --round-timeout"
	// and "0" means unlimited (D91).
	RoundTimeout string `json:"round_timeout,omitempty"`
	// RunWindow is the project's daily authorised execution window as stored
	// (4zcontrol/runwindow Config); absent means no window. The settings page
	// restores its form from this.
	RunWindow *runwindow.Config `json:"run_window,omitempty"`
	// WafPolicy is the manifest's own WAF identification policy, carried
	// verbatim (nil = configured off); the judgment re-validates it on read.
	WafPolicy *wafpolicy.Config `json:"waf_policy,omitempty"`
	// WafPolicyError is the validation failure of that stored policy, when it
	// fails its own checks (a hand-edited manifest): the panel shows the
	// stored value is not being enforced, and why.
	WafPolicyError string `json:"waf_policy_error,omitempty"`
}

func (h *hub) info(p *project.Project) projectInfo {
	db := p.Store.Snapshot()
	out := projectInfo{
		ID:               p.ID,
		Name:             p.Name,
		Scope:            p.ScopeText(),
		Description:      p.DescriptionText(),
		Created:          p.Created,
		Intents:          len(db.Intents),
		Facts:            len(db.Facts),
		Evidence:         len(db.Evidence),
		MaxRunsEffective: h.effectiveMaxRuns(),
	}
	out.RoundTimeout = p.RoundTimeoutRaw()
	out.RunWindow = p.RunWindow
	out.WafPolicy = p.WafPolicyRaw()
	if out.WafPolicy != nil {
		if _, err := p.WafPolicyOf(); err != nil {
			out.WafPolicyError = err.Error()
		}
	}
	if v, ok := p.MaxRunsOverride(); ok {
		out.MaxRuns = &v
		out.MaxRunsEffective = v
	}
	for _, r := range db.Runs {
		if r.Status == "running" {
			out.Running++
		}
	}
	return out
}

// commanderRoundTimeout is the cap this project's decider runs rounds under:
// the manifest override when it has a valid one, else the instance
// --round-timeout. A hand-edited invalid value is reported and ignored here
// rather than silently becoming "inherit" (D91).
func (h *hub) commanderRoundTimeout(p *project.Project) time.Duration {
	if p == nil {
		return h.cfg.RoundTimeout
	}
	d, ok, err := project.ParseRoundTimeout(p.RoundTimeoutRaw())
	if err != nil {
		log.Printf("project %s: round_timeout 非法（%v）：用实例默认 %s", p.ID, err, h.cfg.RoundTimeout)
		return h.cfg.RoundTimeout
	}
	if ok {
		return d
	}
	return h.cfg.RoundTimeout
}

// createProjectRequest is the POST /api/projects body. It is a named type so
// the creation commit can be exercised without going through the HTTP handler.
type createProjectRequest struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
	// Description is the operator's prose: boundaries, forbidden
	// actions, platform rules, how to treat target output. The program
	// carries it into every brief and never parses it (D59).
	Description string `json:"description"`
	// A project is created together with the operator-defined endpoint
	// goal: Scope is the 起点 (brief), Goal is the 终点 (statement).
	// An engagement without a statement has nothing to judge "done"
	// against.
	Goal string `json:"goal"`
	// QuantifiedTarget is the legacy quantified criterion from older
	// consoles; the current console sends only 起点 + 终点. Kept so
	// programmatic callers keep working.
	QuantifiedTarget string `json:"quantified_target"`
	// The three creation-time dispatch and round options a new project can carry.
	// They exist so an operator sets them once, at creation, instead of
	// creating, pausing, opening settings and resuming. Omitted fields
	// write nothing: the project keeps the instance defaults exactly as
	// a project created before these fields existed.
	//
	// Start is the console's 创建并开始 / 只创建 choice, and the only field here
	// that changes what the project is allowed to do. true creates a live project
	// and queues its first operator round; false creates the engagement paused as
	// not_started, so no watchdog sweep can turn the freshly written endpoint goal
	// into a round the operator did not ask for. Absent keeps the historical live
	// creation for programmatic callers that predate the field.
	Start        *bool           `json:"start"`
	MaxRuns      json.RawMessage `json:"max_runs"`
	RoundTimeout *string         `json:"round_timeout"`
}

func (h *hub) serveProjects(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		all := h.mgr.All()
		out := make([]projectInfo, 0, len(all))
		for _, p := range all {
			out = append(out, h.info(p))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"projects": out, "max_runs": h.effectiveMaxRuns(),
			// Directories that did not load ride along so the console can say
			// which project is missing and why. The list is empty on a healthy
			// instance; the instance keeps serving the projects that did load.
			"skipped_projects": h.mgr.Skipped(),
			// A vulnerability-library index this start could not parse was moved
			// aside and the library started empty (cmd/zrcin/vuln_library.go). It
			// rides along for the same reason skipped_projects does: a
			// degradation the operator has to know about cannot live only in
			// the process log. null on a healthy start, so the console can tell
			// "nothing quarantined now" from "this build does not report it".
			"vuln_library_quarantine": h.vulnQuarantine,
			// The instance default for --round-timeout rides along so the
			// per-project form can show "inherit …" instead of guessing.
			"round_timeout_seconds": int(h.cfg.RoundTimeout / time.Second),
		})
	case http.MethodPost:
		var req createProjectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
			return
		}
		// Validate every option before the project exists. A rejected value must
		// not leave a half-created engagement behind: there is nothing to roll
		// back and nothing the operator has to clean up.
		var limit *int
		if len(req.MaxRuns) > 0 {
			v, err := parseMaxRuns(req.MaxRuns)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			limit = v
		}
		if req.RoundTimeout != nil {
			if _, _, err := project.ParseRoundTimeout(*req.RoundTimeout); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		// The simplified console asks for one paragraph and no name: derive a
		// readable project name from it instead of rejecting the request. An
		// explicit name still wins, so programmatic callers are unchanged.
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = projectNameFromBrief(req.Scope)
		}
		p, err := h.mgr.Create(name, req.Scope)
		if err != nil {
			// The only input this call can reject is the name, and an empty one is
			// filled above — so a failure here is a disk write (directory, ledger or
			// manifest), not the operator's request. Say so instead of 400.
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "项目未创建：" + err.Error(),
				"code":  "project_create_failed",
			})
			return
		}
		// Creation is one unit: the project documents (premise policy, the
		// operator's prose), the dispatch options, the initial pause and the
		// endpoint goal are all committed before the project is attached or
		// reported. A 201 project without its goal would look healthy while having
		// nothing to judge "done" against, so a failed commit rolls the whole
		// creation back and says nothing was created.
		if err := h.commitCreatedProject(p, func() error {
			return h.applyCreateCommit(p, req, limit)
		}); err != nil {
			log.Printf("project %s: 创建内容写入失败，已回滚：%v", p.ID, err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "项目未创建：创建内容写入失败（" + err.Error() + "），已回滚",
				"code":  "project_create_failed",
			})
			return
		}
		k := h.attach(p)
		log.Printf("project: 新建 %s（%s）", p.ID, p.Name)
		// 创建并开始 asks for its one round here, in the request that created the
		// project. The console used to append ?autorun=1 and let the browser POST
		// /api/decide, which made "started" depend on the page that received the
		// 201; a closed tab created a project the operator believed was running.
		// 只创建 sends start=false, so it never reaches this branch.
		if req.Start != nil && *req.Start && k != nil && k.dec != nil {
			k.dec.Wake("operator")
		}
		writeJSON(w, http.StatusCreated, h.info(p))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / POST"})
	}
}

// applyCreateOptions persists the options a project is created with, through the
// same setters the settings endpoints use (a manifest rewrite that restores the
// field when the write fails). It runs before attach, so nothing has to be
// restarted or re-armed for the first round to see them. An omitted option
// writes nothing: "inherit the instance default" is the manifest's own zero
// value, not a second stored copy of the instance flag.
func (h *hub) applyCreateOptions(p *project.Project, maxRuns *int, roundTimeout *string) error {
	if maxRuns != nil {
		if err := h.mgr.SetMaxRuns(p.ID, maxRuns); err != nil {
			return fmt.Errorf("max_runs: %w", err)
		}
	}
	if roundTimeout != nil {
		if err := h.mgr.SetRoundTimeout(p.ID, *roundTimeout); err != nil {
			return fmt.Errorf("round_timeout: %w", err)
		}
	}
	return nil
}

// commitCreatedProject runs the creation payload and, on failure, undoes the
// manager's create. A project must not stay observable without its endpoint: a
// 201 project whose goal write failed has nothing to judge "done" against,
// and a directory without project.json would come back as a skipped project on
// every later start. It runs before attach, so there is no kit to cancel; the
// ledger is closed before the tree is removed because a pooled handle keeps
// the files (and on Windows the directory) open.
func (h *hub) commitCreatedProject(p *project.Project, commit func() error) error {
	if err := commit(); err != nil {
		// Remove it from the manager first so a poller cannot observe a project
		// whose directory is being torn down.
		h.mgr.Remove(p.ID)
		var cleanup []error
		if cerr := p.Store.Close(); cerr != nil {
			cleanup = append(cleanup, fmt.Errorf("关闭账本：%w", cerr))
		}
		if rerr := os.RemoveAll(p.Dir); rerr != nil {
			cleanup = append(cleanup, fmt.Errorf("删除目录 %s：%w", p.Dir, rerr))
		}
		return errors.Join(append([]error{err}, cleanup...)...)
	}
	return nil
}

// applyCreateCommit writes everything a new project is created with besides the
// manager's own manifest: the operator's prose, the dispatch options, the
// initial pause and the endpoint goal. Any failure is returned so the whole
// creation can be rolled back instead of reporting a project the operator did
// not get. Input was validated before Create, so a failure here is a write.
func (h *hub) applyCreateCommit(p *project.Project, req createProjectRequest, maxRuns *int) error {
	if desc := strings.TrimSpace(req.Description); desc != "" {
		if err := h.mgr.SetDescription(p.ID, desc); err != nil {
			return fmt.Errorf("description: %w", err)
		}
	}
	if err := h.applyCreateOptions(p, maxRuns, req.RoundTimeout); err != nil {
		return err
	}
	// 只创建: the project and its charter are written, but nothing may run until
	// the operator starts it. The endpoint goal below is otherwise an
	// unacknowledged journal change, and the watchdog's first sweep would wake a
	// commander round within seconds — the operator's "create only" silently
	// became "create and run".
	if req.Start != nil && !*req.Start {
		if err := p.SetPausedWithKind(true, project.PauseKindNotStarted); err != nil {
			return fmt.Errorf("paused: %w", err)
		}
	}
	if goal := strings.TrimSpace(req.Goal); goal != "" {
		if _, err := p.Store.AddGoal(model.Goal{
			Statement:        goal,
			QuantifiedTarget: strings.TrimSpace(req.QuantifiedTarget),
			// The endpoint written at project creation is the operator's: the
			// console's history must not show the first goal as unattributed.
			UpdatedBy: collab.OperatorID,
		}); err != nil {
			return fmt.Errorf("goal: %w", err)
		}
	}
	return nil
}

func (h *hub) serveProjectItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/projects/")
	id, action, _ := strings.Cut(rest, "/")
	if id == "" || strings.Contains(id, "/") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目"})
		return
	}
	if action != "" {
		if action == "export" {
			h.exportProject(w, r, id)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目操作：" + action})
		return
	}
	switch r.Method {
	case http.MethodPut:
		h.updateProject(w, r, id)
	case http.MethodDelete:
		h.deleteProject(w, r, id)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 PUT / DELETE"})
	}
}

// exportProject writes one whole-project archive under <data>/exports. A
// project transfer must describe one committed state, so it refuses to run
// while the engagement can still write: pause first, let the current round
// settle, then export. The archive is downloadable through /api/exports/{name},
// not returned in the JSON response (it can be hundreds of MB).
func (h *hub) exportProject(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	p := h.mgr.Get(id)
	k := h.kit(id)
	if p == nil || k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}

	h.transferMu.Lock()
	defer h.transferMu.Unlock()
	// Re-read after taking the lock: a concurrent delete may have removed the
	// kit while this request waited.
	p = h.mgr.Get(id)
	k = h.kit(id)
	if p == nil || k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	if !p.IsPaused() {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "导出前先暂停项目：导出需要一个不再写入的账本",
			"code":  "project_not_paused",
		})
		return
	}
	if !k.srv.WaitIdle(2 * time.Second) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "还有运行在收尾，等它结束后再导出",
			"code":  "project_busy",
		})
		return
	}
	// Block dispatch/reviews for the short walk itself. The project is already
	// paused, so this cannot abort work; it only closes the window between the
	// idle check and the file listing.
	k.srv.SetDeleting(true)
	defer k.srv.SetDeleting(false)

	dir := filepath.Join(h.cfg.DataDir, "exports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "准备导出目录失败：" + err.Error()})
		return
	}
	base := fmt.Sprintf("%s-%s", id, time.Now().Format("20060102-150405"))
	name := base + ".twproj"
	for i := 2; ; i++ {
		_, statErr := os.Stat(filepath.Join(dir, name))
		if os.IsNotExist(statErr) {
			break
		}
		if statErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "检查导出文件名失败：" + statErr.Error()})
			return
		}
		if i > 1000 {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "导出文件名冲突过多"})
			return
		}
		name = fmt.Sprintf("%s-%d.twproj", base, i)
	}
	out := filepath.Join(dir, name)
	m, err := bundle.ExportProject(p.Dir, p.Store, out, buildVersion)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "导出失败：" + err.Error()})
		return
	}
	info, _ := os.Stat(out)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	log.Printf("project: 导出 %s → %s（%d 个文件，%d 字节，%d 条证据缺失）",
		id, name, m.Counts.Files, size, len(m.Missing))
	writeJSON(w, http.StatusOK, map[string]any{
		"name":     name,
		"url":      "/api/exports/" + name,
		"size":     size,
		"manifest": m,
	})
}

// serveExport streams an archive written by exportProject. Names are flat:
// accepting a path here would let the download route read arbitrary files under
// the data directory.
func (h *hub) serveExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/exports/")
	if name == "" || strings.ContainsAny(name, `/\:`) || name == "." || name == ".." {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个导出包"})
		return
	}
	p := filepath.Join(h.cfg.DataDir, "exports", name)
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个导出包"})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, p)
}

// importReadDeadline is the read budget for one project archive upload. It is
// longer than the instance ReadTimeout because the body limit (up to 4 GiB) is
// not reachable at the default 5-minute body deadline on a slow link.
const importReadDeadline = 30 * time.Minute

// pathWithin reports whether target is base itself or below it. Both paths must
// already be absolute/clean.
func pathWithin(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// importProject accepts either a server-side path (JSON {"path": "..."}) or the
// archive itself as the request body. The upload form is the one the console
// uses; the path form exists for scripted migrations and for a package already
// copied into the data directory.
func (h *hub) importProject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxProjectImportBody)
	// The instance's ReadTimeout is 5 minutes (sized for ordinary requests). A
	// legitimate 4 GiB archive on a slow link would hit it, so this one route
	// extends the read deadline; the body cap and the route's operator-only gate
	// still bound it.
	deadline := time.Now().Add(importReadDeadline)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(deadline)
	// The server's write deadline also runs during the body upload. Keep a
	// separate response budget for validation and publishing after the upload.
	_ = rc.SetWriteDeadline(deadline.Add(10 * time.Minute))
	src := ""
	cleanup := func() {}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "application/json") {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
			return
		}
		src = strings.TrimSpace(req.Path)
		if src == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "需要 path：项目包文件名或路径"})
			return
		}
		dataRoot, absErr := filepath.Abs(h.cfg.DataDir)
		if absErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "数据目录不可用：" + absErr.Error()})
			return
		}
		if !filepath.IsAbs(src) {
			src = filepath.Join(dataRoot, filepath.FromSlash(src))
		}
		src = filepath.Clean(src)
		if !pathWithin(dataRoot, src) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "项目包路径必须位于数据目录内"})
			return
		}
	} else {
		f, err := bundle.CreateProjectUpload(h.cfg.DataDir)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存上传包失败：" + err.Error()})
			return
		}
		src = f.Name()
		cleanup = func() { _ = os.Remove(src) }
		if _, err := io.Copy(f, r.Body); err != nil {
			_ = f.Close()
			cleanup()
			code := http.StatusBadRequest
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				code = http.StatusRequestEntityTooLarge
			}
			writeJSON(w, code, map[string]any{"error": "上传失败：" + err.Error()})
			return
		}
		if err := f.Close(); err != nil {
			cleanup()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存上传包失败：" + err.Error()})
			return
		}
	}
	defer cleanup()

	h.transferMu.Lock()
	defer h.transferMu.Unlock()
	m, err := bundle.ImportProject(src, h.cfg.DataDir)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "已经存在") {
			code = http.StatusConflict
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	p, err := h.mgr.Adopt(m.Project.ID)
	if err != nil {
		// The files are already published. Do not delete them silently: the
		// operator needs the path to inspect a half-opened project, and the next
		// boot will either load it or report the same error with the engine's
		// own message.
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "项目包已解压，但打开项目失败：" + err.Error(),
			"path":  filepath.Join(h.cfg.DataDir, "projects", m.Project.ID),
		})
		return
	}
	h.attach(p)
	log.Printf("project: 导入 %s（%s）", p.ID, p.Name)
	writeJSON(w, http.StatusCreated, map[string]any{
		"project":  h.info(p),
		"manifest": m,
	})
}

// updateProject edits the manifest fields the console owns. Every field is
// optional: an omitted one keeps its value, so the concurrency form can save
// without resending the scope (and vice versa). max_runs additionally accepts
// null, which restores "inherit the instance --max-runs". Model selectors
// are rejected; the external gateway owns model routing.
func (h *hub) updateProject(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Scope        *string         `json:"scope"`
		Description  *string         `json:"description"`
		MaxRuns      json.RawMessage `json:"max_runs"`
		RoundTimeout *string         `json:"round_timeout"`
		// RunWindow is the daily authorised execution window; absent leaves it
		// untouched, null clears it, an object must pass runwindow.Validate or
		// the whole save is a 400 with the previous window still in place.
		RunWindow json.RawMessage `json:"run_window"`
		// WafPolicy rides the same optional-field contract: an object is
		// validated and saved, null restores "configured off", an omitted
		// field keeps whatever the manifest holds. The judgment consumes it
		// on the shell; nothing is pushed to nodes.
		WafPolicy json.RawMessage `json:"waf_policy"`
		// Retired model selectors: parsed only so an old client gets a clear 400
		// instead of having the field silently ignored by the external gateway.
		WorkerProfile *string `json:"worker_profile"`
		StrongProfile *string `json:"strong_profile"`
		// Retired review switch: parsed only to reject it. Accepting it would
		// store a value the console cannot show and dispatch ignores, which is
		// exactly the "looks configurable, does nothing" state this endpoint used
		// to have.
		VerifyAuto json.RawMessage `json:"verify_auto"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
		return
	}
	if req.WorkerProfile != nil || req.StrongProfile != nil {
		writeJSON(w, 400, map[string]any{"error": "模型选择由外部网关管理，请移除 worker_profile/strong_profile"})
		return
	}
	if len(req.VerifyAuto) > 0 {
		writeJSON(w, 400, map[string]any{"error": "verify_auto 已废弃：没有这个设置；请移除该字段"})
		return
	}
	p := h.mgr.Get(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "项目不存在"})
		return
	}
	// A settings card submits several fields together. Validate the complete
	// request before any setter persists it, so a bad later field cannot leave
	// an earlier setting applied behind a 400 response.
	var limit *int
	var err error
	if len(req.MaxRuns) > 0 {
		limit, err = parseMaxRuns(req.MaxRuns)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if req.RoundTimeout != nil {
		if _, _, err := project.ParseRoundTimeout(*req.RoundTimeout); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	var runWindow *runwindow.Config
	var runWindowSchedule *runwindow.Schedule
	if len(req.RunWindow) > 0 {
		if strings.TrimSpace(string(req.RunWindow)) == "null" {
			// Explicit clear: nothing armed, nothing stored.
		} else {
			if err := json.Unmarshal(req.RunWindow, &runWindow); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run_window 不是合法的 JSON 对象"})
				return
			}
			sched, err := runwindow.Validate(*runWindow)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			runWindowSchedule = &sched
		}
	}
	// waf_policy validates whole before anything persists, like the other
	// fields: a bad later field must not leave an earlier setting applied.
	var wafCfg *wafpolicy.Config
	if len(req.WafPolicy) > 0 {
		if string(req.WafPolicy) == "null" {
			wafCfg = nil
		} else {
			cfg := wafpolicy.Config{}
			if err := json.Unmarshal(req.WafPolicy, &cfg); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "waf_policy 不是合法对象：" + err.Error()})
				return
			}
			if _, err := wafpolicy.Validate(cfg); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			wafCfg = &cfg
		}
	}
	// Scope and description are the project documents. Editing them here would
	// bypass the document revision: a console holding an old revision could then
	// overwrite a newer edit without a conflict. Creation still takes both (a new
	// project has no revision to lose), edits go through /api/documents/{kind}.
	if req.Scope != nil || req.Description != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "项目起点与约束现在只能通过 PUT /api/documents/scope 和 /api/documents/constraints 修改（带 revision）；这里不再接受这两个字段",
			"code":  "document_write_moved",
		})
		return
	}
	// A settings save and a delete end at the same manifest and the same kit:
	// without this lock the save can write project.json into a directory the
	// delete already removed. It is per project, so two different projects still save
	// concurrently. TryLock, not Lock: a delete holds the project for its whole
	// run (cancelling its runs, waiting for them to settle, removing the tree),
	// and a save that queued behind it would leave the settings dialog spinning
	// with no answer. A caller that loses the lock is told the project is busy
	// instead. Validation above is pure (no state read); every write below and
	// the final snapshot happen under the lock.
	// Manager.Get released its own lock, so re-check that this is still the
	// manager's project: a delete may have finished in between, and h.info
	// dereferences p.Store immediately.
	unlock, locked := p.TryLockLifecycle()
	if !locked {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "项目正在执行另一个操作（保存或删除），稍后重试",
			"code":  "project_busy",
		})
		return
	}
	defer unlock()
	if h.mgr.Get(id) != p {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "项目不存在（已被删除）",
			"code":  "project_deleted",
		})
		return
	}
	if len(req.MaxRuns) > 0 {
		if err := h.mgr.SetMaxRuns(id, limit); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
	}
	if req.RoundTimeout != nil {
		if err := h.mgr.SetRoundTimeout(id, *req.RoundTimeout); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
	}
	if len(req.RunWindow) > 0 {
		var stored *runwindow.Config
		if strings.TrimSpace(string(req.RunWindow)) != "null" {
			stored = runWindow
		}
		if err := h.mgr.SetRunWindow(id, stored); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		// The watcher reads the armed schedule through the server. Clearing it
		// (nil) re-judges immediately under an empty table: a run_window pause
		// is released at once — runtime and manifest both — while a pause any
		// other path wrote stays exactly as it was.
		if k := h.kit(id); k != nil {
			var armed *runwindow.Schedule
			if stored != nil {
				armed = runWindowSchedule
			}
			k.srv.SetRunWindow(armed, nil)
			// One immediate judge under the new table (baseline reset to the
			// current verdict): a cleared or disabled window releases its own
			// pause at once, a window that just closed pauses at once — no
			// dead "paused by the window, no window" state.
			k.srv.ApplyRunWindowChange()
		}
	}
	if len(req.WafPolicy) > 0 {
		if err := h.mgr.SetWafPolicy(id, wafCfg); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
	}
	if k := h.kit(id); k != nil {
		// Refresh the project briefing before the next dispatch.
		k.srv.SetProjectSettings(h.scopeOf(k.proj), k.proj.DescriptionText())
		// Nothing in this request changes premise admission, so no commander
		// wake is owed.
		if k.dec != nil {
			// The documents are not re-pushed here: the decider reads them from
			// the same server every round, so there is no cached copy to refresh.
			if name, window := k.srv.CommanderModelInfo(); name != "" {
				k.dec.SetModelName(name)
				k.dec.SetContextWindow(window)
			}
			// Round wall clock follows the manifest: the edit applies from the
			// next round, no restart, and no running executor is interrupted.
			k.dec.SetRoundTimeout(h.commanderRoundTimeout(k.proj))
		}
	}
	// p was re-verified under the lifecycle lock, so a concurrent delete cannot
	// have removed it and this re-read can only return p. The nil check is still
	// explicit: h.info dereferences p.Store on its first line, and a nil must
	// never reach it (it used to panic the whole connection instead of
	// answering).
	cur := h.mgr.Get(id)
	if cur == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "项目不存在（已被删除）",
			"code":  "project_deleted",
		})
		return
	}
	writeJSON(w, http.StatusOK, h.info(cur))
}

// parseMaxRuns decodes the optional cap: null clears the override, a
// non-negative integer sets it. 0 is legal and means uncapped.
func parseMaxRuns(raw json.RawMessage) (*int, error) {
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, errors.New("max_runs 必须是整数或 null")
	}
	if n < 0 {
		return nil, errors.New("max_runs 不能是负数（0 = 不限）")
	}
	return &n, nil
}

// reopenDeletedLedger reopens a project ledger after a delete failed, but only
// while the file is still there. Opening a missing path creates a fresh, empty
// ledger, and a half-deleted project coming back as an empty one would silently
// replace real data with a new database: a missing ledger is a data-loss
// report, never a recovery.
func reopenDeletedLedger(p *project.Project) (*store.Store, error) {
	if _, err := os.Stat(p.LedgerPath()); err != nil {
		return nil, fmt.Errorf("账本文件已不存在（%v），未重建空账本；从备份恢复后重启 zrcin", err)
	}
	return store.OpenSQLitePooled(p.LedgerPath())
}

// deleteCancelReason is the structured reason recorded on every run a project
// delete cancels. It says what the control plane did (canceled now, no evidence
// window) and what it did not do (replay an external action). The harness's own
// stop_reason is left to the settlement path.
const deleteCancelReason = "删除项目：取消运行（保留原始 stop_reason，未重放外部动作）"

// deleteCancelSettleTimeout bounds how long a delete waits for already-canceled
// runs to settle. Cancellation normally settles in milliseconds; this budget
// only matters for a run that ignores it (a stuck child process), which must not
// let the tree be removed while something is still writing into it.
const deleteCancelSettleTimeout = 10 * time.Second

// deleteProject removes the engagement: everything below projects/<id>/ goes,
// the process stops touching it first, and the vulnerability library keeps what
// it mirrored (D34). There is no recycle bin on purpose; the confirm parameter
// is the only guard, and it asks for the id you are about to destroy.
//
// A delete is a cancellation, not a graceful stop: the operator asked for the
// engagement to be gone, so live runs are canceled immediately instead of being
// given an evidence window. A canceled run keeps its original stop_reason and no
// external action is replayed.
func (h *hub) deleteProject(w http.ResponseWriter, r *http.Request, id string) {
	if r.URL.Query().Get("confirm") != id {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "删除会删掉整个项目，需要 confirm=<项目 id>",
		})
		return
	}
	p := h.mgr.Get(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	// An export walks this directory and a delete removes it. Let them queue
	// behind each other instead of letting one observe a tree the other is
	// changing.
	h.transferMu.Lock()
	defer h.transferMu.Unlock()
	p = h.mgr.Get(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	// A settings save writes the same manifest and pushes into the same kit.
	// Hold the project's lifecycle lock for the whole delete so the two cannot
	// interleave: without it the save can write project.json into a directory
	// this call already removed.
	// Different projects still delete concurrently, because the lock is per
	// project; transferMu stays the cross-project queue for export/import.
	unlock := p.LockLifecycle()
	defer unlock()

	// Stop writing before removing: a live run's finish() would recreate files
	// in a directory this call is about to delete. Close the dispatch gate first
	// (SetDeleting seals admission for the whole window), then cancel what is
	// running now. There is no evidence window: a process shutdown waits for
	// executors to write down what they already have, but a delete does not owe
	// the engagement another turn.
	k := h.kit(id)
	if k != nil {
		k.srv.SetDeleting(true)
		if n := k.srv.CancelAllWithCause(model.CancelCauseProjectStop, deleteCancelReason); n > 0 {
			log.Printf("project: %s 删除取消了 %d 个运行", id, n)
		}
		if !k.srv.WaitIdle(deleteCancelSettleTimeout) {
			// Not a waiting window: the runs were already canceled above. Only a
			// run that ignores the cancel gets here, and the project stays usable
			// (gate reopened) so the operator can retry instead of losing it.
			k.srv.SetDeleting(false)
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "还有运行没收尾，稍后重试",
			})
			return
		}
		// The boot backfill writes this project's assets.db. It is not a run, so
		// WaitIdle does not cover it: wait before the library is closed and the
		// tree removed, bounded so a slow disk cannot hold the delete open.
		if !waitAssetBackfill(k, deleteCancelSettleTimeout) {
			log.Printf("project: %s 的资产回填未在 %s 内结束，继续删除", id, deleteCancelSettleTimeout)
		}
		if err := k.srv.CheckBrowserReleaseForDeletion(); err != nil {
			k.srv.SetDeleting(false)
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		// The commander's session credential is process-wide state: drop it
		// before the runtime goes away, or a token for this project id would
		// keep resolving (and become a second commander if the id is re-created).
		k.srv.RevokeCommanderIdentity()
		k.cancel()
	}

	// Release the ledger handle before walking the tree. The store keeps one
	// idle connection (internal/store/sqlite.go), and Windows refuses to remove
	// a directory whose ledger/WAL files are still open. Everything above has
	// already sealed admission and settled the canceled runs, so no writer is
	// left. The project's asset library (same tree) is closed the same way.
	if err := p.Store.Close(); err != nil {
		log.Printf("project: %s 关闭账本失败：%v", id, err)
	}
	if k != nil && k.assets != nil {
		if err := k.assets.Store.Close(); err != nil {
			log.Printf("project: %s 关闭资产库失败：%v", id, err)
		}
	}
	if err := os.RemoveAll(p.Dir); err != nil {
		// The directory is still here, so the project must stay usable: an
		// operator can retry the delete or keep working. The old kit's context
		// is already canceled (decider, watchdog, purpose runs), so reopening
		// only the gate would leave a live-looking project with a dead brain.
		// Rebuild the runtime instead; the new kit starts with the delete gate
		// open and a fresh project context (D75). The ledger was closed above,
		// so the rebuild needs it reopened first; if that fails, the runtime
		// cannot be trusted and the operator is told to restart.
		st, reopenErr := reopenDeletedLedger(p)
		if reopenErr != nil {
			log.Printf("project: %s 目录没删干净，账本也没能重开：%v / %v", id, err, reopenErr)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "目录没删干净：" + err.Error() + "；" + reopenErr.Error(),
			})
			return
		}
		p.Store = st
		if nk := h.attach(p); nk != nil {
			nk.srv.SetDeleting(false)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "目录没删干净：" + err.Error(),
		})
		return
	}
	h.mu.Lock()
	delete(h.kits, id)
	h.mu.Unlock()
	h.mgr.Remove(id)

	kept, err := h.vulns.MarkOrphaned(id)
	if err != nil {
		log.Printf("vulnlib: 标记 %s 的条目失败：%v", id, err)
	}
	log.Printf("project: 删除 %s（漏洞库保留 %d 条）", id, kept)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    id,
		"vulns_kept": kept,
		"projects":   h.mgr.Len(),
	})
}

// shutdownDrainTimeout is the longest a process stop waits for evidence
// wrap-up. It matches the api drain window ceiling (90s), so a stop stays
// bounded even if a caller passes something larger. A project delete does not
// use it: a delete cancels its runs immediately.
const shutdownDrainTimeout = 90 * time.Second

// shutdownCleanupGrace is the budget the console gives the whole cleanup
// (drain + canceled-run settlement + host stop). It must be larger than
// shutdownDrainTimeout; otherwise shutdownConsole returns while the drain is
// still running and process exit kills the evidence window it just opened.
const shutdownCleanupGrace = shutdownDrainTimeout + 30*time.Second

// hostStopBudget is the slice of the cleanup grace reserved for taking the local
// Hub and scan node down. Without it the drain can use the whole window and the
// cleanup goroutine is cut off, leaving both children listening after zrcin is gone —
// observed twice during exe swaps. The drain is capped to whatever is left.
const hostStopBudget = 5 * time.Second

// drainSettleTimeout is how long DrainAll waits for already-canceled runs to
// settle before hosts are stopped. The run's finish() must not race host
// teardown; the old 5s was shorter than a normal evidence ingest.
const drainSettleTimeout = 15 * time.Second

// DrainAll is the process-stop wiring point for main.go's shutdown goroutine:
//
//  1. seal each project (closing gate + decider pause);
//  2. api.DrainRunning — deliver the shared evidence-wrap-up notice, wait the
//     bounded window, then cancel whatever is still running with the restart
//     cause;
//  3. WaitIdle so the canceled runs settle (their finish() must not race hosts
//     being stopped or the process exiting);
//  4. revoke each dead runtime's commander identity.
//
// Projects are drained in parallel, so the whole stop is bounded by timeout
// rather than timeout×projects. It returns the number of runs the drain canceled.
// main.go must give the cleanup at least shutdownCleanupGrace; otherwise the
// process exits before this function can finish.
func (h *hub) DrainAll(timeout time.Duration) int {
	if timeout <= 0 || timeout > shutdownDrainTimeout {
		timeout = shutdownDrainTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		canceled int
	)
	for _, p := range h.mgr.All() {
		k := h.kit(p.ID)
		if k == nil {
			continue
		}
		wg.Add(1)
		go func(k *kit, id string) {
			defer wg.Done()
			// Seal first: nothing new may start during the evidence window.
			k.srv.BeginDrain()
			n, err := k.srv.DrainRunning(ctx, timeout)
			if err != nil {
				log.Printf("shutdown: %s 的收尾窗口被中断：%v", id, err)
			}
			if !k.srv.WaitIdle(drainSettleTimeout) {
				log.Printf("shutdown: %s 仍有运行未在 %s 内结束", id, drainSettleTimeout)
			}
			// The boot backfill is not a run; wait for its write too, or the
			// process exits while assets.db is still being written.
			if !waitAssetBackfill(k, drainSettleTimeout) {
				log.Printf("shutdown: %s 的资产回填未在 %s 内结束", id, drainSettleTimeout)
			}
			// The commander's session credential belongs to this runtime; drop it
			// once the rounds are gone (same rule the old shutdown path had).
			k.srv.RevokeCommanderIdentity()
			mu.Lock()
			canceled += n
			mu.Unlock()
		}(k, p.ID)
	}
	wg.Wait()
	return canceled
}

func (h *hub) serveVulns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	project := r.URL.Query().Get("project")
	q := r.URL.Query().Get("q")
	list := h.vulns.List(project, q, limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"vulns": list,
		// total is the whole library; matched is what the current filter hits,
		// including rows beyond this page's limit.
		"total":   h.vulns.Len(),
		"matched": h.vulns.Count(project, q),
		// active excludes withdrawn entries, matching the graph page's
		// board.facts.by_kind.vuln (which skips retracted facts). The evidence
		// page uses it for the project header so the two counts agree.
		"active": h.vulns.CountActive(project, q),
	})
}

// serveVulnVector is the operator's write path for one entry's CVSS vector
// (PUT /api/vulns/{id}/vector). The library validates and stores the
// normalized vector with its score and rating; the saved entry comes back so
// the console can render exactly what was stored instead of re-deriving it.
// An invalid vector is a 400 carrying the library's reason — the operator
// typed it and must see why it did not stick; an unknown id is a 404.
func (h *hub) serveVulnVector(w http.ResponseWriter, r *http.Request) {
	if h.vulns == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "漏洞库未启用"})
		return
	}
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 PUT"})
		return
	}
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/vulns/"), "/vector")
	if id == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个条目"})
		return
	}
	var in struct {
		Vector string `json:"vector"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：需要 vector 字段"})
		return
	}
	entry, err := h.vulns.SetVector(id, in.Vector)
	switch {
	case errors.Is(err, vulnlib.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, entry)
	}
}

// serveVulnEvidence streams one evidence copy from the vulnerability library.
//
// The library copies attacker-influenced bytes (a captured body, a dumped
// binary) and serves them from the console's own origin, so the default is a
// preview, not a download: inline, never sniffed, and CSP-sandboxed when the
// browser would render the file as a document. Saving the original is the
// explicit ?download=1 action. This mirrors the project evidence endpoint on
// the same rule; the document-type decision is shared through the evidence
// package instead of being copied per handler.
func (h *hub) serveVulnEvidence(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/vulns/evidence/")
	path, ok := h.vulns.EvidencePath(rel)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这份证据"})
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("download") == "1" {
		// FormatMediaType is the single writer of this header: it emits filename*
		// (RFC 2231/5987) for non-ASCII names and quotes specials.
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": pathpkg.Base(rel)}))
	} else {
		w.Header().Set("Content-Disposition", "inline")
		// The console's preview sheet frames PDFs; the instance-wide
		// X-Frame-Options: DENY (withSecurityHeaders) would block that
		// same-origin frame. Only this endpoint relaxes it, and document types
		// are CSP-sandboxed below.
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		if ct, ok := evidence.DocumentType("", path); ok {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Security-Policy", "sandbox")
		}
	}
	http.ServeFile(w, r, path)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// projectNameFromBrief derives a display name from the one-paragraph project
// brief. The simplified console does not ask for a name; an empty paragraph is
// still a legal (if useless) engagement, so the fallback is explicit instead of
// an error from Manager.Create.
func projectNameFromBrief(brief string) string {
	for _, line := range strings.Split(brief, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			r := []rune(line)
			if len(r) > 40 {
				return string(r[:40]) + "…"
			}
			return line
		}
	}
	return "未命名项目"
}
