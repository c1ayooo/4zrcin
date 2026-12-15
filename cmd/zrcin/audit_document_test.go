package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

// 审计（GitHub 审计门与审计节点）读到的模型连接。

// 审计文档的路径必须固定。会话里的 github_file 工具在 scan 启动时从环境变量读一次
// ZRCIN_AUDIT_ARGS（4zops/github/tool 的 NewFromEnv），之后一直用；进程内的审计运行器
// 也是开机时拿到参数。文档此前按内容寻址（audit-<摘要>.yaml），这两处就被钉在开机
// 那份模型上：换过模型之后，会话里触发的 GitHub 审计一直用旧的 Key 或旧的入口，保存
// 设置也好、账号链切换也好，都不跟，直到宿主重启。现在每次换模型都重写同一个文件，
// 参数里不再有任何会变的值：窗口和输出上限在文档里，用真实的 cyber-audit 核过
// （config show 只给 --config 就能读到）。
func TestAuditDocumentStaysWhereTheLaunchedHostCanFindIt(t *testing.T) {
	h, _ := singleModelHub(t)
	dataDir := t.TempDir()
	_, _, first, err := runtimeHarnessArgs(h.settings, dataDir, h.settings.Effective())
	if err != nil {
		t.Fatal(err)
	}
	m := h.settings.Effective()
	m.APIKey, m.ContextWindow, m.MaxTokens = "fast-rotated", 64000, 4096
	if err := h.settings.Save(settings.File{Model: m}); err != nil {
		t.Fatal(err)
	}
	_, _, second, err := runtimeHarnessArgs(h.settings, dataDir, h.settings.Effective())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dataDir, "host", "config", "audit.yaml"); second[1] != want {
		t.Fatalf("audit document = %s, want the fixed path %s", second[1], want)
	}
	if first[1] != second[1] {
		t.Fatalf("the audit document moved from %s to %s: arguments read at launch would keep naming the old model", first[1], second[1])
	}
	body, err := os.ReadFile(second[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"api_key: fast-rotated", "context_window: 64000", "max_tokens: 4096"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("the audit document at the fixed path does not carry %q:\n%s", want, body)
		}
	}
	if want := "--config " + second[1] + " --data-dir " + filepath.Join(dataDir, ".cyber"); strings.Join(second, " ") != want {
		t.Fatalf("audit arguments = %v, want only the document and the data directory (%q)", second, want)
	}
	info, err := os.Stat(second[1])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("the audit document holds the API key and is readable by others: %v", info.Mode())
	}
}

// GitHub 工具的契约在换模型前后一字不差：宿主启动时带上的那份参数一直有效，读到的是
// 当前模型。
func TestGitHubAuditContractOutlivesAModelChange(t *testing.T) {
	h, _ := singleModelHub(t)
	dataDir := t.TempDir()
	_, _, before, err := runtimeHarnessArgs(h.settings, dataDir, h.settings.Effective())
	if err != nil {
		t.Fatal(err)
	}
	m := h.settings.Effective()
	m.APIKey, m.Model = "fast-rotated", "rotated-model"
	if err := h.settings.Save(settings.File{Model: m}); err != nil {
		t.Fatal(err)
	}
	_, _, after, err := runtimeHarnessArgs(h.settings, dataDir, h.settings.Effective())
	if err != nil {
		t.Fatal(err)
	}
	contract := func(auditArgs []string) string {
		t.Helper()
		for _, kv := range hostLaunchEnv("", nil, dataDir, "/usr/bin/cyber-audit", auditArgs) {
			if k, v, ok := strings.Cut(kv, "="); ok && k == "ZRCIN_AUDIT_ARGS" {
				return v
			}
		}
		return ""
	}
	got := contract(before)
	if want := `["--config","` + filepath.Join(dataDir, "host", "config", "audit.yaml") + `","--data-dir","` + filepath.Join(dataDir, ".cyber") + `"]`; got != want {
		t.Fatalf("ZRCIN_AUDIT_ARGS = %s, want %s", got, want)
	}
	if contract(after) != got {
		t.Fatalf("ZRCIN_AUDIT_ARGS changed with the model: %q → %q", got, contract(after))
	}
	body, err := os.ReadFile(filepath.Join(dataDir, "host", "config", "audit.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "api_key: fast-rotated") || !strings.Contains(string(body), "model: rotated-model") {
		t.Fatalf("the document the unchanged contract names does not hold the new model:\n%s", body)
	}
}

// 审计节点每次运行都重新取参数。账号链切换此前只暂存宿主的启动配置，审计节点还留在
// 开机或上次保存设置时的模型上：换入口之后新启动的审计运行仍走旧 Key，旧号用尽时
// 每次审计都失败。
func TestAuditRunsFollowTheSwitchedConnection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in auditor is a POSIX shell script")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no POSIX shell to stand in for cyber-audit")
	}
	st, route := routeTestStore(t)
	dir := filepath.Dir(st.Path())
	work := t.TempDir()
	fake := filepath.Join(t.TempDir(), "cyber-audit")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$PWD/argv.txt\"\nprintf '%s\\n' \"$CYBER_API_KEY\" > \"$PWD/key.txt\"\nexit 1\n"
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	reg, err := node.New([]node.Spec{{ID: "audit", Audit: true, Bin: fake}}, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := hubConfig{DataDir: dir, LocalHost: &host.Host{}, Nodes: reg}
	adapter := routePushAdapter{h: cfg, st: st}
	boot, err := route.Project("a1")
	if err != nil {
		t.Fatal(err)
	}
	_, _, auditArgs, err := runtimeHarnessArgs(st, dir, boot)
	if err != nil {
		t.Fatal(err)
	}
	reg.SetLLM(boot.Env(), auditArgs) // the shape boot leaves behind
	a2, err := route.Project("a2")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(settings.File{Model: a2}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Stage(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := reg.Executor(time.Minute).Run(ctx, executor.Request{Node: "audit", WorkDir: work, Prompt: "audit"}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(work, "key.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(key)) != "sk-a2" {
		t.Fatalf("an audit started after the switch ran with key %q, want sk-a2", strings.TrimSpace(string(key)))
	}
	argv, err := os.ReadFile(filepath.Join(work, "argv.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(argv)), "\n")
	document := ""
	for i := 0; i+1 < len(lines); i++ {
		if lines[i] == "--config" {
			document = lines[i+1]
		}
	}
	if document == "" {
		t.Fatalf("the audit run was not given its model document: %q", lines)
	}
	body, err := os.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "api_key: sk-a2") {
		t.Fatalf("the audit run's document does not name the switched key:\n%s", body)
	}
}
