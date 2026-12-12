package main

import (
	"reflect"
	"testing"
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
