// Command zrcin-report-eval drives the report-quality evaluation against a
// running shell instance: it seeds one synthetic sample per case, triggers a
// real report generation, evaluates what came back and keeps a comparable
// run record. The judgment lives in github.com/c1ayooo/4zreport/eval; this
// command only feeds samples in, collects reports out and renders the
// comparison text.
//
// 真实模型调用只在显式给出 ZRCIN_EVAL_BASE_URL 与 ZRCIN_EVAL_TOKEN 时发生；
// 缺任一个，run 说明原因退出，一个请求都不发。
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "list":
		return cmdList(args[1:])
	case "run":
		return cmdRun(args[1:])
	case "compare":
		return cmdCompare(args[1:])
	case "-h", "-help", "--help":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n", args[0])
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `用法：
  zrcin-report-eval list                              列出六个内嵌样本
  zrcin-report-eval run  --label after --out ./re-after 触发真实生成并评测（需环境变量）
  zrcin-report-eval compare --before A --after B        比较两份 run 记录

run 需要 ZRCIN_EVAL_BASE_URL 与 ZRCIN_EVAL_TOKEN：评测样本不连真实目标，
但报告生成会调用实例配置的模型。缺任一变量时 run 不发任何请求直接退出。
`)
}

// gateEnv reads the two environment variables the run gate requires. An empty
// value is the same as unset.
func gateEnv() (baseURL, token string) {
	baseURL = strings.TrimSpace(os.Getenv(evalBaseURLEnv))
	token = strings.TrimSpace(os.Getenv(evalTokenEnv))
	return baseURL, token
}

// captureStdout redirects os.Stdout for the duration of fn and returns both
// what was printed and fn's exit code.
func captureStdout(fn func() int) struct {
	code int
	text string
} {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return struct {
			code int
			text string
		}{fn(), ""}
	}
	os.Stdout = w
	code := fn()
	w.Close()
	os.Stdout = old
	var buf strings.Builder
	tmp := make([]byte, 4096)
	for {
		n, err := r.Read(tmp)
		buf.Write(tmp[:n])
		if err != nil {
			break
		}
	}
	return struct {
		code int
		text string
	}{code, buf.String()}
}

var errUsage = errors.New("用法错误")
