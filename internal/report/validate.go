package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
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
	// probe outside the report directory.
	var dangling []string
	for _, f := range findings {
		for _, rel := range f.Evidence {
			abs, ok := safeJoin(dir, rel)
			if !ok {
				dangling = append(dangling, f.Fact+" 路径越界 "+rel)
				continue
			}
			if st, err := os.Stat(abs); err != nil || st.IsDir() {
				dangling = append(dangling, f.Fact+" 证据不存在 "+rel)
				continue
			}
			if fact, ok := byID[f.Fact]; ok && !ownedBy(db, fact, rel) {
				dangling = append(dangling, f.Fact+" 证据不属于该事实 "+rel)
			}
		}
	}
	add("evidence_inside", len(dangling) == 0, strings.Join(dangling, "；"))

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
	b.WriteString("- " + Snapshot + "：本次要写的事实、目标、范围（唯一的结论来源）；每条事实带它当前断言的核验记录\n")
	b.WriteString("- report.json：本报告的编号与生成时间\n")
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
	b.WriteString("- " + Snapshot + "：本次只含那一条漏洞事实，附它当前断言的核验记录（唯一的结论来源）\n")
	b.WriteString("- report.json：本报告的编号与生成时间\n")
	b.WriteString("- " + EvidenceDir + "/：证据原文件，文件名形如 <证据id>-<原名>\n")
	b.WriteString("- 可写结论只有 snapshot.json 里的那一条，不多不少\n")
	if scope != "" {
		b.WriteString("授权范围：" + scope + "\n")
	}
	return b.String()
}
