package host

import (
	"strings"
	"testing"
)

// The console's HTTP traffic page is fed by the harness's observe(http) events.
// The observe extension is only built from the `--observe` command line, and
// that option has no config-file mapping, so dropping the flag here silently
// empties the page while everything else keeps working. Pin the flag: the kind
// has to be named, or a host that starts fine still publishes no flow.
func TestExecArgsEnableHTTPObservation(t *testing.T) {
	h := &Host{addr: "http://127.0.0.1:18766", db: `D:\data\host\cyber-web.db`, token: "tok"}
	args := h.nodeArgs(nil)
	if len(args) < 2 || args[0] != "agent" {
		t.Fatalf("args = %v", args)
	}
	kinds := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--observe" {
			kinds = args[i+1]
		}
	}
	if kinds == "" {
		t.Fatalf("host is launched without --observe; the traffic page would stay empty: %v", args)
	}
	found := false
	for _, kind := range strings.Split(kinds, ",") {
		if strings.TrimSpace(kind) == "http" {
			found = true
		}
	}
	if !found {
		t.Fatalf("--observe = %q does not include http", kinds)
	}
}

func TestExecArgsCarryTheHostIdentity(t *testing.T) {
	h := &Host{addr: "http://127.0.0.1:18766", db: `D:\data\host\cyber-web.db`, token: "tok"}
	args := h.execArgs()
	want := map[string]string{
		"--addr":  "127.0.0.1:18766",
		"--db":    `D:\data\host\cyber-web.db`,
		"--token": "tok",
	}
	for i := 0; i+1 < len(args); i++ {
		if value, ok := want[args[i]]; ok {
			if args[i+1] != value {
				t.Fatalf("%s = %q, want %q", args[i], args[i+1], value)
			}
			delete(want, args[i])
		}
	}
	if len(want) != 0 {
		t.Fatalf("args missing %v: %v", want, args)
	}
}

func observeKindsOf(t *testing.T, args []string) []string {
	t.Helper()
	value := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--observe" {
			value = args[i+1]
		}
	}
	if value == "" {
		t.Fatalf("host is launched without --observe: %v", args)
	}
	return strings.Split(value, ",")
}

// The tools/commands/processes observe kinds only have a consumer when the
// operator configured an OTLP exporter endpoint; without it the scan must keep
// the historic --observe http exactly. Setting the endpoint is the opt-in, so
// every variable of the standard contract has to work, including the logs one.
func TestNodeArgsObserveFollowsOTelEndpointEnv(t *testing.T) {
	keys := []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT",
	}
	clear := func(t *testing.T) {
		t.Helper()
		for _, key := range keys {
			t.Setenv(key, "")
		}
	}
	h := &Host{addr: "http://127.0.0.1:18766", db: `D:\data\host\cyber-web.db`, token: "tok"}

	clear(t)
	if got := observeKindsOf(t, h.nodeArgs(nil)); len(got) != 1 || got[0] != "http" {
		t.Fatalf("without an OTLP endpoint --observe = %v, want [http]", got)
	}

	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			clear(t)
			t.Setenv(key, "http://collector.test:4317")
			kinds := observeKindsOf(t, h.nodeArgs(nil))
			want := map[string]bool{"http": false, "tools": false, "commands": false, "processes": false}
			for _, kind := range kinds {
				if _, ok := want[kind]; ok {
					want[kind] = true
				}
			}
			for kind, found := range want {
				if !found {
					t.Fatalf("--observe = %v misses %q (env %s set)", kinds, kind, key)
				}
			}
		})
	}
}

// 设置页保存的 OTEL_ 环境经 Config.Env 注入子进程；observeKinds 读不到它就会
// 漏掉 tools/commands/processes 三类观测，OTel 导出只剩空壳。实例环境的判断
// 与进程环境的判断要等价。
func TestNodeArgsObserveFollowsConfiguredEnv(t *testing.T) {
	keys := []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			for _, other := range keys {
				t.Setenv(other, "")
			}
			h := &Host{addr: "http://127.0.0.1:18766", db: `D:\data\host\cyber-web.db`, token: "tok",
				cfg: Config{Env: []string{key + "=http://collector.test:4317"}}}
			kinds := observeKindsOf(t, h.nodeArgs(nil))
			if len(kinds) != 4 {
				t.Fatalf("--observe = %v, want the four kinds (configured env %s)", kinds, key)
			}
		})
	}
}

// 本机 scan 的 IOA 固定跟随 Hub 内嵌的服务端（<server-url>/ioa，同一份
// token）：机器级 cyber.yaml 里的 ioa.client.url 指向独立 IOA 时，scan 会
// 拨那个没人启动的地址然后退出。CLI 的 --ioa-url 压过配置文件，所以必须在
// nodeArgs 里与 --server-url 同源带上。
func TestNodeArgsFollowTheHubEmbeddedIOA(t *testing.T) {
	h := &Host{addr: "http://127.0.0.1:18766", db: `D:\data\host\cyber-web.db`, token: "tok"}
	args := h.nodeArgs(nil)
	want := map[string]string{
		"--server-url": "http://tok@127.0.0.1:18766",
		"--ioa-url":    "http://tok@127.0.0.1:18766/ioa",
	}
	for i := 0; i+1 < len(args); i++ {
		if value, ok := want[args[i]]; ok {
			if args[i+1] != value {
				t.Fatalf("%s = %q, want %q", args[i], args[i+1], value)
			}
			delete(want, args[i])
		}
	}
	if len(want) != 0 {
		t.Fatalf("args missing %v: %v", want, args)
	}
}
