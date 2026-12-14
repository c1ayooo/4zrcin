package main

import (
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zwebshell/webshell"
)

// wireShells hands the project server the sealing half of the webshell surface
// (docs/webshell.md): the sealer keeps every credential ciphertext in the
// ledger. The sealing key follows the instance secret, so a restart opens what
// the previous process sealed.
//
// The runner half (the tunnel-node directive channel) is not wired yet: this
// instance runs shells on its own host and direct AOP nodes over the command
// channel, and directive-node operations answer 503 rather than running
// anywhere.
func wireShells(srv *api.Server, instanceSecret string) {
	srv.ProductState().ShellSealer = webshell.NewSealer([]byte(instanceSecret))
}
