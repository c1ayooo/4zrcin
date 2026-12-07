package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// 两种接入命令的 IOA 都固定跟随 Hub 内嵌服务端：--ioa-url 与各自的
// server_url 同主机同端口、路径多出 /ioa（token 在 userinfo），操作员跨
// 机器改主机时两处要一起改。
func TestNodeJoinIOAFollowsTheHub(t *testing.T) {
	s, _ := newBindingServer(t)
	join := func(url string) (serverURL string, args []string) {
		rec := call(t, s, "GET", url, nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", url, rec.Code, rec.Body.String())
		}
		var body struct {
			ServerURL string   `json:"server_url"`
			Args      []string `json:"args"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		return body.ServerURL, body.Args
	}
	value := func(args []string, flag string) string {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == flag {
				return args[i+1]
			}
		}
		return ""
	}
	for _, path := range []string{"/api/nodes/join", "/api/nodes/join?shared=false"} {
		serverURL, args := join(path)
		ioa := value(args, "--ioa-url")
		if ioa == "" {
			t.Fatalf("%s 的接入命令没有 --ioa-url：%v", path, args)
		}
		server, err := url.Parse(serverURL)
		if err != nil {
			t.Fatal(err)
		}
		ioaURL, err := url.Parse(ioa)
		if err != nil {
			t.Fatal(err)
		}
		if ioaURL.Host != server.Host || ioaURL.User.String() != server.User.String() {
			t.Fatalf("%s 的 --ioa-url 与 server-url 不同源：%q vs %q", path, ioa, serverURL)
		}
		if !strings.HasSuffix(strings.TrimRight(ioaURL.Path, "/"), "/ioa") {
			t.Fatalf("%s 的 --ioa-url 路径不是 <server>/ioa：%q", path, ioa)
		}
	}
}
