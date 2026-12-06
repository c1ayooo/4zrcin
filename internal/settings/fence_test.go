package settings

import (
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/scope"
)

func sampleFence() scope.FenceConfig {
	return scope.FenceConfig{
		EnabledCommands: true,
		Commands: []scope.FenceCommand{
			{ID: "g1", Pattern: `rm\s+-rf\s+/`, Action: "deny", Desc: "删根"},
		},
		EnabledDomains:      true,
		Domains:             []scope.FenceDomain{{ID: "d1", Host: "10.9.0.0/16"}},
		EnabledAllowDomains: true,
		AllowDomains:        []scope.FenceDomain{{ID: "a1", Host: "dns.alidns.com"}},
	}
}

// The instance red lines are the console's own settings.json section: an
// unconfigured instance reads as absent, a save persists, and a restart keeps
// every list.
func TestFencePersistAndSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadAt(path, filepath.Join(t.TempDir(), "cyber.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Fence(); ok {
		t.Fatal("unconfigured instance must read as absent")
	}
	if err := s.SetFence(sampleFence()); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Fence()
	if !ok {
		t.Fatal("saved fence missing")
	}
	if len(got.Commands) != 1 || got.Commands[0].Pattern != `rm\s+-rf\s+/` {
		t.Fatalf("fence = %+v", got)
	}

	reopened, err := LoadAt(path, filepath.Join(t.TempDir(), "cyber.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	again, ok := reopened.Fence()
	if !ok || len(again.Domains) != 1 || again.Domains[0].Host != "10.9.0.0/16" {
		t.Fatalf("fence after restart = %+v ok=%v", again, ok)
	}
	if !again.EnabledAllowDomains || len(again.AllowDomains) != 1 {
		t.Fatalf("allow list after restart = %+v", again)
	}
}

// An invalid config must not reach the file: a fence the node would refuse
// would leave the instance unfenced while the console reports it on.
func TestSetFenceRefusesInvalid(t *testing.T) {
	s, err := LoadAt(filepath.Join(t.TempDir(), "settings.json"), filepath.Join(t.TempDir(), "cyber.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	bad := sampleFence()
	bad.Commands[0].Pattern = "rm -rf ("
	if err := s.SetFence(bad); err == nil {
		t.Fatal("invalid fence accepted")
	}
	if _, ok := s.Fence(); ok {
		t.Fatal("refused save left a config behind")
	}
}

// The fence section shares settings.json with the model mirror and the
// account chain: a fence save must keep them verbatim.
func TestSetFenceKeepsOtherSections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	// Empty harness path: Save must not touch the harness file in this test.
	s, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRuntime(Runtime{AuxiliaryConcurrency: 3}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFence(sampleFence()); err != nil {
		t.Fatal(err)
	}
	if n := s.RuntimeSettings().AuxiliaryConcurrency; n != 3 {
		t.Fatalf("runtime concurrency = %d, want 3", n)
	}
	route := Route{Connections: []Connection{{ID: "c1", Label: "主连接", BaseURL: "http://llm:8080", Model: "m"}},
		Keys: []Key{{ID: "k1", ConnectionID: "c1", Label: "主", APIKey: "sk-test"}}}
	if err := s.SetRoute(route); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFence(sampleFence()); err != nil {
		t.Fatal(err)
	}
	if r, ok := s.Route(); !ok || len(r.Keys) != 1 {
		t.Fatalf("route lost after fence save: %+v ok=%v", r, ok)
	}
	if got, _ := s.Fence(); len(got.Commands) != 1 {
		t.Fatalf("fence lost after route save: %+v", got)
	}
	// The model-only save path (Save with a fresh File, as the settings API
	// calls it) must keep the fence section too.
	if err := s.Save(File{}); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Fence(); !ok || len(got.Commands) != 1 {
		t.Fatalf("fence lost after a model save: %+v ok=%v", got, ok)
	}
}
