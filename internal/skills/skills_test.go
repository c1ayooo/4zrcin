package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureWritesEmbeddedSkills(t *testing.T) {
	dir := t.TempDir()
	paths, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, Report, "SKILL.md")
	found := false
	for _, p := range paths {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("paths = %v, want %s", paths, want)
	}
	body, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: zrcin-report", "findings.json"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("skill body missing %q", want)
		}
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	first, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info1, _ := os.Stat(first[0])
	second, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info2, _ := os.Stat(second[0])
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Error("unchanged skill should not be rewritten")
	}
}

func TestResolveByNameAndPath(t *testing.T) {
	dir := t.TempDir()
	paths, err := Ensure(dir)
	if err != nil || len(paths) == 0 {
		t.Fatalf("ensure: %v", err)
	}
	report := filepath.Join(dir, Report, "SKILL.md")
	got, err := Resolve([]string{Report, "", report}, dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("resolved = %v, %v; want 1 (duplicates dropped)", got, err)
	}
	if !strings.HasSuffix(got[0], filepath.Join(Report, "SKILL.md")) {
		t.Fatalf("resolved = %q", got[0])
	}
}

// Harness discovers `.cyber/skills` relative to its working directory; Install
// is how the commander skill lands there, so the session (not zrcin) expands
// /skill:commander (D78).
func TestInstallPutsSkillWhereHarnessLooks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".cyber", "skills")
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, Commander, "SKILL.md")
	if p != want {
		t.Fatalf("installed = %s, want %s", p, want)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// The note contract must travel with the skill: a commander that does not
	// know its note is the memory across sessions will just re-scout after
	// memory loss (D80). The note is also the commander's own file of
	// conclusions and clues, not a chronological round log: the skill must say
	// what belongs in it and that it may rewrite/delete it (D106). The complete
	// contract travels too: the reason is the only thing the console can show
	// for "why is this met" (D96), and the goal judgement belongs to the
	// commander, not to a code count (D97). Completion is the stop rule: when
	// the goals are stamped and no direction is open, the round noops instead
	// of inventing more work (D102). The knowledge base is read in two steps:
	// the hit list carries no body, so the skill must name the field that says
	// a body exists and the call that opens exactly one entry. Without it the
	// commander either pulls nothing or pulls the whole library.
	for _, needle := range []string{"name: commander", "$ZRCIN_API", "$ZRCIN_API/api/kb", "has_detail", "api/kb?id=", "$ZRCIN_AUTH", "$ZRCIN_BATTLE", "`PUT /api/state`", ".zrcin/auth", "整份重写", "不是轮次日志", "只留对下一轮有价值", "可以自己整份重写或删改", "操作员定义", "说清目标口径怎么被证据满足", "目标是否达成由你", "没有待办、在途意图或显式等待事项", "结束本轮", "可复核的原始证据", "不当作结论或目标完成证明", "不依赖项目是否启用约束文档", "项目里已有事实时", "不会挂起等操作员", "一个意图对应一个可独立验收的结果", "待派发意图可以多于并发数", "槽空出来不会自动派发"} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("skill body missing %q", needle)
		}
	}
	// continue rebuilds the task book from the intent body, so its goal and
	// eval stay the original ones. The evaluator keeps judging that original
	// acceptance; a say/message cannot repurpose the run. The skill states the
	// consequence instead of leaving it to be inferred (a repurposed intent
	// would be scored against the wrong acceptance).
	for _, needle := range []string{
		"continue 的任务书按**原意图正文**重建，目标和 `eval` 不变",
		"评估器仍按原意图的验收判分",
		"新建一条带自己 `eval` 的意图",
		"continue 不改变意图的目标与 `eval`",
	} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing continue-scope semantics %q", needle)
		}
	}
	// The installed skill must describe the same handoff as the round prompt:
	// a pending intent title describes the action, with completion checked
	// separately. The evaluator pacing spec rides between the two stable halves
	// of that sentence, so each half is pinned on its own.
	intentHandoff := []string{
		"意图是交给执行者的下一步。意图标题写这一步的动作；`eval`（验收标准）是可选字段：写了，本轮会启用评估器，按它判完成度，不通过且还有进展时可能继续；不写，就不跑评估器，执行者按指派自判收手。",
		"`eval_rounds` 可选，是写给评估器的节奏口径",
		"不写则由评估器自行判断、上限 20 轮",
		"不写 `eval` 时，请在说明里写清怎样算完成（或本轮以什么信号收手），否则执行者没有停手线。",
	}
	for _, needle := range intentHandoff {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing intent handoff guidance %q", needle)
		}
	}
	// The first-turn skill used to assign the underlying engagement to the
	// commander, contradicting the round prompt's separation of execution and judgment.
	if strings.Contains(string(body), "你的职责是把渗透做完") {
		t.Error("commander skill assigns execution to the commander")
	}
	// The retired wording read as "one executor should take the whole batch":
	// it pushed the commander to pack several independently verifiable results
	// into one intent. The skill now states the unit instead.
	for _, gone := range []string{"不要强制每个意图都先拆分", "一个执行者能完成就直接完成"} {
		if strings.Contains(string(body), gone) {
			t.Errorf("commander skill still steers intent granularity with %q", gone)
		}
	}
	// Goal completion requires original evidence and excludes withdrawn facts
	// and notes; a review record is not a fact state.
	for _, want := range []string{
		"目标完成引用的每条事实都要有自己的原始证据且原件校验通过；已撤回的事实和 note 不能作为验收依据",
		// The commander decides continue vs a new intent; the difference is a
		// session fact. continue re-sends the task book rebuilt to current state
		// (the session's copy is history); a new intent starts a fresh session
		// that never sees the old conversation.
		"continue 在原会话上续话，保留原工作目录、已读上下文与现场材料；任务书按当前状态重建后随本轮输入重发，会话里的旧原文只是历史。新建意图是新会话，执行者只拿到新任务书和挂载的事实，不继承旧会话的上下文。",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing goal evidence guidance %q", want)
		}
	}
	for _, banned := range []string{"只引用支撑目标的那几条已验证事实", "未复核结论只能作为 candidate"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill unconditionally requires review: %q", banned)
		}
	}
	// A stale skill can conflict with a current round on stalls, review and
	// premise links, even when the control plane computes them correctly.
	for _, want := range []string{
		"确实无可推进时，写明具体卡点和正在等待的事项即可",
		"核验记录以账本当前内容为准",
		"`from_fact_ids` 挂载这一步建立在其上的事实",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing %q", want)
		}
	}
	// Context-window mechanics stay out of the skill (operator, 2026-11-11): the
	// window is per model and the harness reports the real usage, so a fixed
	// percentage or line cap in the skill only seeds invented thresholds (a
	// commander on a 1M window once warned a worker about "approaching 200k").
	// The round prompt carries the handoff instruction when the reported usage
	// actually reaches the line.
	for _, banned := range []string{"85%", "80%", "150 行", "上下文占用", "标准模式"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill must not hardcode context limits: found %q", banned)
		}
	}
	// The battlefield token no longer lives in the host environment: every
	// session inherits that environment, so the skill reads the per-round
	// identity file instead.
	if strings.Contains(string(body), "ZRCIN_AGENT_TOKEN") {
		t.Error("commander skill still reads the removed host-environment token")
	}
	// A current commander may apply an explicit operator instruction to a goal;
	// creation and edits must retain that provenance, without support-run access.
	for _, required := range []string{"operator_message_id", "操作员明确要求改变终点", "POST /api/goals/<id>/update", "/met 仍由操作员"} {
		if !strings.Contains(string(body), required) {
			t.Errorf("commander goal contract missing %q", required)
		}
	}
	for _, banned := range []string{"你维护全局目标", "evaluator"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill carries unsupported authority: %q", banned)
		}
	}
	// The commander's input must not carry report content: report generation and
	// its delivery gates belong to the operator's console, not to the commander
	// session, which ends at the ledger (D102). The skill may say that a review
	// record does not block reporting; it must not hand report authoring to the
	// commander.
	for _, banned := range []string{"报告正文", "生成报告", "写报告", "报告模板"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill assigns report content %q: the commander's job ends at the ledger (D102)", banned)
		}
	}
}

