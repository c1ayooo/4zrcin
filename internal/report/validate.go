package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zreport/evidencecheck"
)

// Validate checks a finished report against the evidence invariants that make it
// deliverable. Rules are structural, never stylistic: they must be things the
// model cannot argue its way around. The report body is free-form, so what the
// code guarantees is only that every row points at a live fact, copies the
// assertion version it saw, and cites evidence that is inside the report and
// belongs to that fact.
func Validate(dir string, db store.DB) []Check {
	var checks []Check
	add := func(rule string, ok bool, detail string) {
		checks = append(checks, Check{Rule: rule, OK: ok, Detail: detail})
	}

	// 1. findings.json parses into the agreed shape. A parse failure does not
	// stop the run: the remaining rules still report what else is missing.
	findings, err := readFindings(dir)
	if err != nil {
		add("findings_json", false, err.Error())
		findings = nil
	} else {
		add("findings_json", true, "")
	}

	byID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		byID[f.ID] = f
	}

	// 2. Every row names a fact that exists and may be reported. "May be
	// reported" is exactly reportable(): a conclusion kind the snapshot carries
	// and not withdrawn. A row pointing at an id nobody recorded is a claim
	// attached to nothing; a row for a withdrawn fact would report something the
	// operator took back.
	usable := make(map[string]bool)
	for _, f := range reportable(db.Facts) {
		usable[f.ID] = true
	}
	var stray []string
	for _, f := range findings {
		if !usable[f.Fact] {
			stray = append(stray, f.Fact)
		}
	}
	add("fact_exists", len(stray) == 0, "图谱里没有、已撤回或不可报告："+strings.Join(stray, "；"))

	// 3. Every row binds the assertion version it described. Without it a
	// citation is only a fact id, and a later correction would look covered by
	// an old report. The copy must match the ledger row the writer saw; a
	// version-unknown row is a writing error in a new report (old reports are
	// not re-validated on read, and the precheck treats their rows as unknown).
	var badVersion []string
	for _, f := range findings {
		fact, ok := byID[f.Fact]
		if !ok {
			continue // fact_exists already reports a row that resolves to nothing
		}
		switch {
		case f.FactClaimVersion == 0:
			badVersion = append(badVersion, f.Fact+" 缺少 fact_claim_version")
		case f.FactClaimVersion != fact.ClaimVersion:
			badVersion = append(badVersion, fmt.Sprintf("%s 报告 v%d / 账本 v%d", f.Fact, f.FactClaimVersion, fact.ClaimVersion))
		}
	}
	add("finding_claim_versions", len(badVersion) == 0, strings.Join(badVersion, "；"))

	// 4. Every evidence path resolves to a real file inside the report, and the
	// file belongs to the fact it is attached to: a report that swaps two proofs
	// is worse than one with no proof at all. The path is model-written, so it
	// goes through safeJoin; `../..` must not turn the check into a filesystem
	// probe outside the report directory. 复现步骤里的证据引用走同一判定：
	// 引用别的结论的证据副本（或指向不存在的文件）同样在这条里点名——十段
	// 骨架把引用搬进步骤，归属门槛不因此多一处也不少一处。
	var dangling []string
	for _, f := range findings {
		for _, rel := range f.Evidence {
			if msg := danglingEvidence(dir, db, byID, f.Fact, rel); msg != "" {
				dangling = append(dangling, msg)
			}
		}
		if f.Vuln == nil {
			continue
		}
		for _, step := range f.Vuln.Steps {
			for _, rel := range step.Evidence {
				if msg := danglingEvidence(dir, db, byID, f.Fact, rel); msg != "" {
					dangling = append(dangling, msg)
				}
			}
		}
	}
	add("evidence_inside", len(dangling) == 0, strings.Join(dangling, "；"))

	// 4.5 steps_consistent（只提示不判负）：十段骨架的复现步骤按声明顺序编号
	// （数组顺序即编号），每步有标题，步骤的证据引用解析到该条自己的证据副本
	// ——最后一项的归属判定已并入上一条 evidence_inside（判负不变），这里只
	// 出结构化计数：步数、缺标题数、引用未解析数。转写是否逐字、写得好不好，
	// 归评测与读它的人，不是交付门槛。
	stepsTotal, missingTitle, stepUnresolved := 0, 0, 0
	for _, f := range findings {
		if f.Vuln == nil {
			continue
		}
		for _, step := range f.Vuln.Steps {
			stepsTotal++
			if strings.TrimSpace(step.Title) == "" {
				missingTitle++
			}
			for _, rel := range step.Evidence {
				if msg := danglingEvidence(dir, db, byID, f.Fact, rel); msg != "" {
					stepUnresolved++
				}
			}
		}
	}
	stepDetail := fmt.Sprintf("复现步骤 %d 个（按声明顺序编号），%d 个缺标题，%d 个证据引用未解析到该条自己的证据副本", stepsTotal, missingTitle, stepUnresolved)
	add("steps_consistent", true, stepDetail)
	checks[len(checks)-1].StepsTotal = stepsTotal
	checks[len(checks)-1].StepsMissingTitle = missingTitle
	checks[len(checks)-1].StepsUnresolved = stepUnresolved

	// 4.6 counts_consistent（只提示不判负）：report.json 的 severity_counts
	// 是生成时从冻结快照算定的概况计数（逐字槽位的真值侧）；findings 行按
	// 账本等级分解是实际侧。两侧一致说明概况计数与报告行数对得上；行少了、
	// 多了都只进计数与 Detail，不拦交付。meta 没带 severity_counts（旧目录、
	// 手工构造的夹具）时如实说明，两侧数字都不造。
	if meta, err := ReadMeta(dir); err != nil || meta.SeverityCounts == nil {
		add("counts_consistent", true, "report.json 缺 severity_counts，概况计数无从核对")
	} else {
		actual := map[string]int{}
		for _, f := range findings {
			if fact, ok := byID[f.Fact]; ok {
				actual[fact.Severity]++
			}
		}
		add("counts_consistent", true, countsDetail("概况计数核对：report.json", meta.SeverityCounts, "；findings", actual))
		checks[len(checks)-1].CountsExpected = meta.SeverityCounts
		checks[len(checks)-1].CountsActual = actual
	}

	// 5. 引用核验（evidence_quotes）：findings.json 每条的 description、
	// reproduction 与十段骨架的复现步骤（标题、上下文、请求块、结果）、危害
	// 段里的围栏代码块逐行，能否在报告目录内该条结论自己的证据副本（safeJoin
	// 限定；归属由 evidence_inside 已核对）中逐字定位。只提示不判负：OK 恒为
	// true，报告状态不因它变 incomplete——引用定位只回答「转写是否逐字」，
	// 采信与否由读它的人决定。未匹配引用列前几条进 Detail，界面据此显示与悬停。
	quoteTotal, quoteMiss := 0, 0
	var misses []string
	// 单文件读取上限（S4 乙-6）：4zreport evidencecheck 文档把正文大小上限
	// 显式交给存储读取层（单段/累计 4 MiB），报告校验就是那个读取层。超限
	// 的证据不比对——把可比对子集当全量，会把它够不到的引用误报成未匹配。
	const maxQuoteEvidenceBytes = 4 << 20
	oversizeFindings := 0
	for _, f := range findings {
		quotes := evidencecheck.Extract(quotableText(f))
		if len(quotes) == 0 {
			continue
		}
		var bodies []evidencecheck.Body
		findingOversize := false
		for _, rel := range f.Evidence {
			abs, ok := safeJoin(dir, rel)
			if !ok {
				continue
			}
			raw, err := readEvidenceCapped(abs, maxQuoteEvidenceBytes)
			if err != nil {
				if errors.Is(err, errEvidenceTooLarge) {
					findingOversize = true
				}
				continue
			}
			bodies = append(bodies, evidencecheck.Body{ID: rel, Text: raw})
		}
		if findingOversize {
			oversizeFindings++
			continue
		}
		results, err := evidencecheck.CheckQuotes(quotes, bodies)
		if err != nil {
			// Body 列表在这里构造不出来时跳过该条：证据不完整已是
			// evidence_inside 的判定对象，这里不给它二次定罪。
			continue
		}
		for i, r := range results {
			quoteTotal++
			if r.Verdict != evidencecheck.VerdictMatched {
				quoteMiss++
				if len(misses) < 5 {
					misses = append(misses, quotes[i])
				}
			}
		}
	}
	quoteDetail := fmt.Sprintf("引用核验：%d 段，%d 段未在证据中定位；比对的是报告内证据副本", quoteTotal, quoteMiss)
	if oversizeFindings > 0 {
		quoteDetail += fmt.Sprintf("；%d 条结论的证据过大未比对", oversizeFindings)
	}
	if len(misses) > 0 {
		quoteDetail += "；未匹配：" + strings.Join(misses, "／")
	}
	// 计数是结构化字段：文案属于 Detail，数字属于字段，前端不切字符串。
	add("evidence_quotes", true, quoteDetail)
	checks[len(checks)-1].QuotesTotal = quoteTotal
	checks[len(checks)-1].QuotesUnmatched = quoteMiss

	return checks
}

