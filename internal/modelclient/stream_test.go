package modelclient

// Streaming reproduction tests. Guarded failures: (1) reasoning inlined as
// <think> blocks leaking into the visible deltas or the consolidated content,
// including a tag split across chunk boundaries; (2) a provider that ignores
// stream=true and answers a plain JSON body being silently treated as a
// stream; (3) streamed usage / model metadata not reaching the Result.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sse(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher := w.(http.Flusher)
	for _, f := range frames {
		fmt.Fprintf(w, "data: %s\n\n", f)
		flusher.Flush()
	}
}

func TestChatStreamOpenAIRoutesVisibleChunksAndStripsThink(t *testing.T) {
	// The think block spans chunk boundaries; nothing inside it may reach
	// onDelta, and the consolidated content must equal what the deltas sum to.
	frames := []string{
		`{"choices":[{"delta":{"content":"<thi"}}]}`,
		`{"choices":[{"delta":{"content":"nk>secret reasoning"}}]}`,
		`{"choices":[{"delta":{"content":"</think>{"}}]}`,
		`{"choices":[{"delta":{"content":"\"reply\":\"结论"}}]}`,
		`{"choices":[{"delta":{"content":"在此\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":7,"total_tokens":10}}`,
		`[DONE]`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatStreamRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			t.Errorf("stream flag not sent")
		}
		if req.ResponseFormat["type"] != "json_object" {
			t.Errorf("json mode lost in stream request")
		}
		sse(w, frames...)
	}))
	defer srv.Close()

	c, err := NewWithProvider(srv.URL, "k", "m", "openai")
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	res, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, func(s string) { seen.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	want := `{"reply":"结论在此"}`
	if seen.String() != want {
		t.Fatalf("deltas = %q, want %q", seen.String(), want)
	}
	if res.Content != want {
		t.Fatalf("content = %q, want %q", res.Content, want)
	}
	if res.Usage.TotalTokens != 10 || res.ReturnedModel != "" {
		t.Fatalf("usage=%+v model=%q", res.Usage, res.ReturnedModel)
	}
}

func TestChatStreamAnthropicCollectsTextDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req anthropicRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			t.Errorf("stream flag not sent")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, f := range []string{
			`{"type":"message_start","message":{"model":"claude-x","usage":{"input_tokens":11}}}`,
			`{"type":"ping"}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello "}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"world"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", f)
			flusher.Flush()
		}
	}))
	defer srv.Close()

	c, err := NewWithProvider(srv.URL, "k", "m", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	res, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, func(s string) { seen.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if seen.String() != "hello world" || res.Content != "hello world" {
		t.Fatalf("deltas=%q content=%q", seen.String(), res.Content)
	}
	if res.Model != "claude-x" || res.Usage.PromptTokens != 11 || res.Usage.CompletionTokens != 5 {
		t.Fatalf("model=%q usage=%+v", res.Model, res.Usage)
	}
}

func TestChatStreamRefusesNonStreamBody(t *testing.T) {
	// A gateway that ignores stream=true answers one plain JSON document.
	// Treating it as a stream would fake incremental output from a full
	// reply; the call must fail loudly instead.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"full reply"}}]}`)
	}))
	defer srv.Close()

	c, err := NewWithProvider(srv.URL, "k", "m", "openai")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, nil); err == nil {
		t.Fatal("non-SSE body accepted as a stream")
	}
}

func TestThinkFilterHoldsBackPartialTags(t *testing.T) {
	f := &thinkFilter{}
	out := f.feed("abc<th")
	if out != "abc" {
		t.Fatalf("partial opener leaked: %q", out)
	}
	if out := f.feed("ink>ok</thi"); out != "" {
		t.Fatalf("mid-stream = %q, want empty (partial closer must be held)", out)
	}
	if out := f.feed("nk>tail"); out != "tail" {
		t.Fatalf("tail = %q", out)
	}
}

// stream_options.include_usage 按规范会在 [DONE] 之前多发一帧 usage 有值、
// choices 为空数组的帧。空数组不是 nil——解析处只判了 != nil，于是
// Choices[0] 越界；控制台助手的回合 goroutine 没有 recover，整个控制面
// 进程退出。任何按规范实现的服务端（OpenAI 官方、DeepSeek、vLLM）都会
// 触发。finish 照常取自带 choices 的那一帧，usage 取空数组帧。
func TestChatStreamOpenAITakesUsageFromTheEmptyChoicesFrame(t *testing.T) {
	frames := []string{
		`{"choices":[{"delta":{"content":"结论"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":2,"total_tokens":13}}`,
		`[DONE]`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, frames...)
	}))
	defer srv.Close()

	c, err := NewWithProvider(srv.URL, "k", "m", "openai")
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	res, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, func(s string) { seen.WriteString(s) })
	if err != nil {
		t.Fatalf("usage 帧不能中断流：%v", err)
	}
	if seen.String() != "结论" || res.Content != "结论" {
		t.Fatalf("deltas/content = %q / %q, want 结论", seen.String(), res.Content)
	}
	if res.Usage.PromptTokens != 11 || res.Usage.CompletionTokens != 2 || res.Usage.TotalTokens != 13 {
		t.Fatalf("usage = %+v, want 11/2/13（取自空 choices 帧）", res.Usage)
	}
}
