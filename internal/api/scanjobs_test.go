package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/aop/tool"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// fakeScanHub stands in for the Hub's scan service. It records the submissions
// so a test can assert the ledger row already existed when the wire call went
// out ("先落记录再提交"), and its hooks answer however the test needs.
type fakeScanHub struct {
	mu       sync.Mutex
	submits  []aop.ScanSubmit
	onSubmit func(in aop.ScanSubmit) (aop.ScanOutcome, error)
	onCancel func(requestID, scanID string) (aop.ScanOutcome, error)
	scans    []aop.Scan
	pages    map[string]fakeArtifactPage
	failList error
	failSync error
}

type fakeArtifactPage struct {
	deliveries []aop.ArtifactDelivery
	next       string
}

func (f *fakeScanHub) SubmitScan(_ context.Context, in aop.ScanSubmit) (aop.ScanOutcome, error) {
	f.mu.Lock()
	f.submits = append(f.submits, in)
	hook := f.onSubmit
	f.mu.Unlock()
	if hook != nil {
		return hook(in)
	}
	return aop.ScanOutcome{RequestID: in.RequestID, Accepted: true, Scan: aop.Scan{
		ID: "hub-" + in.RequestID, Target: in.Target, Mode: in.Mode, Status: aop.ScanStatusQueued,
	}}, nil
}

func (f *fakeScanHub) CancelScan(_ context.Context, requestID, scanID string) (aop.ScanOutcome, error) {
	if f.onCancel != nil {
		return f.onCancel(requestID, scanID)
	}
	return aop.ScanOutcome{RequestID: requestID, Accepted: true, Scan: aop.Scan{
		ID: scanID, Status: aop.ScanStatusCanceled,
	}}, nil
}

func (f *fakeScanHub) GetScan(_ context.Context, scanID string) (aop.Scan, error) {
	for _, s := range f.scans {
		if s.ID == scanID {
			return s, nil
		}
	}
	return aop.Scan{}, context.Canceled // unreachable in these tests
}

func (f *fakeScanHub) ListScans(_ context.Context) ([]aop.Scan, error) {
	if f.failList != nil {
		return nil, f.failList
	}
	return f.scans, nil
}

func (f *fakeScanHub) SyncArtifacts(_ context.Context, afterCursor string) ([]aop.ArtifactDelivery, string, error) {
	if f.failSync != nil {
		return nil, afterCursor, f.failSync
	}
	page, ok := f.pages[afterCursor]
	if !ok {
		// A cursor nobody advertised is an empty page, not an error.
		return nil, afterCursor, nil
	}
	return page.deliveries, page.next, nil
}

func (f *fakeScanHub) submitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.submits)
}

// scanServer is a project server whose Hub is the fake. The seam variable is
// package state, so it is restored on cleanup for the other tests.
func scanServer(t *testing.T, hub *fakeScanHub) *Server {
	t.Helper()
	s, _ := newBindingServer(t)
	previous := newScanHub
	newScanHub = func(*Server) (scanHub, error) { return hub, nil }
	t.Cleanup(func() { newScanHub = previous })
	return s
}

func mustScanJob(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var envelope struct {
		Job map[string]any `json:"job"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("response is not json: %v (%s)", err, body)
	}
	return envelope.Job
}

func decodeScanList(t *testing.T, body []byte) ([]map[string]any, map[string]any) {
	t.Helper()
	var envelope struct {
		Scans    []map[string]any `json:"scans"`
		HubError string           `json:"hub_error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("response is not json: %v (%s)", err, body)
	}
	rest := map[string]any{}
	if envelope.HubError != "" {
		rest["hub_error"] = envelope.HubError
	}
	return envelope.Scans, rest
}

// gogoDelivery builds one archived service artifact carrying the scan's
// operation ref, the way the Hub archives scan node output.
func gogoDelivery(cursor, scanID, resultID, data string) aop.ArtifactDelivery {
	return aop.ArtifactDelivery{
		Cursor: cursor, CallID: scanID, EventID: "ev-" + cursor,
		Artifact: &tool.Artifact{Tool: "gogo", Kind: "service", Target: "10.0.0.5:80",
			Data: []byte(data), MediaType: "application/json", ResultId: resultID},
	}
}

