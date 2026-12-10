package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/chainreactors/cyber/aop/traffic"
)

func TestHTTPObservationPersistsAndReadsThroughProjectAPIWithoutCreatingFacts(t *testing.T) {
	s, _ := newBindingServer(t)
	run, _ := s.Store.AddRun(model.Run{Purpose: "commander"})
	openTestJournal(t, s, run.ID)
	defer s.closeJournal(run.ID)
	flow := &traffic.Flow{Id: "1", Complete: true, Request: &traffic.HttpRequest{Method: "GET", Url: "https://example.test/path", Body: []byte{0, 255}}, Response: &traffic.HttpResponse{StatusCode: 200, Body: []byte("<script>untrusted</script>")}}
	if err := s.appendRunEvent(run.ID, executor.Event{Kind: "http", SessionID: "s1", NativeEventID: "e1", NativeFlow: flow}); err != nil {
		t.Fatal(err)
	}
	if len(s.Store.Snapshot().Facts) != 0 {
		t.Fatal("HTTP exchange promoted into fact")
	}
	rows := call(t, s, http.MethodGet, "/api/traffic/flows?q=example.test", nil)
	if rows.Code != 200 {
		t.Fatal(rows.Body.String())
	}
	var list struct {
		Flows []struct {
			Ref string `json:"ref"`
		} `json:"flows"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rows.Body.Bytes(), &list); err != nil || list.Total != 1 {
		t.Fatalf("list: %s %v", rows.Body.String(), err)
	}
	detail := call(t, s, http.MethodGet, "/api/traffic/flow?ref="+url.QueryEscape(list.Flows[0].Ref), nil)
	if detail.Code != 200 {
		t.Fatal(detail.Body.String())
	}
	var body struct {
		Flow struct {
			Request struct {
				Body []byte `json:"body"`
			} `json:"request"`
		} `json:"flow"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &body); err != nil || len(body.Flow.Request.Body) != 2 || body.Flow.Request.Body[1] != 255 {
		t.Fatal("binary bytes lost", err)
	}
	request := httptest.NewRequest("GET", "/api/traffic/flow?ref="+url.QueryEscape(list.Flows[0].Ref)+"&download=1", nil)
	rec := httptest.NewRecorder()
	s.httpFlow(rec, request)
	if rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("download can execute under console origin")
	}
	lines := readJournalFileLines(t, s.DataDir, run.ID)
	if len(lines) != 1 || lines[0]["flow_ref"] != list.Flows[0].Ref {
		t.Fatal("journal reference missing")
	}
	other, _ := newBindingServer(t)
	missing := call(t, other, http.MethodGet, "/api/traffic/flow?ref="+url.QueryEscape(list.Flows[0].Ref), nil)
	if missing.Code != 404 {
		t.Fatal("flow crossed project boundary")
	}
}

func TestHTTPFlowsHideTheInstancesOwnAPICalls(t *testing.T) {
	// Failure mode: the session's curl calls to $ZRCIN_API were stored as
	// target observations, so the traffic page filled with
	// 127.0.0.1:8090/agent/... rows carrying the run's bearer token. New
	// rounds are exempted before capture; rows an older instance already
	// stored stay on disk but must not show up as target traffic.
	s, _ := newBindingServer(t)
	s.APIBase = "http://127.0.0.1:8090"
	run, _ := s.Store.AddRun(model.Run{Purpose: "commander"})
	openTestJournal(t, s, run.ID)
	defer s.closeJournal(run.ID)
	for _, flow := range []*traffic.Flow{
		{Id: "self", Complete: true, Request: &traffic.HttpRequest{Method: "GET", Url: "http://127.0.0.1:8090/agent/p-1/api/facts?intent=in_1"}, Response: &traffic.HttpResponse{StatusCode: 200}},
		{Id: "target", Complete: true, Request: &traffic.HttpRequest{Method: "GET", Url: "https://example.test/path"}, Response: &traffic.HttpResponse{StatusCode: 200}},
	} {
		if err := s.appendRunEvent(run.ID, executor.Event{Kind: "http", SessionID: "s1", NativeEventID: flow.Id, NativeFlow: flow}); err != nil {
			t.Fatal(err)
		}
	}
	rows := call(t, s, http.MethodGet, "/api/traffic/flows", nil)
	if rows.Code != 200 {
		t.Fatal(rows.Body.String())
	}
	var list struct {
		Flows []struct {
			Ref string `json:"ref"`
			URL string `json:"url"`
		} `json:"flows"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rows.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || len(list.Flows) != 1 || list.Flows[0].URL != "https://example.test/path" {
		t.Fatalf("list = %+v; the instance's own API call must not count as target traffic", list)
	}
	selfRef := run.ID + "/self"
	detail := call(t, s, http.MethodGet, "/api/traffic/flow?ref="+url.QueryEscape(selfRef), nil)
	if detail.Code != 404 {
		t.Fatalf("self-call detail status = %d, want 404", detail.Code)
	}
}
