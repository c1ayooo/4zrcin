package aop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The scan RPCs are Connect unary calls on the Hub, same transport as the
// session/config calls in connect.go. The tests assert the request document
// (proto field names are strict on the host) and the decoded outcome, including
// the Hub's in-band rejection: SubmitScan answers 200 with a rejected oneof when
// no scan node is connected, and that text is the operator's only explanation.

func TestScanSubmitSendsRequestAndDecodesAccepted(t *testing.T) {
	var request map[string]any
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "SubmitScan", in: &request, status: 200,
		body: `{"requestId":"req-1","accepted":{"id":"scan-1","target":"127.0.0.1:8000","mode":"quick","options":{"verify":false,"sniper":true},"status":"SCAN_STATUS_QUEUED","progress":"","createdAt":"2026-12-06T02:00:00Z","updatedAt":"2026-12-06T02:00:00Z"}}`,
	}})
	verify := false
	out, err := client.SubmitScan(context.Background(), ScanSubmit{
		RequestID: "req-1", Target: "127.0.0.1:8000", Mode: "quick", Options: ScanOptions{Verify: &verify, Sniper: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if request["requestId"] != "req-1" || request["target"] != "127.0.0.1:8000" || request["mode"] != "quick" {
		t.Fatalf("request = %v", request)
	}
	options, _ := request["options"].(map[string]any)
	if options["verify"] != false || options["sniper"] != true {
		t.Fatalf("options = %v", options)
	}
	if !out.Accepted || out.Scan.ID != "scan-1" || out.Scan.Target != "127.0.0.1:8000" {
		t.Fatalf("outcome = %+v", out)
	}
	if out.Scan.Status != "queued" {
		t.Fatalf("status = %q", out.Scan.Status)
	}
	if !out.Scan.Options.VerifySet || *out.Scan.Options.Verify || !out.Scan.Options.Sniper {
		t.Fatalf("options = %+v", out.Scan.Options)
	}
	if want := time.Date(2026, 12, 6, 2, 0, 0, 0, time.UTC); !out.Scan.CreatedAt.Equal(want) {
		t.Fatalf("createdAt = %s", out.Scan.CreatedAt)
	}
}

func TestScanSubmitKeepsHubRejectionText(t *testing.T) {
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "SubmitScan", status: 200,
		body: `{"requestId":"req-2","rejected":{"code":"FAILED_PRECONDITION","message":"no scan execution nodes connected; connect a cyber-scan agent with --server-url"}}`,
	}})
	out, err := client.SubmitScan(context.Background(), ScanSubmit{RequestID: "req-2", Target: "127.0.0.1", Mode: "quick"})
	if err == nil || out.Accepted {
		t.Fatalf("a rejected submit answered success: %+v %v", out, err)
	}
	if out.Code != "FAILED_PRECONDITION" {
		t.Fatalf("code = %q", out.Code)
	}
	if !strings.Contains(out.Message, "no scan execution nodes connected") {
		t.Fatalf("rejection text lost: %q", out.Message)
	}
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Code != "FAILED_PRECONDITION" || ce.Status != http.StatusOK {
		t.Fatalf("error = %v", err)
	}
}

func TestScanSubmitOmittedVerifyIsNotAValue(t *testing.T) {
	var request map[string]any
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "SubmitScan", in: &request, status: 200,
		body: `{"requestId":"req-3","accepted":{"id":"scan-3","target":"http://127.0.0.1:3000","mode":"full","status":"SCAN_STATUS_QUEUED"}}`,
	}})
	out, err := client.SubmitScan(context.Background(), ScanSubmit{RequestID: "req-3", Target: "http://127.0.0.1:3000", Mode: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := request["options"]; has {
		t.Fatalf("empty options were sent as a value: %v", request["options"])
	}
	if out.Scan.Options.VerifySet {
		t.Fatal("an absent verify decoded as set")
	}
}

func TestScanGetAndListDecodeHubState(t *testing.T) {
	var getRequest map[string]any
	var listRequest map[string]any
	_, client := fakeConnectServer(t, []*connectRPC{
		{method: "GetScan", in: &getRequest, status: 200,
			body: `{"scan":{"id":"scan-1","target":"127.0.0.1","mode":"quick","status":"SCAN_STATUS_RUNNING","progress":"fingerprint 3/10","updatedAt":"2026-12-06T03:00:00Z"}}`},
		{method: "ListScans", in: &listRequest, status: 200,
			body: `{"scans":[{"id":"scan-1","status":"SCAN_STATUS_FAILED","error":"scan timed out"},{"id":"scan-2","status":"SCAN_STATUS_CANCELED"}]}`},
	})
	scan, err := client.GetScan(context.Background(), "scan-1")
	if err != nil {
		t.Fatal(err)
	}
	if getRequest["scanId"] != "scan-1" {
		t.Fatalf("get request = %v", getRequest)
	}
	if scan.Status != "running" || scan.Progress != "fingerprint 3/10" {
		t.Fatalf("scan = %+v", scan)
	}
	scans, err := client.ListScans(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(scans) != 2 || scans[0].Status != "failed" || scans[0].Error != "scan timed out" || scans[1].Status != "canceled" {
		t.Fatalf("scans = %+v", scans)
	}
}

func TestScanGetUnknownIDIsHostRejection(t *testing.T) {
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "GetScan", status: http.StatusNotFound,
		body: `{"code":"not_found","message":"scan not found"}`,
	}})
	_, err := client.GetScan(context.Background(), "gone")
	if !IsConnectNotFound(err) {
		t.Fatalf("want NOT_FOUND, got %v", err)
	}
}

