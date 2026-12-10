package aop

// The management RPCs are Connect unary calls. Over HTTP/1.1 the harness serves
// them as Connect JSON (the browser console and `agent/connectrpc` examples use
// the same transport), so the control plane can read canonical session history,
// list a session's native commands, reset a session and push a config without
// linking the whole harness module or opening a second AOP stream.
//
// This file is deliberately separate from client.go: the WebSocket client above
// is the execution path (turns, events, PTY), while these calls are reads and
// one bounded config write. Requests and responses are the engine's generated
// RPC messages (github.com/chainreactors/cyber/core/types) encoded with protojson —
// the codec Connect JSON uses — so a harness field change fails at compile time
// instead of a hand-copied field name. ListEvents decodes the generated response and
// re-marshals each event, because callers relay that proto JSON onwards (history
// JSONL for /resume, the observation projection, the console); the message shape
// is generated, the payload stays the harness's own JSON. A rejection is a
// Connect error response, not a broken document, and is surfaced with the host's
// own code and message.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/chainreactors/cyber/aop"
	types "github.com/chainreactors/cyber/core/types"
)

// Connect paths. They are the generated service names from
// cyber-harness pkg/rpc (SessionService, ConfigService); keep them literal so a
// harness upgrade that moves the services fails here with a clear 404 instead of
// silently decoding something else.
const (
	connectSessionService = "cyber.rpc.chat.SessionService"
	connectConfigService  = "cyber.rpc.config.ConfigService"
)

// ConnectError is one rejection from a Connect unary call: the HTTP error
// carried a code and a message. Callers use the code to tell "the host refused
// this request" from "the host is unreachable", and never report a refusal as
// success. It is a value so errors.As works across wrapped errors.
type ConnectError struct {
	// RPC is the method that failed ("ListEvents", "ResetSession", ...).
	RPC string
	// Code is the Connect code (invalid_argument, not_found, unauthenticated…).
	Code string
	// Message is the host's message, verbatim.
	Message string
	// Status is the HTTP status the transport answered with.
	Status int
}

func (e *ConnectError) Error() string {
	code := strings.TrimSpace(e.Code)
	if code == "" {
		code = fmt.Sprintf("HTTP %d", e.Status)
	}
	if msg := strings.TrimSpace(e.Message); msg != "" {
		return fmt.Sprintf("aop: %s 被宿主拒绝（%s）：%s", e.RPC, code, msg)
	}
	return fmt.Sprintf("aop: %s 被宿主拒绝（%s）", e.RPC, code)
}

// IsConnectCode reports whether err is a Connect rejection with one of the
// given codes. It matches case-insensitively because Connect's JSON code and
// the harness's own AOP rejection codes use different spellings.
func IsConnectCode(err error, codes ...string) bool {
	var ce *ConnectError
	if !errors.As(err, &ce) {
		return false
	}
	for _, code := range codes {
		if strings.EqualFold(strings.TrimSpace(code), strings.TrimSpace(ce.Code)) {
			return true
		}
	}
	return false
}

// IsConnectNotFound reports the host "session not found" answer. The AOP stream
// spells the same condition NOT_FOUND, so both are accepted here rather than
// making every caller compare strings.
func IsConnectNotFound(err error) bool {
	return IsConnectCode(err, "not_found", "NOT_FOUND")
}

// SessionEvents is one page of canonical session history.
type SessionEvents struct {
	Events     []SessionEvent `json:"events"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// SessionEvent is one delivered event. The event payload stays raw JSON for the
// caller to relay: it is the harness's proto JSON, and rebuilding a second
// projection here would drift from the session store. It was decoded from the
// generated ListEvents response and re-marshalled, so the document is still the
// harness's own field set, not a hand-written subset.
type SessionEvent struct {
	Cursor string          `json:"cursor"`
	Event  json.RawMessage `json:"event"`
}

// SessionCommand is one native command a session's console can run.
type SessionCommand struct {
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases,omitempty"`
	Usage       string   `json:"usage,omitempty"`
	Description string   `json:"description,omitempty"`
}

// SessionReset is the outcome of ResetSession: either the receipt of the
// replacement session or the host's rejection.
type SessionReset struct {
	RequestID string
	Accepted  bool
	// Previous is the session the host closed; Current is the replacement.
	Previous string
	Current  string
	Code     string
	Message  string
}

// LLMProbe is a TestLLM/ListModels request. Empty values ask the host to probe
// its effective runtime; explicit values probe a candidate connection without
// saving it, which is what the settings page's "test" button needs.
type LLMProbe struct {
	ProfileID string
	Provider  string
	BaseURL   string
	APIKey    string
	Model     string
	Proxy     string
}

// LLMProbeResult is the host's TestLLM answer.
type LLMProbeResult struct {
	OK        bool
	Provider  string
	Model     string
	LatencyMS int64
	Reply     string
	Error     string
}

// LLMModels is the host's ListModels answer. Supported=false means the provider
// has no catalogue endpoint; that is not an error.
type LLMModels struct {
	OK        bool
	Supported bool
	Models    []string
	Error     string
}

