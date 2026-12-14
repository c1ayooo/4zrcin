package aop

// Hub management reads: the session roster, one deletion and the system status.
// They are Connect unary calls on the same application connection as the
// session reads in connect.go, and they decode the engine's generated messages
// so a harness field change fails at compile time. ListSessions and GetStatus
// are pure reads; DeleteSession carries a request id the host uses to replay
// the receipt instead of deleting twice.

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	types "github.com/c1ayooo/4zrcin/internal/aop/types"
)

// connectSystemService is the generated service name from cyber-harness
// pkg/rpc (SystemService); literal like its siblings in connect.go so a moved
// service fails with a clear 404.
const connectSystemService = "cyber.rpc.system.SystemService"

// HubSessionsQuery is one page request. Empty values ask for the host's
// defaults; IncludeClosed brings already closed sessions back into the list.
type HubSessionsQuery struct {
	AfterCursor   string
	Limit         int
	IncludeClosed bool
	Search        string
}

// HubSession is one session on the Hub. CreatedAt/UpdatedAt are zero when the
// host did not report them; a missing timestamp is unknown, not a guess.
type HubSession struct {
	ID        string
	State     string
	NodeID    string
	Title     string
	AgentName string
	CreatedAt time.Time
	UpdatedAt time.Time
	Archived  bool
}

// HubSessionsPage is one decoded page of the roster.
type HubSessionsPage struct {
	Sessions   []HubSession
	NextCursor string
}

// HubSessionDelete is the outcome of DeleteSession: either the host's receipt
// or its rejection.
type HubSessionDelete struct {
	RequestID string
	Accepted  bool
	SessionID string
	Code      string
	Message   string
}

// HubStatus is the host's self-report. Every field passes through as the host
// answered it; an absent status message is an error, not a zero value.
type HubStatus struct {
	Version             string
	LLMAvailable        bool
	LLMProvider         string
	LLMModel            string
	LLMAPIKeyConfigured bool
	ConfigPath          string
	ConfigLoaded        bool
	Agents              uint32
	ServerURL           string
}

// HubSessions lists one page of the Hub's session roster.
func (c *Client) HubSessions(ctx context.Context, query HubSessionsQuery) (HubSessionsPage, error) {
	request := &types.ListSessionsRequest{
		AfterCursor:   strings.TrimSpace(query.AfterCursor),
		IncludeClosed: query.IncludeClosed,
		Search:        query.Search,
	}
	if query.Limit > 0 {
		request.Limit = uint32(query.Limit)
	}
	var response types.ListSessionsResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "ListSessions", request, &response); err != nil {
		return HubSessionsPage{}, err
	}
	next := response.GetNextCursor()
	if next != "" && next == request.AfterCursor {
		return HubSessionsPage{}, errors.New("aop: ListSessions 返回的游标未推进")
	}
	page := HubSessionsPage{NextCursor: next, Sessions: make([]HubSession, 0, len(response.GetSessions()))}
	for _, record := range response.GetSessions() {
		session := record.GetSession()
		page.Sessions = append(page.Sessions, HubSession{
			ID:        session.GetId(),
			State:     session.GetState(),
			NodeID:    session.GetNodeId(),
			Title:     session.GetTitle(),
			AgentName: record.GetAgentName(),
			CreatedAt: timestampOrZero(record.GetCreatedAt()),
			UpdatedAt: timestampOrZero(record.GetUpdatedAt()),
			Archived:  record.GetArchived(),
		})
	}
	return page, nil
}

// HubDeleteSession deletes one session on the Hub. The request id makes the
// call idempotent on the host: retrying with the same id replays the receipt.
// A rejection comes back as the host's own code and message, not as success.
func (c *Client) HubDeleteSession(ctx context.Context, requestID, sessionID string) (HubSessionDelete, error) {
	if strings.TrimSpace(sessionID) == "" {
		return HubSessionDelete{}, errors.New("aop: DeleteSession 缺少 session_id")
	}
	request := &types.DeleteSessionRequest{RequestId: requestID, SessionId: sessionID}
	var response types.DeleteSessionResponse
	outcome := HubSessionDelete{RequestID: requestID}
	if err := c.ConnectJSON(ctx, connectSessionService, "DeleteSession", request, &response); err != nil {
		return outcome, err
	}
	if rejected := response.GetRejected(); rejected != nil {
		outcome.Code, outcome.Message = rejected.GetCode(), rejected.GetMessage()
		return outcome, &ConnectError{RPC: "DeleteSession", Code: outcome.Code, Message: outcome.Message}
	}
	accepted := response.GetAccepted()
	if accepted == nil {
		return outcome, errors.New("aop: DeleteSession 回复既没有 accepted 也没有 rejected")
	}
	outcome.Accepted = true
	outcome.SessionID = accepted.GetId()
	return outcome, nil
}

// HubStatus reads the host's self-report: version, model availability, provider
// and model, whether the config file loaded, and how many agents are attached.
func (c *Client) HubStatus(ctx context.Context) (HubStatus, error) {
	var response types.GetStatusResponse
	if err := c.ConnectJSON(ctx, connectSystemService, "GetStatus", &types.GetStatusRequest{}, &response); err != nil {
		return HubStatus{}, err
	}
	status := response.GetStatus()
	if status == nil {
		return HubStatus{}, errors.New("aop: GetStatus 没有返回状态")
	}
	return HubStatus{
		Version:             status.GetVersion(),
		LLMAvailable:        status.GetLlmAvailable(),
		LLMProvider:         status.GetLlmProvider(),
		LLMModel:            status.GetLlmModel(),
		LLMAPIKeyConfigured: status.GetLlmApiKeyConfigured(),
		ConfigPath:          status.GetConfigPath(),
		ConfigLoaded:        status.GetConfigLoaded(),
		Agents:              status.GetAgents(),
		ServerURL:           status.GetServerUrl(),
	}, nil
}

// timestampOrZero converts an optional proto timestamp. nil means the host did
// not record one, and stays zero here.
func timestampOrZero(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Time{}
	}
	return ts.AsTime()
}
