// Package report builds the customer-facing artifact.
//
// The report is a directory, not a rendered string. A report run writes index.md
// (prose) and findings.json (machine-readable rows); Go validates evidence
// integrity and refuses to call the result ready when it fails. Nothing here
// formats prose — that is the whole point of the split:排版交给模型，规则留给代码.
package report

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/skills"
	"github.com/c1ayooo/4zrcin/internal/store"
	"google.golang.org/protobuf/types/known/anypb"
)

// Layout inside <caseRoot>/reports/<id>/.
const (
	Dir         = "reports"
	MetaFile    = "report.json"
	Snapshot    = "snapshot.json"
	IndexFile   = "index.md"
	Findings    = "findings.json"
	ChecksFile  = "checks.json"
	EvidenceDir = "evidence"
)

// Report states. incomplete is not an error: it means "not deliverable yet".
const (
	StatusDraft      = "draft"
	StatusReady      = "ready"
	StatusIncomplete = "incomplete"
	StatusStale      = "stale"
)

// Finding is one line of findings.json: the machine-readable half of a report.
// A report carries only the conclusion's description, how to reproduce it, the
// evidence files it cites and the review record for the assertion it describes.
// There is no report-side verdict and no grade: those were the report inventing a
// state the ledger does not have.
type Finding struct {
	Fact string `json:"fact"`
	// FactClaimVersion is the claim version the row was written against. It
	// makes a report citation a (fact id, assertion version) pair: a later
	// correction does not silently turn an old report into coverage of the new
	// claim. Rows written before this field are version-unknown, never assumed
	// current.
	FactClaimVersion uint64   `json:"fact_claim_version,omitempty"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Reproduction     string   `json:"reproduction"`
	Evidence         []string `json:"evidence"`
	// Review is the review record for the current assertion, copied from the
	// snapshot. Older reports carry a different row shape (a report-side verdict
	// and grade); those keys are ignored on read, and the new fields render with
	// fallbacks.
	Review *ReviewRecord `json:"review,omitempty"`
	// Vuln 是这条结论的十段剖面：事实 profile 的原样转写加等级与定级依据。
	// 没有 profile 的事实省略整个键——报告如实缺那些段，不造空对象。
	Vuln *VulnRow `json:"vuln,omitempty"`
}

// VulnRow 是 findings.json 的 vuln 键：槽位与账本 VulnDetails 一一对应
// （vuln_type / cwe / assets / urls / impact / accounts / steps / harms /
// sample / boundary / fixes），外加随等级走的 severity 与 severity_note。
// 写侧逐字转写快照，这里只定义形状，不做任何归一或补齐。
type VulnRow struct {
	Severity     string `json:"severity,omitempty"`
	SeverityNote string `json:"severity_note,omitempty"`
	model.VulnDetails
}

// ReviewRecord is one review of the assertion a finding row describes. It is a
// record about a claim, not a state of the fact or of the report: "who looked,
// when, at which assertion version, with what verdict and notes". The report
// copies it; it never re-judges the conclusion.
type ReviewRecord struct {
	Verdict      string    `json:"verdict"` // pass|needs_evidence|reject
	Notes        string    `json:"notes,omitempty"`
	ClaimVersion uint64    `json:"claim_version"`
	At           time.Time `json:"at"`
	// By names the actor: "verifier" for a verifier run, otherwise the operator.
	By          string `json:"by,omitempty"`
	VerifierRun string `json:"verifier_run,omitempty"`
}

// Check is one invariant, verified or not.
type Check struct {
	Rule   string `json:"rule"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	// QuotesTotal/QuotesUnmatched 只由 evidence_quotes 写入（其余规则省略）：
	// 前端用这两个数拼界面文案，不解析 Detail 的自由文本。
	QuotesTotal     int `json:"quotes_total,omitempty"`
	QuotesUnmatched int `json:"quotes_unmatched,omitempty"`
	// Steps* 只由 steps_consistent 写入；Counts* 只由 counts_consistent 写入。
	// 两条都是只提示不判负的确定性检查，数字进结构化字段供前端拼文案。
	StepsTotal        int `json:"steps_total,omitempty"`
	StepsMissingTitle int `json:"steps_missing_title,omitempty"`
	StepsUnresolved   int `json:"steps_unresolved,omitempty"`
	// CountsExpected/CountsActual：概况计数核对两侧——expected 来自
	// report.json 的 severity_counts（冻结快照算定），actual 来自 findings
	// 行按账本等级的分解。键是 severity 原值，空串 = 未标注等级。
	CountsExpected map[string]int `json:"counts_expected,omitempty"`
	CountsActual   map[string]int `json:"counts_actual,omitempty"`
}