// ConnectJSON posts one Connect unary request and decodes its JSON answer. A
// non-2xx answer is a Connect error ({"code","message"}); a 200 whose body is
// itself an error object is also treated as a rejection, so a proxy that
// rewrites statuses cannot turn a refusal into a zero value.
func (c *Client) ConnectJSON(ctx context.Context, service, method string, in, out any) error {
	path := "/" + service + "/" + method
	body, err := marshalConnectDocument(in)
	if err != nil {
		return fmt.Errorf("aop: %s 请求无法编码：%w", method, err)
	}
	url := c.BaseURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("aop: %s 请求无法创建：%w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("aop: %s 连不上宿主 %s：%w", method, url, err)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if readErr != nil {
		return fmt.Errorf("aop: %s 读取回复失败：%w", method, readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code, message := decodeConnectError(raw)
		return &ConnectError{RPC: method, Code: code, Message: message, Status: resp.StatusCode}
	}
	// A Connect error served with 200 is still an error (connect-go never does
	// this, but an intermediary may). Only check when out is absent or the body
	// is an error object, so a normal payload is never mistaken for one.
	if code, message := decodeConnectError(raw); code != "" && message != "" && out == nil {
		return &ConnectError{RPC: method, Code: code, Message: message, Status: resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	if err := unmarshalConnectDocument(raw, out); err != nil {
		return fmt.Errorf("aop: %s 回复无法解码：%w", method, err)
	}
	return nil
}

// marshalConnectDocument encodes one Connect unary request: generated protocol
// messages go through protojson (Connect's JSON codec), a plain value falls back
// to encoding/json for callers that hand-build a document.
func marshalConnectDocument(in any) ([]byte, error) {
	if message, ok := in.(proto.Message); ok {
		return protojson.Marshal(message)
	}
	return json.Marshal(in)
}

// unmarshalConnectDocument decodes one Connect unary answer. A generated message
// is decoded with protojson and unknown fields are discarded: this process is
// built together with the harness checkout, so a field it does not know means
// the binary pair drifted — the vendoring gate reports that — and a read path
// should still use the fields it does know.
func unmarshalConnectDocument(raw []byte, out any) error {
	if message, ok := out.(proto.Message); ok {
		return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(raw, message)
	}
	return json.Unmarshal(raw, out)
}

// decodeConnectError extracts {"code","message"} from a Connect JSON error
// document. Empty code means "not an error document".
func decodeConnectError(raw []byte) (code, message string) {
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		// Some intermediaries produce {"error": "..."} with no message.
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", ""
	}
	code = strings.TrimSpace(body.Code)
	message = strings.TrimSpace(body.Message)
	if message == "" && code == "" {
		message = strings.TrimSpace(body.Error)
	}
	return code, message
}

// SessionCreatedAt returns the Hub's creation timestamp for exactly this session.
func (c *Client) SessionCreatedAt(ctx context.Context, sessionID string) (time.Time, error) {
	request := &types.GetSessionRequest{SessionId: sessionID}
	var response types.GetSessionResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "GetSession", request, &response); err != nil {
		return time.Time{}, err
	}
	record := response.GetSession()
	if record.GetSession().GetId() != sessionID || record.GetCreatedAt() == nil {
		return time.Time{}, errors.New("aop: GetSession 未返回匹配的会话与创建时间")
	}
	return record.GetCreatedAt().AsTime(), nil
}

// Events reads canonical history for one session, after a cursor. The control
// plane relays these events read-only; it never dispatches or replays them.
func (c *Client) Events(ctx context.Context, sessionID, afterCursor string, limit int) (*SessionEvents, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("aop: ListEvents 缺少 session_id")
	}
	request := &pb.ListEventsRequest{SessionId: sessionID, AfterCursor: strings.TrimSpace(afterCursor)}
	if limit > 0 {
		request.Limit = uint32(limit)
	}
	var response pb.ListEventsResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "ListEvents", request, &response); err != nil {
		return nil, err
	}
	next := response.GetNextCursor()
	if next != "" && next == afterCursor {
		return nil, errors.New("aop: ListEvents 返回的游标未推进")
	}
	page := &SessionEvents{NextCursor: next, Events: make([]SessionEvent, 0, len(response.GetEvents()))}
	for _, delivery := range response.GetEvents() {
		event := json.RawMessage("null")
		if payload := delivery.GetEvent(); payload != nil {
			encoded, err := protojson.Marshal(payload)
			if err != nil {
				return nil, fmt.Errorf("aop: ListEvents 事件无法编码：%w", err)
			}
			event = encoded
		}
		page.Events = append(page.Events, SessionEvent{Cursor: delivery.GetCursor(), Event: event})
	}
	return page, nil
}

