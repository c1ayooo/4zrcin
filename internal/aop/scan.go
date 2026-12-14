package aop

// The scan RPCs are Connect unary calls on the Hub (cyber.rpc.scan.ScanService,
// cyber.rpc.artifact.ArtifactService), same transport as connect.go: the
// control plane submits operator scans, reads their state and pulls the
// archived native artifacts back, without opening a second AOP stream. Types
// are the engine's generated messages (cyber.scan, cyber.artifact), so a field
// change on the harness fails here at compile time, not on the wire.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	operationpb "github.com/c1ayooo/4zrcin/internal/aop/operation"
	toolpb "github.com/c1ayooo/4zrcin/internal/aop/tool"
	types "github.com/c1ayooo/4zrcin/internal/aop/types"
	scanpb "github.com/c1ayooo/4zrcin/internal/aop/webscan"
)

// Service names from cyber-harness proto/rpc (scan.proto, artifact.proto); kept
// literal like connect.go so a moved service fails with a 404 instead of
// silently decoding something else.
const (
	connectScanService     = "cyber.rpc.scan.ScanService"
	connectArtifactService = "cyber.rpc.artifact.ArtifactService"
)

// ScanOptions is cyber.scan.ScanOptions. Verify is a three-state choice: nil
// means "not specified" and the executing node resolves the default (model
// present: on, otherwise off) — inventing a boolean here would lie about who
// decided.
type ScanOptions struct {
	Verify    *bool
	VerifySet bool
	Sniper    bool
}

// scanOptionsFromPB copies the generated options, keeping "not specified"
// distinguishable from "off".
func scanOptionsFromPB(options *scanpb.ScanOptions) ScanOptions {
	out := ScanOptions{}
	if options != nil && options.Verify != nil {
		v := options.GetVerify()
		out.Verify, out.VerifySet = &v, true
		out.Sniper = options.GetSniper()
	}
	return out
}

// toPBOptions encodes the choice for the wire; nil options stay nil so the
// request does not carry a decided value the operator never made.
func (o ScanOptions) toPBOptions() *scanpb.ScanOptions {
	if o.Verify == nil && !o.Sniper {
		return nil
	}
	out := &scanpb.ScanOptions{Sniper: o.Sniper}
	if o.Verify != nil {
		out.Verify = o.Verify
	}
	return out
}

// ScanSubmit is one job for SubmitScan. RequestID is the idempotency key: the
// caller generates it and retries with the same value replay the receipt.
type ScanSubmit struct {
	RequestID string
	Target    string
	Mode      string
	Options   ScanOptions
}

// Scan statuses as the Hub's enum decodes. UNSPECIFIED stays "unspecified"
// rather than collapsing into queued: a status nobody set is not a decision.
const (
	ScanStatusUnspecified = "unspecified"
	ScanStatusQueued      = "queued"
	ScanStatusRunning     = "running"
	ScanStatusCompleted   = "completed"
	ScanStatusFailed      = "failed"
	ScanStatusCanceled    = "canceled"
)

func scanStatusFromPB(status scanpb.ScanStatus) string {
	switch status {
	case scanpb.ScanStatus_SCAN_STATUS_QUEUED:
		return ScanStatusQueued
	case scanpb.ScanStatus_SCAN_STATUS_RUNNING:
		return ScanStatusRunning
	case scanpb.ScanStatus_SCAN_STATUS_COMPLETED:
		return ScanStatusCompleted
	case scanpb.ScanStatus_SCAN_STATUS_FAILED:
		return ScanStatusFailed
	case scanpb.ScanStatus_SCAN_STATUS_CANCELED:
		return ScanStatusCanceled
	default:
		return ScanStatusUnspecified
	}
}