// The commander skill used to hardcode a Windows host and an evidence timing
// from the retired facts.jsonl entry. The console runs on Linux/macOS too, so
// the platform must come from the system prompt's Environment section; the
// structured declaration entry preserves evidence when it is submitted, not
// when the intent settles. A commander acting on the old sentence would either
// run Windows-only commands or misread an evidence gap.
func TestCommanderSkillTracksCurrentHostAndEvidenceTiming(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{
		"宿主跑在 Windows 上",
		"运行中补的证据在意图收口时登记进账本",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill still states the stale rule %q", banned)
		}
	}
	for _, want := range []string{
		"按系统提示的 `## Environment` 与 bash 工具描述判断",
		"证据在声明时即保全",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing the current rule %q", want)
		}
	}
}

// The executor's file tools only resolve paths inside the session workspace, so
// a skill selected by a control-plane path has to be staged under the case and
// referenced relatively. The directory copy keeps adjacent assets working.
func TestStageCopiesSkillIntoTheCaseAndReturnsRelativePaths(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(t.TempDir(), "demo")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "notes.txt"), []byte("asset\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Stage(work, []string{filepath.Join(src, "SKILL.md")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ".zrcin/skills/demo/SKILL.md" {
		t.Fatalf("stage = %v, want one relative SKILL.md", got)
	}
	if body, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(got[0]))); err != nil || string(body) != "# demo\n" {
		t.Fatalf("staged skill = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(work, ".zrcin", "skills", "demo", "notes.txt")); err != nil {
		t.Fatalf("adjacent asset was not copied: %v", err)
	}
}

