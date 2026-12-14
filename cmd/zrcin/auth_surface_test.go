package main

// 4z fork-owned. The account gate's additions to the two surfaces the kernel's
// tests already walk: the post-login redirect and what a harness session may
// read of the project's own asset library.

import (
	"net/http"
	"testing"
)

// The console sets Referrer-Policy: no-referrer, so the page reached after a
// form login has an empty document.referrer and cannot tell the SPA that a
// login just happened. welcomeTarget's one-shot ?welcome=1 is that signal; it
// must not lose the redirect's own query or hash (?view=, ?tab=, #top).
func TestWelcomeTargetKeepsRedirectContext(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/", "/?welcome=1"},
		{"/g/?view=projects", "/g/?view=projects&welcome=1"},
		{"/p/prj-1/?view=state&tab=goals#f:abc", "/p/prj-1/?tab=goals&view=state&welcome=1#f:abc"},
	} {
		if got := welcomeTarget(tc.in); got != tc.want {
			t.Errorf("welcomeTarget(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// 项目面的资产读面对会话凭据可见（docs/assets.md）：搜索、tree、成员、详情、
// 单位列表、导出都算读；单位的增删、指派与重建是操作员动作——sessionWriteRoutes
// 不含 assets 条目，指挥官凭据也写不进（写操作经控制台登录态走同一 handler）。
func TestProjectAssetReadsAreSessionVisibleWritesAreNot(t *testing.T) {
	for _, path := range []string{
		"/p/p1/api/assets",
		"/p/p1/api/assets/tree",
		"/p/p1/api/assets/members",
		"/p/p1/api/assets/units",
		"/p/p1/api/assets/export",
		"/p/p1/api/assets/1",
	} {
		if agentRouteHidden(path) {
			t.Fatalf("project asset read hidden from session credentials: %s", path)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/p/p1/api/assets/units"},
		{http.MethodDelete, "/p/p1/api/assets/units/1"},
		{http.MethodPost, "/p/p1/api/assets/1/unit"},
		{http.MethodPost, "/p/p1/api/assets/rebuild"},
	} {
		if sessionWriteAllowed(tc.method, tc.path) {
			t.Fatalf("session credential can write the asset library: %s %s", tc.method, tc.path)
		}
	}
}
