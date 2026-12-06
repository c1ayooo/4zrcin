package modelclient

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/testutil"
)

// 纯文本消息编出来的请求字节和从前一致：content 是字符串，不出现多段数组。
func TestPlainTextRequestBytesUnchangedOpenAI(t *testing.T) {
	var raw map[string]any
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("request body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-1",
			"choices": []map[string]any{{
				"message":       map[string]any{"content": "{}"},
				"finish_reason": "stop",
			}},
		})
	}))
	defer srv.Close()

	c, err := New(srv.URL, "sk", "m-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Chat(context.Background(), []Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "user text"},
	}); err != nil {
		t.Fatal(err)
	}
	messages, ok := raw["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages = %v", raw["messages"])
	}
	first := messages[0].(map[string]any)
	if first["role"] != "system" || first["content"] != "sys" {
		t.Fatalf("first message = %v, want string content", first)
	}
	if content, ok := first["content"].(string); !ok {
		t.Fatalf("content is not a JSON string: %v", first["content"])
	} else if content != "sys" {
		t.Fatalf("content = %q", content)
	}
}

// 同一条规则在 Anthropic 上成立：纯文本走字符串 content，system 拆出去。
func TestPlainTextRequestBytesUnchangedAnthropic(t *testing.T) {
	var raw map[string]any
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("request body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       "m-1",
			"content":     []map[string]any{{"type": "text", "text": "{}"}},
			"usage":       map[string]any{"input_tokens": 1, "output_tokens": 1},
			"stop_reason": "end_turn",
		})
	}))
	defer srv.Close()

	c, err := NewWithProvider(srv.URL, "sk", "m-1", ProviderAnthropic)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Chat(context.Background(), []Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "user text"},
	}); err != nil {
		t.Fatal(err)
	}
	messages := raw["messages"].([]any)
	first := messages[0].(map[string]any)
	if first["role"] != "user" {
		t.Fatalf("first role = %v", first["role"])
	}
	if content, ok := first["content"].(string); !ok || content != "user text" {
		t.Fatalf("anthropic plain content = %v, want the string", first["content"])
	}
	if raw["system"] != "sys" {
		t.Fatalf("system = %v", raw["system"])
	}
}

// 带图片的多段内容：OpenAI 是 content 数组，文本段加 image_url（data URL 内联）。
func TestImagePartsShapeOpenAI(t *testing.T) {
	var raw map[string]any
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-1",
			"choices": []map[string]any{{
				"message":       map[string]any{"content": "{}"},
				"finish_reason": "stop",
			}},
		})
	}))
	defer srv.Close()

	c, err := New(srv.URL, "sk", "m-1")
	if err != nil {
		t.Fatal(err)
	}
	msgs := []Message{{
		Role:    "user",
		Content: "这张截图里是什么",
		Parts: []Part{
			{Image: &Image{MIME: "image/png", Data: []byte{0x89, 0x50, 0x4E, 0x47}}},
			{Text: "补充说明"},
		},
	}}
	if _, err := c.Chat(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}
	messages := raw["messages"].([]any)
	only := messages[0].(map[string]any)
	parts, ok := only["content"].([]any)
	if !ok {
		t.Fatalf("content = %v, want a part array", only["content"])
	}
	if len(parts) != 3 {
		t.Fatalf("parts = %v, want text + image + text", parts)
	}
	if parts[0].(map[string]any)["type"] != "text" || parts[0].(map[string]any)["text"] != "这张截图里是什么" {
		t.Fatalf("leading text part = %v", parts[0])
	}
	image := parts[1].(map[string]any)
	if image["type"] != "image_url" {
		t.Fatalf("image part type = %v", image["type"])
	}
	url := image["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Fatalf("image url = %q, want an inline data URL", url)
	}
	if !strings.HasSuffix(url, encodeBase64([]byte{0x89, 0x50, 0x4E, 0x47})) {
		t.Fatalf("image payload lost: %q", url)
	}
	if parts[2].(map[string]any)["text"] != "补充说明" {
		t.Fatalf("trailing text part = %v", parts[2])
	}
}