// Commander is invoked by name from the control plane, but its body is not
// executor knowledge: `internal: true` hides it from the harness's skill list.
// Collaborate must stay visible so a solo executor can discover that
// peer/access APIs exist. The report outline is not installed at all; its body
// is injected into the report turn by internal/report.
func TestRoleOnlySkillsStayHiddenFromExecutors(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "internal: true") {
		t.Error("commander skill is visible to executors")
	}

	p, err = Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "internal: true") {
		t.Error("collaborate skill is hidden from the executors that need it")
	}
}

func TestBodyCarriesReportOutlineWithoutFrontmatter(t *testing.T) {
	body, err := Body(Report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "internal: true") || strings.Contains(body, "description:") {
		t.Errorf("report body still carries frontmatter:\n%s", body)
	}
	if !strings.Contains(body, "## 一、产物") {
		t.Errorf("report body lost its outline:\n%s", body)
	}
}

func TestResolveExplicitFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "custom.md")
	if err := os.WriteFile(p, []byte("---\nname: custom\ndescription: x\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve([]string{p}, dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("resolved = %v, %v", got, err)
	}
}

func TestExplicitSkillSelectionCannotSilentlyLoseMissingOrEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.md")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, selected := range []string{"missing", empty, dir} {
		if got, err := Resolve([]string{Report, selected}, dir); err == nil || got != nil {
			t.Fatalf("incomplete selection %q was accepted: %v, %v", selected, got, err)
		}
	}
}

// The intent-state contract (round 3b): a direction ends up parked or carrying
// stop fields — there is no held/claimed/failed intent state, cancel is one
// route (park, reason required), and the operator's stop fence answers
// stopped_by_operator. A skill line teaching the old route or code would send
// the commander against the API it actually faces.
func TestCommanderSkillTracksStopAndParkContract(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`stopped_by_operator`",
		"带停止字段的 pending",
		"理由必写",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing %q", want)
		}
	}
	for _, banned := range []string{
		"held_by_operator",
		"/cancel",
		"done/failed/parked",
		"failed/pending",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill still carries the removed cancel/hold contract: %q", banned)
		}
	}
}

// Executors receive no mandatory skill: the handoff contract lives in the
// dispatch prompt so it cannot fail to load (D32). Skills still ship: the
// commander reads commander via /skill: expansion (D78), collaborate is
// discoverable content an executor reads only when it needs a peer or the live
// graph, and zrcin-vuln-report is the single-vuln auto-report variant of the
// report skill. All travel with the binary.
func TestShippedSkills(t *testing.T) {
	got := Names()
	want := []string{
		"api-security-testing",
		"application-security-testing",
		Collaborate,
		Commander,
		"conducting-internal-network-penetration-test",
		"find-security-vulnerabilities-in-code",
		"owasp-top-10-testing",
		"web-app-penetration-testing",
		Report,
		VulnReport,
	}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}
}

