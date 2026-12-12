// Package ioa sends a message into a live harness session through the IOA
// server that aiscan web mounts beside AOP.
//
// 4zrcin does not need a harness fork for "say": aiscan web already embeds the
// IOA server at <host>/ioa, and the harness IOA extension turns a targeted
// message into Runtime.Deliver -> session inbox -> the same run. This package
// is only the HTTP client for that already-existing path.
package ioa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client talks to one host's IOA endpoint. It resolves the space, sender and
// target agent once and reuses them; a host restart invalidates the cached ids
// and the next send re-resolves them.
type Client struct {
	BaseURL string
	Token   string
	Agent   string
	HTTP    *http.Client

	mu     sync.Mutex
	space  string
	sender string
	target string
}

// New returns a client for a harness host. BaseURL is the AOP endpoint
// (http://127.0.0.1:18766); the IOA server lives at its /ioa path.
func New(baseURL, token, agent string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		Agent:   strings.TrimSpace(agent),
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

type space struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Nodes []node `json:"nodes"`
}

type node struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sendMessage struct {
	Content map[string]any `json:"content"`
	Refs    *refs          `json:"refs,omitempty"`
	Meta    map[string]any `json:"meta,omitempty"`
}

type refs struct {
	Messages []string `json:"messages,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
}

type message struct {
	ID string `json:"id"`
}

// ErrCursorGone is specific to the all=true history-read contract: every
// other query value is constructed locally and valid, so its 422 response
// means that the supplied after id is absent from the selected space.
var ErrCursorGone = errors.New("IOA 消息游标已失效")

type responseError struct {
	path   string
	status int
	detail string
}

func (e *responseError) Error() string {
	return fmt.Sprintf("IOA %s 失败（%d %s）：%s", e.path, e.status, http.StatusText(e.status), e.detail)
}

// Message is one persisted IOA record as the read API returns it. The observer
// only needs identity, sender, content and meta; transport fields it does not
// understand stay in Content/Meta.
type Message struct {
	ID        string         `json:"id"`
	SpaceID   string         `json:"space_id,omitempty"`
	Sender    string         `json:"sender"`
	CreatedAt string         `json:"created_at"`
	Content   map[string]any `json:"content"`
	Refs      *refs          `json:"refs,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Read returns persisted messages after the given IOA message id. It is the
// read side of the observer: cursor-based, oldest first, no delivery side
// effects. limit <= 0 leaves the server default.
func (c *Client) Read(ctx context.Context, after string, limit int) ([]Message, error) {
	space, sender, _, err := c.ids(ctx)
	if err != nil {
		return nil, err
	}
	path := "/spaces/" + url.PathEscape(space) + "/messages"
	q := url.Values{}
	if after != "" {
		q.Set("after", after)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	// The observer wants the space history, not only messages addressed to one
	// node; harness history reads use the same flag.
	q.Set("all", "true")
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out []Message
	if err := c.getHeaders(ctx, path, &out, map[string]string{"X-Node-ID": sender}); err != nil {
		// A restarted host may have new space/node ids; resolve again next call.
		c.invalidate()
		var response *responseError
		if after != "" && errors.As(err, &response) && response.status == http.StatusUnprocessableEntity {
			return nil, fmt.Errorf("%w：%w", ErrCursorGone, err)
		}
		return nil, err
	}
	return out, nil
}

// Send injects text into sessionID. interrupt=true asks the harness to stop the
// current model request and skip tool calls that have not started; false lets
// the current turn finish and drains the message before the next model call.
//
// A nil error means the IOA server accepted the message, not that the model has
// already read it: IOA has no end-to-end acknowledgement for this path. The
// caller should record the message id and let the run's next event show it.
//
// The space/sender/target ids are cached per host. A host restart can change
// them, so a "gone" response clears the cache and the request is retried once
// after re-resolving; without that, every later say kept POSTing to an id that
// no longer existed until zrcin itself was restarted.
func (c *Client) Send(ctx context.Context, sessionID, text string, interrupt bool) (string, error) {
	return c.SendEvent(ctx, sessionID, text, interrupt, "")
}

// SendEvent is Send with a stable application event id. The id travels in the
// v1 envelope and is what the harness dedupes on when a retry reuses it; an
// empty id keeps the old behaviour (the transport id is the only identity).
func (c *Client) SendEvent(ctx context.Context, sessionID, text string, interrupt bool, eventID string) (string, error) {
	return c.SendEventReply(ctx, sessionID, text, interrupt, eventID, "")
}

// SendEventReply is SendEvent plus the IOA reply edge: refs.messages points at
// the IOA message id this event answers. The edge is transport metadata on the
// IOA record (not part of the v1 envelope), so the harness still sees the same
// event identity; the projection reads the edge from IOA refs.
func (c *Client) SendEventReply(ctx context.Context, sessionID, text string, interrupt bool, eventID, replyTo string) (string, error) {
	return c.SendEventReplyAttributed(ctx, sessionID, text, interrupt, eventID, replyTo, MessageAttribution{})
}

// MessageAttribution is the sender identity a proxied message carries. The
// display attribution (From/Kind) rides in content outside the v1 envelope:
// a 4zrcin-delivered message has no live source session of its own, so without
// the content fields the console could not tell operator, commander and
// executor apart. Source is the protocol half: the sender participant's stable
// sentinel in source.session_id, which is what a harness reply can target.
// Records written before Source existed still attribute through From.
//
// FactRefs are the fact ids the message cites. They are message content, not
// ledger state: the console projection renders them from the same record, and
// the receiving prompt shows them with the body. InReplyTo is the application
// id the sender quoted, kept next to the transport reply edge so a compacted
// reader can tell which event (not just which IOA row) was answered.
type MessageAttribution struct {
	From      string
	Kind      string
	FactRefs  []string
	InReplyTo string
	// Source is the stable sentinel session of the participant on whose behalf
	// 4zrcin writes the record (commander/operator/intent). The v1 envelope
	// carries it as source.session_id so a reply targets the participant
	// instead of the IOA node id; attribution content stays unchanged.
	Source string
}

// withSource puts the replyable participant address into the envelope. The
// source is protocol addressing, not attribution: it is the only side a
// harness reply can use, while from remains the display attribution for
// older records and the console.
func withSource(meta map[string]any, source string) map[string]any {
	if source = strings.TrimSpace(source); source != "" {
		meta["source"] = map[string]any{"session_id": source}
	}
	return meta
}

// SendEventReplyAttributed is SendEventReply with the sender attribution in
// content (from / kind). Empty fields leave the content as the plain
// {"text": ...} document of SendEventReply.
func (c *Client) SendEventReplyAttributed(ctx context.Context, sessionID, text string, interrupt bool, eventID, replyTo string, attribution MessageAttribution) (string, error) {
	meta := map[string]any{
		"version":   1,
		"event":     "message",
		"target":    map[string]any{"session_id": sessionID},
		"interrupt": interrupt,
	}
	if eventID != "" {
		meta["id"] = eventID
	}
	withSource(meta, attribution.Source)
	return c.send(ctx, SendTarget{SessionID: sessionID}, meta, attributedContent(text, attribution), replyTo)
}

// SendTarget is the wire address of one outgoing record: a live session, a
// stable sentinel session 4zrcin uses for a participant that has none, and/or the
// participant's task id (the intent id for an executor). A session lets the
// harness deliver into a live run; a sentinel/task-only address stays in IOA as
// "saved" for the projection and the target's next prompt.
type SendTarget struct {
	SessionID string
	TaskID    string
	// Saved marks a sentinel address: no session can receive it. The record's
	// observation edge then names the control-plane node (the sender) instead of
	// the participant's node, because that edge is also harness delivery scope —
	// a session on the participant's node would otherwise read the record,
	// find no route for the sentinel name, and report a failed delivery for mail
	// that was never meant to be delivered. The projection reads space history
	// regardless of the edge, so the record is still visible and still injected.
	Saved bool
}

// Outgoing is the protocol identity and non-protocol attribution of one
// explicit record. TaskResult selects the v1 task.result event (which requires a
// stable id and may carry the chain); otherwise the record is a plain v1 message.
type Outgoing struct {
	EventID    string
	ReplyTo    string
	Interrupt  bool
	TaskResult bool
	Chain      []string
	// From/Kind/FactRefs/InReplyTo are the message content the projection reads;
	// they never enter the v1 envelope. Source is the protocol address of the
	// sending participant; it is written as source.session_id when present.
	From      string
	Kind      string
	FactRefs  []string
	InReplyTo string
	Source    string
}

// SendTo posts one record to an explicit address. It is the one send the
// control plane uses when it writes a message at send time instead of waiting for
// a delivery worker: the target is the live session when the participant has one
// and the sentinel/task address otherwise, so exactly one record exists and the
// projection, live delivery and next-prompt injection all read that same record.
func (c *Client) SendTo(ctx context.Context, target SendTarget, text string, outgoing Outgoing) (string, error) {
	target.SessionID = strings.TrimSpace(target.SessionID)
	target.TaskID = strings.TrimSpace(target.TaskID)
	if target.SessionID == "" && target.TaskID == "" {
		return "", errors.New("消息没有目标地址")
	}
	address := map[string]any{}
	if target.SessionID != "" {
		address["session_id"] = target.SessionID
	}
	if target.TaskID != "" {
		address["task_id"] = target.TaskID
	}
	attribution := MessageAttribution{From: outgoing.From, Kind: outgoing.Kind, FactRefs: outgoing.FactRefs, InReplyTo: outgoing.InReplyTo}
	content := attributedContent(text, attribution)
	if outgoing.TaskResult {
		if outgoing.EventID == "" {
			return "", errors.New("task.result 需要稳定的 event id")
		}
		meta := map[string]any{
			"version": 1,
			"event":   "task.result",
			"id":      outgoing.EventID,
			"target":  address,
		}
		if len(outgoing.Chain) > 0 {
			meta["chain"] = outgoing.Chain
		}
		withSource(meta, outgoing.Source)
		return c.send(ctx, target, meta, content, "")
	}
	meta := map[string]any{
		"version": 1,
		"event":   "message",
		"target":  address,
	}
	if outgoing.EventID != "" {
		meta["id"] = outgoing.EventID
	}
	if outgoing.Interrupt {
		meta["interrupt"] = true
	}
	withSource(meta, outgoing.Source)
	return c.send(ctx, target, meta, content, outgoing.ReplyTo)
}

// SendResult sends one v1 task.result record. It requires a stable event id:
// the protocol uses it for admission idempotency across transport retries.
// chain is the task-result chain (bounded by the harness); it is empty for a
// direct result.
func (c *Client) SendResult(ctx context.Context, sessionID, text, eventID string, chain []string) (string, error) {
	return c.SendResultAttributed(ctx, sessionID, text, eventID, chain, MessageAttribution{})
}

// SendResultAttributed is SendResult with the sender attribution in content.
func (c *Client) SendResultAttributed(ctx context.Context, sessionID, text, eventID string, chain []string, attribution MessageAttribution) (string, error) {
	return c.SendTo(ctx, SendTarget{SessionID: sessionID}, text, Outgoing{
		EventID: eventID, TaskResult: true, Chain: chain, From: attribution.From, Kind: attribution.Kind,
		Source: attribution.Source,
	})
}

// attributedContent is the message body: the text the harness delivers plus the
// non-protocol attribution fields the projection reads. The harness validates a
// body only when content_type names a protocol schema, so these extra keys stay
// opaque to it.
func attributedContent(text string, attribution MessageAttribution) map[string]any {
	content := map[string]any{"text": strings.TrimSpace(text)}
	if from := strings.TrimSpace(attribution.From); from != "" {
		content["from"] = from
	}
	if kind := strings.TrimSpace(attribution.Kind); kind != "" {
		content["kind"] = kind
	}
	if len(attribution.FactRefs) > 0 {
		facts := make([]string, 0, len(attribution.FactRefs))
		for _, ref := range attribution.FactRefs {
			if ref = strings.TrimSpace(ref); ref != "" {
				facts = append(facts, ref)
			}
		}
		if len(facts) > 0 {
			content["facts"] = facts
		}
	}
	if inReplyTo := strings.TrimSpace(attribution.InReplyTo); inReplyTo != "" {
		content["in_reply_to"] = inReplyTo
	}
	return content
}

// send posts one message record. replyTo, when set, becomes refs.messages: the
// IOA edge that says which message this one answers (the harness never carries
// reply text in the envelope). The target address is already inside meta; here it
// only proves a destination exists.
func (c *Client) send(ctx context.Context, target SendTarget, meta map[string]any, content map[string]any, replyTo string) (string, error) {
	if c == nil || c.BaseURL == "" {
		return "", errors.New("宿主没有 IOA 地址")
	}
	if target.SessionID == "" && target.TaskID == "" {
		return "", errors.New("消息没有目标地址")
	}
	if text, ok := content["text"].(string); !ok || strings.TrimSpace(text) == "" {
		return "", errors.New("插话内容为空")
	}
	body := sendMessage{
		Content: content,
		Meta:    meta,
	}

	for attempt := 0; attempt < 2; attempt++ {
		spaceID, sender, deliveryNode, err := c.ids(ctx)
		if err != nil {
			return "", err
		}
		observed := deliveryNode
		if target.Saved {
			observed = sender
		}
		edge := &refs{Nodes: []string{observed}}
		if replyTo = strings.TrimSpace(replyTo); replyTo != "" {
			edge.Messages = []string{replyTo}
		}
		body.Refs = edge
		data, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		endpoint := c.apiURL("/spaces/" + url.PathEscape(spaceID) + "/messages")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Node-ID", sender)
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		resp, err := c.http().Do(req)
		if err != nil {
			// The connection may have died with the host. Re-resolve next time.
			c.invalidate()
			return "", fmt.Errorf("IOA 发送失败：%w", err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			// 404/410 mean the cached space or node id is gone (host restarted
			// with a new DB). Retry once with fresh ids; the message was not
			// accepted, so a retry cannot duplicate it.
			c.invalidate()
			if (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) && attempt == 0 {
				continue
			}
			return "", fmt.Errorf("IOA 发送失败（%s）：%s", resp.Status, clip(string(raw), 300))
		}
		var out message
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("IOA 回复无法解析：%w", err)
		}
		if out.ID == "" {
			return "", errors.New("IOA 接受了请求但没有返回 message id")
		}
		return out.ID, nil
	}
	return "", errors.New("IOA 发送失败：缓存的 space/node id 已失效，重试后仍不可用")
}

// invalidate drops the cached ids after a failed send, so the next attempt
// resolves them again from the (possibly restarted) host.
func (c *Client) invalidate() {
	c.mu.Lock()
	c.space, c.sender, c.target = "", "", ""
	c.mu.Unlock()
}

// ids returns the resolved space/sender/target, resolving them on first use.
func (c *Client) ids(ctx context.Context) (space, sender, target string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.space == "" || c.sender == "" || c.target == "" {
		if err := c.resolve(ctx); err != nil {
			return "", "", "", err
		}
	}
	return c.space, c.sender, c.target, nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) apiURL(path string) string {
	base := strings.TrimRight(c.BaseURL, "/")
	if strings.HasSuffix(base, "/ioa") {
		return base + path
	}
	return base + "/ioa" + path
}

// resolve chooses the space, sender node and target agent node. The target is
// the agent's node id (not its display name): IOA's refs.nodes compares ids.
func (c *Client) resolve(ctx context.Context) error {
	var spaces []space
	if err := c.get(ctx, "/spaces", &spaces); err != nil {
		return err
	}
	if len(spaces) == 0 {
		return errors.New("IOA 没有 space")
	}
	var nodes []node
	if err := c.get(ctx, "/nodes", &nodes); err != nil {
		return err
	}
	if len(nodes) == 0 {
		return errors.New("IOA 没有已注册节点")
	}

	target := c.pickTarget(nodes)
	if target == "" {
		return fmt.Errorf("IOA 里找不到 agent %q 对应的节点", c.Agent)
	}
	sender := c.pickSender(nodes, target)
	if sender == "" {
		return errors.New("IOA 里没有可作为发送方的节点（需要 cyber.web 或另一个非 agent 节点）")
	}

	chosen := ""
	for _, s := range spaces {
		if s.Name == "default" {
			chosen = s.ID
			break
		}
	}
	if chosen == "" {
		for _, s := range spaces {
			for _, n := range s.Nodes {
				if n.ID == target {
					chosen = s.ID
					break
				}
			}
			if chosen != "" {
				break
			}
		}
	}
	if chosen == "" {
		chosen = spaces[0].ID
	}
	c.space, c.sender, c.target = chosen, sender, target
	return nil
}

func (c *Client) pickTarget(nodes []node) string {
	selector := c.Agent
	if selector != "" {
		for _, n := range nodes {
			if n.ID == selector {
				return n.ID
			}
		}
	} else {
		selector = "local"
	}
	selected := ""
	for _, n := range nodes {
		if n.Name == selector {
			if selected != "" {
				return ""
			}
			selected = n.ID
		}
	}
	return selected
}

func (c *Client) pickSender(nodes []node, target string) string {
	for _, n := range nodes {
		if n.Name == "cyber.web" && n.ID != target {
			return n.ID
		}
	}
	for _, n := range nodes {
		if n.ID != target {
			return n.ID
		}
	}
	return ""
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.getHeaders(ctx, path, out, nil)
}

func (c *Client) getHeaders(ctx context.Context, path string, out any, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL(path), nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("IOA 请求失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &responseError{path: path, status: resp.StatusCode, detail: clip(string(raw), 200)}
	}
	// A resynchronization reads all retained history. Decode from the response
	// stream instead of truncating a successful snapshot at an arbitrary byte
	// boundary; the request context still bounds its lifetime.
	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("IOA %s 回复无法解析：%w", path, err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("回复包含多个 JSON 值")
		}
		return fmt.Errorf("IOA %s 回复无法解析：%w", path, err)
	}
	return nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
