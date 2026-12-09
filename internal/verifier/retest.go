// 修复后复测：一条用途为 retest 的运行，结论落为绑定断言版本的复核记录。
//
// 与复核（Run/Start）同构——同一运行互斥（running）、同一只读凭据与围栏、
// 同一段提示词边界——差异只在三处：产物是 retest.json 且判据是复测三态；
// 结论经 4zreport/retest 的状态机（Start/Conclude）落台账；复核记录的 verdict
// 按已定映射从复测状态得出（仍可复现→pass，已修复→reject，无法确认→
// needs_evidence）。它不联动漏洞库处置状态：复测结论是一条记录，不是事实
// 或条目的状态。
package verifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/skills"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zreport/retest"
	"google.golang.org/protobuf/types/known/anypb"
)

// RetestVerdictPath 是复测运行写结论的产物，相对其工作目录。
const RetestVerdictPath = "retest.json"

// retestVerdict 把复测状态映射成复核记录的三态结论。映射是已定的产品决定：
// 仍可复现 = 原断言依然成立（pass），已修复 = 原断言不再成立（reject），
// 无法确认 = 缺少可核验材料（needs_evidence）。
func retestVerdict(status retest.Status) string {
	switch status {
	case retest.StatusReproduced:
		return "pass"
	case retest.StatusFixed:
		return "reject"
	default:
		return "needs_evidence"
	}
}

// toModuleRetests 把台账行转成模块值对象（状态机运算只在模块包做）。
func toModuleRetests(rows []model.Retest) []retest.Retest {
	out := make([]retest.Retest, 0, len(rows))
	for _, r := range rows {
		m, ok := toModuleRetest(r)
		if ok {
			out = append(out, m)
		}
	}
	return out
}

func toModuleRetest(r model.Retest) (retest.Retest, bool) {
	status, err := retest.ParseStatus(r.Status)
	if err != nil {
		return retest.Retest{}, false
	}
	m := retest.Retest{
		ID: r.ID, FactID: r.FactID,
		AssertionVersion: strconv.FormatUint(r.AssertionVersion, 10),
		Status:           status, StartedAt: r.StartedAt, RunID: r.RunID,
		Note: r.Note, AssertionChanged: r.AssertionChanged,
	}
	if r.FinishedAt != nil {
		m.FinishedAt = *r.FinishedAt
	}
	return m, true
}

// fromModuleRetest 把模块值对象写回台账形状。
func fromModuleRetest(m retest.Retest) model.Retest {
	r := model.Retest{
		ID: m.ID, FactID: m.FactID,
		AssertionVersion: parseUintOrZero(m.AssertionVersion),
		Status:           m.Status.String(), StartedAt: m.StartedAt,
		RunID: m.RunID, Note: m.Note, AssertionChanged: m.AssertionChanged,
	}
	if !m.FinishedAt.IsZero() {
		at := m.FinishedAt
		r.FinishedAt = &at
	}
	return r
}

func parseUintOrZero(s string) uint64 {
	n, _ := strconv.ParseUint(s, 10, 64)
	return n
}