// Meta is report.json: the index a reader (or the UI) can trust without
// parsing prose.
type Meta struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	SourceDigest string     `json:"source_digest"`
	ScopeDigest  string     `json:"scope_digest,omitempty"`
	Findings     int        `json:"findings"`
	RunID        string     `json:"run_id,omitempty"`
	Checks       []Check    `json:"checks,omitempty"`
	// Title 由生成时代码拼装（`<项目名> 渗透测试报告（YYYY-MM-DD）`），不由
	// 模型编：正文一级标题与列表行标题都取它。项目名缺省时只带日期，不猜。
	Title string `json:"title,omitempty"`
	// SeverityCounts 是各等级结论数，生成时从冻结快照的事实算定。概况段的
	// 计数是逐字槽位：写侧从这里转写，校验侧（counts_consistent）拿它与
	// findings 行按账本等级的分解核对。键是 severity 原值，空串 = 未标注。
	SeverityCounts map[string]int `json:"severity_counts,omitempty"`
	// VulnRef 非空表示这是单漏洞自动报告，值是那条漏洞事实的 id；
	// 空 = 整项目报告。
	VulnRef string `json:"vuln_ref,omitempty"`
	// HasReplay 是生成时就定死的「证据副本里有完整 HTTP 报文」标记，与下载
	// 端点同一口径（ReplayRequests）：列表与详情据此决定是否显示「复现包」
	// 下载项，下载时再按同一口径组装，确实没有就 404。
	HasReplay bool `json:"has_replay,omitempty"`
	// Instructions 是操作员在生成前填写的附加要求原样留痕。它不是事实，不进
	// 校验、不进正文逐字槽位；只让读报告的人能追溯这次写侧收到的额外要求。
	Instructions string `json:"instructions,omitempty"`
}

// severityCounts 把事实等级按原值计数：空串 = 未标注等级，未知取值保持
// 原键——计数不改写、不归并，读侧自己判断。
func severityCounts(facts []model.Fact) map[string]int {
	out := map[string]int{}
	for _, f := range facts {
		out[f.Severity]++
	}
	return out
}

// reportTitle 把报告标题拼死在代码里：`<项目名> 渗透测试报告（YYYY-MM-DD）`。
// 项目名是唯一活值；缺省时只带日期——标题里没有模型编的内容。
func reportTitle(name string, at time.Time) string {
	name = strings.TrimSpace(name)
	if name != "" {
		return name + " 渗透测试报告（" + at.Format("2006-01-02") + "）"
	}
	return "渗透测试报告（" + at.Format("2006-01-02") + "）"
}

func (g *Generator) projectName() string {
	if g.NameFor == nil {
		return ""
	}
	return g.NameFor()
}

// Generator owns one report run at a time.
type Generator struct {
	ScopeFor func() string
	Admit    func(context.Context) (func(), error)
	Store    *store.Store
	Exec     executor.Executor
	CaseRoot string
	Scope    string
	Timeout  time.Duration
	// Node is where the report is written; empty means the executor's default.
	Node string
	// NodeFor overrides Node at generation time. The report is a documentation
	// pass, so it follows the project's default node, which may change between
	// generations.
	NodeFor func() string
	// Track hands the live run to the control plane, which cancels it when the
	// project is paused or deleted. The returned func is called after the
	// executor settles and reports the structured cancel cause ("" when nobody
	// canceled it). Without this the run kept writing into a project that was
	// stopping, and its row said failed when the control plane stopped it.
	Track func(runID string, cancel context.CancelFunc) func() string
	// TrackAuto 只对「暂停不取消」的触发（自动与评测）生效，替代 Track。
	// 完成报告是目标达成的交付物，不该被达成触发的 AutoPause 杀掉——宿主给
	// 它注册「暂停不取消、仅删除/停机取消」的通道（如 TrackReviewRun），让
	// 报告跑完。nil 时这类运行与手动运行同走 Track。
	TrackAuto func(runID string, cancel context.CancelFunc) func() string
	// Log opens the run's event journal and returns its appender and closer. It
	// is optional: a generator without it still writes the report, it just keeps
	// no `runs/<id>.jsonl`. The control plane supplies it so the writing pass is
	// auditable from the console like any other run.
	Log func(runID string) (func(executor.Event), func())
	// FenceExtensions builds the fence extensions (scope rules, red lines,
	// egress) the writing pass carries. A report run is this project's harness
	// session on the project's node, so the operator's fence holds here too.
	// Optional (nil): nothing rides. A returned error fails the run with the
	// field named.
	FenceExtensions func() ([]*anypb.Any, error)
	// OnAutoReady 只在**自动触发**的运行（StartVulnAuto / StartProjectAuto）
	// 落盘后调用，同一 goroutine 内同步执行；手动发起的报告（操作员 API）
	// 不经过它——自动报告的 wiki 推送编排挂这里，操作员手动出稿不被连带推送。
	// 生成失败不调。
	OnAutoReady func(Meta)
	// NameFor returns the project name the title is assembled from. The title
	// is code-assembled（`<项目名> 渗透测试报告（YYYY-MM-DD）`）——the writer
	// transcribes report.json, it never invents one. nil or an empty name
	// degrades the title to「渗透测试报告（日期）」: the absence is honest.
	NameFor func() string

	mu      sync.Mutex
	running bool
}

// runSpec 是一次运行「为了什么、由谁发起」：限定的事实与触发方式。start 把
// 它按值交给这次运行的 goroutine。它以前存在生成器的字段里，而 start 在
// 返回时就把字段清空——generate 在冻结快照之后才读（冻结是毫秒级，发布钩子
// 在几分钟后），所以每次异步运行读到的都是「手动、整项目」：自动报告会被
// 暂停取消、从不发布，单漏洞报告出成整项目报告。
type runSpec struct {
	factID      string // 空 = 整项目报告
	trigger     trigger
	instructions string // 操作员生成前附加要求；拼进写侧 prompt，并落进 report.json 留痕
}