func TestScanCancelAcceptedAndRejected(t *testing.T) {
	var request map[string]any
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "CancelScan", in: &request, status: 200,
		body: `{"requestId":"creq-1","accepted":{"id":"scan-1","status":"SCAN_STATUS_CANCELED"}}`,
	}})
	out, err := client.CancelScan(context.Background(), "creq-1", "scan-1")
	if err != nil {
		t.Fatal(err)
	}
	if request["requestId"] != "creq-1" || request["scanId"] != "scan-1" {
		t.Fatalf("request = %v", request)
	}
	if !out.Accepted || out.Scan.Status != "canceled" {
		t.Fatalf("outcome = %+v", out)
	}

	_, rejected := fakeConnectServer(t, []*connectRPC{{
		method: "CancelScan", status: 200,
		body: `{"requestId":"creq-2","rejected":{"code":"FAILED_PRECONDITION","message":"scan scan-2 is completed"}}`,
	}})
	out, err = rejected.CancelScan(context.Background(), "creq-2", "scan-2")
	if err == nil || out.Accepted || !strings.Contains(out.Message, "is completed") {
		t.Fatalf("rejection = %+v %v", out, err)
	}
}

// The archive page is decoded with the generated cyber.artifact response: each
// delivery keeps its archive cursor, its operation call id (the Hub's scan id
// for operator scans) and an Artifact or Loot payload. Anything else means the
// binary pair drifted and is an error, not a silently skipped row.
func TestScanSyncArtifactsDecodesPage(t *testing.T) {
	var request map[string]any
	data := base64.StdEncoding.EncodeToString([]byte(`{"ip":"10.0.0.5","port":"80"}`))
	body := fmt.Sprintf(`{"artifacts":[`+
		`{"cursor":"c8","event":{"id":"ev-1","emittedAt":"2026-12-06T03:00:00Z","extension":{"@type":"type.googleapis.com/aop.tool.Artifact","tool":"gogo","kind":"service","target":"10.0.0.5:80","data":%q,"mediaType":"application/json","resultId":"res-1"},"extensions":[{"@type":"type.googleapis.com/aop.operation.Ref","callId":"scan-1"}]}},`+
		`{"cursor":"c9","event":{"id":"ev-2","extension":{"@type":"type.googleapis.com/aop.tool.Loot","resultId":"res-1","tool":"neutron","kind":"vuln","priority":"high","verificationStatus":"confirmed","description":"RCE"},"extensions":[{"@type":"type.googleapis.com/aop.operation.Ref","callId":"scan-1"}]}}]}`, data)
	_, client := fakeConnectServer(t, []*connectRPC{{method: "SyncArtifacts", in: &request, status: 200, body: body}})
	page, next, err := client.SyncArtifacts(context.Background(), "c7")
	if err != nil {
		t.Fatal(err)
	}
	if request["afterCursor"] != "c7" {
		t.Fatalf("request = %v", request)
	}
	if next != "c9" {
		t.Fatalf("next cursor = %q", next)
	}
	if len(page) != 2 {
		t.Fatalf("page = %+v", page)
	}
	first := page[0]
	if first.Cursor != "c8" || first.CallID != "scan-1" || first.EventID != "ev-1" || first.Artifact == nil {
		t.Fatalf("first delivery = %+v", first)
	}
	if first.Artifact.Tool != "gogo" || first.Artifact.Kind != "service" || string(first.Artifact.Data) != `{"ip":"10.0.0.5","port":"80"}` {
		t.Fatalf("artifact = %+v", first.Artifact)
	}
	second := page[1]
	if second.Loot == nil || second.Artifact != nil || second.Loot.VerificationStatus != "confirmed" || second.Loot.ResultId != "res-1" {
		t.Fatalf("second delivery = %+v", second)
	}
}

func TestScanSyncArtifactsRefusesUndecodableRow(t *testing.T) {
	_, client := fakeConnectServer(t, []*connectRPC{{
		method: "SyncArtifacts", status: 200,
		body: `{"artifacts":[{"cursor":"c10","event":{"id":"ev-3"}}]}`,
	}})
	if _, _, err := client.SyncArtifacts(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "ev-3") {
		t.Fatalf("an undecodable row was accepted: %v", err)
	}
}