// BuildRetestPrompt 是复测运行的整份任务书。只写角色、可见面、判据、停手线
// 与输出契约；工具用法归 harness 工具描述，授权范围逐字带入不解释。只读
// 原件段与边界段与复核提示词共用同一段文字。
func BuildRetestPrompt(f model.Fact, assertionVersion uint64, evidence []string, scope string) string {
	var b strings.Builder
	b.WriteString("你是复测者。这条结论此前成立过；现在做修复后复测：重新执行一次最小复现，判断它此刻是否仍可复现。\n")
	b.WriteString("不要扩大范围、不要扫描新目标、不要改动任何已有文件（除了写 retest.json）。\n\n")

	b.WriteString("## 待复测结论\n")
	fmt.Fprintf(&b, "类型：%s\n标题：%s\n发起时断言：v%d\n", f.Kind, f.Title, assertionVersion)
	if f.Summary != "" {
		b.WriteString("摘要：" + f.Summary + "\n")
	}
	if f.Doc != "" {
		b.WriteString("详情：\n" + f.Doc + "\n")
	}
	if len(evidence) == 0 {
		b.WriteString("宣称的证据：（无）\n")
	} else {
		b.WriteString("宣称的证据：\n")
		for _, p := range evidence {
			b.WriteString("- " + p + "\n")
		}
	}

	b.WriteString("\n## 只读原件\n")
	b.WriteString(readOnlySurfaceText)
	b.WriteString("本轮只看这条结论的证据原件：不要浏览别的意图的结论或证据，也不要去翻账本里的其它表。\n")
	if scope != "" {
		b.WriteString("\n授权范围：" + scope + "\n")
	}

	b.WriteString("\n## 判据\n")
	b.WriteString("复测只回答一件事：修复之后，这条漏洞还能不能按原样复现。\n")
	b.WriteString("- reproduced：复现成功，关键现象仍出现——漏洞仍在\n")
	b.WriteString("- fixed：复现失败，且失败方式指向修复生效（目标已不存在、访问被拒绝、行为与结论描述不再一致）\n")
	b.WriteString("- inconclusive：无法执行或无法判断（目标不可达、材料缺失、环境变化到无法与原结论比对）\n")
	b.WriteString("只按你自己跑出来的输出判定；不要复用原证据或原结论的说法当你的结果。\n")

	b.WriteString("\n" + materialBoundaryHeading + "\n")
	b.WriteString(claimBoundaryText)
	b.WriteString(injectionDefenseText)

	b.WriteString("\n## 停手线\n")
	b.WriteString("目标不可达、材料缺失或环境变化到无法与原结论比对时，如实地判 inconclusive；不要为得出 reproduced 或 fixed 而扩大范围、换目标重打或改用别的攻击路径。\n")

	b.WriteString("\n## 输出\n")
	fmt.Fprintf(&b, "把结论写进当前目录的 %s：\n", RetestVerdictPath)
	b.WriteString(`{"status":"reproduced|fixed|inconclusive","note":"一句判断理由","proof":"你执行了什么、看到的关键输出"}` + "\n")
	b.WriteString(notesLanguageLine)
	return b.String()
}

type retestArtifact struct {
	Status string `json:"status"`
	Note   string `json:"note"`
	Proof  string `json:"proof"`
}

// maxVerdictBytes caps the conclusion files the shell reads back: the model
// writes them, and an unbounded read is a memory lever it must not have
// (report-S4 丙-2). 1 MiB is far above any honest verdict.
const maxVerdictBytes = 1 << 20

// errFileTooLarge marks a capped read that hit its cap; callers decide
// whether that is a bad artifact or an incomparable evidence file.
var errFileTooLarge = errors.New("文件超过读取大小上限")

// readFileCapped reads at most maxBytes bytes without loading the rest:
// ReadAll over a LimitReader, so an oversized file never enters memory whole.
func readFileCapped(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w（上限 %d 字节）", errFileTooLarge, maxBytes)
	}
	return raw, nil
}

// readRetestArtifact reads the run's conclusion. The status enum is closed,
// and a non-fixed conclusion must carry a note — same shape rules as the
// review's verdict file. The read is capped; an oversized artifact is a bad
// artifact, not something to parse partially.
func readRetestArtifact(path string) (retestArtifact, error) {
	raw, err := readFileCapped(path, maxVerdictBytes)
	if errors.Is(err, os.ErrNotExist) {
		return retestArtifact{}, fmt.Errorf("没写 %s", RetestVerdictPath)
	}
	if err != nil {
		return retestArtifact{}, fmt.Errorf("%s 读取失败：%v", RetestVerdictPath, err)
	}
	var a retestArtifact
	if err := json.Unmarshal(raw, &a); err != nil {
		return retestArtifact{}, fmt.Errorf("%s 不是合法 JSON", RetestVerdictPath)
	}
	a.Status = strings.ToLower(strings.TrimSpace(a.Status))
	switch a.Status {
	case model.RetestReproduced, model.RetestFixed, model.RetestInconclusive:
	default:
		return retestArtifact{}, fmt.Errorf("status 不合法：%q", a.Status)
	}
	if strings.TrimSpace(a.Note) == "" && a.Status != model.RetestFixed {
		return retestArtifact{}, fmt.Errorf("非 fixed 的结论必须写明 note")
	}
	return a, nil
}