// trigger 是报告的一次触发起态：登记通道与发布行为在类型里配死。可被暂停
// 取消、却落盘后发布——这第四种组合构造不出来。
//
//	triggerManual — 手动出稿：走 Track（暂停可取消），落盘后不发布；
//	triggerAuto   — 自动报告（StartVulnAuto/StartProjectAuto）：走 TrackAuto
//	                （暂停不取消），落盘后经 OnAutoReady 发布；
//	triggerEval   — 报告评测（StartEvalReport）：走 TrackAuto（暂停不取消），
//	                OnAutoReady 永不调用——合成样本的报告绝不推到真实通道。
type trigger int

const (
	triggerManual trigger = iota
	triggerAuto
	triggerEval
)

// pauseProof reports whether a project pause leaves this run alone. Only the
// manual report is the pause's to stop.
func (t trigger) pauseProof() bool {
	return t != triggerManual
}

// publishes reports whether this trigger's ready report goes out through
// OnAutoReady. Only the auto trigger publishes.
func (t trigger) publishes() bool {
	return t == triggerAuto
}

// trackFor 返回本次运行应使用的登记通道：自动与评测运行优先 TrackAuto
// （暂停不取消，宿主接 TrackReviewRun 语义），手动/未配置时回落 Track。
func (g *Generator) trackFor(t trigger) func(runID string, cancel context.CancelFunc) func() string {
	if t.pauseProof() && g.TrackAuto != nil {
		return g.TrackAuto
	}
	return g.Track
}

func (g *Generator) Busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running
}

// ScopeDigest binds the report to the project documents supplied to its writer.
func ScopeDigest(scope string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
}

func (g *Generator) scope() string {
	if g.ScopeFor != nil {
		return g.ScopeFor()
	}
	return g.Scope
}

// Dir returns the absolute directory of one report.
func (g *Generator) Dir(id string) string {
	return filepath.Join(g.CaseRoot, Dir, id)
}

func (g *Generator) reserve() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running {
		return false
	}
	g.running = true
	return true
}

func (g *Generator) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = false
}

// ErrBusy 表示生成器已被一份报告占用（一次一份，reserve 互斥）。宿主用
// errors.Is 区分「值得等它跑完再重试」与其他启动失败——目标达成时先一步
// 占住生成器的单漏洞报告跑完后，完成报告应接着出，而不是报失败收场。
var ErrBusy = errors.New("已有报告在生成中")

// Start reserves the generator and persists a run before returning its receipt.
func (g *Generator) Start(ctx context.Context, onError func(error)) (string, error) {
	return g.StartWithInstructions(ctx, "", onError)
}

// StartWithInstructions is the manual entry with an operator's pre-generation
// note. The note only adds to the writing brief; it never changes which facts
// may land (that stays with the frozen snapshot) and is saved on the report.
func (g *Generator) StartWithInstructions(ctx context.Context, instructions string, onError func(error)) (string, error) {
	return g.start(ctx, runSpec{instructions: strings.TrimSpace(instructions)}, onError)
}

// StartEvalReport 以评测模式生成一份整项目报告：登记在「暂停不取消」通道上
// （TrackAuto，未配置回落 Track，与自动运行同一规则），OnAutoReady 永不调用
// ——评测的合成样本报告绝不推到真实通道。它是报告评测命令（zrcin-report-eval）
// 的触发面，只在实例的评测模式下可达。
func (g *Generator) StartEvalReport(ctx context.Context, onError func(error)) (string, error) {
	return g.start(ctx, runSpec{trigger: triggerEval}, onError)
}

// StartVulnAuto 以单漏洞模式生成一份自动报告。factID 为空视为编程错误：
// 单漏洞入口必须带目标，走 Start。
func (g *Generator) StartVulnAuto(ctx context.Context, factID string, onError func(error)) (string, error) {
	if strings.TrimSpace(factID) == "" {
		return "", fmt.Errorf("单漏洞自动报告缺少目标事实 id")
	}
	return g.start(ctx, runSpec{factID: factID, trigger: triggerAuto}, onError)
}

// StartProjectAuto 以整项目模式生成一份自动报告。
func (g *Generator) StartProjectAuto(ctx context.Context, onError func(error)) (string, error) {
	return g.start(ctx, runSpec{trigger: triggerAuto}, onError)
}

func (g *Generator) start(ctx context.Context, spec runSpec, onError func(error)) (string, error) {
	if !g.reserve() {
		return "", ErrBusy
	}
	if err := g.preflight(); err != nil {
		g.release()
		return "", err
	}
	run, err := g.prepareRun()
	if err != nil {
		g.release()
		return "", err
	}
	go func() {
		defer g.release()
		if _, err := g.generate(ctx, run, spec); err != nil && onError != nil {
			onError(err)
		}
	}()
	return run.ID, nil
}

// Generate writes one whole-project manual report synchronously and returns
// its meta.
func (g *Generator) Generate(ctx context.Context) (Meta, error) {
	return g.generateRun(ctx, runSpec{})
}