// Scan is the Hub's view of one scan job (decoded cyber.scan.Scan).
type Scan struct {
	ID        string
	Target    string
	Mode      string
	Options   ScanOptions
	Status    string
	Progress  string
	Error     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func scanFromPB(scan *scanpb.Scan) Scan {
	out := Scan{
		ID: scan.GetId(), Target: scan.GetTarget(), Mode: scan.GetMode(),
		Options:  scanOptionsFromPB(scan.GetOptions()),
		Status:   scanStatusFromPB(scan.GetStatus()),
		Progress: scan.GetProgress(), Error: scan.GetError(),
	}
	if scan.GetCreatedAt() != nil {
		out.CreatedAt = scan.GetCreatedAt().AsTime()
	}
	if scan.GetUpdatedAt() != nil {
		out.UpdatedAt = scan.GetUpdatedAt().AsTime()
	}
	return out
}

// ScanOutcome is Submit/Cancel's answer: either the Hub accepted (with the scan
// in its own words) or rejected with a code and message that are shown to the
// operator verbatim. The rejection is also returned as a ConnectError so
// IsConnectCode works on it the way it does on transport rejections.
type ScanOutcome struct {
	RequestID string
	Accepted  bool
	Scan      Scan
	Code      string
	Message   string
}

func scanOutcome(clientMethod string, response *scanpb.SubmitScanResponse) (ScanOutcome, error) {
	out := ScanOutcome{RequestID: response.GetRequestId()}
	if rejected := response.GetRejected(); rejected != nil {
		out.Code, out.Message = rejected.GetCode(), rejected.GetMessage()
		return out, &ConnectError{RPC: clientMethod, Code: out.Code, Message: out.Message, Status: http.StatusOK}
	}
	accepted := response.GetAccepted()
	if accepted == nil {
		return out, errors.New("aop: 回复既没有 accepted 也没有 rejected")
	}
	out.Accepted = true
	out.Scan = scanFromPB(accepted)
	return out, nil
}

// SubmitScan hands one scan job to the Hub. The Hub picks the scan node; a
// rejection (no scan node connected, bad target or mode) comes back in the
// outcome's Code/Message with the Hub's text verbatim.
func (c *Client) SubmitScan(ctx context.Context, in ScanSubmit) (ScanOutcome, error) {
	request := &scanpb.SubmitScanRequest{
		RequestId: in.RequestID, Target: in.Target, Mode: in.Mode, Options: in.Options.toPBOptions(),
	}
	var response scanpb.SubmitScanResponse
	if err := c.ConnectJSON(ctx, connectScanService, "SubmitScan", request, &response); err != nil {
		return ScanOutcome{RequestID: in.RequestID}, err
	}
	return scanOutcome("SubmitScan", &response)
}

// CancelScan asks the Hub to stop one scan. CancelScanRequest takes both ids:
// the request id (this call's own idempotency key) and the Hub's scan id.
func (c *Client) CancelScan(ctx context.Context, requestID, scanID string) (ScanOutcome, error) {
	request := &scanpb.CancelScanRequest{RequestId: requestID, ScanId: scanID}
	var response scanpb.CancelScanResponse
	if err := c.ConnectJSON(ctx, connectScanService, "CancelScan", request, &response); err != nil {
		return ScanOutcome{RequestID: requestID}, err
	}
	out := ScanOutcome{RequestID: response.GetRequestId()}
	if rejected := response.GetRejected(); rejected != nil {
		out.Code, out.Message = rejected.GetCode(), rejected.GetMessage()
		return out, &ConnectError{RPC: "CancelScan", Code: out.Code, Message: out.Message, Status: http.StatusOK}
	}
	accepted := response.GetAccepted()
	if accepted == nil {
		return out, errors.New("aop: 回复既没有 accepted 也没有 rejected")
	}
	out.Accepted = true
	out.Scan = scanFromPB(accepted)
	return out, nil
}

// GetScan reads one scan's current state. An unknown id is the Hub's
// NOT_FOUND, surfaced as a ConnectError like any other rejection.
func (c *Client) GetScan(ctx context.Context, scanID string) (Scan, error) {
	var response scanpb.GetScanResponse
	if err := c.ConnectJSON(ctx, connectScanService, "GetScan", &scanpb.GetScanRequest{ScanId: scanID}, &response); err != nil {
		return Scan{}, err
	}
	return scanFromPB(response.GetScan()), nil
}

// ListScans reads every scan the Hub knows (its own cap is 100 rows).
func (c *Client) ListScans(ctx context.Context) ([]Scan, error) {
	var response scanpb.ListScansResponse
	if err := c.ConnectJSON(ctx, connectScanService, "ListScans", &scanpb.ListScansRequest{}, &response); err != nil {
		return nil, err
	}
	scans := response.GetScans()
	out := make([]Scan, 0, len(scans))
	for _, scan := range scans {
		out = append(out, scanFromPB(scan))
	}
	return out, nil
}

// ArtifactDelivery is one archived artifact event the Hub handed back: its
// archive cursor, the operation it belongs to (CallID — for operator scans
// this is the Hub's scan id) and the decoded payload. Exactly one of Artifact
// or Loot is set.
type ArtifactDelivery struct {
	Cursor    string
	CallID    string
	EventID   string
	EmittedAt time.Time
	Artifact  *toolpb.Artifact
	Loot      *toolpb.Loot
}

// SyncArtifacts pages the Hub's artifact archive after a cursor and returns
// the page in archive order; the caller resumes from the last delivered
// cursor. The request's upload field stays empty: 4zrcin reads the archive,
// it does not append browser artifacts to it.
func (c *Client) SyncArtifacts(ctx context.Context, afterCursor string) ([]ArtifactDelivery, string, error) {
	request := &types.SyncArtifactsRequest{AfterCursor: strings.TrimSpace(afterCursor)}
	var response types.SyncArtifactsResponse
	if err := c.ConnectJSON(ctx, connectArtifactService, "SyncArtifacts", request, &response); err != nil {
		return nil, afterCursor, err
	}
	deliveries := response.GetArtifacts()
	out := make([]ArtifactDelivery, 0, len(deliveries))
	next := afterCursor
	for _, delivery := range deliveries {
		event := delivery.GetEvent()
		item := ArtifactDelivery{Cursor: delivery.GetCursor(), EventID: event.GetId()}
		if event.GetEmittedAt() != nil {
			item.EmittedAt = event.GetEmittedAt().AsTime()
		}
		switch {
		case event.GetExtension().MessageIs(new(toolpb.Artifact)):
			artifact := new(toolpb.Artifact)
			if err := event.GetExtension().UnmarshalTo(artifact); err != nil {
				return nil, next, errors.New("aop: SyncArtifacts 产物事件无法解码：" + err.Error())
			}
			item.Artifact = artifact
		case event.GetExtension().MessageIs(new(toolpb.Loot)):
			loot := new(toolpb.Loot)
			if err := event.GetExtension().UnmarshalTo(loot); err != nil {
				return nil, next, errors.New("aop: SyncArtifacts 战利品事件无法解码：" + err.Error())
			}
			item.Loot = loot
		default:
			return nil, next, errors.New("aop: SyncArtifacts 返回了既不是产物也不是战利品的事件 " + item.EventID)
		}
		// The owning call rides as a typed extension (aop.operation.Ref) beside
		// others; the first one matching the type is the owner.
		ref := new(operationpb.Ref)
		for _, extension := range event.Extensions {
			if extension != nil && extension.MessageIs(ref) {
				if err := extension.UnmarshalTo(ref); err != nil {
					return nil, next, errors.New("aop: SyncArtifacts 归属事件无法解码：" + err.Error())
				}
				item.CallID = ref.GetCallId()
				break
			}
		}
		out = append(out, item)
		next = item.Cursor
	}
	return out, next, nil
}