// ErrRetestInProgress 标记台账里已有进行中的复测。
var ErrRetestInProgress = errors.New("同一事实已有进行中的复测")

// ErrFactNotFound 标记一个账本里没有的事实 id；调用方据此回 404。
var ErrFactNotFound = errors.New("fact not found")

// ErrNotEligible 标记资格不符（类别不是 vuln/cred，或事实已撤回）；调用方
// 据此回 409。判定用 errors.Is，不解析错误文本。
var ErrNotEligible = errors.New("只复测未撤回的 vuln/cred 结论；其他类别或已撤回的记录不可复测")

// RunRetest 同步跑完一次复测（调用方需要结论落定时用它）。资格与复核相同
// （ReviewEligible）；同一事实同时只有一个进行中的复核或复测（共享复核的
// 运行互斥）；同一事实已有进行中的复测（台账状态机）也拒绝。
func (v *Verifier) RunRetest(ctx context.Context, factID string) (model.Retest, error) {
	f, ok := v.Store.FactByID(factID)
	if !ok {
		return model.Retest{}, fmt.Errorf("%w: %s", ErrFactNotFound, factID)
	}
	if !store.ReviewEligible(f) {
		return model.Retest{}, ErrNotEligible
	}
	// 台账级的双发拒绝先于运行互斥：遗留的进行中行（重启遗留）与正在跑的
	// 复测都该拒绝，且错误点名进行中那条的 id。占位 id 只为过必填校验，
	// Start 是纯函数、无副作用。
	if _, err := retest.Start("probe", factID, strconv.FormatUint(f.ClaimVersion, 10), "",
		toModuleRetests(v.Store.Retests(factID)), time.Now()); err != nil {
		return model.Retest{}, fmt.Errorf("%w: %v", ErrRetestInProgress, err)
	}
	if v.Busy(factID) {
		return model.Retest{}, fmt.Errorf("%w: %s", ErrBusy, factID)
	}
	if nodeID := executor.ResolveNode(v.Exec, v.nodeFor(f)); !executor.NodeSharesCase(v.Exec, nodeID) {
		return model.Retest{}, &executor.SeparateCaseErr{Node: nodeID}
	}
	if !v.claim(factID) {
		return model.Retest{}, fmt.Errorf("%w: %s", ErrBusy, factID)
	}
	defer v.release(factID)
	if ctx == nil {
		ctx = context.Background()
	}
	return v.runRetest(ctx, f, factID)
}

// RunRetestAdmission is StartRetest's synchronous half: the same checks
// RunRetest makes before anything runs, so the API can answer 404/409 with a
// named reason instead of a 202 that dies in the background.
func (v *Verifier) RunRetestAdmission(ctx context.Context, factID string) error {
	f, ok := v.Store.FactByID(factID)
	if !ok {
		return fmt.Errorf("%w: %s", ErrFactNotFound, factID)
	}
	if !store.ReviewEligible(f) {
		return ErrNotEligible
	}
	// 与 RunRetest 同序：台账双发先于运行互斥，错误点名进行中那条的 id。
	if _, err := retest.Start("probe", factID, strconv.FormatUint(f.ClaimVersion, 10), "",
		toModuleRetests(v.Store.Retests(factID)), time.Now()); err != nil {
		return fmt.Errorf("%w: %v", ErrRetestInProgress, err)
	}
	if v.Busy(factID) {
		return fmt.Errorf("%w: %s", ErrBusy, factID)
	}
	if nodeID := executor.ResolveNode(v.Exec, v.nodeFor(f)); !executor.NodeSharesCase(v.Exec, nodeID) {
		return &executor.SeparateCaseErr{Node: nodeID}
	}
	return nil
}

