package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

// 宿主的环境只有一个出口，模型连接不在里面。

// harness 给自己进程环境里的模型变量的优先级高于配置文件，Hub 下发每份配置前又把
// 这组变量盖上去（cyber-harness pkg/web/service/node_config.go）。2026-12-15 之前启动
// 环境带着 settings.Model.Env()：账号链换供应商永远等不到节点上报新绑定，只换 Key
// 时等 8 秒没等到拒绝就记成已应用，节点从头到尾用的是启动时那把 Key。现在连接只走
// --config 文档（runtime_config.go），启动环境里出现任何一个模型变量都会让同样的
// 事情重来。
func TestHostLaunchEnvCarriesNoModelConnection(t *testing.T) {
	t.Setenv("CYBER_EXCLUDE_TOOLS", "")
	env := hostLaunchEnv(filepath.Join("data", "harness", "session-env.sh"), nil, "/data", "/usr/bin/cyber-audit",
		[]string{"--config", "/data/host/config/audit.yaml"})
	joined := strings.Join(env, "\n")
	for _, name := range inheritedModelEnv() {
		if strings.Contains(joined, "\n"+name+"=") || strings.HasPrefix(joined, name+"=") {
			t.Fatalf("host launch env carries the model variable %s: %v", name, env)
		}
	}
	for _, want := range []string{
		"BASH_ENV=data/harness/session-env.sh",
		"CYBER_RULES_DIR=/data/" + rules.DirName,
		"ZRCIN_AUDIT_BIN=/usr/bin/cyber-audit",
		`ZRCIN_AUDIT_ARGS=["--config","/data/host/config/audit.yaml"]`,
		"CYBER_EXCLUDE_TOOLS=benchmark",
		"PYTHONUTF8=1",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("host launch env lost %q: %v", want, env)
		}
	}
}

// 一次切换之后，下次启动（崩溃重启）读到的连接必须是节点刚接受的那一个，并且和
// 设置保存后的下次启动一模一样。此前账号链这条路自己拼环境，漏了规则库目录和
// GitHub 审计契约：一次切换后崩溃重启的宿主跑的是二进制里内置的规则快照。三个出口
// 只能有一个，所以 hostEnv 在产品代码里只许 hostLaunchEnv 调用。
func TestHostEnvIsAssembledInOnePlace(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	assembled := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(source), "\n") {
			if strings.Contains(line, "hostEnv(") && !strings.HasPrefix(strings.TrimSpace(line), "func hostEnv(") &&
				!strings.HasPrefix(strings.TrimSpace(line), "//") {
				assembled++
				if file != "host_launch.go" {
					t.Errorf("%s assembles the host env outside hostLaunchEnv: %s", file, strings.TrimSpace(line))
				}
			}
		}
	}
	if assembled == 0 {
		t.Fatal("no production code calls hostEnv: the local host would start without its session env")
	}
}

// 控制面自己环境里的模型变量来自操作员的 shell 或 --model-* 参数。它们是设置缺项时的
// 回退值，已经写进 --config 文档；再原样传给宿主，宿主就被钉在这份连接上。剔除的名字
// 必须正好是审计运行还在用的那四个（settings.Model.Env()），两张表不许各写各的。
func TestInheritedModelEnvNamesMatchTheModelEnv(t *testing.T) {
	m := settings.Model{BaseURL: "https://a.example.com/v1", APIKey: "sk-x", Model: "model-a", Provider: "openai"}
	var names []string
	for _, kv := range m.Env() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("model env entry %q is not K=V", kv)
		}
		names = append(names, k)
	}
	if want := []string{modelclient.EnvBase, modelclient.EnvKey, modelclient.EnvModel, modelclient.EnvProvider}; !reflect.DeepEqual(names, want) {
		t.Fatalf("settings.Model.Env() names = %v, want %v", names, want)
	}
	if !reflect.DeepEqual(inheritedModelEnv(), names) {
		t.Fatalf("dropped names = %v, want the model env's %v", inheritedModelEnv(), names)
	}
}

// 开机那一次启动没有对象可测，只能看源码。受管宿主的配置里必须剔除继承的模型变量：
// 漏掉这一行，操作员 shell 里导出的旧 CYBER_API_KEY 就会原样进宿主，把节点钉在那份
// 连接上（2026-12-15 之前它被放进环境的设置值盖住，去掉之后必须显式剔除）。
func TestBootDropsInheritedModelEnvForTheLocalHost(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(source), "host.Start(ctx, host.Config{")
	if start < 0 {
		t.Fatal("main.go no longer starts the local host with host.Start(ctx, host.Config{…})")
	}
	block := string(source[start:])
	if end := strings.Index(block, "\n\t})"); end >= 0 {
		block = block[:end]
	}
	if !strings.Contains(block, "DropEnv:") {
		t.Fatalf("the local host inherits zrcin's model variables:\n%s", block)
	}
	if strings.Contains(block, ".Env()") {
		t.Fatalf("the local host is still handed a model environment:\n%s", block)
	}
}
