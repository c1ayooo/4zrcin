package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zreport/eval"
)

// writeRunRecord materializes one run directory: run.json plus a review
// template per case, exactly what runAll writes.
func writeRunRecord(t *testing.T, dir string, run eval.Run, reviews map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	rvDir := filepath.Join(dir, "reviews")
	if err := os.MkdirAll(rvDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for id, reviewer := range reviews {
		rev := eval.Review{Reviewer: reviewer, Scores: map[eval.Dimension]int{
			eval.DimensionFactScope: 2, eval.DimensionConditions: 2,
			eval.DimensionSteps: 2, eval.DimensionMaterials: 2,
		}}
		if reviewer == "" {
			rev = eval.Review{}
		}
		raw, _ := json.Marshal(rev)
		if err := os.WriteFile(filepath.Join(rvDir, id+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func sampleRecord(id, model, source string, failing []string) eval.CaseRecord {
	digest, _ := evalSampleDigest(id)
	metrics := []eval.Metric{{Name: "findings_structure", Pass: true}}
	for _, name := range failing {
		metrics = append(metrics, eval.Metric{Name: name, Pass: false, Detail: name + " 未过"})
	}
	return eval.CaseRecord{
		Source: source, Model: model, OutputIndexSHA256: "idx-" + id, OutputFindingsSHA256: "fnd-" + id,
		SampleDigest: digest, Metrics: metrics,
	}
}

// reviewedAll fills the review template for every case the run carries.
func reviewedAll() map[string]string {
	m := map[string]string{}
	for _, id := range evalIDs() {
		m[id] = "操作员"
	}
	return m
}

func completeRun(label string) eval.Run {
	run := eval.Run{Label: label, Model: "test-model/1", PolicySummary: "整项目体例（与 zrcin-report 技能文档同源）", Cases: map[string]eval.CaseRecord{}}
	for _, id := range evalIDs() {
		run.Cases[id] = sampleRecord(id, "test-model/1", eval.SourceModel, nil)
	}
	return run
}

// Two complete runs compare clean and carry no limitations.
func TestRenderCompareComplete(t *testing.T) {
	dir := t.TempDir()
	writeRunRecord(t, filepath.Join(dir, "before"), completeRun("before"), reviewedAll())
	writeRunRecord(t, filepath.Join(dir, "after"), completeRun("after"), reviewedAll())
	text, complete, err := renderCompare(filepath.Join(dir, "before"), filepath.Join(dir, "after"))
	if err != nil {
		t.Fatal(err)
	}
	if !complete {
		t.Fatalf("comparison should be complete: %s", text)
	}
	if strings.Contains(text, "限制") || strings.Contains(text, "未通过") && strings.Contains(text, "findings_structure") {
		t.Errorf("a complete comparison must not list failures")
	}
	if strings.Contains(text, "变好") || strings.Contains(text, "提升") {
		t.Errorf("the text must not draw an improvement conclusion: %s", text)
	}
}

// Every completion condition surfaces as a limitation when broken: a missing
// case, a manual source, an unfinished review, a model mismatch.
func TestRenderCompareListsLimitations(t *testing.T) {
	dir := t.TempDir()
	before := completeRun("before")
	after := completeRun("after")
	delete(after.Cases, "session")                                         // 六例不齐
	after.Cases["idor"] = sampleRecord("idor", "", eval.SourceManual, nil) // 产出来源
	// 模型门按各例判定（S4 乙-2 的裁决）：after/idor 是 manual 来源、无模型；
	// injection 改成另一个模型，前后同例不同——两种 shape 各点一条 limitation。
	if rec := after.Cases["injection"]; true {
		rec.Model = "other/2"
		after.Cases["injection"] = rec
	}
	writeRunRecord(t, filepath.Join(dir, "before"), before, reviewedAll())
	// the after side's review templates stay empty: no reviewer, no scores
	writeRunRecord(t, filepath.Join(dir, "after"), after, map[string]string{})
	text, complete, err := renderCompare(filepath.Join(dir, "before"), filepath.Join(dir, "after"))
	if err != nil {
		t.Fatal(err)
	}
	if complete {
		t.Fatalf("comparison must be incomplete: %s", text)
	}
	for _, want := range []string{"缺少评测记录", "产出来源不是模型", "人工审阅未完成",
		"injection 前后运行模型不同", "after/idor 的运行模型未记录"} {
		if !strings.Contains(text, want) {
			t.Errorf("limitations do not mention %q:\n%s", want, text)
		}
	}
}

// A failing metric on one side is named with its detail on both sides.
func TestRenderCompareNamesFailingMetrics(t *testing.T) {
	dir := t.TempDir()
	before := completeRun("before")
	after := completeRun("after")
	aCase := after.Cases["idor"]
	aCase.Metrics = append(aCase.Metrics, eval.Metric{Name: "review_transcribed", Pass: false, Detail: "核验备注不是逐字转写"})
	after.Cases["idor"] = aCase
	writeRunRecord(t, filepath.Join(dir, "before"), before, reviewedAll())
	writeRunRecord(t, filepath.Join(dir, "after"), after, reviewedAll())
	text, complete, err := renderCompare(filepath.Join(dir, "before"), filepath.Join(dir, "after"))
	if err != nil || !complete {
		t.Fatalf("err=%v complete=%v", err, complete)
	}
	if !strings.Contains(text, "review_transcribed") || !strings.Contains(text, "核验备注不是逐字转写") {
		t.Errorf("failing metric not rendered:\n%s", text)
	}
}

// A case that produced no report must not read as a clean case: its metric
// list is empty, and an empty failing list used to print "两侧全部通过".
// The reason goes into the limitations and into the case's own section.
func TestRenderCompareNamesFailedCase(t *testing.T) {
	dir := t.TempDir()
	before := completeRun("before")
	after := completeRun("after")
	after.Cases["idor"] = eval.CaseRecord{Failure: "报告生成未完成：报告未就绪：incomplete", SampleDigest: after.Cases["idor"].SampleDigest}
	writeRunRecord(t, filepath.Join(dir, "before"), before, reviewedAll())
	writeRunRecord(t, filepath.Join(dir, "after"), after, reviewedAll())
	text, complete, err := renderCompare(filepath.Join(dir, "before"), filepath.Join(dir, "after"))
	if err != nil {
		t.Fatal(err)
	}
	if complete {
		t.Fatalf("a failed case must keep the comparison incomplete:\n%s", text)
	}
	for _, want := range []string{"未产出报告", "报告未就绪：incomplete", "改后：未产出报告："} {
		if !strings.Contains(text, want) {
			t.Errorf("text does not mention %q:\n%s", want, text)
		}
	}
	section := text[strings.Index(text, "[idor]"):]
	if end := strings.Index(section[1:], "\n["); end >= 0 {
		section = section[:end+1]
	}
	if strings.Contains(section, "两侧全部通过") {
		t.Errorf("a failed case must not print as passed:\n%s", section)
	}
}
