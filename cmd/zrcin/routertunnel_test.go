package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zpier/pier/tunnel"
)

const (
	testRelay    = "relay.example.com:18443"
	testHub      = "http://127.0.0.1:18766"
	testConsole  = "http://127.0.0.1:8080"
	testPassword = "relay-secret-pass"
)

// The relay publishes two things: the Hub a node's scan dials, and the
// console its model calls. By default each keeps its own port number and
// nothing is bound to a particular address.
func TestRouterPublicationForwardsHubAndConsoleByDefault(t *testing.T) {
	pub, err := routerPublicationFor(routerOptions{relay: testRelay, auth: "user:" + testPassword}, testHub, testConsole)
	if err != nil {
		t.Fatal(err)
	}
	args, err2 := tunnel.Args(pub.spec)
	if err2 != nil {
		t.Fatal(err2)
	}
	want := []string{"-L", "rtcp://:18766/127.0.0.1:18766", "-L", "rtcp://:8080/127.0.0.1:8080", "-F", "socks5://user:" + testPassword + "@" + testRelay}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("引擎参数不对：\n得到 %v\n想要 %v", args, want)
	}
	if pub.hubHost != "relay.example.com:18766" {
		t.Fatalf("Hub 接入地址 = %s", pub.hubHost)
	}
	if pub.apiBase != "http://relay.example.com:8080" {
		t.Fatalf("控制台接入地址 = %s", pub.apiBase)
	}
}

// 复现：发布端口写死成服务自己的端口号。中继那边只放行了别的端口，或这个号在中继上
// 已被占用，隧道就建立不了。端口、绑定地址和节点拨的主机都要能选。
func TestRouterPublicationOnConfiguredPortsAndBind(t *testing.T) {
	pub, err := routerPublicationFor(routerOptions{
		relay: testRelay, auth: "user:" + testPassword,
		port: "18095", consolePort: "18096", publishAddr: "127.0.0.1", joinHost: "10.9.8.7",
	}, testHub, testConsole)
	if err != nil {
		t.Fatal(err)
	}
	args, err2 := tunnel.Args(pub.spec)
	if err2 != nil {
		t.Fatal(err2)
	}
	want := []string{"-L", "rtcp://127.0.0.1:18095/127.0.0.1:18766", "-L", "rtcp://127.0.0.1:18096/127.0.0.1:8080", "-F", "socks5://user:" + testPassword + "@" + testRelay}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("引擎参数不对：\n得到 %v\n想要 %v", args, want)
	}
	if pub.hubHost != "10.9.8.7:18095" || pub.apiBase != "http://10.9.8.7:18096" {
		t.Fatalf("接入地址不对：%s %s", pub.hubHost, pub.apiBase)
	}
}

// Hub 绑在本机某个地址上时，转发要回到那个地址；通配绑定没有可拨的地址，回到 loopback。
func TestRouterPublicationForwardsToTheBoundAddress(t *testing.T) {
	for _, tc := range []struct{ endpoint, want string }{
		{"http://127.0.0.1:18766", "127.0.0.1:18766"},
		{"http://0.0.0.0:18766", "127.0.0.1:18766"},
		{"http://[::]:18766", "127.0.0.1:18766"},
		{"http://:18766", "127.0.0.1:18766"},
		{"http://192.0.2.10:18766", "192.0.2.10:18766"},
		{"http://hub.internal:18766", "hub.internal:18766"},
	} {
		pub, err := routerPublicationFor(routerOptions{relay: testRelay}, tc.endpoint, testConsole)
		if err != nil {
			t.Fatalf("%s: %v", tc.endpoint, err)
		}
		if pub.spec.Forwards[0].Local != tc.want {
			t.Fatalf("%s: forward target = %q, want %s", tc.endpoint, pub.spec.Forwards[0].Local, tc.want)
		}
	}
}

// What cannot be served is refused before anything starts: a relay without
// BIND, a port that is not a port, both services on one port, an address
// that is not an address.
func TestRouterPublicationRefusesWhatItCannotServe(t *testing.T) {
	for name, tc := range map[string]struct {
		opts                  routerOptions
		hub, console, wantErr string
	}{
		"http 中继":     {routerOptions{relay: "http://relay.example.com:18443"}, testHub, testConsole, "socks5"},
		"中继缺端口":       {routerOptions{relay: "relay.example.com"}, testHub, testConsole, "无效"},
		"没有中继":        {routerOptions{}, testHub, testConsole, "缺少"},
		"端口越界":        {routerOptions{relay: testRelay, port: "70000"}, testHub, testConsole, "-router-port"},
		"端口不是数字":      {routerOptions{relay: testRelay, consolePort: "abc"}, testHub, testConsole, "-router-console-port"},
		"两个服务同一个发布端口": {routerOptions{relay: testRelay}, "http://127.0.0.1:8080", testConsole, "同一个端口"},
		"绑定地址不是IP":    {routerOptions{relay: testRelay, publishAddr: "localhost"}, testHub, testConsole, "-router-publish-addr"},
		"Hub 地址无法解析":  {routerOptions{relay: testRelay}, "127.0.0.1:18766", testConsole, "本机 Hub"},
		"控制台地址缺端口":    {routerOptions{relay: testRelay}, testHub, "http://127.0.0.1", "本机控制台"},
	} {
		_, err := routerPublicationFor(tc.opts, tc.hub, tc.console)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s 应被拒绝（想要含 %q），得到 %v", name, tc.wantErr, err)
		}
	}
}

