package api

// The boot reattachment probe is the only part of the feature that talks to a
// real host. The seam tests pin the settlement logic, but they replace the probe
// itself; this acceptance runs one real turn on a real harness and then reads the
// session's canonical timeline through the same code path boot uses.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aopexec"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/host"
)

// probeHostExec is an executor plus the terminal endpoint lookup the hub's node
// router normally provides, so probeTrackedSession can dial the host it just ran.
type probeHostExec struct {
	*aopexec.Executor
	endpoint, token, agent string
}

func (e probeHostExec) TerminalEndpoint(string) (string, string, string, bool) {
	return e.endpoint, e.token, e.agent, true
}

// probeGateway answers the fixture model with a single completed turn; the probe
// only reads the host's timeline, so the reply carries no content of its own.
type probeGateway struct{}

func (probeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Stream bool `json:"stream"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	handoffHarnessWriteText(w, req.Stream, "done")
}

func TestProbeTrackedSessionReadsARealHostTimeline(t *testing.T) {
	bin := os.Getenv("ZRCIN_HARNESS_BIN")
	scan := os.Getenv("ZRCIN_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set ZRCIN_HARNESS_BIN and ZRCIN_SCAN_BIN for the reattachment acceptance")
	}

	s, _, _ := newCommanderServer(t)
	gateway := &probeGateway{}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	config := filepath.Join(dir, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := host.Start(context.Background(), host.Config{
		Bin: bin, NodeBin: scan, Dir: dir, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_", "ZRCIN_CONSOLE_TOKEN", "ZRCIN_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("start harness: %v", err)
	}
	defer h.Stop()

	exec := &aopexec.Executor{BaseURL: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}
	s.Exec = probeHostExec{Executor: exec, endpoint: h.Endpoint(), token: h.Token(), agent: h.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h.Status

	workDir := filepath.Join(s.CaseRoot, "probe-case")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if _, err := exec.Run(ctx, executor.Request{IntentID: "probe-case", WorkDir: workDir, Node: "local", Prompt: "PROBE-REAL-TIMELINE"}, func(executor.Event) {}); err != nil {
		t.Fatalf("run one turn: %v", err)
	}
	loc, ok := aopexec.ReadSession(workDir)
	if !ok || loc.Session == "" || loc.Turn == "" {
		t.Fatalf("turn left no tracked session pointer: %+v ok=%v", loc, ok)
	}

	// Boot re-reads the session from the start when the committed cursor is
	// already past the terminal; probe with an empty cursor here for the same
	// full view and require a real terminal.
	got, finalized, _, err := s.probeTrackedSession(ctx, aopexec.SessionInfo{
		Session: loc.Session, URL: h.Endpoint(), Agent: h.Agent(), Turn: loc.Turn,
	})
	if err != nil {
		t.Fatalf("probe real timeline: %v", err)
	}
	if !finalized {
		t.Fatalf("probe did not find the turn terminal: %+v", got)
	}
	if got.StopReason == "" || got.IsError {
		t.Fatalf("probe terminal = %+v, want a completed turn", got)
	}
	if got.Tokens == 0 && !got.UsageKnown {
		t.Fatalf("probe folded no usage: %+v", got)
	}
}
