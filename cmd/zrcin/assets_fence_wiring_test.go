package main

// The candidate registration's red-line arm reads ProductState().FenceSet —
// a hook that has to be wired at attach from the settings store. It was never
// assigned in production: only tests injected it, so the instance red lines
// never reached the registration review while docs/assets.md promised the
// opposite. The wiring is a live closure over the settings store: a red-line
// save takes effect for the next registration without re-attaching.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

const fenceWireConfig = `{
  "enabled_domains": true,
  "domains": [{"id": "rl1", "host": "example.com"}]
}`

func settingsWithFence(t *testing.T, wire string) *settings.Store {
	t.Helper()
	st, err := settings.LoadAt(filepath.Join(t.TempDir(), "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if wire != "" {
		var cfg scope.FenceConfig
		if err := json.Unmarshal([]byte(wire), &cfg); err != nil {
			t.Fatal(err)
		}
		if err := st.SetFence(cfg); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func fenceHubFixture(t *testing.T, st *settings.Store) (*hub, *project.Project) {
	t.Helper()
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := newBootHub(ctx, m)
	h.settings = st
	k := h.attach(p)
	if k == nil {
		t.Fatal("attach returned no runtime")
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	return h, p
}

// 配置了实例红线：attach 把 WireSet 接进评审臂，命中语义与登记一致。
func TestAttachWiresTheRedLineSet(t *testing.T) {
	h, p := fenceHubFixture(t, settingsWithFence(t, fenceWireConfig))
	k := h.kit(p.ID)
	get := k.srv.ProductState().FenceSet
	if get == nil {
		t.Fatal("attach did not wire FenceSet: the red-line arm is dead")
	}
	set := get()
	if set == nil || !set.EnabledDomains {
		t.Fatalf("FenceSet() = %+v, want an enabled set", set)
	}
	rule, hit := set.DomainHit("app.example.com")
	if !hit || rule.ID != "rl1" {
		t.Fatalf("DomainHit(app.example.com) = %+v, %v; want rl1", rule, hit)
	}
	if _, hit := set.DomainHit("other.test"); hit {
		t.Fatal("DomainHit hit an unconfigured host")
	}
}

// 未配置红线的实例：钩子在但给出 nil，评审臂如实不带 fence。
func TestAttachWithoutFenceLeavesTheArmOff(t *testing.T) {
	h, p := fenceHubFixture(t, settingsWithFence(t, ""))
	get := h.kit(p.ID).srv.ProductState().FenceSet
	if get == nil {
		t.Fatal("attach must still wire the hook (nil set = arm off)")
	}
	if set := get(); set != nil {
		t.Fatalf("FenceSet() = %+v, want nil on an unconfigured instance", set)
	}
}

// 挂载之后保存红线：下一次登记就能看到，不需要重新挂载或重启。
func TestRedLineSaveTakesEffectLive(t *testing.T) {
	h, p := fenceHubFixture(t, settingsWithFence(t, ""))
	get := h.kit(p.ID).srv.ProductState().FenceSet
	if get == nil {
		t.Fatal("attach must still wire the hook (nil set = arm off)")
	}
	if set := get(); set != nil {
		t.Fatalf("FenceSet() = %+v before any save, want nil", set)
	}
	if err := h.settings.SetFence(mustFenceConfig(t, fenceWireConfig)); err != nil {
		t.Fatal(err)
	}
	set := get()
	if set == nil || !set.EnabledDomains {
		t.Fatalf("FenceSet() after save = %+v, want the new set live", set)
	}
	if _, hit := set.DomainHit("www.example.com"); !hit {
		t.Fatal("the saved red line does not hit after a live save")
	}
}

func mustFenceConfig(t *testing.T, wire string) (cfg scope.FenceConfig) {
	t.Helper()
	if err := json.Unmarshal([]byte(wire), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}