// The record precedes the wire call: when the Hub's SubmitScan arrives, the
// ledger already holds this project's submitting row with the same request id
// and target. After the answer the row carries the Hub's scan id.
func TestScanJobCreateWritesTheRowBeforeSubmitting(t *testing.T) {
	var sawRow model.ScanJob
	hub := &fakeScanHub{}
	s := scanServer(t, hub)
	hub.onSubmit = func(in aop.ScanSubmit) (aop.ScanOutcome, error) {
		for _, row := range s.Store.ListScanJobs() {
			if row.Status == model.ScanJobStatusSubmitting && row.Target == in.Target && row.RequestID == in.RequestID {
				sawRow = row
			}
		}
		return aop.ScanOutcome{RequestID: in.RequestID, Accepted: true, Scan: aop.Scan{
			ID: "hub-1", Target: in.Target, Mode: in.Mode, Status: aop.ScanStatusQueued,
		}}, nil
	}

	rec := call(t, s, http.MethodPost, "/api/scans", map[string]any{
		"target": "127.0.0.1:8000", "mode": "quick", "verify": false, "sniper": true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if sawRow.ID == "" || sawRow.Mode != "quick" || !sawRow.Sniper || sawRow.Verify == nil || *sawRow.Verify {
		t.Fatalf("the submitting row was not in the ledger at wire time: %+v", sawRow)
	}
	job := mustScanJob(t, rec.Body.Bytes())
	if job["scan_id"] != "hub-1" || job["status"] != model.ScanJobStatusQueued || job["request_id"] == "" {
		t.Fatalf("job = %v", job)
	}
	if row, _ := s.Store.GetScanJob(sawRow.ID); row.ScanID != "hub-1" || row.Status != model.ScanJobStatusQueued {
		t.Fatalf("row = %+v", row)
	}

	// target and mode are required: the ledger row names the job.
	if rec := call(t, s, http.MethodPost, "/api/scans", map[string]any{"target": "  "}); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty target = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, s, http.MethodPost, "/api/scans", map[string]any{"target": "1.2.3.4"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing mode = %d %s", rec.Code, rec.Body)
	}
}

// A Hub without scan nodes refuses in-band. The refusal is recorded with its
// reason and nothing pretends to be running — not in the answer, not in the
// list, not after a restart.
func TestScanJobCreateRecordsHubRejection(t *testing.T) {
	hub := &fakeScanHub{}
	s := scanServer(t, hub)
	hub.onSubmit = func(in aop.ScanSubmit) (aop.ScanOutcome, error) {
		outcome := aop.ScanOutcome{RequestID: in.RequestID,
			Code: "FAILED_PRECONDITION", Message: "no scan execution nodes connected; connect a cyber-scan agent with --server-url"}
		return outcome, &aop.ConnectError{RPC: "SubmitScan", Code: outcome.Code, Message: outcome.Message, Status: http.StatusOK}
	}

	rec := call(t, s, http.MethodPost, "/api/scans", map[string]any{"target": "10.0.0.9", "mode": "full"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rejected create = %d %s", rec.Code, rec.Body)
	}
	job := mustScanJob(t, rec.Body.Bytes())
	if job["status"] != model.ScanJobStatusRejected || job["scan_id"] != nil {
		t.Fatalf("job = %v", job)
	}
	rows := s.Store.ListScanJobs()
	if len(rows) != 1 || rows[0].Status != model.ScanJobStatusRejected || rows[0].ScanID != "" ||
		!strings.Contains(rows[0].Error, "no scan execution nodes connected") ||
		rows[0].RejectionCode != "FAILED_PRECONDITION" {
		t.Fatalf("rows = %+v", rows)
	}

	jobs, envelope := decodeScanList(t, call(t, s, http.MethodGet, "/api/scans", nil).Body.Bytes())
	if len(jobs) != 1 || jobs[0]["status"] != model.ScanJobStatusRejected {
		t.Fatalf("jobs = %+v", jobs)
	}
	if _, has := envelope["hub_error"]; has {
		t.Fatalf("hub_error on a healthy hub: %v", envelope)
	}
}

// The list merges the Hub's live state into this project's rows by scan id,
// and says when the Hub itself could not be reached instead of guessing.
func TestScanJobListMergesHubState(t *testing.T) {
	hub := &fakeScanHub{scans: []aop.Scan{
		{ID: "hub-1", Target: "10.0.0.9", Mode: "full", Status: aop.ScanStatusRunning, Progress: "fingerprint 2/9"},
	}}
	s := scanServer(t, hub)
	created, err := s.Store.CreateScanJob(model.ScanJob{RequestID: "scq_1", Target: "10.0.0.9", Mode: "full", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateScanJob(created.ID, func(j *model.ScanJob) { j.ScanID = "hub-1"; j.Status = model.ScanJobStatusQueued }); err != nil {
		t.Fatal(err)
	}
	// A second job the Hub no longer knows: the ledger row stands as stored.
	stale, err := s.Store.CreateScanJob(model.ScanJob{RequestID: "scq_2", Target: "10.0.0.8", Mode: "quick", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateScanJob(stale.ID, func(j *model.ScanJob) { j.ScanID = "hub-gone"; j.Status = model.ScanJobStatusQueued }); err != nil {
		t.Fatal(err)
	}

	jobs, envelope := decodeScanList(t, call(t, s, http.MethodGet, "/api/scans", nil).Body.Bytes())
	if len(jobs) != 2 {
		t.Fatalf("jobs = %+v", jobs)
	}
	byID := map[string]map[string]any{}
	for _, job := range jobs {
		byID[job["id"].(string)] = job
	}
	if got := byID[created.ID]; got["status"] != model.ScanJobStatusRunning || got["progress"] != "fingerprint 2/9" {
		t.Fatalf("merged job = %v", got)
	}
	if got := byID[stale.ID]; got["status"] != model.ScanJobStatusQueued {
		t.Fatalf("unknown-to-hub job = %v", got)
	}
	if _, has := envelope["hub_error"]; has {
		t.Fatalf("hub_error on a healthy hub: %v", envelope)
	}

	// Hub unreachable: the ledger's own state is still served, with the reason.
	hub.failList = context.DeadlineExceeded
	jobs, envelope = decodeScanList(t, call(t, s, http.MethodGet, "/api/scans", nil).Body.Bytes())
	after := map[string]map[string]any{}
	for _, job := range jobs {
		after[job["id"].(string)] = job
	}
	if len(jobs) != 2 || after[created.ID]["status"] != model.ScanJobStatusQueued || after[created.ID]["progress"] != nil {
		t.Fatalf("jobs after hub loss = %+v", jobs)
	}
	if msg, _ := envelope["hub_error"].(string); msg == "" {
		t.Fatal("an unreachable hub was not reported")
	}
}

func TestScanJobCancel(t *testing.T) {
	hub := &fakeScanHub{}
	s := scanServer(t, hub)
	queued, err := s.Store.CreateScanJob(model.ScanJob{RequestID: "scq_1", Target: "10.0.0.9", Mode: "quick", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateScanJob(queued.ID, func(j *model.ScanJob) { j.ScanID = "hub-1"; j.Status = model.ScanJobStatusQueued }); err != nil {
		t.Fatal(err)
	}
	// A job the Hub never accepted has nothing to cancel.
	pre, err := s.Store.CreateScanJob(model.ScanJob{RequestID: "scq_2", Target: "10.0.0.8", Mode: "quick", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if rec := call(t, s, http.MethodPost, "/api/scans/"+pre.ID+"/cancel", nil); rec.Code != http.StatusConflict {
		t.Fatalf("cancel without scan id = %d %s", rec.Code, rec.Body)
	}

	rec := call(t, s, http.MethodPost, "/api/scans/"+queued.ID+"/cancel", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body)
	}
	if job := mustScanJob(t, rec.Body.Bytes()); job["status"] != model.ScanJobStatusCanceled {
		t.Fatalf("job = %v", job)
	}
	if row, _ := s.Store.GetScanJob(queued.ID); row.Status != model.ScanJobStatusCanceled {
		t.Fatalf("row after cancel = %+v", row)
	}

	// The Hub refusing the cancel is an answer: the row keeps its state and
	// the reason goes back to the operator.
	hub.onCancel = func(_, scanID string) (aop.ScanOutcome, error) {
		outcome := aop.ScanOutcome{Code: "FAILED_PRECONDITION", Message: "scan " + scanID + " is completed"}
		return outcome, &aop.ConnectError{RPC: "CancelScan", Code: outcome.Code, Message: outcome.Message, Status: http.StatusOK}
	}
	if rec := call(t, s, http.MethodPost, "/api/scans/"+queued.ID+"/cancel", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "is completed") {
		t.Fatalf("rejected cancel = %d %s", rec.Code, rec.Body)
	}
	if row, _ := s.Store.GetScanJob(queued.ID); row.Status != model.ScanJobStatusCanceled {
		t.Fatalf("row = %+v", row)
	}

	if rec := call(t, s, http.MethodPost, "/api/scans/sc_missing/cancel", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing cancel = %d", rec.Code)
	}
}

// The pull pages the Hub archive from the row's cursor, keeps only this
// scan's deliveries (a sibling scan's events advance the cursor but are not
// recorded), appends the raw records to the case directory and merges Loot
// markers onto their artifact rows.
func TestScanJobArtifactsPullAndImport(t *testing.T) {
	hub := &fakeScanHub{pages: map[string]fakeArtifactPage{
		// From the start: our scan's artifact, then another scan's event, then
		// the Loot marker for our artifact.
		"": {deliveries: []aop.ArtifactDelivery{
			gogoDelivery("c1", "hub-1", "res-1", `{"ip":"10.0.0.5","port":"80","protocol":"http","title":"edge"}`),
			{Cursor: "c2", CallID: "hub-other", EventID: "ev-2",
				Artifact: &tool.Artifact{Tool: "spray", Kind: "web", Target: "http://10.9.9.9/", Data: []byte(`{"url":"http://10.9.9.9/"}`), MediaType: "application/json", ResultId: "res-other"}},
			{Cursor: "c3", CallID: "hub-1", EventID: "ev-3",
				Loot: &tool.Loot{ResultId: "res-1", Tool: "gogo", Kind: "service", Target: "10.0.0.5:80", Priority: "low", Description: "web service", VerificationStatus: "confirmed"}},
		}, next: "c3"},
	}}
	s := scanServer(t, hub)
	created, err := s.Store.CreateScanJob(model.ScanJob{RequestID: "scq_1", Target: "10.0.0.5", Mode: "quick", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateScanJob(created.ID, func(j *model.ScanJob) { j.ScanID = "hub-1"; j.Status = model.ScanJobStatusCompleted }); err != nil {
		t.Fatal(err)
	}

	// Nothing to show before the first pull.
	if rec := call(t, s, http.MethodGet, "/api/scans/"+created.ID+"/artifacts", nil); rec.Code != http.StatusOK {
		t.Fatalf("pre-pull view = %d %s", rec.Code, rec.Body)
	}

	_, artifacts := mustPull(t, s, created.ID)
	if len(artifacts) != 1 {
		t.Fatalf("artifacts = %+v", artifacts)
	}
	got := artifacts[0]
	if got["tool"] != "gogo" || got["target"] != "10.0.0.5:80" || got["result_id"] != "res-1" {
		t.Fatalf("artifact = %v", got)
	}
	if loot, _ := got["loot"].(map[string]any); loot == nil || loot["verification_status"] != "confirmed" {
		t.Fatalf("loot merge = %v", got["loot"])
	}
	// The cursor advanced past the sibling scan's event, and the row recorded it.
	if row, _ := s.Store.GetScanJob(created.ID); row.ArtifactCursor != "c3" {
		t.Fatalf("cursor = %q", row.ArtifactCursor)
	}
	// The raw slice on disk holds only this scan's deliveries.
	raw, err := os.ReadFile(filepath.Join(s.CaseRoot, ".scans", created.ID+".jsonl"))
	if err != nil || strings.Count(string(raw), "\n") != 2 {
		t.Fatalf("case-dir slice = %s (%v)", raw, err)
	}
	if strings.Contains(string(raw), "10.9.9.9") {
		t.Fatal("another scan's artifact leaked into this job's slice")
	}

	// A second pull resumes from the stored cursor: the Hub answers with an
	// empty page, and the view is served from the case-dir slice.
	_, again := mustPull(t, s, created.ID)
	if len(again) != 1 {
		t.Fatalf("second pull = %+v", again)
	}

	// The gogo records are the format the asset import already reads: one
	// JSONL line per record, turned into evidence plus service/host facts.
	rec := call(t, s, http.MethodPost, "/api/scans/"+created.ID+"/import", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	var result struct {
		Records int    `json:"records"`
		Hosts   int    `json:"hosts"`
		Facts   int    `json:"facts"`
		Intent  string `json:"intent_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Records != 1 || result.Hosts != 1 || result.Facts != 2 || result.Intent == "" {
		t.Fatalf("import result = %+v", result)
	}
	for _, fact := range s.Store.ListFacts("", 0) {
		if fact.Kind == "service" && fact.Title == "10.0.0.5:80" {
			return
		}
	}
	t.Fatal("the imported record did not become a service fact")
}

// Without a Hub scan id there is nothing to pull, and import without a pull is
// refused instead of importing an empty file.
func TestScanJobArtifactsGuards(t *testing.T) {
	hub := &fakeScanHub{}
	s := scanServer(t, hub)
	created, err := s.Store.CreateScanJob(model.ScanJob{RequestID: "scq_1", Target: "10.0.0.5", Mode: "quick", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if rec := call(t, s, http.MethodPost, "/api/scans/"+created.ID+"/artifacts", nil); rec.Code != http.StatusConflict {
		t.Fatalf("pull without scan id = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, s, http.MethodPost, "/api/scans/"+created.ID+"/import", nil); rec.Code != http.StatusConflict {
		t.Fatalf("import without pull = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, s, http.MethodGet, "/api/scans/sc_missing/artifacts", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing artifacts = %d", rec.Code)
	}
}

func mustPull(t *testing.T, s *Server, id string) (job map[string]any, artifacts []map[string]any) {
	t.Helper()
	rec := call(t, s, http.MethodPost, "/api/scans/"+id+"/artifacts", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pull = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Job       map[string]any   `json:"job"`
		Artifacts []map[string]any `json:"artifacts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Job, out.Artifacts
}