// generateRun is the synchronous body of one run, for callers that need a
// trigger other than manual without going through start's goroutine.
func (g *Generator) generateRun(ctx context.Context, spec runSpec) (Meta, error) {
	// 无论从哪个入口进来，纯空白要求都不落盘、也不进 prompt——空标题会让模型
	// 猜「操作员要求了什么」。入口已 Trim；这里再收一次是核心不依赖调用方。
	spec.instructions = strings.TrimSpace(spec.instructions)
	if !g.reserve() {
		return Meta{}, ErrBusy
	}
	defer g.release()
	run, err := g.prepareRun()
	if err != nil {
		return Meta{}, err
	}
	return g.generate(ctx, run, spec)
}

func (g *Generator) prepareRun() (model.Run, error) {

	// Resolve the writing node first: a report whose node has vanished must fail
	// before this run leaves a run row or a directory behind.
	nodeID := strings.TrimSpace(g.Node)
	if g.NodeFor != nil {
		if n := strings.TrimSpace(g.NodeFor()); n != "" {
			nodeID = n
		}
	}
	if nodeID != "" && !executor.HasNode(g.Exec, nodeID) {
		return model.Run{}, fmt.Errorf("报告节点 %s 已不在 nodes.json 里", nodeID)
	}
	if nodeID == "" {
		nodeID = executor.ResolveNode(g.Exec, "")
	}
	// A node without a shared case directory carries no filesystem the report
	// could read; refuse before the run row exists, not after a fake success.
	if !executor.NodeSharesCase(g.Exec, nodeID) {
		return model.Run{}, &executor.SeparateCaseErr{Node: nodeID}
	}

	// The run row comes before the freeze because PreparePurposeInput validates
	// the run under the store lock and records the frozen instruction versions on
	// it. It is not a report yet: report.json — the file List() advertises — is
	// written only after the freeze succeeds.
	return g.Store.AddRun(model.Run{Node: nodeID, Purpose: "report"})
}