// ownedBy reports whether rel (a report-relative evidence path) is one of the
// fact's evidence files. Ownership is checked by the evidence id prefix that
// copyEvidence writes.
func ownedBy(db store.DB, fact model.Fact, rel string) bool {
	base := filepath.Base(rel)
	for _, eid := range fact.EvidenceIDs {
		for _, e := range db.Evidence {
			if e.ID == eid && strings.HasPrefix(base, eid+"-") {
				return true
			}
		}
	}
	return false
}

// danglingEvidence returns the human sentence for one evidence path that does
// not resolve to the fact's own copy inside the report, or "" when it does.
// The conclusion's evidence list and the skeleton's step citations share this
// single judgment.
func danglingEvidence(dir string, db store.DB, byID map[string]model.Fact, factID, rel string) string {
	abs, ok := safeJoin(dir, rel)
	if !ok {
		return factID + " 路径越界 " + rel
	}
	if st, err := os.Stat(abs); err != nil || st.IsDir() {
		return factID + " 证据不存在 " + rel
	}
	if fact, ok := byID[factID]; ok && !ownedBy(db, fact, rel) {
		return factID + " 证据不属于该事实 " + rel
	}
	return ""
}

// countsDetail renders both sides of the counts comparison over the union of
// both key sets, zeros included: a bucket present on one side and absent on
// the other is exactly the drift a reader needs to see, so the detail spells
// it out instead of hiding it behind a missing key.
func countsDetail(prefix string, expected map[string]int, middle string, actual map[string]int) string {
	keys := map[string]bool{}
	for k := range expected {
		keys[k] = true
	}
	for k := range actual {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	left := make([]string, 0, len(sorted))
	right := make([]string, 0, len(sorted))
	for _, k := range sorted {
		name := k
		if k == "" {
			name = "未标注"
		}
		left = append(left, fmt.Sprintf("%s %d", name, expected[k]))
		right = append(right, fmt.Sprintf("%s %d", name, actual[k]))
	}
	return prefix + " {" + strings.Join(left, ", ") + "}" + middle + " {" + strings.Join(right, ", ") + "}"
}

// quotableText is the extraction input of evidence_quotes: the prose fields of
// one finding row. The skeleton's step blocks (title, context, request, result)
// and the harm section (harms, sample, boundary) joined in — the extraction
// itself (fenced blocks only) is unchanged.
func quotableText(f Finding) string {
	text := f.Description + "\n" + f.Reproduction
	if f.Vuln == nil {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	for _, step := range f.Vuln.Steps {
		b.WriteString("\n" + step.Title + "\n" + step.Context + "\n" + step.Request + "\n" + step.Result)
	}
	b.WriteString("\n" + strings.Join(f.Vuln.Harms, "\n"))
	b.WriteString("\n" + f.Vuln.Sample + "\n" + f.Vuln.Boundary)
	return b.String()
}

func safeJoin(dir, rel string) (string, bool) {
	rel = strings.TrimSpace(strings.TrimPrefix(rel, "./"))
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", false
	}
	// A Windows drive-relative path ("C:x") is not caught by IsAbs.
	if vol := filepath.VolumeName(rel); vol != "" {
		return "", false
	}
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	out, err := filepath.Rel(dir, abs)
	if err != nil || out == ".." || strings.HasPrefix(out, ".."+string(filepath.Separator)) {
		return "", false
	}
	return abs, true
}

// ReadFindings is the read-only accessor for one report's finding rows. The
// control plane compares the fact ids a report cites against the ledger, and it
// must read the same file the validator reads: a second parser would let the
// console's answer and the report's own checks disagree about one format.
func ReadFindings(dir string) ([]Finding, error) { return readFindings(dir) }

func readFindings(dir string) ([]Finding, error) {
	b, err := os.ReadFile(filepath.Join(dir, Findings))
	if err != nil {
		return nil, fmt.Errorf("缺少 %s", Findings)
	}
	var out []Finding
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s 不是合法的 JSON 数组", Findings)
	}
	return out, nil
}