// Anthropic 的多段形状：content 数组里 image 用 base64 source，带 media_type。
func TestImagePartsShapeAnthropic(t *testing.T) {
	var raw map[string]any
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       "m-1",
			"content":     []map[string]any{{"type": "text", "text": "{}"}},
			"usage":       map[string]any{"input_tokens": 1, "output_tokens": 1},
			"stop_reason": "end_turn",
		})
	}))
	defer srv.Close()

	c, err := NewWithProvider(srv.URL, "sk", "m-1", ProviderAnthropic)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []Message{{
		Role:    "user",
		Content: "看图",
		Parts:   []Part{{Image: &Image{MIME: "image/jpeg", Data: []byte{0xFF, 0xD8, 0xFF}}}},
	}}
	if _, err := c.Chat(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}
	parts := raw["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("parts = %v", parts)
	}
	if parts[0].(map[string]any)["text"] != "看图" {
		t.Fatalf("text part = %v", parts[0])
	}
	image := parts[1].(map[string]any)
	if image["type"] != "image" {
		t.Fatalf("image part type = %v", image["type"])
	}
	source := image["source"].(map[string]any)
	if source["type"] != "base64" || source["media_type"] != "image/jpeg" {
		t.Fatalf("image source = %v", source)
	}
	if source["data"] != encodeBase64([]byte{0xFF, 0xD8, 0xFF}) {
		t.Fatalf("image data = %v", source["data"])
	}
}

// 只有图片没有正文的用户消息也要发得出去：跳过空文本的规则不能吞掉图片段。
func TestImageOnlyMessageIsSent(t *testing.T) {
	var raw map[string]any
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-1",
			"choices": []map[string]any{{
				"message":       map[string]any{"content": "{}"},
				"finish_reason": "stop",
			}},
		})
	}))
	defer srv.Close()

	c, err := New(srv.URL, "sk", "m-1")
	if err != nil {
		t.Fatal(err)
	}
	msgs := []Message{{
		Role:  "user",
		Parts: []Part{{Image: &Image{MIME: "image/png", Data: []byte("img")}}},
	}}
	if _, err := c.Chat(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}
	parts := raw["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["type"] != "image_url" {
		t.Fatalf("parts = %v, want the single image", parts)
	}
}

// 流式路径同样携带多段内容（签名与文本行为不变）；纯文本流的字节也不变。
func TestStreamCarriesImageParts(t *testing.T) {
	var raw map[string]any
	body := "data: {\"model\":\"m-1\",\"choices\":[{\"delta\":{\"content\":\"{}\"},\"finish_reason\":\"stop\"}]}\n\ndata: {\"usage\":{\"total_tokens\":3}}\n\ndata: [DONE]\n\n"
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c, err := New(srv.URL, "sk", "m-1")
	if err != nil {
		t.Fatal(err)
	}
	msgs := []Message{{
		Role:  "user",
		Parts: []Part{{Image: &Image{MIME: "image/png", Data: []byte("img")}}},
	}}
	if _, err := c.ChatStream(context.Background(), msgs, func(string) {}); err != nil {
		t.Fatal(err)
	}
	parts := raw["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["type"] != "image_url" {
		t.Fatalf("stream parts = %v", parts)
	}
}

// 非法形状在请求前拒绝：没数据的图、非图片 MIME、空段。
func TestMalformedPartsAreRejected(t *testing.T) {
	c, err := New("http://unused.test", "sk", "m-1")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]Part{
		"无数据":     {{Image: &Image{MIME: "image/png", Data: nil}}},
		"无MIME":   {{Image: &Image{Data: []byte("x")}}},
		"非图片MIME": {{Image: &Image{MIME: "application/pdf", Data: []byte("x")}}},
		"空段":      {{}},
	}
	for name, parts := range cases {
		msgs := []Message{{Role: "user", Content: "x", Parts: parts}}
		if _, err := c.Chat(context.Background(), msgs); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