func (g *Generator) generate(ctx context.Context, run model.Run, spec runSpec) (Meta, error) {
	fail := func(reason string) {
		now := time.Now()
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status, r.ExitReason, r.EndedAt = model.RunFailed, reason, &now
		})
	}

	// ONE freeze for the whole report. Facts, evidence rows/bytes, goals, the
	// effective persistent instructions, the source digest and the validation
	// ledger all come from this single locked clone. Before this, Generate took
	// Snapshot() here and froze the instructions later, so a fact or instruction
	// written in between produced a report whose snapshot, source digest and
	// checks disagreed about the input the writer actually read.
	scope := g.scope()
	db, _, err := g.Store.PreparePurposeInput(run.ID)
	if err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	id := store.NewID("rp")
	dir := g.Dir(id)
	for _, sub := range []string{"", EvidenceDir} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			fail(err.Error())
			return Meta{}, err
		}
	}
	// A failed generation must not leave a directory behind: once report.json
	// exists, List() advertises a draft that never finishes and there is no API
	// to delete it. Only a completed (ready or incomplete) report is kept.
	finished := false
	defer func() {
		if !finished {
			_ = os.RemoveAll(dir)
		}
	}()

	facts := reportable(db.Facts)
	facts, err = selectFacts(facts, spec.factID)
	if err != nil {
		fail(err.Error())
		return Meta{}, err
	}
	copied, err := g.copyEvidence(dir, db, facts)
	if err != nil {
		// Nothing was produced: do not leave an empty report directory behind
		// for List() to advertise. The run row is settled failed so the
		// generator does not keep looking like it is still writing.
		fail(err.Error())
		return Meta{}, err
	}
	if err := writeSnapshot(dir, db, copied, scope, nil, facts); err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	createdAt := time.Now()
	meta := Meta{
		ID:             id,
		Status:         StatusDraft,
		CreatedAt:      createdAt,
		SourceDigest:   board.ContentDigest(board.BuildFromDB(db, 20)),
		ScopeDigest:    ScopeDigest(scope),
		Findings:       len(facts),
		RunID:          run.ID,
		Title:          reportTitle(g.projectName(), createdAt),
		SeverityCounts: severityCounts(facts),
		Instructions:   spec.instructions,
	}
	// has_replay 与下载端点同口径：现在数一遍写死进 report.json，之后证据
	// 目录不再重读两次。
	if replayRequests, err := ReplayRequests(dir, db); err == nil && len(replayRequests) > 0 {
		meta.HasReplay = true
	}
	if spec.factID != "" {
		meta.VulnRef = spec.factID
	}
	if err := writeMeta(dir, meta); err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	// Journal the writing pass: the run row already counted its events, but with
	// no `runs/<id>.jsonl` the console showed "no log for run" and the execution
	// review was empty on the most expensive step of delivery.
	emit, closeLog := func(executor.Event) {}, func() {}
	if g.Log != nil {
		emit, closeLog = g.Log(run.ID)
	}
	defer closeLog()
	// The harness reports the model it resolved in session_started. A purpose run
	// requests no saved profile (Request.Profile is empty, so the host's default
	// answers), and the generator cannot know which saved entry that was. Record
	// only what is observed; an invented Profile/ResolvedProfile/Provider would
	// be a binding claim the generator cannot make.
	modelName := ""
	observe := func(ev executor.Event) {
		if modelName == "" {
			modelName = executor.SessionModel(ev)
		}
		emit(ev)
	}

	// The project may stop this run while it is writing (pause/delete). The
	// registry gives the control plane the cancel func; settle reports the
	// structured cause back so the row settles as canceled, not failed.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	settle := func() string { return "" }
	if track := g.trackFor(spec.trigger); track != nil {
		settle = track(run.ID, cancel)
	}
	if g.Timeout > 0 {
		var tcancel context.CancelFunc
		ctx, tcancel = context.WithTimeout(ctx, g.Timeout)
		defer tcancel()
	}

	started := time.Now()
	var res executor.Result
	var runErr error
	if g.Admit != nil {
		var release func()
		release, runErr = g.Admit(ctx)
		if runErr == nil {
			defer release()
		}
	}
	if runErr == nil {
		skillName := skills.Report
		prompt := BuildPrompt(len(facts), scope)
		if spec.factID != "" {
			skillName = skills.VulnReport
			prompt = BuildSinglePrompt(scope)
		}
		// 附加要求是操作员的写侧偏好，排在体例与材料之后、作为明确的一节附上。
		// 它不能越过硬约束：只写快照里的事实、两个产物、逐字槽位与校验仍由上面
		// 的体例和代码决定。空要求不写这一节，避免给模型一段空标题去猜。
		if spec.instructions != "" {
			prompt += "\n## 操作员的附加要求\n" + spec.instructions + "\n\n" +
				"以上要求只调整写法与侧重；体例、产物、逐字槽位、授权范围与校验规则不变，仍以技能与前文为准。\n"
		}
		body, bodyErr := skills.Body(skillName)
		if bodyErr != nil {
			runErr = fmt.Errorf("读取报告体例：%w", bodyErr)
		} else {
			// The fence rides the writing pass like any other turn; a
			// construction failure fails the run instead of writing unfenced.
			var fence []*anypb.Any
			if g.FenceExtensions != nil {
				fence, runErr = g.FenceExtensions()
				if runErr != nil {
					runErr = fmt.Errorf("范围围栏配置无效：%w", runErr)
				}
			}
			if runErr == nil {
				res, runErr = g.Exec.Run(ctx, executor.Request{
					Prompt:     body + "\n\n" + prompt,
					WorkDir:    dir,
					Node:       run.Node,
					Purpose:    "report",
					Extensions: fence,
				}, observe)
			}
		}
	}

	now := time.Now()
	if cause := settle(); cause != "" {
		// A canceled generation produced nothing: the deferred cleanup removes
		// the half-written report directory and no validation runs on a
		// deliverable that was never written.
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = model.RunCanceled
			r.CancelCause = cause
			r.StartedAt = started
			r.EndedAt = &now
			r.ExitReason = "项目停止：报告生成被取消"
			r.Events = res.Events
			r.Tokens = res.Tokens
			r.StopReason = res.StopReason
			r.Model = modelName
			r.Usage = executor.UsageOf(res)
		})
		return Meta{}, fmt.Errorf("报告生成已取消（%s）", cause)
	}

	status := model.RunDone
	reason := ""
	if runErr != nil || res.ExitCode != 0 || res.IsError || res.StopReason == "error" || ctx.Err() != nil {
		status = model.RunFailed
		reason = strings.TrimSpace(res.Output)
		if runErr != nil {
			reason = runErr.Error()
		}
	}
	recordRun := func(status, reason string) {
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = status
			r.StartedAt = started
			r.EndedAt = &now
			r.Events = res.Events
			r.ExitReason = reason
			// The writing pass costs tokens like any other run; leaving them out
			// hides the most expensive step of delivery. Unknown usage stays
			// unknown (Known=false), never a fabricated zero.
			r.Tokens = res.Tokens
			r.StopReason = res.StopReason
			r.Model = modelName
			r.Usage = executor.UsageOf(res)
		})
	}

	if status == model.RunFailed {
		recordRun(status, reason)
		return Meta{}, fmt.Errorf("报告生成未成功结束：%s", reason)
	}
	checks := Validate(dir, db)
	meta.Checks = checks
	meta.FinishedAt = &now
	meta.Status = StatusReady
	for _, c := range checks {
		if !c.OK {
			meta.Status = StatusIncomplete
			break
		}
	}
	if err := writeChecks(dir, checks); err != nil {
		recordRun(model.RunFailed, err.Error())
		return meta, err
	}
	if err := writeMeta(dir, meta); err != nil {
		recordRun(model.RunFailed, err.Error())
		return meta, err
	}
	finished = true
	recordRun(model.RunDone, "")
	if spec.trigger.publishes() && g.OnAutoReady != nil {
		g.OnAutoReady(meta)
	}
	return meta, nil
}

