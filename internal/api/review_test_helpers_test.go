package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

type batchExec struct {
	block        chan struct{}
	body         string
	retestBody   string // written to retest.json for purpose=retest runs
	backfillBody string // written to backfill.json for purpose=backfill runs
}

func (e *batchExec) Name() string { return "batch-stub" }

func (e *batchExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if e.block != nil {
		select {
		case <-e.block:
		case <-ctx.Done():
			return executor.Result{ExitCode: 1}, ctx.Err()
		}
	}
	if e.body != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, verifier.VerdictPath), []byte(e.body), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	if req.Purpose == "retest" && e.retestBody != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, verifier.RetestVerdictPath), []byte(e.retestBody), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	if req.Purpose == "backfill" && e.backfillBody != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, verifier.BackfillArtifactPath), []byte(e.backfillBody), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	return executor.Result{ExitCode: 0}, nil
}

func newBatchServer(t *testing.T, ex executor.Executor) (*Server, *store.Store, *http.ServeMux) {
	t.Helper()
	dir := t.TempDir()
	cases := filepath.Join(dir, "cases")
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, ex, dir, cases)
	s.Timeout = 0
	s.Verifier = verifier.New(st, ex, cases)
	mux := http.NewServeMux()
	s.Register(mux)
	return s, st, mux
}

// addVerifyFact seeds one live (not withdrawn) fact of the given kind with an
// evidence row. A fact has no review state any more, so a fixture cannot ask for
// "verified" or "rejected"; those states do not exist. What a review produces is
// an appended record, which the tests that need it record explicitly.
func addVerifyFact(t *testing.T, st *store.Store, kind string) model.Fact {
	t.Helper()
	ev, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: kind, Title: kind,
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// addWithdrawnFact seeds one fact and retracts it: the only state a fact records.
func addWithdrawnFact(t *testing.T, st *store.Store, kind string) model.Fact {
	t.Helper()
	f := addVerifyFact(t, st, kind)
	if _, err := st.WithdrawFact(f.ID, "operator", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	got, on := st.FactByID(f.ID)
	if !on {
		t.Fatalf("fact %s vanished after withdrawal", f.ID)
	}
	return got
}

type reviewProbeExec struct {
	mu         sync.Mutex
	titles     []string
	failTitle  string
	blockFirst bool
	blockCount int
	entered    chan struct{}
	release    chan struct{}
}

func (e *reviewProbeExec) Name() string { return "review-probe" }

func (e *reviewProbeExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	title := promptFactTitle(req.Prompt)
	e.mu.Lock()
	index := len(e.titles)
	e.titles = append(e.titles, title)
	block := (e.blockFirst && index == 0) || index < e.blockCount
	e.mu.Unlock()
	if block {
		if e.entered != nil {
			select {
			case e.entered <- struct{}{}:
			default:
			}
		}
		if e.release != nil {
			select {
			case <-e.release:
			case <-ctx.Done():
				return executor.Result{ExitCode: 1}, ctx.Err()
			}
		}
	}
	if e.failTitle != "" && title == e.failTitle {
		return executor.Result{ExitCode: 1}, context.DeadlineExceeded
	}
	if err := os.WriteFile(filepath.Join(req.WorkDir, verifier.VerdictPath), []byte(`{"verdict":"pass","notes":"ok"}`), 0o644); err != nil {
		return executor.Result{ExitCode: 1}, err
	}
	return executor.Result{ExitCode: 0}, nil
}

func (e *reviewProbeExec) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.titles)
}

func promptFactTitle(prompt string) string {
	for _, line := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(line, "标题：") {
			return strings.TrimSpace(strings.TrimPrefix(line, "标题："))
		}
	}
	return ""
}

func proofPolicyFixture(t *testing.T) (*Server, *project.Project, model.Fact, *reviewProbeExec) {
	t.Helper()
	s, p := newBindingServer(t)
	s.Exec = reliabilityFinishOnlyExec{}
	ex := &reviewProbeExec{}
	s.Verifier = verifier.New(p.Store, ex, s.CaseRoot)
	s.Verifier.Track = s.TrackReviewRun
	owner, err := p.Store.CreateIntent(model.Intent{Title: "observation owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Store.UpdateIntent(owner.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(s.CaseRoot, owner.ID, "proof.txt")
	if err = os.MkdirAll(filepath.Dir(src), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(src, []byte("fixture observation"), 0600); err != nil {
		t.Fatal(err)
	}
	proof, err := evidence.Preserve(s.CaseRoot, src)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := p.Store.AddEvidence(model.Evidence{IntentID: owner.ID, URI: proof.URI, Digest: proof.Digest, Size: proof.Size, Name: "proof.txt", SourceURI: owner.ID + "/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := p.Store.AddFact(model.Fact{IntentID: owner.ID, Kind: "host", Title: "fixture host observation", Summary: "a specific observed condition", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.BeginShutdown(); s.WaitIdle(2 * time.Second) })
	return s, p, f, ex
}

func doPost(t *testing.T, mux *http.ServeMux, path string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}
