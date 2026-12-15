package host

import (
	"strings"
	"testing"
)

// The model connection reaches the harness through its --config document alone
// (cmd/zrcin/runtime_config.go). The Hub gives the model variables it was
// started with precedence over that document and overlays them on everything it
// distributes (cyber-harness pkg/web/service/node_config.go), so one inherited
// from zrcin's own environment — an operator's shell, or the --model-* flags,
// which set the same names — pinned every node to that connection for the life
// of the host: settings saves and account-chain switches were confirmed, or
// waited forever, while the nodes kept the inherited key (2026-12-15). DropEnv
// removes those variables by exact name before Env is applied. A prefix would
// take neighbouring names with it, which the sweep in platform_env_test.go
// forbids.
func TestChildEnvDropsExactNames(t *testing.T) {
	t.Setenv("CYBER_API_KEY", "inherited")
	t.Setenv("CYBER_API_KEYS", "neighbour")
	t.Setenv("MY_CYBER_API_KEY", "not-the-name")
	t.Setenv("ZRCIN_PLATFORM_TEST", "kept")
	h := &Host{cfg: Config{
		Logf:    func(string, ...any) {},
		DropEnv: []string{"CYBER_API_KEY"},
		Env:     []string{"CYBER_EXCLUDE_TOOLS=benchmark"},
	}}
	env := h.childEnv(h.cfg.Env)
	if n := countEnvName(env, "CYBER_API_KEY"); n != 0 {
		t.Fatalf("the inherited model variable reached the child %d time(s): %q", n, envValue(env, "CYBER_API_KEY"))
	}
	for name, want := range map[string]string{
		"CYBER_API_KEYS":      "neighbour",
		"MY_CYBER_API_KEY":    "not-the-name",
		"ZRCIN_PLATFORM_TEST": "kept",
		"CYBER_EXCLUDE_TOOLS": "benchmark",
	} {
		if got := envValue(env, name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}

// A name dropped from the inherited environment can still be set through Env:
// the drop protects against what zrcin happened to inherit, not against the
// instance's own settings.
func TestChildEnvAppliesSettingsAfterDroppingNames(t *testing.T) {
	t.Setenv("CYBER_PROVIDER", "inherited")
	h := &Host{cfg: Config{
		Logf:    func(string, ...any) {},
		DropEnv: []string{"CYBER_PROVIDER"},
		Env:     []string{"CYBER_PROVIDER=instance"},
	}}
	if got := envValue(h.childEnv(h.cfg.Env), "CYBER_PROVIDER"); got != "instance" {
		t.Fatalf("CYBER_PROVIDER = %q, want the instance's value", got)
	}
}

// countEnvName counts the definitions of one variable, case-insensitively like
// every lookup here; zero means absent, which envValue cannot tell from empty.
func countEnvName(env []string, name string) int {
	n := 0
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
			n++
		}
	}
	return n
}
