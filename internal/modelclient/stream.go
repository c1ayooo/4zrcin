package modelclient

// True streaming (docs/04 M4): the same transcripts Chat speaks, but the
// provider pushes text chunks over SSE as it generates them. The caller gets
// each visible chunk through onDelta while the call is in flight, so a
// console round can journal message_delta events live instead of slicing a
// finished reply after the fact.
//
// Both protocol clients share the visible-text filter: models that inline
// reasoning as <think>/<thinking>/<analysis> blocks would otherwise leak
// their reasoning into the stream, while Chat strips those blocks from the
// finished content. The incremental filter holds back any tail that could be
// the start of a tag, so the deltas a consumer sees concatenate to exactly
// the text Chat would have returned.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DeltaSink receives one visible text chunk. It must not block for long: the
// SSE reader runs while it returns.
type DeltaSink func(text string)

// ChatStream runs the transcript with stream=true, calling onDelta for each
// visible text chunk as it arrives. The returned Result carries the
// consolidated content (what onDelta saw in total, after the same cleanup
// Chat applies). Usage is whatever the provider puts in the stream's final
// frames; a provider that reports none yields a zero Usage rather than an
// invented one.
func (c *Client) ChatStream(ctx context.Context, msgs []Message, onDelta DeltaSink) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(msgs) == 0 {
		return Result{}, fmt.Errorf("空对话")
	}
	if onDelta == nil {
		onDelta = func(string) {}
	}
	if c.Provider == ProviderAnthropic {
		return c.chatStreamAnthropic(ctx, msgs, onDelta)
	}
	return c.chatStreamOpenAI(ctx, msgs, onDelta)
}

// ---------------------------------------------------------------------------
// incremental <think> filter
// ---------------------------------------------------------------------------

var streamTagPairs = [][2]string{
	{"<think>", "</think>"},
	{"<thinking>", "</thinking>"},
	{"<analysis>", "</analysis>"},
}

// thinkFilter hides reasoning blocks from a chunk stream. It never emits
// text it cannot yet vouch for: a tail that might grow into a tag opener or
// closer is held back until the next feed decides.
type thinkFilter struct {
	inside bool
	hold   string
}

// longestTagPrefixLen returns the length of the longest suffix of s that is a
// proper or full prefix of any tag.
func longestTagPrefixLen(s string, tags []string) int {
	best := 0
	for _, tag := range tags {
		max := len(tag)
		if max > len(s) {
			max = len(s)
		}
		for n := max; n > best; n-- {
			if s[len(s)-n:] == tag[:n] {
				best = n
				break
			}
		}
	}
	return best
}

func (f *thinkFilter) feed(chunk string) string {
	s := f.hold + chunk
	f.hold = ""
	var out strings.Builder
	all := make([]string, 0, len(streamTagPairs)*2)
	for _, pair := range streamTagPairs {
		all = append(all, pair[0], pair[1])
	}
	for {
		if f.inside {
			bestPos, bestLen := -1, 0
			for _, pair := range streamTagPairs {
				if j := strings.Index(s, pair[1]); j >= 0 && (bestPos < 0 || j < bestPos) {
					bestPos, bestLen = j, len(pair[1])
				}
			}
			if bestPos >= 0 {
				s = s[bestPos+bestLen:]
				f.inside = false
				continue
			}
			// Reasoning text is dropped, never emitted; only a tail that might
			// still grow into the closer is held back for the next feed.
			hold := longestTagPrefixLen(s, closersOnly())
			f.hold = s[len(s)-hold:]
			return out.String()
		}
		bestPos, bestTag := -1, ""
		for _, pair := range streamTagPairs {
			if j := strings.Index(s, pair[0]); j >= 0 && (bestPos < 0 || j < bestPos) {
				bestPos, bestTag = j, pair[0]
			}
		}
		if bestPos >= 0 {
			out.WriteString(s[:bestPos])
			s = s[bestPos+len(bestTag):]
			f.inside = true
			continue
		}
		hold := longestTagPrefixLen(s, openersOnly())
		f.hold = s[len(s)-hold:]
		out.WriteString(s[:len(s)-hold])
		return out.String()
	}
}

func openersOnly() []string {
	out := make([]string, len(streamTagPairs))
	for i, pair := range streamTagPairs {
		out[i] = pair[0]
	}
	return out
}

func closersOnly() []string {
	out := make([]string, len(streamTagPairs))
	for i, pair := range streamTagPairs {
		out[i] = pair[1]
	}
	return out
}

// ---------------------------------------------------------------------------
// OpenAI-compatible stream
// ---------------------------------------------------------------------------

type chatStreamRequest struct {
	Model          string            `json:"model"`
	Messages       []Message         `json:"messages"`
	Temperature    float64           `json:"temperature,omitempty"`
	MaxTokens      int               `json:"max_tokens,omitempty"`
	ResponseFormat map[string]string `json:"response_format,omitempty"`
	Stream         bool              `json:"stream"`
	StreamOptions  *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
}

type chatStreamChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// sseDataLines iterates one SSE body's data payloads. Comment and event-name
// lines are skipped; the caller decides when the stream ends.
func sseDataLines(body io.Reader, yield func(payload string) bool) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		if !yield(strings.TrimSpace(strings.TrimPrefix(line, "data:"))) {
			return nil
		}
	}
	return scanner.Err()
}

