package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 复现：中继配成 http 时远程转发无效——gost 的 rtcp 依赖 SOCKS5 BIND，http
// 链会在客户端本地监听、再让中继拨自己的 loopback（2026-12-12 实测：中继
// 永远连不回 Hub）。现在 http 明确拒绝，未写 scheme 时默认 socks5。
func TestRouterRelayURLRequiresSocks5(t *testing.T) {
	chain, host, err := routerRelayURL("relay.example.com:18443", "u:p")
	if err != nil {
		t.Fatal(err)
	}
	if chain != "socks5://u:p@relay.example.com:18443" {
		t.Fatalf("中继 URL 不对：%s", chain)
	}
	if host != "relay.example.com" {
		t.Fatalf("中继主机不对：%s", host)
	}
	for name, addr := range map[string]string{
		"http 链": "http://relay.example.com:18443",
		"缺端口":    "relay.example.com",
		"空地址":    "",
	} {
		if _, _, err := routerRelayURL(addr, ""); err == nil {
			t.Fatalf("%s 应被拒绝：%q", name, addr)
		}
	}
}

func TestRouterForwardArgsExposeHubPort(t *testing.T) {
	got := routerForwardArgs("127.0.0.1:18766", "18766")
	want := []string{"-L", "rtcp://:18766/127.0.0.1:18766"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("转发参数不对：%v", got)
	}
}

// waitFor polls cond until it holds or the deadline passes, so the supervision
// tests wait on observable facts instead of sleeps.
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

// 复现：4zrouter 客户端退出（中继重启、网络抖动）后 supervisor 直接放弃，已发布
// 的接入端口从此不可用。supervise 必须按退避重连，第三次能拉起同一个假二进制。
// 假二进制每次运行在 marker 里追加一行，退出码 0；退避在测试里缩短到毫秒级。
func TestRouterTunnelSuperviseRestartsAfterExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("假 4zrouter 是一段 shell 脚本")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "runs")
	script := filepath.Join(dir, "fake-4zrouter")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho run >> \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := routerTunnelBackoff
	routerTunnelBackoff = 10 * time.Millisecond
	defer func() { routerTunnelBackoff = old }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tun := &routerTunnel{bin: script, args: []string{marker}, relay: "relay.example.com", logf: t.Logf}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tun.supervise(ctx)
	}()
	waitFor(t, 10*time.Second, func() bool {
		b, err := os.ReadFile(marker)
		return err == nil && bytes.Count(b, []byte("run")) >= 3
	})
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancel 后 supervise 没有返回")
	}
}

// 复现：进程停止时 4zrouter 子进程必须跟着死——CommandContext 不接线的话，退出
// 的 zrcin 会把假中继留在原地，一直占着已发布的接入端口。脚本先写 marker 证明
// 子进程已起，再阻塞等 stop 文件；cancel 后 supervise 必须返回（Wait 收尸）。
// 脚本的自旋最多留下一个 50ms 的 sleep 孙进程，自行退出，不遗留常驻进程。
func TestRouterTunnelSuperviseKillsChildOnStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("假 4zrouter 是一段 shell 脚本")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	stop := filepath.Join(dir, "stop")
	script := filepath.Join(dir, "fake-4zrouter")
	body := "#!/bin/sh\ntouch \"$1\"\nwhile [ ! -f \"$2\" ]; do sleep 0.05; done\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tun := &routerTunnel{bin: script, args: []string{marker, stop}, relay: "relay.example.com", logf: t.Logf}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tun.supervise(ctx)
	}()
	waitFor(t, 10*time.Second, func() bool {
		_, err := os.Stat(marker)
		return err == nil
	})
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancel 后 supervise 没有返回，子进程没有被杀")
	}
}

// fakeRouter writes an exit script and returns its path. The script touches a
// marker, prints one line, and exits: enough for the supervisor to start it.
func fakeRouter(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假 4zrouter 是一段 shell 脚本")
	}
	script := filepath.Join(t.TempDir(), "fake-4zrouter")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho up\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// 复现：中继凭据随链节点 URL 走在 -F 参数里，启动日志原样打印整条命令行，
// -router-auth 的密码进了实例日志。日志只说中继主机与本机 Hub，不含凭据。
func TestRouterTunnelLogNeverCarriesRelayCredentials(t *testing.T) {
	var logs bytes.Buffer
	logf := func(format string, args ...any) { fmt.Fprintf(&logs, format+"\n", args...) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	joinHost, err := startRouterTunnel(ctx, fakeRouter(t), "relay.example.com:18443", "user:relay-secret-pass", "http://127.0.0.1:18766", logf)
	if err != nil {
		t.Fatal(err)
	}
	if joinHost != "relay.example.com:18766" {
		t.Fatalf("接入地址 = %s，want 中继主机加 Hub 端口", joinHost)
	}
	waitFor(t, 10*time.Second, func() bool { return strings.Contains(logs.String(), "进程已启动") })
	if strings.Contains(logs.String(), "relay-secret-pass") {
		t.Fatalf("中继凭据进了日志：\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "relay.example.com") || !strings.Contains(logs.String(), "127.0.0.1:18766") {
		t.Fatalf("日志应当说明中继主机与本机 Hub：\n%s", logs.String())
	}
}

// 复现：-router-bin 给错路径时旧实现只在 supervise 里每 5 秒重试一次，同时
// 已经把没人转发的中继端口发布成接入地址。程序必须先确认能执行。
func TestRouterTunnelRefusesAMissingBinaryBeforePublishing(t *testing.T) {
	_, err := startRouterTunnel(context.Background(), filepath.Join(t.TempDir(), "no-such-4zrouter"),
		"relay.example.com:18443", "", "http://127.0.0.1:18766", t.Logf)
	if err == nil || !strings.Contains(err.Error(), "4zrouter") {
		t.Fatalf("missing binary = %v, want an error naming 4zrouter", err)
	}
}

// Hub 绑在本机某个地址上时，转发要回到那个地址；通配绑定没有可拨的地址，
// 回到 loopback。endpoint 是 Host.Endpoint 的形状（带 scheme）。
func TestRouterTunnelForwardsToTheBoundAddress(t *testing.T) {
	for _, tc := range []struct{ endpoint, wantLocal string }{
		{"http://127.0.0.1:18766", "127.0.0.1:18766"},
		{"http://0.0.0.0:18766", "127.0.0.1:18766"},
		{"http://192.0.2.10:18766", "192.0.2.10:18766"},
		{"http://hub.internal:18766", "hub.internal:18766"},
	} {
		var logged bytes.Buffer
		logf := func(format string, args ...any) { fmt.Fprintf(&logged, format+"\n", args...) }
		ctx, cancel := context.WithCancel(context.Background())
		_, err := startRouterTunnel(ctx, fakeRouter(t), "relay.example.com:18443", "", tc.endpoint, logf)
		if err != nil {
			t.Fatalf("%s: %v", tc.endpoint, err)
		}
		waitFor(t, 10*time.Second, func() bool { return strings.Contains(logged.String(), "进程已启动") })
		cancel()
		if !strings.Contains(logged.String(), "本机 Hub "+tc.wantLocal) {
			t.Fatalf("%s: forward target = %q, want %s", tc.endpoint, logged.String(), tc.wantLocal)
		}
	}
}