// The report skill is the single source of the deliverable's body shape. The
// body is the ten-section skeleton: overview → one group per finding → the
// re-verification appendix, with the verbatim slots named so a rename cannot
// silently change what the writer produces. Report-side verdict states stay
// banned: the report copies review records, it never invents a grade.
func TestReportSkillPinsNarrowedOutline(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Report, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	sections := []string{
		"## 一、产物",
		"## 二、正文结构",
		"## 三、每条漏洞的十段骨架",
		"## 四、findings.json 字段",
		"## 五、不写什么",
		"## 六、写法",
	}
	last := -1
	for _, s := range sections {
		i := strings.Index(string(body), s)
		if i < 0 {
			t.Fatalf("report skill missing section %q", s)
		}
		if i < last {
			t.Fatalf("report skill section %q is out of order", s)
		}
		last = i
	}
	for _, want := range []string{
		"概况", "附录「复验说明」", "severity_counts",
		"**等级与定级依据**", "**类型与 CWE**", "**影响资产**", "**漏洞URL**", "**描述**",
		"**测试账号与会话上下文**", "**复现步骤**", "**危害**", "**修复建议**", "**核验记录**",
		"逐字槽位", "evidence_by_source", "没有剖面的旧事实",
		"尚无核验记录", "fact_claim_version", "verifier_run", "不建每条漏洞的独立页面",
		"简体中文", "200 行",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("report skill missing %q", want)
		}
	}
	for _, banned := range []string{"confirmed", "candidate", "已复核", "待复核"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("report skill still carries the removed report contract: %q", banned)
		}
	}
	// 十段顺序在骨架表里按序出现：段名一旦换序，写侧的十段就跟着乱。
	segments := []string{"**等级与定级依据**", "**类型与 CWE**", "**影响资产**", "**漏洞URL**", "**描述**", "**测试账号与会话上下文**", "**复现步骤**", "**危害**", "**修复建议**", "**核验记录**"}
	last = -1
	for _, s := range segments {
		i := strings.Index(string(body), "| "+s)
		if i < 0 {
			t.Fatalf("report skill skeleton missing segment %q", s)
		}
		if i < last {
			t.Fatalf("report skill skeleton segment %q is out of order", s)
		}
		last = i
	}
}

// The collaboration skill must tell the executor where its identity is and that
// messages are not facts; otherwise the model would invent a sender or paste
// chat into facts.jsonl.
func TestCollaborateSkillCarriesIdentityAndBoundary(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"name: collaborate", ".zrcin/identity.json", "idempotency_key", "不是事实", "generation", "worker-note.md", "第二份账本", "篇幅由你判断", "战场态势（只读）", "$BATTLE", "has_detail", "$API/kb?id=", "<meta charset=\"utf-8\">", "curl.exe", "bash 工具描述为准"} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("collaborate skill missing %q", needle)
		}
	}
	// The declaration schema is defined once, in the task book's fact-writing
	// section; the skill defers to it and does not state whether a declaration
	// is required (operator, 2026-12-03).
	if !strings.Contains(string(body), "本轮任务书的「事实写入」") {
		t.Error("collaborate skill does not defer to the task book's fact-writing section")
	}
	for _, banned := range []string{"交接（必做）", "交接（可选）", "事实仍然按交接契约及时声明", "必须声明"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill still states the retired declaration requirement %q", banned)
		}
	}
	// Report/verification runs and the review queue are operator-side
	// post-processing: the executor skill must not name the harness evaluator.
	// The project's start/end text is not part of the executor's input at all —
	// its round is judged by this intent and its acceptance criterion alone, so
	// the skill must not promise it can read the goal document.
	if strings.Contains(string(body), "evaluator") {
		t.Error("collaborate skill must not expose the harness evaluator")
	}
	if !strings.Contains(string(body), "本轮目标就是本意图及其验收标准") {
		t.Error("collaborate skill must say the round's target is this intent and its acceptance criterion")
	}
	if strings.Contains(string(body), "执行者可读取") && strings.Contains(string(body), "终点") {
		t.Error("collaborate skill must not tell the executor the start/end documents are readable")
	}
	// Like the commander skill, the executor skill must not encode context
	// percentages: a run is not shown its own usage, so an "80%/85%" rule is
	// both unobservable and an invitation to invent thresholds. The control
	// plane owns recycling; the skill owns the note contract.
	for _, banned := range []string{"80%", "85%", "上下文会满"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill must not hardcode context limits: found %q", banned)
		}
	}
}

// Native ioa send is open to project sessions: the host and turn environments
// no longer set the harness switch that hides it. The skills must not keep the
// retired "closed" claim, and they carry the one 4zrcin-side timing the harness
// tool description cannot know — a message to a peer that is not running waits
// in IOA and is read from that peer's next prompt.
func TestSkillsStateNativeIOASendDeliveryTiming(t *testing.T) {
	for _, skill := range []string{Commander, Collaborate} {
		body, err := Body(skill)
		if err != nil {
			t.Fatalf("body %s: %v", skill, err)
		}
		if strings.Contains(body, "`ioa send` 已关闭") {
			t.Errorf("%s skill still says native ioa send is closed", skill)
		}
		for _, want := range []string{"ioa send", "--ref-messages", "未读消息（IOA）"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s skill missing native IOA send fact %q", skill, want)
			}
		}
	}
}
