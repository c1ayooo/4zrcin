// 4z fork-owned. Everything the product's own handlers keep on the console
// server. The kernel's Server struct carries one pointer (Product); each
// product feature's state lives here so the kernel struct stays upstream's.
package api

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/c1ayooo/4zcontrol/runwindow"
	"github.com/c1ayooo/4zfence/globalfence"
	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	"github.com/c1ayooo/4zwebshell/webshell"
)

type ProductState struct {
	// EvalMode arms the report-eval command's two operator-only endpoints
	// (internal/api/eval_seed.go, docs/report-eval.md). It is the
	// --report-eval startup flag and belongs on an isolated
	// temporary-data-dir instance only: with it on, the command can seed
	// synthetic facts and spend the instance's model budget. The hub sets it
	// before any project mux is registered, so the flag decides whether the
	// routes are mounted at all (product_routes.go).
	EvalMode bool
	// AssetLibrary is this project's own asset library handle (4zassets),
	// opened by the hub when the project attached. nil means the library is
	// unavailable: the asset endpoints answer 503 instead of pretending to
	// serve. assetsRebuilding guards the explicit rebuild: one at a time.
	AssetLibrary     *assetsmirror.Service
	assetsRebuilding atomic.Bool
	// FenceSet reports the instance red-line Set for the candidate
	// registration review; nil when this instance has no red-line config.
	FenceSet func() *globalfence.Set
	// ShellRunner executes a webshell operation on a remote node and
	// ShellSealer seals shell credentials for the ledger. Unset means the
	// shell routes answer 503 instead of running anything.
	ShellRunner ShellRunner
	ShellSealer webshell.Sealer
	// OpsSealer seals remote-connection credentials; opsMu serialises the
	// connection ledger's read-check-write sequences. OpsProbe runs one
	// remote-operation task on a node.
	OpsSealer OpsSealer
	opsMu     sync.Mutex
	OpsProbe  OpsProbeRunner
	// opsTermMu guards opsTerms: one retained SSH terminal per
	// connection/node, surviving browser detaches until the node closes it.
	opsTermMu sync.Mutex
	opsTerms  map[string]*opsTerminal
	// RouteFailure offers a gateway failure to the account chain: it reports
	// whether the chain took it (switching accounts in the background) and,
	// when it did not, the reason to pause with. RouteCurrentKey names the key
	// applied right now. Both are nil without a chain (route_failure.go).
	RouteFailure    func(keyID, class, msg string) (bool, string)
	RouteCurrentKey func() string
	// runKeys is the dispatch-time key of each live run: a failure belongs to
	// the key the run started on, not to one a queued switch lands later.
	runKeysMu sync.Mutex
	runKeys   map[string]string
	// HubConfigLink dials the local host's management endpoint for the Hub
	// configuration view and its connectivity test.
	HubConfigLink HubConfigLink
	// runWatch holds the SSE subscribers of each run journal (events_stream.go).
	runWatchMu sync.Mutex
	runWatch   map[string]map[chan struct{}]struct{}
	// runWindow is the project's validated daily window (4zcontrol/runwindow);
	// nil or disabled means unrestricted. runWindowLastAllowed is the previous
	// verdict, so the watcher acts only on a transition. runWindowNow is
	// injectable so tests drive the clock (run_window.go). The lock is only
	// ever taken while controlMu is held or free, never the other way round.
	runWindowMu          sync.Mutex
	runWindow            *runwindow.Schedule
	runWindowLastAllowed bool
	runWindowNow         func() time.Time

	// wafMu serializes the WAF stop decisions of this project: two flows of one
	// intent arriving back to back must not race past the dedup check into two
	// registrations (wafwatch.go).
	wafMu sync.Mutex
}

var productMu sync.Mutex

// ProductState returns the server's product state, creating it on first use.
func (s *Server) ProductState() *ProductState {
	productMu.Lock()
	defer productMu.Unlock()
	if s.Product == nil {
		s.Product = &ProductState{}
	}
	return s.Product
}