// StartRetest 异步发起一次复测（202 语义）：校验同步给出明确错误，运行与
// 落账在后台完成。
func (v *Verifier) StartRetest(ctx context.Context, factID string, onDone func()) error {
	if err := v.RunRetestAdmission(ctx, factID); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		if _, err := v.RunRetest(ctx, factID); err == nil && onDone != nil {
			onDone()
		}
	}()
	return nil
}

// runRetest 执行一次复测。运行没有正常结束（被取消、超时、拨号失败、回合
// 出错）时按「无法确认」收口：运行行如实落败，台账行出结论、备注含原因，
// 复核记录绑定本 run——留进行中只会被双发检查锁死；只有控制面进程被杀才
// 把进行中的行留给重启收口。
func (v *Verifier) runRetest(ctx context.Context, f model.Fact, factID string) (model.Retest, error) {
	nodeID := v.nodeFor(f)
	if nodeID != "" && !executor.HasNode(v.Exec, nodeID) {
		return model.Retest{}, fmt.Errorf("复测节点 %s 已不在 nodes.json 里：结论只在那个网络位置可复现", nodeID)
	}
	if nodeID == "" {
		nodeID = executor.ResolveNode(v.Exec, "")
	}
	if !executor.NodeSharesCase(v.Exec, nodeID) {
		return model.Retest{}, &executor.SeparateCaseErr{Node: nodeID}
	}
	queuedAt := time.Now()
	run, err := v.Store.AddRun(model.Run{IntentID: f.IntentID, Node: nodeID, Purpose: "retest", QueuedAt: &queuedAt})
	if err != nil {
		return model.Retest{}, err
	}
	db, _, err := v.Store.PreparePurposeInput(run.ID)
	if err != nil {
		v.settleRetestRun(run.ID, model.RunFailed, err.Error(), time.Now())
		return model.Retest{}, err
	}
	evidence, err := v.verifiedEvidencePaths(db, f)
	if err != nil {
		v.settleRetestRun(run.ID, model.RunFailed, err.Error(), time.Now())
		return model.Retest{}, err
	}
	startedModule, err := retest.Start("rt_"+run.ID, factID, strconv.FormatUint(f.ClaimVersion, 10), run.ID,
		toModuleRetests(v.Store.Retests(factID)), time.Now())
	if err != nil {
		v.settleRetestRun(run.ID, model.RunFailed, err.Error(), time.Now())
		return model.Retest{}, err
	}
	if _, err := v.Store.AddRetest(fromModuleRetest(startedModule)); err != nil {
		v.settleRetestRun(run.ID, model.RunFailed, err.Error(), time.Now())
		return model.Retest{}, err
	}

	workDir := filepath.Join(v.CaseRoot, f.IntentID, ".retest", f.ID, run.ID)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		v.settleRetestRun(run.ID, model.RunFailed, err.Error(), time.Now())
		return model.Retest{}, err
	}

	if v.IssueRead != nil {
		cred, cerr := v.IssueRead(run.ID)
		if cerr != nil {
			v.settleRetestRun(run.ID, model.RunFailed, "只读凭证："+cerr.Error(), time.Now())
			return model.Retest{}, cerr
		}
		if werr := writeReadCredential(workDir, cred, f.IntentID); werr != nil {
			v.releaseRead(run.ID, workDir)
			v.settleRetestRun(run.ID, model.RunFailed, "写只读凭证："+werr.Error(), time.Now())
			return model.Retest{}, werr
		}
		defer v.releaseRead(run.ID, workDir)
	}
	emit, closeLog := func(executor.Event) {}, func() {}
	if v.Log != nil {
		emit, closeLog = v.Log(run.ID)
	}
	defer closeLog()

	// The harness reports the model it resolved in session_started. A retest
	// has no profile binding of its own; record the observed model only,
	// never an invented Profile/Provider (same accounting as the review).
	modelName := ""
	observe := func(ev executor.Event) {
		if modelName == "" {
			modelName = executor.SessionModel(ev)
		}
		emit(ev)
	}

	promptPaths := make([]string, len(evidence))
	for i, ev := range evidence {
		promptPaths[i] = ev.Path
	}
	scope := ""
	if v.ScopeFor != nil {
		scope = v.ScopeFor()
	} else {
		scope = v.Scope
	}
	prompt := BuildRetestPrompt(f, f.ClaimVersion, promptPaths, scope)
	if v.NoteInjected != nil {
		if n := MaterialBoundaryBytes(prompt); n > 0 {
			v.NoteInjected(run.ID, "untrusted_input_retest", n)
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	settle := func() string { return "" }
	// 复测是对外执行：走独立的 retest 通道，窗口关闭与项目暂停都会取消它
	// （复核的 D137 豁免不适用）；接缝为空回落 Track，夹具与旧行为不破。
	if v.TrackRetest != nil {
		settle = v.TrackRetest(run.ID, cancel)
	} else if v.Track != nil {
		settle = v.Track(run.ID, cancel)
	}
	// 登记之后再核一次发起接口那个判定：窗口可能恰好关在「202 已答」与这次
	// 登记之间——那时取消快照已经跑过，扫不到这一条。先登记、后核对：核对
	// 之前关的窗在这里挡住，核对之后关的窗被快照取消，对外执行两头都不漏。
	var gateRefusal string
	if v.RetestGate != nil {
		if err := v.RetestGate(); err != nil {
			gateRefusal = err.Error()
			cancel()
		}
	}
	// 复测与复核共用同一把辅助运行闸门（S4 乙-2）：容量等待可被操作员取消，
	// 但排队不消耗执行超时——长队列不是复测失败。
	var queueMS, executionMS *int64
	var executionStarted *time.Time
	var res executor.Result
	var runErr error
	if gateRefusal != "" {
		runErr = fmt.Errorf("复测未执行：%s", gateRefusal)
	}
	if runErr == nil && v.Admit != nil {
		var release func()
		release, runErr = v.Admit(ctx)
		if runErr == nil {
			defer release()
		}
	}
	if runErr == nil {
		if v.Timeout > 0 {
			var tcancel context.CancelFunc
			ctx, tcancel = context.WithTimeout(ctx, v.Timeout)
			defer tcancel()
		}
		started := time.Now()
		executionStarted = &started
		waitMS := started.Sub(queuedAt).Milliseconds()
		queueMS = &waitMS
		if _, serr := v.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.ExecutionStartedAt, r.QueueMS = executionStarted, queueMS
		}); serr != nil {
			runErr = serr
		}
	}
	stagedSkills, stageErr := skills.Stage(workDir, nil)
	if stageErr == nil && runErr == nil {
		var fence []*anypb.Any
		if v.FenceExtensions != nil {
			fence, runErr = v.FenceExtensions()
			if runErr != nil {
				runErr = fmt.Errorf("范围围栏配置无效：%w", runErr)
			}
		}
		if runErr == nil {
			res, runErr = v.Exec.Run(ctx, executor.Request{
				IntentID:   f.IntentID,
				Prompt:     prompt,
				WorkDir:    workDir,
				Node:       nodeID,
				Purpose:    "retest",
				Skills:     stagedSkills,
				Extensions: fence,
			}, observe)
		}
	}

	now := time.Now()
	if executionStarted != nil {
		ms := now.Sub(*executionStarted).Milliseconds()
		executionMS = &ms
	}
	cause := settle()
	if cause == "" && gateRefusal != "" {
		// 被第二道闸挡下的复测没有执行：走取消的同一条收口。
		cause = gateRefusal
	}
	if cause == "" && ctx.Err() != nil {
		// 无 cause 的上下文错误是执行超时（项目停止走 settle 的 cause）。
		cause = "复测超时（上限 " + v.Timeout.String() + "）"
		runStatus := model.RunFailed
		if rerr := ctx.Err(); rerr != nil && !errors.Is(rerr, context.DeadlineExceeded) {
			runStatus = model.RunCanceled
		}
		_, _ = v.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = runStatus
			r.CancelCause = map[bool]string{true: cause, false: ""}[runStatus == model.RunCanceled]
			r.QueueMS, r.ExecutionMS = queueMS, executionMS
			r.EndedAt = &now
			r.Tokens = res.Tokens
			r.StopReason = res.StopReason
			r.Model = modelName
			r.Usage = executor.UsageOf(res)
		})
		note := "复测未完成（" + cause + "）：按无法确认收口，可重新发起。"
		row, cerr := v.concludeRetest(run.ID, model.RetestInconclusive, note, factID)
		if cerr != nil {
			return model.Retest{}, fmt.Errorf("复测未完成（%s），收口失败：%v", cause, cerr)
		}
		return row, nil
	}
	if cause != "" {
		_, _ = v.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = model.RunCanceled
			r.CancelCause = cause
			r.QueueMS, r.ExecutionMS = queueMS, executionMS
			r.EndedAt = &now
			r.Tokens = res.Tokens
			r.StopReason = res.StopReason
			r.Model = modelName
			r.Usage = executor.UsageOf(res)
		})
		// 取消不是「没有答案」：按无法确认收口（备注含原因），台账行出
		// 结论、复测可以重新发起——留进行中只会被双发检查锁死。
		note := "复测已取消（" + cause + "）：按无法确认收口，可重新发起。"
		row, cerr := v.concludeRetest(run.ID, model.RetestInconclusive, note, factID)
		if cerr != nil {
			return model.Retest{}, fmt.Errorf("复测已取消（%s），收口失败：%v", cause, cerr)
		}
		return row, nil
	}
	runStatus := model.RunDone
	reason := ""
	if runErr != nil || res.ExitCode != 0 || res.IsError || res.StopReason == "error" {
		runStatus = model.RunFailed
		reason = strings.TrimSpace(res.Output)
		if runErr != nil {
			reason = runErr.Error()
		}
	}
	_, _ = v.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = runStatus
		r.QueueMS, r.ExecutionMS = queueMS, executionMS
		r.EndedAt = &now
		r.Events = res.Events
		r.ExitReason = reason
		r.Tokens = res.Tokens
		r.StopReason = res.StopReason
		r.Model = modelName
		r.Usage = executor.UsageOf(res)
	})
	if runStatus != model.RunDone {
		// 运行没有正常结束（拨号失败、回合出错）：同样按无法确认收口——
		// 只有控制面进程被杀才留进行中归重启收口。
		note := "复测运行没有正常结束（" + clip(reason, 300) + "）：按无法确认收口，可重新发起。"
		row, cerr := v.concludeRetest(run.ID, model.RetestInconclusive, note, factID)
		if cerr != nil {
			return model.Retest{}, fmt.Errorf("复测没有正常结束（%s），收口失败：%v", clip(reason, 300), cerr)
		}
		return row, nil
	}
	return v.finishRetest(run.ID, workDir, factID)
}