// reportable selects the facts that can appear as findings: conclusions, not
// observations. host/service/note/loot stay in the ledger. Withdrawal is the only
// state a fact records, and a withdrawn fact is kept for audit but never reported.
func reportable(facts []model.Fact) []model.Fact {
	out := make([]model.Fact, 0, len(facts))
	for _, f := range facts {
		switch f.Kind {
		case "vuln", "cred":
			if !f.Withdrawn() {
				out = append(out, f)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// selectFacts 是单漏洞模式的过滤：factID 为空原样返回；非空时只留那条事实，
// 找不到报错——宁可这次不出稿，也不出一份写着别的漏洞的报告。
func selectFacts(facts []model.Fact, factID string) ([]model.Fact, error) {
	if factID == "" {
		return facts, nil
	}
	var matched []model.Fact
	for _, f := range facts {
		if f.ID == factID {
			matched = append(matched, f)
		}
	}
	if len(matched) == 0 {
		return nil, fmt.Errorf("目标漏洞 %s 不在可报告结论里（可能已撤回）", factID)
	}
	return matched, nil
}

// copyEvidence puts every referenced artifact inside the report so it can be
// handed over as one folder. Returns fact id -> report-relative evidence paths.
//
// A missing original is a hard failure, not a thinner report. The whole promise
// of the deliverable is "every conclusion opens its proof"; quietly copying what
// is left would produce a report that looks complete and is not. The operator's
// way out is to restore the file or to withdraw the fact.
//
// A digest conflict is its own failure, reported separately: the original is
// present but its bytes are not the admitted proof (the preserved copy was
// altered). Copying them would turn tampering into a deliverable, so the report
// refuses and names the evidence id/file.
func (g *Generator) copyEvidence(dir string, db store.DB, facts []model.Fact) (map[string][]string, error) {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	out := make(map[string][]string, len(facts))
	var missing, conflicts []string
	for _, f := range facts {
		for _, eid := range f.EvidenceIDs {
			e, ok := byID[eid]
			if !ok {
				missing = append(missing, eid+"（图谱里没有这一行）")
				continue
			}
			name := eid + "-" + evidenceCopyName(e)
			dst := filepath.Join(dir, EvidenceDir, name)
			if err := evidence.CopyTo(g.CaseRoot, e, dst); err != nil {
				switch {
				case errors.Is(err, evidence.ErrDigestMismatch):
					conflicts = append(conflicts, eid+"（"+e.URI+"）")
				case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
					missing = append(missing, e.URI+"（事实 "+f.ID+"）")
				default:
					missing = append(missing, e.URI+"（复制失败："+err.Error()+"）")
				}
				continue
			}
			out[f.ID] = append(out[f.ID], EvidenceDir+"/"+name)
		}
	}
	if len(conflicts) > 0 {
		return nil, digestConflictError(conflicts)
	}
	if len(missing) > 0 {
		return nil, missingEvidenceError(missing)
	}
	return out, nil
}

// evidenceCopyName picks the human-facing filename inside the report. URI is the
// immutable object's address now (<sha256>), so it must not become the file name
// shown to a client; the admitted source name is the useful one. All candidates
// are reduced to a base name because the report serves this directory over HTTP.
func evidenceCopyName(e model.Evidence) string {
	for _, candidate := range []string{e.Name, e.SourceURI, e.URI} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		base := filepath.Base(filepath.FromSlash(candidate))
		if base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return "evidence"
}

// snapshot is the input the report run reads. It is written by the control
// plane, never by the model: the model may describe the ledger, not extend it.
type snapshot struct {
	Scope string `json:"scope,omitempty"`
	// Instructions is the effective persistent constraint set this run obeyed
	// (the same rows whose versions the run row froze and whose text the prompt
	// carried). A report is only answerable if a later reader can tell what it
	// was told it may not do; the prose prompt is not a durable record.
	Instructions []instructionView `json:"instructions,omitempty"`
	Facts        []factView        `json:"facts"`
	Goals        []model.Goal      `json:"goals"`
}

// instructionView is one persistent instruction as the report run received it:
// identity, frozen version, scope and text. The version is what an auditor
// compares against the run row; the text is what the writer actually read.
type instructionView struct {
	ID       string `json:"id"`
	Version  uint64 `json:"version"`
	IntentID string `json:"intent_id,omitempty"`
	Text     string `json:"text"`
}

type factView struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// ClaimVersion is the assertion the report writer saw. The finding row must
	// copy it so the citation stays bound to the content it described.
	ClaimVersion uint64 `json:"claim_version"`
	Title        string `json:"title"`
	Summary      string `json:"summary"`
	Doc          string `json:"doc,omitempty"`
	// Severity/SeverityNote/Profile 是十段骨架的逐字槽位来源：写侧原样转写进
	// findings 的 vuln 键，没有就缺省——快照不补齐、不改写。
	Severity     string             `json:"severity,omitempty"`
	SeverityNote string             `json:"severity_note,omitempty"`
	Profile      *model.VulnDetails `json:"profile,omitempty"`
	Surface      string             `json:"surface,omitempty"`
	Evidence     []string           `json:"evidence"`
	// EvidenceBySource 把步骤引用的名字空间（声明路径）映射到报告内的证据副本：
	// 键是证据行的 SourceURI 去掉意图前缀（执行者声明的路径）与证据原名（合成
	// 语料的引用按原文件名走）；两条同名的证据让名字键退出映射——按名字解析
	// 不了就不给键，写侧按纯文本照录，不猜。映射不改变引用本身，只给写侧对照。
	EvidenceBySource map[string]string `json:"evidence_by_source,omitempty"`
	// Review is the review record bound to the current assertion. The report
	// attaches it as-is; it is not a ledger state.
	Review *ReviewRecord `json:"review,omitempty"`
	// Refs are citations the ledger could not turn into bytes — a url, an
	// artifact id, or a file the run named that is gone. They cannot be
	// evidence, but the writer must not silently drop them: "we saw it at this
	// URL, we can no longer replay it" is information the client is entitled to.
	Refs []model.Ref `json:"refs,omitempty"`
}

func reviewsByFact(reviews []model.Review) map[string][]model.Review {
	out := make(map[string][]model.Review)
	for _, r := range reviews {
		out[r.FactID] = append(out[r.FactID], r)
	}
	return out
}

// viewOf narrows a ledger review into the record a report carries. The actor is
// derived from the record itself: a verifier run is named as such, anything else
// is the operator.
func viewOf(r model.Review) *ReviewRecord {
	by := "operator"
	if r.VerifierRun != "" {
		by = "verifier"
	}
	return &ReviewRecord{
		Verdict: r.Verdict, Notes: r.Notes, ClaimVersion: r.ClaimVersion,
		At: r.CreatedAt, By: by, VerifierRun: r.VerifierRun,
	}
}

func writeSnapshot(dir string, db store.DB, evidence map[string][]string, scope string, instructions []model.Instruction, facts []model.Fact) error {
	reviews := reviewsByFact(db.Reviews)
	s := snapshot{Scope: scope, Goals: db.Goals}
	for _, in := range instructions {
		s.Instructions = append(s.Instructions, instructionView{
			ID: in.ID, Version: in.Version, IntentID: in.IntentID, Text: in.Text,
		})
	}
	byEvidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e
	}
	for _, f := range facts {
		v := factView{
			ID: f.ID, ClaimVersion: f.ClaimVersion, Kind: f.Kind, Title: f.Title, Summary: f.Summary,
			Doc: f.Doc, Evidence: evidence[f.ID], Refs: f.Refs,
			Severity: f.Severity, SeverityNote: f.SeverityNote, Profile: f.Profile,
			EvidenceBySource: evidenceBySource(f, byEvidence, evidence[f.ID]),
		}
		if r, ok := model.LatestReviewForClaim(f, reviews[f.ID]); ok {
			v.Review = viewOf(r)
		}
		s.Facts = append(s.Facts, v)
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, Snapshot), b, 0o644)
}

// evidenceBySource builds the declaration-path → report-copy mapping a writer
// needs to turn a step citation into a link inside the report. Keys come from
// the ledger's own fields — the evidence row's SourceURI minus the intent
// prefix (the declared path), and the admitted source name — never from a
// guess. Two evidence rows sharing a name make that name ambiguous, so the
// name key drops out rather than pointing at one of them.
func evidenceBySource(f model.Fact, byEvidence map[string]model.Evidence, copies []string) map[string]string {
	if len(f.EvidenceIDs) == 0 || len(copies) == 0 {
		return nil
	}
	out := make(map[string]string, 2*len(f.EvidenceIDs))
	byName := make(map[string]string, len(f.EvidenceIDs))
	ambiguous := map[string]bool{}
	for _, eid := range f.EvidenceIDs {
		e, ok := byEvidence[eid]
		if !ok {
			continue
		}
		rel := EvidenceDir + "/" + eid + "-" + evidenceCopyName(e)
		if strings.HasPrefix(e.SourceURI, f.IntentID+"/") {
			out[strings.TrimPrefix(e.SourceURI, f.IntentID+"/")] = rel
		}
		name := filepath.Base(filepath.FromSlash(e.Name))
		if name == "" || name == "." {
			continue
		}
		if prev, seen := byName[name]; seen && prev != rel {
			ambiguous[name] = true
		}
		byName[name] = rel
	}
	for name, rel := range byName {
		if !ambiguous[name] {
			if _, taken := out[name]; !taken {
				out[name] = rel
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func writeMeta(dir string, m Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, MetaFile), b, 0o644)
}

func writeChecks(dir string, checks []Check) error {
	b, err := json.MarshalIndent(checks, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ChecksFile), b, 0o644)
}

// SafePath resolves a report-relative path and refuses anything outside dir.
// The report directory is served over HTTP, so containment is not optional.
func SafePath(dir, rel string) (string, bool) {
	return safeJoin(dir, rel)
}

// Evidence issue kinds. The API shows them as machine codes; the generator's
// own error strings use the same classification so the preflight shown before
// generation and the refusal during generation cannot disagree.
const (
	EvidenceMissing        = "missing"         // the file (or its ledger row) is not there
	EvidenceDigestMismatch = "digest_mismatch" // the bytes are not the admitted proof
	EvidenceUnreadable     = "unreadable"      // the file exists but cannot be read
	EvidenceNoLedgerRow    = "no_ledger_row"   // an evidence id with no ledger row
)

// EvidenceIssue is one reason a report could not carry a cited proof. FactIDs
// names every conclusion that rests on the broken evidence, so the operator can
// fix or withdraw the right facts without reading the report writer's log.
type EvidenceIssue struct {
	Evidence string   `json:"evidence,omitempty"`
	URI      string   `json:"uri,omitempty"`
	FactIDs  []string `json:"fact_ids,omitempty"`
	Kind     string   `json:"kind"`
	Detail   string   `json:"detail,omitempty"`
}

// EvidenceIssues lists the evidence originals a report would cite but cannot
// trust: files that are gone, files whose bytes no longer match the digest the
// ledger recorded, and ids with no ledger row. The two operator problems are
// kept apart — restore the file vs. the preserved proof was altered — because
// the way out is different.
//
// One evidence id is one issue even when several conclusions cite it: the facts
// are attached to that issue instead of repeating the same broken path.
func EvidenceIssues(caseRoot string, db store.DB) (missing, conflicts []EvidenceIssue) {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	missingAt := map[string]int{}
	conflictAt := map[string]int{}
	for _, f := range reportable(db.Facts) {
		for _, eid := range f.EvidenceIDs {
			e, ok := byID[eid]
			if !ok {
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, FactIDs: []string{f.ID}, Kind: EvidenceNoLedgerRow,
						Detail: "图谱里没有这一行",
					})
				}
				continue
			}
			err := evidence.Verify(caseRoot, e)
			switch {
			case err == nil:
			case errors.Is(err, evidence.ErrDigestMismatch):
				if at, seen := conflictAt[eid]; seen {
					conflicts[at].FactIDs = appendUnique(conflicts[at].FactIDs, f.ID)
				} else {
					conflictAt[eid] = len(conflicts)
					conflicts = append(conflicts, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceDigestMismatch,
						Detail: "保全副本已被改动",
					})
				}
			case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceMissing,
						Detail: "原件不在",
					})
				}
			default:
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceUnreadable,
						Detail: err.Error(),
					})
				}
			}
		}
	}
	return missing, conflicts
}

