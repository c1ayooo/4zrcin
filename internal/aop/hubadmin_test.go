package aop

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The Hub-admin reads (ListSessions / DeleteSession / GetStatus) ride the same
// Connect JSON transport as the session reads. The fake server lives in
// connect_test.go; these tests pin the request documents and the decoded
// projections, because a harness field rename must fail here instead of
// silently reading zeros.

func TestHubListSessionsSendsPageAndDecodesRecords(t *testing.T) {
	var request map[string]any
	body := `{"sessions":[
		{"session":{"id":"sess-1","state":"open","nodeId":"local","title":"侦察"},"agentName":"cyber-scan","createdAt":"2026-12-05T02:00:00Z","updatedAt":"2026-12-05T03:00:00Z"},
		{"session":{"id":"sess-2","state":"closed","nodeId":"lab","title":"利用"},"archived":true}
	],"nextCursor":"sess-2"}`
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "ListSessions", in: &request, status: 200, body: body,
	}})
	page, err := client.HubSessions(context.Background(), HubSessionsQuery{AfterCursor: "sess-0", Limit: 50, IncludeClosed: true, Search: "侦察"})
	if err != nil {
		t.Fatal(err)
	}
	if request["afterCursor"] != "sess-0" || request["limit"] != float64(50) || request["includeClosed"] != true || request["search"] != "侦察" {
		t.Fatalf("request = %v", request)
	}
	if page.NextCursor != "sess-2" || len(page.Sessions) != 2 {
		t.Fatalf("page = %+v", page)
	}
	first := page.Sessions[0]
	if first.ID != "sess-1" || first.State != "open" || first.NodeID != "local" || first.Title != "侦察" || first.AgentName != "cyber-scan" || first.Archived {
		t.Fatalf("session = %+v", first)
	}
	if want := time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC); !first.CreatedAt.Equal(want) {
		t.Fatalf("createdAt = %s, want %s", first.CreatedAt, want)
	}
	if second := page.Sessions[1]; second.State != "closed" || !second.Archived || !second.CreatedAt.IsZero() {
		t.Fatalf("closed session = %+v", second)
	}
}

// A cursor that does not advance would page forever; Events already refuses
// that, and the session list holds the same line.
func TestHubListSessionsRefusesStuckCursor(t *testing.T) {
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "ListSessions", status: 200,
		body: `{"sessions":[],"nextCursor":"c0"}`,
	}})
	if _, err := client.HubSessions(context.Background(), HubSessionsQuery{AfterCursor: "c0"}); err == nil || !strings.Contains(err.Error(), "游标未推进") {
		t.Fatalf("stuck cursor = %v", err)
	}
}

func TestHubDeleteSessionAcceptsAndRejects(t *testing.T) {
	var request map[string]any
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "DeleteSession", in: &request, status: 200,
		body: `{"requestId":"req-1","accepted":{"id":"sess-1","state":"deleted","nodeId":"local"}}`,
	}})
	out, err := client.HubDeleteSession(context.Background(), "req-1", "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if request["requestId"] != "req-1" || request["sessionId"] != "sess-1" {
		t.Fatalf("request = %v", request)
	}
	if !out.Accepted || out.SessionID != "sess-1" {
		t.Fatalf("outcome = %+v", out)
	}

	_, rejected := fakeConnectServer(t, []*connectRPC{{
		method: "DeleteSession", status: 200,
		body: `{"requestId":"req-2","rejected":{"code":"NOT_FOUND","message":"session not found"}}`,
	}})
	out, err = rejected.HubDeleteSession(context.Background(), "req-2", "gone")
	if err == nil || !IsConnectNotFound(err) {
		t.Fatalf("want NOT_FOUND rejection, got %v", err)
	}
	if out.Accepted || out.Code != "NOT_FOUND" || !strings.Contains(err.Error(), "session not found") {
		t.Fatalf("outcome = %+v err = %v", out, err)
	}
}

func TestHubStatusDecodesSystemStatus(t *testing.T) {
	var request map[string]any
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "GetStatus", in: &request, status: 200,
		body: `{"status":{"version":"v0.9.4","llmAvailable":true,"llmProvider":"openai","llmModel":"gpt-x","llmApiKeyConfigured":true,"configPath":"/home/o/.cyber/cyber.yaml","configLoaded":true,"agents":2,"serverUrl":"http://127.0.0.1:18766"}}`,
	}})
	status, err := client.HubStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(request) != 0 {
		t.Fatalf("GetStatus takes no fields: %v", request)
	}
	want := HubStatus{
		Version: "v0.9.4", LLMAvailable: true, LLMProvider: "openai", LLMModel: "gpt-x",
		LLMAPIKeyConfigured: true, ConfigPath: "/home/o/.cyber/cyber.yaml", ConfigLoaded: true,
		Agents: 2, ServerURL: "http://127.0.0.1:18766",
	}
	if status != want {
		t.Fatalf("status = %+v, want %+v", status, want)
	}

	_, empty := fakeConnectServer(t, []*connectRPC{{
		method: "GetStatus", status: 200, body: `{}`,
	}})
	if status, err := empty.HubStatus(context.Background()); err == nil || status != (HubStatus{}) {
		t.Fatalf("missing status = %+v (%v), want a refusal", status, err)
	}
}

func TestHubStatusReturnsHostRejection(t *testing.T) {
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "GetStatus", status: http.StatusUnauthorized,
		body: `{"code":"unauthenticated","message":"invalid or missing access key"}`,
	}})
	_, err := client.HubStatus(context.Background())
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Code != "unauthenticated" {
		t.Fatalf("want ConnectError unauthenticated, got %v", err)
	}
}
