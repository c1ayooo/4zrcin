package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/report"
)

// 三个条件缺一个都不出稿：项目开关、能接收报告的通道、登记在跑的项目；漏洞
// 触发线还受通道的级别门槛。每一种缺失都让账本里不出现 report 运行——这里的
// 生成器没有账本，触发线要是越过了条件，会在它的 goroutine 里直接崩掉测试。
func TestAutoReportTriggersStayOffWithoutTheirConditions(t *testing.T) {
	h := notifyHubFixture(t)
	// A sink for whatever the engine delivers while the test runs.
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer sink.Close()

	m, err := project.Open(filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{Reports: &report.Generator{}}
	h.mu.Lock()
	h.kits = map[string]*kit{p.ID: {proj: p, srv: srv}}
	h.mu.Unlock()
	dingtalk := func(minSeverity string) notify.ChannelConfig {
		return notify.ChannelConfig{
			ID: "c1", Name: "群", Kind: notify.KindDingTalk, Enabled: true,
			Config: map[string]any{"webhook": sink.URL}, MinSeverity: minSeverity,
		}
	}
	save := func(channels ...notify.ChannelConfig) {
		t.Helper()
		if err := h.notifyStore.Save(notify.File{Enabled: true, Channels: channels}); err != nil {
			t.Fatal(err)
		}
	}

	// The switch is off: a running project and a capable channel are not enough.
	save(dingtalk(""))
	h.maybeAutoVulnReport(p, "f_1", "high")
	h.onProjectCompleted(p, srv)
	assertNoReportRun(t, p)

	if err := p.SetAutoReport(true); err != nil {
		t.Fatal(err)
	}
	// No channel can carry a report.
	save()
	h.maybeAutoVulnReport(p, "f_1", "high")
	h.onProjectCompleted(p, srv)
	assertNoReportRun(t, p)

	// The channel takes reports only from high and above.
	save(dingtalk("high"))
	h.maybeAutoVulnReport(p, "f_1", "low")
	assertNoReportRun(t, p)

	// Not a running project (the boot backfill reaches the trigger this way).
	h.mu.Lock()
	delete(h.kits, p.ID)
	h.mu.Unlock()
	h.maybeAutoVulnReport(p, "f_1", "high")
	h.onProjectCompleted(p, nil)
	assertNoReportRun(t, p)
}

func assertNoReportRun(t *testing.T, p *project.Project) {
	t.Helper()
	for _, r := range p.Store.Snapshot().Runs {
		if r.Purpose == "report" {
			t.Fatalf("a report run %s was started without its conditions", r.ID)
		}
	}
}
