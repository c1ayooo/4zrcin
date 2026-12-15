package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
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
	joinHost, err := startRouterTunnel(ctx, fakeRouter(t), "relay.example.com:18443", "user:relay-secret-pass", "", "http://127.0.0.1:18766", logf)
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
		"relay.example.com:18443", "", "", "http://127.0.0.1:18766", t.Logf)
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
		_, err := startRouterTunnel(ctx, fakeRouter(t), "relay.example.com:18443", "", "", tc.endpoint, logf)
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

// syncLogs is a logf whose lines can be read while the tunnel's goroutines are
// still writing: the supervisor and the port watch each log from their own.
type syncLogs struct {
	mu sync.Mutex
	b  bytes.Buffer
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

// shortenRouterProbe makes the port watch decide in milliseconds instead of
// its production cadence.
func shortenRouterProbe(t *testing.T) {
	t.Helper()
	every, grace := routerProbeEvery, routerProbeGrace
	routerProbeEvery, routerProbeGrace = 10*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { routerProbeEvery, routerProbeGrace = every, grace })
}

// freePort reserves a loopback port and releases it again, for a listener the
// test starts itself.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// 复现：中继用 gost v3 启动却没带 ?bind=true 时，4zrouter 进程照常运行、一直重试，日志里
// 只有「进程已启动」，接入端口其实从未发布（2026-12-15 实测：拒绝的原因只写在中继自己的
// 日志里）。端口在宽限期内一直没人接，日志必须说出来、指到 ?bind=true，且不进凭据。
func TestRouterTunnelReportsAnUnpublishedPort(t *testing.T) {
	shortenRouterProbe(t)
	logs := &syncLogs{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	joinHost, err := startRouterTunnel(ctx, fakeRouter(t), "127.0.0.1:18443", "user:relay-secret-pass", "",
		fmt.Sprintf("http://127.0.0.1:%d", freePort(t)), logs.logf)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool { return strings.Contains(logs.String(), "接入端口尚未发布") })
	got := logs.String()
	switch {
	case !strings.Contains(got, "?bind=true") || !strings.Contains(got, joinHost):
		t.Fatalf("日志应当指到 ?bind=true 并点名接入地址：\n%s", got)
	case strings.Contains(got, "relay-secret-pass"):
		t.Fatalf("中继凭据进了日志：\n%s", got)
	case strings.Contains(got, "接入端口已发布"):
		t.Fatalf("没人监听却报了已发布：\n%s", got)
	}
}

// 复现：中继端口上有没有人接，是唯一能说明反向发布被接受的信号。发布后报「已发布」，
// 中继停掉报「不可达」，回来再报「已发布」；这些行只说地址，不含凭据。
func TestRouterTunnelTracksThePublishedPort(t *testing.T) {
	shortenRouterProbe(t)
	logs := &syncLogs{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	joinHost, err := startRouterTunnel(ctx, fakeRouter(t), "127.0.0.1:18443", "user:relay-secret-pass", "", "http://"+addr, logs.logf)
	if err != nil {
		t.Fatal(err)
	}
	if joinHost != addr {
		t.Fatalf("接入地址 = %s，want %s", joinHost, addr)
	}
	published := func() int { return strings.Count(logs.String(), "接入端口已发布") }
	waitFor(t, 10*time.Second, func() bool { return published() >= 1 })

	ln.Close()
	waitFor(t, 10*time.Second, func() bool { return strings.Contains(logs.String(), "接入端口不可达") })

	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	waitFor(t, 10*time.Second, func() bool { return published() >= 2 })

	if strings.Contains(logs.String(), "relay-secret-pass") {
		t.Fatalf("中继凭据进了日志：\n%s", logs.String())
	}
}

// recordingRouter writes a fake 4zrouter that appends each start's arguments
// to argsFile, one per line, and exits: enough to see what the tunnel was
// asked to publish.
func recordingRouter(t *testing.T, argsFile string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假 4zrouter 是一段 shell 脚本")
	}
	script := filepath.Join(t.TempDir(), "fake-4zrouter")
	body := "#!/bin/sh\nfor a in \"$@\"; do echo \"$a\" >> " + argsFile + "; done\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func readLines(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(string(b), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// 复现：发布到中继上的端口写死成 Hub 自己的端口号。中继那边只放行了别的端口（安全组），
// 或者这个号在中继上已被占用，隧道就永远建立不了，操作员无从改起。指定 -router-port 后：
// 中继上监听的是它，转回的仍是 Hub 的地址与端口，接入地址也用它。
func TestRouterTunnelPublishesOnTheConfiguredPort(t *testing.T) {
	shortenRouterProbe(t)
	logs := &syncLogs{}
	// The published port is free and something already listens on it, as the
	// relay would once it accepted the forward.
	pub := strconv.Itoa(freePort(t))
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", pub))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// The Hub's own port is a different number.
	hub := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	argsFile := filepath.Join(t.TempDir(), "args")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	joinHost, err := startRouterTunnel(ctx, recordingRouter(t, argsFile), "127.0.0.1:18443", "", pub, "http://"+hub, logs.logf)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"-L", "rtcp://:" + pub + "/" + hub, "-F", "socks5://127.0.0.1:18443"}, "\n")
	waitFor(t, 10*time.Second, func() bool { return strings.Join(readLines(argsFile), "\n") == want })
	if joinHost != net.JoinHostPort("127.0.0.1", pub) {
		t.Fatalf("接入地址 = %s，want 中继主机加发布的端口", joinHost)
	}
	waitFor(t, 10*time.Second, func() bool { return strings.Contains(logs.String(), "接入端口已发布") })
	if !strings.Contains(logs.String(), "本机 Hub "+hub) {
		t.Fatalf("转回的目标应当仍是 Hub 自己的地址：\n%s", logs.String())
	}
}

// 复现：-router-port 填了用不了的值。无效端口要在启动前拒绝，而不是拼进一条永远
// 发布不成的转发命令。
func TestRouterTunnelRefusesAnUnusablePublishPort(t *testing.T) {
	logs := &syncLogs{}
	for _, port := range []string{"0", "70000", "abc", "-1"} {
		_, err := startRouterTunnel(context.Background(), fakeRouter(t), "127.0.0.1:18443", "", port, "http://127.0.0.1:18766", logs.logf)
		if err == nil || !strings.Contains(err.Error(), "-router-port") {
			t.Fatalf("-router-port %q 应被拒绝，得到 %v", port, err)
		}
	}
	if strings.Contains(logs.String(), "进程已启动") {
		t.Fatalf("端口无效时不应启动 4zrouter：\n%s", logs.String())
	}
}

// 留空时沿用 Hub 自己的端口号：既有部署的接入地址不变。
func TestRouterPublishPortDefaultsToTheHubPort(t *testing.T) {
	for _, tc := range []struct{ configured, hub, want string }{
		{"", "18766", "18766"},
		{" 18443 ", "18766", "18443"},
		{"80", "18766", "80"},
		{"65535", "18766", "65535"},
	} {
		got, err := routerPublishPort(tc.configured, tc.hub)
		if err != nil || got != tc.want {
			t.Fatalf("routerPublishPort(%q, %q) = %q, %v; want %q", tc.configured, tc.hub, got, err, tc.want)
		}
	}
}