func appendUnique(values []string, add string) []string {
	for _, v := range values {
		if v == add {
			return values
		}
	}
	return append(values, add)
}

// evidenceProblemText is the human sentence both the preflight and the copy path
// use for one structured issue.
func evidenceProblemText(i EvidenceIssue) string {
	facts := strings.Join(i.FactIDs, "、")
	switch i.Kind {
	case EvidenceNoLedgerRow:
		return i.Evidence + "（图谱里没有这一行；事实 " + facts + "）"
	case EvidenceDigestMismatch:
		return i.Evidence + "（" + i.URI + "；事实 " + facts + "）"
	case EvidenceUnreadable:
		return i.URI + "（事实 " + facts + "；无法读取：" + i.Detail + "）"
	default:
		if i.URI == "" {
			return i.Evidence + "（事实 " + facts + "）"
		}
		return i.URI + "（事实 " + facts + "）"
	}
}

// Preflight answers whether a report could be generated at all, without
// spending a model run. The API uses it to fail fast with a useful message.
func (g *Generator) Preflight() error {
	if g.Busy() {
		return ErrBusy
	}
	return g.preflight()
}

func (g *Generator) preflight() error {
	db := g.Store.Snapshot()
	facts := reportable(db.Facts)
	if len(facts) == 0 {
		return fmt.Errorf("还没有可写进报告的结论（vuln / cred）")
	}
	// Checked here, synchronously, so the operator sees it as a 409 instead of
	// a line in the server log while the request returns 202.
	missing, conflicts := EvidenceIssues(g.CaseRoot, db)
	if len(conflicts) > 0 {
		return digestConflictError(issueTexts(conflicts))
	}
	if len(missing) > 0 {
		return missingEvidenceError(issueTexts(missing))
	}
	return nil
}

