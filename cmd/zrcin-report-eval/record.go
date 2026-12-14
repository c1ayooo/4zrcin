package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/c1ayooo/4zreport/eval"
)

// loadRun reads one run record from a directory. The reviews/ directory next
// to it is the human's half of the record: the template files the run wrote,
// filled in before compare can call the comparison complete.
func loadRun(dir string) (eval.Run, map[string]eval.Review, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		return eval.Run{}, nil, fmt.Errorf("%s 缺少 run.json：%v", dir, err)
	}
	var run eval.Run
	if err := json.Unmarshal(raw, &run); err != nil {
		return eval.Run{}, nil, fmt.Errorf("%s/run.json 不是合法的 eval.Run：%v", dir, err)
	}
	reviews := map[string]eval.Review{}
	entries, err := os.ReadDir(filepath.Join(dir, "reviews"))
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, "reviews", entry.Name()))
			if err != nil {
				return eval.Run{}, nil, err
			}
			var rev eval.Review
			if err := json.Unmarshal(raw, &rev); err != nil {
				return eval.Run{}, nil, fmt.Errorf("%s/reviews/%s 不是合法的审阅：%v", dir, entry.Name(), err)
			}
			// A partial scores map is a partial review: Complete() decides.
			reviews[strings.TrimSuffix(entry.Name(), ".json")] = rev
		}
	}
	for id := range run.Cases {
		if rev, ok := reviews[id]; ok {
			rec := run.Cases[id]
			rec.Review = &rev
			run.Cases[id] = rec
		}
	}
	return run, reviews, nil
}

// renderCompare produces the human-readable comparison: the completion
// verdict and its limitations verbatim at the top, then one section per case
// listing the metrics that did not pass on either side. It never says whether
// the report got better — deciding that is the human's job, and the eval
// package's Comparison has no conclusion field to render even if the command
// wanted one.
func renderCompare(beforeDir, afterDir string) (string, bool, error) {
	before, _, err := loadRun(beforeDir)
	if err != nil {
		return "", false, err
	}
	after, _, err := loadRun(afterDir)
	if err != nil {
		return "", false, err
	}
	comparison := eval.Compare(before, after)

	var b strings.Builder
	fmt.Fprintf(&b, "报告评测对照：%s（改前） vs %s（改后）\n", before.Label, after.Label)
	fmt.Fprintf(&b, "模型：before=%q after=%q\n", before.Model, after.Model)
	fmt.Fprintf(&b, "写作规则：before=%q after=%q\n", before.PolicySummary, after.PolicySummary)
	fmt.Fprintf(&b, "\n对照完整：%v\n", comparison.Complete)
	if len(comparison.Limitations) > 0 {
		fmt.Fprintf(&b, "限制（逐条，不解读）：\n")
		for _, l := range comparison.Limitations {
			fmt.Fprintf(&b, "  - %s\n", l)
		}
	}
	fmt.Fprintf(&b, "\n逐例：只列未通过的指标（空 = 该例两侧全部通过）\n")

	ids := evalIDs()
	sort.Strings(ids)
	for _, id := range ids {
		bCase, okB := before.Cases[id]
		aCase, okA := after.Cases[id]
		if !okB || !okA {
			continue // missing cases are limitations above; nothing to compare
		}
		fmt.Fprintf(&b, "\n[%s]\n", id)
		// A side that produced no report has no metrics. Printing the empty
		// metric list as "all passed" would read as a clean case.
		failed := false
		if bCase.Failure != "" {
			fmt.Fprintf(&b, "  改前：未产出报告：%s\n", bCase.Failure)
			failed = true
		}
		if aCase.Failure != "" {
			fmt.Fprintf(&b, "  改后：未产出报告：%s\n", aCase.Failure)
			failed = true
		}
		failing := failedByMetric(bCase.Metrics, aCase.Metrics)
		if len(failing) == 0 {
			if !failed {
				fmt.Fprintf(&b, "  （两侧全部通过）\n")
			}
			continue
		}
		for _, name := range failing {
			fmt.Fprintf(&b, "  %s：\n", name)
			if m, ok := metricByName(bCase.Metrics, name); ok {
				fmt.Fprintf(&b, "    改前：通过=%v%s\n", m.Pass, detailLine(m.Detail))
			}
			if m, ok := metricByName(aCase.Metrics, name); ok {
				fmt.Fprintf(&b, "    改后：通过=%v%s\n", m.Pass, detailLine(m.Detail))
			}
		}
	}
	return b.String(), comparison.Complete, nil
}

func failedByMetric(before, after []eval.Metric) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range append(append([]eval.Metric(nil), before...), after...) {
		if m.Pass {
			continue
		}
		if !seen[m.Name] {
			seen[m.Name] = true
			out = append(out, m.Name)
		}
	}
	sort.Strings(out)
	return out
}

func metricByName(metrics []eval.Metric, name string) (eval.Metric, bool) {
	for _, m := range metrics {
		if m.Name == name {
			return m, true
		}
	}
	return eval.Metric{}, false
}

func detailLine(detail string) string {
	if strings.TrimSpace(detail) == "" {
		return ""
	}
	return "：" + detail
}