// Commands lists the native command menu for one session.
func (c *Client) Commands(ctx context.Context, sessionID string) ([]SessionCommand, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("aop: ListCommands 缺少 session_id")
	}
	request := &types.ListCommandsRequest{SessionId: sessionID}
	var response types.ListCommandsResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "ListCommands", request, &response); err != nil {
		return nil, err
	}
	commands := make([]SessionCommand, 0, len(response.GetCommands()))
	for _, command := range response.GetCommands() {
		commands = append(commands, SessionCommand{
			Name:        command.GetName(),
			Aliases:     command.GetAliases(),
			Usage:       command.GetUsage(),
			Description: command.GetDescription(),
		})
	}
	return commands, nil
}

// ResetSession replaces a session with a fresh one on the same node. The
// request id makes the call idempotent on the host: retrying with the same id
// replays the receipt instead of opening a second session. The old session must
// still be known to the host (a NOT_FOUND rejection is returned as such).
func (c *Client) ResetSession(ctx context.Context, requestID, sessionID, newSessionID, title string) (SessionReset, error) {
	request := &types.ResetSessionRequest{
		RequestId: requestID, SessionId: sessionID, NewSessionId: newSessionID, Title: title,
	}
	var response types.ResetSessionResponse
	outcome := SessionReset{RequestID: requestID}
	if err := c.ConnectJSON(ctx, connectSessionService, "ResetSession", request, &response); err != nil {
		return outcome, err
	}
	if rejected := response.GetRejected(); rejected != nil {
		outcome.Code, outcome.Message = rejected.GetCode(), rejected.GetMessage()
		return outcome, &ConnectError{RPC: "ResetSession", Code: outcome.Code, Message: outcome.Message, Status: http.StatusOK}
	}
	accepted := response.GetAccepted()
	if accepted == nil {
		return outcome, errors.New("aop: ResetSession 回复既没有 accepted 也没有 rejected")
	}
	outcome.Accepted = true
	outcome.Previous = accepted.GetPrevious().GetId()
	outcome.Current = accepted.GetCurrent().GetSession().GetId()
	return outcome, nil
}

// ProbeLLM runs the host's own lightweight inference probe. An explicit
// candidate connection is tested without saving it.
func (c *Client) ProbeLLM(ctx context.Context, probe LLMProbe) (LLMProbeResult, error) {
	request := &types.LLMProbeRequest{
		ProfileId: probe.ProfileID, Provider: probe.Provider, BaseUrl: probe.BaseURL,
		ApiKey: probe.APIKey, Model: probe.Model, Proxy: probe.Proxy,
	}
	var response types.LLMProbeResult
	if err := c.ConnectJSON(ctx, connectConfigService, "TestLLM", request, &response); err != nil {
		return LLMProbeResult{}, err
	}
	return LLMProbeResult{
		OK:        response.GetOk(),
		Provider:  response.GetProvider(),
		Model:     response.GetModel(),
		LatencyMS: response.GetLatencyMs(),
		Reply:     response.GetReply(),
		Error:     response.GetError(),
	}, nil
}

// ListModels asks the host's endpoint for its catalogue.
func (c *Client) ListModels(ctx context.Context, probe LLMProbe) (LLMModels, error) {
	request := &types.LLMProbeRequest{
		ProfileId: probe.ProfileID, Provider: probe.Provider, BaseUrl: probe.BaseURL,
		ApiKey: probe.APIKey, Model: probe.Model, Proxy: probe.Proxy,
	}
	var response types.ListModelsResult
	if err := c.ConnectJSON(ctx, connectConfigService, "ListModels", request, &response); err != nil {
		return LLMModels{}, err
	}
	return LLMModels{
		OK:        response.GetOk(),
		Supported: response.GetSupported(),
		Models:    response.GetModels(),
		Error:     response.GetError(),
	}, nil
}

// UpdateConfig pushes one shared configuration document and returns the host's
// view. The llm section is a top-level proto field; product sections such as
// recon/gateway ride DistributeConfig.extensions. The host rebuilds the node
// profile when a product section changes.
//
// The document is a map because callers build it from the operator's settings;
// it is decoded into the generated cyber.config.DistributeConfig before it is
// sent, so a section or field the harness does not define fails here with the
// field named instead of being pushed and silently ignored. The host's view is
// returned as the same proto JSON shape the endpoint answered with.
func (c *Client) UpdateConfig(ctx context.Context, config map[string]any) (json.RawMessage, error) {
	document, err := json.Marshal(map[string]any{"config": config})
	if err != nil {
		return nil, fmt.Errorf("aop: UpdateConfig 请求无法编码：%w", err)
	}
	request := &types.UpdateConfigRequest{}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(document, request); err != nil {
		return nil, fmt.Errorf("aop: UpdateConfig 请求不符合 cyber.config.DistributeConfig：%w", err)
	}
	var response types.UpdateConfigResponse
	if err := c.ConnectJSON(ctx, connectConfigService, "UpdateConfig", request, &response); err != nil {
		return nil, err
	}
	view, err := protojson.Marshal(&response)
	if err != nil {
		return nil, fmt.Errorf("aop: UpdateConfig 回复无法编码：%w", err)
	}
	return view, nil
}
