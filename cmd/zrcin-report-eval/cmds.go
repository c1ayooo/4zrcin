package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// cmdList prints the fixed sample list; purely local, no instance involved.
func cmdList(args []string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fmt.Printf("%-12s %-8s %-42s %s\n", "样本", "类型", "场景", "证据")
	for _, id := range evalIDs() {
		s, err := evalLoad(id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "样本 %s 加载失败：%v\n", id, err)
			return 1
		}
		fmt.Printf("%-12s %-8s %-42s %d\n", s.ID, s.Kind, s.Name, len(s.Evidence))
	}
	return 0
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	label := fs.String("label", "", "这次评测的标签（before/after，compare 用它区分）")
	out := fs.String("out", "", "run 记录与报告的输出目录（默认 ./report-eval-<label>）")
	samples := fs.String("samples", "", "逗号分隔的样本 id（缺省六个全跑）")
	policyFile := fs.String("policy-file", "", "覆盖内置写作规则的 JSON（eval.Policy 形状）")
	timeout := fs.Duration("timeout", defaultRunTimeout(), "单个样本等待报告生成的上限")
	keep := fs.Bool("keep-project", false, "保留临时项目（默认评测后删除；删除失败只警告）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*label) == "" {
		fmt.Fprintln(os.Stderr, "run 需要 --label（compare 用它区分改前与改后）")
		return 2
	}

	// The gate: a real report generation calls the model the instance is
	// configured with, so without an explicit instance address and token the
	// command refuses before touching the network — not even a health probe.
	baseURL, token := gateEnv()
	if baseURL == "" || token == "" {
		missing := evalBaseURLEnv
		if token == "" {
			missing += " 与 " + evalTokenEnv
		}
		fmt.Fprintf(os.Stderr, "run 需要环境变量 %s（实例地址）与 %s（实例令牌）；缺少 %s。\n"+
			"评测样本是离线合成材料、不连真实目标，但报告生成会调用实例配置的模型，所以这次什么请求都没有发。\n",
			evalBaseURLEnv, evalTokenEnv, missing)
		return 2
	}

	ids := evalIDs()
	if strings.TrimSpace(*samples) != "" {
		ids = nil
		for _, raw := range strings.Split(*samples, ",") {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			if !knownSample(id) {
				fmt.Fprintf(os.Stderr, "样本 %q 不在固定清单里：%v\n", id, evalIDs())
				return 2
			}
			ids = append(ids, id)
		}
	}

	policy, summary, err := loadPolicy(*policyFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}

	d := &driver{baseURL: strings.TrimRight(baseURL, "/"), token: token, timeout: *timeout}
	outDir := *out
	if strings.TrimSpace(outDir) == "" {
		outDir = "report-eval-" + *label
	}

	rec, err := d.runAll(*label, ids, outDir, policy, summary, *keep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run 失败：%v\n", err)
		return 1
	}
	// A case that produced no report is a failed case. Count it by Failure:
	// Source used to be pre-declared for every case, so a run where every
	// generation failed printed "0 failed" and exited 0 — success, to
	// anything checking the exit status. The record is still written; the
	// non-zero exit only says the run is not a clean one.
	failed := 0
	for _, id := range ids {
		if r, ok := rec.Cases[id]; ok && r.Failure != "" {
			failed++
		}
	}
	fmt.Printf("完成：%s（失败 %d 例）\n", outDir, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

func cmdCompare(args []string) int {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	before := fs.String("before", "", "改前的 run 目录")
	after := fs.String("after", "", "改后的 run 目录")
	out := fs.String("out", "", "比较文本的输出路径（缺省打印到 stdout）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*before) == "" || strings.TrimSpace(*after) == "" {
		fmt.Fprintln(os.Stderr, "compare 需要 --before 与 --after（各自是一份 run 目录）")
		return 2
	}
	text, complete, err := renderCompare(*before, *after)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compare 失败：%v\n", err)
		return 1
	}
	if strings.TrimSpace(*out) != "" {
		if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "写入 %s 失败：%v\n", *out, err)
			return 1
		}
		fmt.Printf("比较结果已写入 %s\n", *out)
	} else {
		fmt.Print(text)
	}
	// A comparison that is not complete must be loud in CI, but the text
	// itself never says whether the report got better — that is the human's
	// job (eval.Compare renders the limits verbatim).
	if !complete {
		return 3
	}
	return 0
}
