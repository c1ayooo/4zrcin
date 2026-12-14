package main

import (
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/opsprobe"
)

// wireOpsConnections hands the project server the remote-operation surface's
// two halves: the sealer (the same instance-key implementation the managed
// WebShell uses) and the probe runner over the node's existing channel. The
// tunnel half of the runner (the enroll directive queue) is not wired yet:
// direct nodes go over the terminal endpoint, and there is no directive
// channel to fall back to.
func wireOpsConnections(srv *api.Server, instanceSecret string) {
	srv.ProductState().OpsSealer = opsledger.NewWebShellSealer([]byte(instanceSecret))
	if tn, ok := srv.Exec.(executor.TerminalNode); ok {
		srv.ProductState().OpsProbe = opsprobe.New(srv.CaseRoot, tn, nil)
	}
}