// BuildPrompt is the whole brief of a report run. It carries the material, the
// two artifacts and the hard invariants — the ones the code also checks. The
// body's outline and wording live in the zrcin-report skill, which travels into
// the same turn prompt; restating them here is how the two drift apart.
func BuildPrompt(findings int, scope string) string {
	var b strings.Builder
	// The style half — two artifacts, per-finding sections, the findings.json
	// fields, what not to write — lives in the zrcin-report skill body, which the
	// generator prepends to this text. Restating it here made a second copy that
	// drifted from the validated skill; this prompt is only the control-plane
	// half: where the material is, how many findings may be written, and the
	// authorization scope.
	b.WriteString("你是报告撰写者。材料在当前目录；体例、产物与 findings.json 字段按上面的 zrcin-report 技能执行（只写 " + IndexFile + " 与 " + Findings + "，不建其他文件或目录）。\n\n")
	b.WriteString("## 材料（都在当前目录）\n")
	b.WriteString("- " + Snapshot + "：本次要写的事实、目标、范围（唯一的结论来源）；每条事实带它当前断言的核验记录，漏洞事实带它的十段剖面（profile）与声明路径到证据副本的映射（evidence_by_source）\n")
	b.WriteString("- report.json：本报告的标题（title）、编号、生成时间与各等级结论数（severity_counts）\n")
	b.WriteString("- " + EvidenceDir + "/：证据原文件，文件名形如 <证据id>-<原名>\n")
	fmt.Fprintf(&b, "- 可写结论 %d 条\n", findings)
	if scope != "" {
		b.WriteString("授权范围：" + scope + "\n")
	}
	return b.String()
}

