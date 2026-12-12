package main

import (
	"path/filepath"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/executorctl"
	"github.com/c1ayooo/4zrcin/internal/hoststat"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/opsprobe"
)

// wireOpsConnections hands the project server the remote-operation surface's
// two halves: the sealer (the same instance-key implementation the managed
// WebShell uses) and the probe runner over the node's existing channel. The
// tunnel half of the runner (the enroll directive queue) is not wired yet:
// direct nodes go over the terminal endpoint, and there is no directive
// channel to fall back to.
func wireOpsConnections(srv *api.Server, instanceSecret, relayAddr, joinHost, nodeBin string) {
	srv.OpsSealer = opsledger.NewWebShellSealer([]byte(instanceSecret))
	if tn, ok := srv.Exec.(executor.TerminalNode); ok {
		srv.OpsProbe = opsprobe.New(srv.CaseRoot, tn, nil)
	}
	wireExecutors(srv, instanceSecret, relayAddr, joinHost, nodeBin)
}

// wireExecutors hands the executor fleet page its store (sealed with the same
// instance key), the SSH deployer, and the deploy config. Join commands reuse
// the node registry, and joinHost rewrites their Hub address to the relay the
// control plane publishes, so a remote target dials something it can reach.
// nodeBin is the control-plane scan build streamed to SSH targets.
func wireExecutors(srv *api.Server, instanceSecret, relayAddr, joinHost, nodeBin string) {
	if srv.DataDir == "" {
		return
	}
	sealer := opsledger.NewWebShellSealer([]byte(instanceSecret))
	srv.ExecutorStore = executorctl.NewStore(filepath.Join(srv.DataDir, "executors.json"), sealer)
	srv.ExecutorDeploy = executorctl.NewSSHDeployer()
	// The built-in local executor reads this host's own counters; its disk dial
	// shows the volume the instance writes to.
	srv.ExecutorLocal = hoststat.NewSampler(srv.DataDir)
	srv.ExecutorJoinHost = joinHost
	srv.ExecutorConfig = executorctl.DeployConfig{
		NodeBin:     nodeBin,
		RelayAddr:   relayAddr,
		JoinCommand: srv.JoinShellCommand,
	}
}