func (c *Client) chatStreamOpenAI(ctx context.Context, msgs []Message, onDelta DeltaSink) (Result, error) {
	max := c.MaxTokens
	reqBody := chatStreamRequest{
		Model:          c.Model,
		Messages:       msgs,
		Temperature:    0.2,
		MaxTokens:      max,
		ResponseFormat: map[string]string{"type": "json_object"},
		Stream:         true,
		StreamOptions: &struct {
			IncludeUsage bool `json:"include_usage"`
		}{IncludeUsage: true},
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return Result{}, err
	}

	url := c.BaseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Accept", "text/event-stream")
	ApplyEndpointHeaders(req, c.SessionID)

	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("模型请求失败（%s）：%w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return Result{}, &APIError{StatusCode: resp.StatusCode, Body: clip(string(raw), 400)}
	}

	filter := &thinkFilter{}
	var content strings.Builder
	var usage Usage
	var model string
	finish := ""
	err = sseDataLines(resp.Body, func(payload string) bool {
		if payload == "[DONE]" {
			return false
		}
		var chunk chatStreamChunk
		if jsonErr := json.Unmarshal([]byte(payload), &chunk); jsonErr != nil {
			err = fmt.Errorf("模型流式响应里有无法解析的帧：%w", jsonErr)
			return false
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			err = fmt.Errorf("模型报错：%s", chunk.Error.Message)
			return false
		}
		if chunk.Model != "" {
			model = chunk.Model
		}
		if chunk.Usage.TotalTokens > 0 {
			usage = chunk.Usage
		}
		if chunk.Choices != nil {
			if fr := chunk.Choices[0].FinishReason; fr != "" {
				finish = fr
			}
			if text := chunk.Choices[0].Delta.Content; text != "" {
				if visible := filter.feed(text); visible != "" {
					content.WriteString(visible)
					onDelta(visible)
				}
			}
		}
		return true
	})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return Result{}, err
	}
	return streamResult(c, model, finish, content.String(), usage, start, max)
}

// ---------------------------------------------------------------------------
// Anthropic Messages stream
// ---------------------------------------------------------------------------

type anthropicStreamEvent struct {
	Type  string `json:"type"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Message *struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens int `json:"input_tokens"`
		} `json:"usage"`
	} `json:"message"`
	Delta *struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (c *Client) chatStreamAnthropic(ctx context.Context, msgs []Message, onDelta DeltaSink) (Result, error) {
	// The same turn-shaping rules as chatAnthropic: system pulled out, same-role
	// turns merged, user first.
	var system []string
	turns := make([]anthropicMessage, 0, len(msgs))
	for _, m := range msgs {
		content := strings.TrimSpace(m.Content)
		role := strings.ToLower(strings.TrimSpace(m.Role))
		switch role {
		case "system", "developer":
			if content != "" {
				system = append(system, m.Content)
			}
		case "assistant", "user":
			if content == "" {
				continue
			}
			if n := len(turns); n > 0 && turns[n-1].Role == role {
				turns[n-1].Content += "\n\n" + m.Content
				continue
			}
			turns = append(turns, anthropicMessage{Role: role, Content: m.Content})
		}
	}
	if len(turns) == 0 {
		return Result{}, fmt.Errorf("空对话：没有 user/assistant 消息")
	}
	if turns[0].Role != "user" {
		turns = append([]anthropicMessage{{Role: "user", Content: "(continue)"}}, turns...)
	}
	max := c.MaxTokens
	if max <= 0 {
		max = anthropicDefaultMaxToken
	}
	body, err := json.Marshal(anthropicRequest{
		Model:       c.Model,
		MaxTokens:   max,
		System:      strings.Join(system, "\n\n"),
		Messages:    turns,
		Temperature: 0.2,
		Stream:      true,
	})
	if err != nil {
		return Result{}, err
	}

	endpoint := c.BaseURL + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("Accept", "text/event-stream")
	ApplyEndpointHeaders(req, c.SessionID)

	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("模型请求失败（%s）：%w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return Result{}, &APIError{StatusCode: resp.StatusCode, Body: clip(string(raw), 400)}
	}

	filter := &thinkFilter{}
	var content strings.Builder
	var usage Usage
	var model string
	stopReason := ""
	err = sseDataLines(resp.Body, func(payload string) bool {
		var ev anthropicStreamEvent
		if jsonErr := json.Unmarshal([]byte(payload), &ev); jsonErr != nil {
			err = fmt.Errorf("模型流式响应里有无法解析的帧：%w", jsonErr)
			return false
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				if ev.Message.Model != "" {
					model = ev.Message.Model
				}
				usage.PromptTokens = ev.Message.Usage.InputTokens
			}
		case "content_block_delta":
			if ev.Delta != nil && ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				if visible := filter.feed(ev.Delta.Text); visible != "" {
					content.WriteString(visible)
					onDelta(visible)
				}
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				stopReason = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				usage.CompletionTokens = ev.Usage.OutputTokens
			}
		case "error":
			if ev.Error != nil && ev.Error.Message != "" {
				err = fmt.Errorf("模型报错：%s", ev.Error.Message)
				return false
			}
		}
		return true
	})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return Result{}, err
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return streamResult(c, model, stopReason, content.String(), usage, start, max)
}

// streamResult applies the same final cleanup Chat does and refuses the same
// empty/truncated outcomes, so a streaming round and a Chat round produce the
// same Result for the same transcript.
func streamResult(c *Client, returnedModel, finish, visible string, usage Usage, start time.Time, max int) (Result, error) {
	text := strings.TrimSpace(thinkBlock.ReplaceAllString(visible, ""))
	if text == "" {
		if finish == "max_tokens" || finish == "length" {
			return Result{}, fmt.Errorf("模型输出被 max_tokens 截断（%d），没有正文", max)
		}
		return Result{}, fmt.Errorf("模型返回空内容（finish=%s）", finish)
	}
	model := returnedModel
	if model == "" {
		model = c.Model
	}
	return Result{
		ReturnedModel: returnedModel,
		Content:       text,
		Usage:         usage,
		Latency:       time.Since(start),
		Model:         model,
	}, nil
}
