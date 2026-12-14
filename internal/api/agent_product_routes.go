package api

import "net/http"

// registerProductAgent mounts the product's participant-face routes. The
// kernel's registerAgent calls it last (agent.go, one registered line): these
// are the two places a run declares what it found — a webshell it planted and
// a remote connection it opened — so the operator's ledgers fill without a
// second manual entry.
//
// The four shell routes are the contract of the harness's webshell tools
// (4zwebshell/tools/client.go): list, credential, register, outcome. They are
// mounted together because the tools call all four; one missing is a 404 the
// model meets mid-run while the operator's face looks healthy.
func (s *Server) registerProductAgent(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/shells", s.listShells)
	mux.HandleFunc("GET /api/shells/{id}/credential", s.shellCredential)
	mux.HandleFunc("POST /api/shells", s.registerShellFromSession)
	mux.HandleFunc("POST /api/shells/{id}/outcome", s.recordShellObserved)
	mux.HandleFunc("GET /api/ops/connections", s.listOpsConnectionsFromSession)
	mux.HandleFunc("POST /api/ops/connections", s.createOpsConnectionFromSession)
}
