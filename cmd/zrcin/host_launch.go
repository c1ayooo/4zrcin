package main

import (
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

// hostLaunchEnv is the environment the local host is launched and re-launched
// with: at boot, after a settings save, and after an account-chain switch. It
// is the one place that environment is assembled.
//
// It carries no model connection. The harness gives the model variables in its
// own process environment precedence over its configuration file, and the Hub
// overlays them on every document it distributes (cyber-harness
// pkg/web/service/node_config.go). A connection placed here outlives every
// settings save and account-chain switch: on 2026-12-15 a vendor switch was
// never confirmed and an invalid key was recorded as applied while the nodes
// kept the key the host had started with. The connection travels in the
// --config documents instead (runtime_config.go), and a variable inherited from
// zrcin's own environment is dropped on the way in (inheritedModelEnv).
func hostLaunchEnv(sessionEnv string, otelEnv []string, dataDir, auditBin string, auditArgs []string) []string {
	return rulesEnv(githubHostEnv(hostEnv(nil, sessionEnv, otelEnv), dataDir, auditBin, auditArgs), dataDir)
}

// hostLaunchEnv is this instance's: the session shell init, the settings page's
// OTLP pairs, the rule library and the GitHub audit contract.
func (h *hub) hostLaunchEnv() []string {
	return h.cfg.launchEnv(h.cfg.SessionEnv, h.otelEnv())
}

// launchEnv is hostLaunchEnv for this instance's data directory and GitHub
// audit contract.
func (c hubConfig) launchEnv(sessionEnv string, otelEnv []string) []string {
	return hostLaunchEnv(sessionEnv, otelEnv, c.DataDir, c.GitHub.Bin, c.GitHub.Args)
}

// stageLaunch records what the next launch of the local host must use, without
// touching the live child (host.StageConfig): the environment, the Hub's and
// the scan's arguments, and — audit runs take the connection per run — the
// audit arguments. A settings save and an account-chain switch both go through
// here; assembled separately, the switch once staged an environment without the
// rule library and the GitHub audit contract.
func (c hubConfig) stageLaunch(m settings.Model, env, hubArgs, scanArgs, auditArgs []string) {
	if c.LocalHost != nil {
		c.LocalHost.StageConfig(env, hubArgs, scanArgs)
	}
	if c.Nodes != nil {
		c.Nodes.SetLLM(m.Env(), auditArgs)
	}
}

// inheritedModelEnv names the model variables zrcin's own environment may carry
// — an operator's shell, or the --model-* flags, which set the same names. They
// are the fallback for values the settings leave empty, so they already reach
// the harness through the --config documents. Inherited by the host they would
// pin it to that connection for its whole life, which is why the local host
// drops them (host.Config.DropEnv). The names are exactly the ones audit runs
// still take per run (settings.Model.Env()).
func inheritedModelEnv() []string {
	return []string{modelclient.EnvBase, modelclient.EnvKey, modelclient.EnvModel, modelclient.EnvProvider}
}