func issueTexts(issues []EvidenceIssue) []string {
	out := make([]string, 0, len(issues))
	for _, i := range issues {
		out = append(out, evidenceProblemText(i))
	}
	return out
}

// missingEvidenceError is the one sentence both the preflight and the copy path
// say, so the operator gets the same two ways out wherever they hit it.
func missingEvidenceError(missing []string) error {
	return fmt.Errorf("证据原件不在，报告不能出：%s；补回文件，或撤回对应事实后再出报告",
		strings.Join(missing, "；"))
}

// digestConflictError refuses a report whose cited bytes no longer hash to the
// ledger's digest. It names the evidence id and address, and it does not offer
// "restore the working file" as the way out: the preserved proof itself is what
// changed, so the operator must restore the original bytes (or withdraw the fact).
func digestConflictError(conflicts []string) error {
	return fmt.Errorf("%w，报告不能出：%s；保全副本已被改动，需从备份恢复该原件（不要用工作路径的新内容顶替），或撤回对应事实后再出报告",
		evidence.ErrDigestMismatch, strings.Join(conflicts, "；"))
}

// ReadMeta loads one report's index from disk. The directory is the record;
// there is no reports table to drift away from it.
func ReadMeta(dir string) (Meta, error) {
	b, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return Meta{}, err
	}
	return m, nil
}

// List returns every report under the case root, newest first.
func List(caseRoot string) []Meta {
	root := filepath.Join(caseRoot, Dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := make([]Meta, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m, err := ReadMeta(filepath.Join(root, e.Name())); err == nil {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}