// fakeEngine is a stand-in for 4zrouter: it says it started and stays up.
func fakeEngine(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假引擎是一段 shell 脚本")
	}
	script := filepath.Join(t.TempDir(), "fake-engine")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho started\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

type syncLogs struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncLogs) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(&l.b, format+"\n", args...)
}

func (l *syncLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("条件在时限内没有成立")
}

// 复现：引擎路径给错时旧实现只在监督循环里每 5 秒重试一次，同时已经把没人转发的中继
// 端口发布成接入地址。启动前必须确认引擎存在。
func TestRouterTunnelRefusesAMissingEngineBeforePublishing(t *testing.T) {
	logs := &syncLogs{}
	_, err := startRouterTunnel(context.Background(), routerOptions{relay: testRelay},
		filepath.Join(t.TempDir(), "no-such-engine"), testHub, testConsole, logs.logf)
	if err == nil || !strings.Contains(err.Error(), "引擎") {
		t.Fatalf("missing engine = %v, want an error naming the engine", err)
	}
	if strings.Contains(logs.String(), "进程已启动") {
		t.Fatalf("引擎不存在时不该报已启动：\n%s", logs.String())
	}
}

// 复现：中继凭据随链节点 URL 走在引擎的命令行里，启动日志原样打印就会把它写进实例
// 日志。日志只说中继主机与本机地址，不含凭据；返回的接入地址也不含。
func TestRouterTunnelLogNeverCarriesRelayCredentials(t *testing.T) {
	logs := &syncLogs{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pub, err := startRouterTunnel(ctx, routerOptions{relay: testRelay, auth: "user:" + testPassword, port: "18095"},
		fakeEngine(t), testHub, testConsole, logs.logf)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool { return strings.Contains(logs.String(), "进程已启动") })
	if strings.Contains(logs.String(), testPassword) {
		t.Fatalf("中继凭据进了日志：\n%s", logs.String())
	}
	for _, want := range []string{"relay.example.com", "127.0.0.1:18766"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("日志应当说明中继主机与本机地址 %q：\n%s", want, logs.String())
		}
	}
	if pub.hubHost != "relay.example.com:18095" || strings.Contains(pub.apiBase, testPassword) {
		t.Fatalf("接入地址不对：%s %s", pub.hubHost, pub.apiBase)
	}
	cancel()
}

// A session carries the instance's API base as it was configured. When that
// is a loopback address the console may be published, but a remote node's
// model still cannot reach it: the operator is told which address to name.
func TestRouterAPIBaseWarning(t *testing.T) {
	pub := routerPublication{apiBase: "http://relay.example.com:18095"}
	for _, base := range []string{"http://127.0.0.1:8080", "http://localhost:8080", "http://[::1]:8080"} {
		if w := routerAPIBaseWarning(base, pub); !strings.Contains(w, pub.apiBase) || !strings.Contains(w, "--agent-api-base") {
			t.Fatalf("%s 应当给出改用 --agent-api-base 的提示，得到 %q", base, w)
		}
	}
	for _, base := range []string{"http://192.168.31.20:8080", "http://203.0.113.5:8080", "http://relay.example.com:18095", "not a url"} {
		if w := routerAPIBaseWarning(base, pub); w != "" {
			t.Fatalf("%s 不该有提示，得到 %q", base, w)
		}
	}
}

// 复现：旗标注册进一个按值返回的结构体，flag.Parse 写的是函数里那份副本，调用方拿到的
// 选项永远是空的——中继配置了却不会启动。解析后的值必须到达调用方。
func TestRouterFlagsReachTheCaller(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	o := routerFlags(fs)
	if err := fs.Parse([]string{"-router-relay", testRelay, "-router-auth", "u:p", "-router-port", "18095",
		"-router-console-port", "18096", "-router-publish-addr", "127.0.0.1", "-router-join-host", "10.9.8.7",
		"-router-bin", "/opt/eng/4zrouter"}); err != nil {
		t.Fatal(err)
	}
	if !o.configured() || o.relay != testRelay || o.auth != "u:p" || o.port != "18095" || o.consolePort != "18096" ||
		o.publishAddr != "127.0.0.1" || o.joinHost != "10.9.8.7" || o.bin != "/opt/eng/4zrouter" {
		t.Fatalf("解析后的旗标没有到达调用方：%+v", o)
	}
	if (routerOptions{}).configured() {
		t.Fatal("没有中继地址时不该算已配置")
	}
}