func (v *Verifier) settleRetestRun(runID string, status, reason string, now time.Time) {
	_, _ = v.Store.UpdateRun(runID, func(r *model.Run) {
		r.Status, r.ExitReason, r.EndedAt = status, reason, &now
	})
}

// finishRetest reads the artifact, concludes through the module state machine
// and appends the review record bound to the assertion version observed now.
func (v *Verifier) finishRetest(runID, workDir string, factID string) (model.Retest, error) {
	artifact, err := readRetestArtifact(filepath.Join(workDir, RetestVerdictPath))
	if err != nil {
		// 运行结束但没有可用结论：按模块语义收口为无法确认，理由进备注。
		return v.concludeRetest(runID, model.RetestInconclusive, "复测运行没有给出可用结论："+err.Error(), factID)
	}
	note := strings.TrimSpace(artifact.Note)
	if proof := strings.TrimSpace(artifact.Proof); proof != "" {
		if note != "" {
			note += "\n"
		}
		note += "证明：" + proof
	}
	return v.concludeRetest(runID, artifact.Status, note, factID)
}

// concludeRetest runs the module state machine against the ledger version now,
// folds the row back and appends the mapped review record. The review binds
// the version the store holds at conclusion time (the store refuses anything
// else); the version at start and whether it moved stay on the retest row and
// in the review's notes.
func (v *Verifier) concludeRetest(runID string, status model.RetestStatus, note, factID string) (model.Retest, error) {
	// 与复核记录同口径：台账行是运维记录，不收模型写的超大 proof 全文。
	note = clip(note, 4000)
	current, ok := v.Store.FactByID(factID)
	if !ok {
		return model.Retest{}, fmt.Errorf("fact %s not found", factID)
	}
	inProgressID := ""
	for _, r := range v.Store.Retests(factID) {
		if r.Status == model.RetestInProgress {
			inProgressID = r.ID
			break
		}
	}
	if inProgressID == "" {
		return model.Retest{}, fmt.Errorf("%w（没有找到进行中的复测行）", ErrRetestInProgress)
	}
	m, ok := toModuleRetest(inProgressRow(v, factID, inProgressID))
	if !ok {
		return model.Retest{}, fmt.Errorf("进行中的复测行状态不合法：%s", inProgressRow(v, factID, inProgressID).Status)
	}
	concluded, err := retest.ParseStatus(string(status))
	if err != nil {
		return model.Retest{}, err
	}
	updated, err := m.Conclude(concluded, strconv.FormatUint(current.ClaimVersion, 10), note, time.Now())
	if err != nil {
		return model.Retest{}, err
	}
	row := fromModuleRetest(updated)
	if _, err := v.Store.UpdateRetest(row.ID, func(r *model.Retest) { *r = row }); err != nil {
		return model.Retest{}, err
	}
	review := model.Review{
		FactID:  current.ID,
		Verdict: retestVerdict(concluded),
		Notes: fmt.Sprintf("复测 %s：发起时断言 v%d，结论时 v%d%s；%s",
			row.ID, row.AssertionVersion, current.ClaimVersion,
			map[bool]string{true: "（断言已变）", false: ""}[row.AssertionChanged], clip(note, 400)),
		VerifierRun: runID,
	}
	review.ClaimVersion, review.ClaimHash = current.ClaimVersion, current.ClaimHash
	if _, err := v.Store.ReviewFact(review); err != nil {
		return model.Retest{}, err
	}
	return row, nil
}

func inProgressRow(v *Verifier, factID, id string) model.Retest {
	for _, r := range v.Store.Retests(factID) {
		if r.ID == id {
			return r
		}
	}
	return model.Retest{}
}

// RestoreRetests 收口重启遗留：进行中的复测按「无法确认」结案（模块文档的
// 建议），理由写进备注；复核记录绑定其运行，台账行的 RunID 不丢。调用方在
// 启动阶段跑它，此时不存在仍在跑的复测运行。
func (v *Verifier) RestoreRetests() (int, error) {
	closed := 0
	var lastErr error
	for _, row := range v.Store.AllRetests() {
		if row.Status != model.RetestInProgress {
			continue
		}
		note := row.Note
		if note != "" {
			note += "；"
		}
		note += "控制面重启：复测中断，按无法确认收口，可重新发起。"
		if _, err := v.concludeRetest(row.RunID, model.RetestInconclusive, note, row.FactID); err != nil {
			lastErr = err
			continue
		}
		closed++
	}
	return closed, lastErr
}