// BuildSinglePrompt 是单漏洞报告运行的提示词：体例在 zrcin-vuln-report 技能里，
// 这里只指材料与「只有一条」这一事实。
func BuildSinglePrompt(scope string) string {
	var b strings.Builder
	b.WriteString("你是报告撰写者。材料在当前目录；体例、产物与 findings.json 字段按上面的 zrcin-vuln-report 技能执行（只写 " + IndexFile + " 与 " + Findings + "，不建其他文件或目录）。\n\n")
	b.WriteString("## 材料（都在当前目录）\n")
	b.WriteString("- " + Snapshot + "：本次只含那一条漏洞事实，附它当前断言的核验记录与十段剖面（profile）、evidence_by_source 映射（唯一的结论来源）\n")
	b.WriteString("- report.json：本报告的标题（title）、编号、生成时间与各等级结论数（severity_counts）\n")
	b.WriteString("- " + EvidenceDir + "/：证据原文件，文件名形如 <证据id>-<原名>\n")
	b.WriteString("- 可写结论只有 snapshot.json 里的那一条，不多不少\n")
	if scope != "" {
		b.WriteString("授权范围：" + scope + "\n")
	}
	return b.String()
}

// errEvidenceTooLarge marks a capped evidence read that hit its cap.
var errEvidenceTooLarge = errors.New("证据超过读取大小上限")

// readEvidenceCapped reads at most maxBytes bytes without loading the rest.
// 证据文件由节点保全、大小不受本仓控制；读取层按 evidencecheck 文档的口径
// 设单文件上限（4 MiB），避免校验路径的内存峰值无界。
func readEvidenceCapped(path string, maxBytes int64) ([]byte, error) {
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
		return nil, fmt.Errorf("%w（上限 %d 字节）", errEvidenceTooLarge, maxBytes)
	}
	return raw, nil
}
