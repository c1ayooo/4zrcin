package modelclient

// 多段内容：把一张截图和它的说明文字放进同一条消息。两家协议的形状各自落：
// OpenAI 用 content 数组 + image_url（data URL 内联），Anthropic 用 content
// 数组 + base64 source（media_type 标注）。只带文本的消息不走这条路——线上
// 仍是纯字符串 content，请求字节与从前一致；流式与非流式共用同一组构造器。
//
// 字段拼写对照（proto 风格的拼写不在这里出现，这是两家 API 自己的线格式）：
// OpenAI: [{"type":"text","text":…},{"type":"image_url","image_url":{"url":"data:image/png;base64,…"}}]
// Anthropic: [{"type":"text","text":…},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"…"}}]

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// Image is one inline image: a MIME type and the raw bytes.
type Image struct {
	MIME string
	Data []byte
}

// Part is one segment of a multi-part message: either text or an image.
type Part struct {
	Text  string
	Image *Image
}

// OpenAI wire types. Content 为字符串时与旧结构的字节一致。
type openAIMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

// openAIWireMessages shapes a transcript for the chat-completions wire. A
// message without parts keeps its string content, so a text-only request
// encodes byte-for-byte as before.
func openAIWireMessages(msgs []Message) ([]openAIMessage, error) {
	out := make([]openAIMessage, 0, len(msgs))
	for _, m := range msgs {
		content, err := openAIWireContent(m)
		if err != nil {
			return nil, err
		}
		out = append(out, openAIMessage{Role: m.Role, Content: content})
	}
	return out, nil
}

func openAIWireContent(m Message) (any, error) {
	if len(m.Parts) == 0 {
		return m.Content, nil
	}
	if err := validateParts(m.Parts); err != nil {
		return nil, err
	}
	parts := make([]openAIContentPart, 0, len(m.Parts)+1)
	if strings.TrimSpace(m.Content) != "" {
		parts = append(parts, openAIContentPart{Type: "text", Text: m.Content})
	}
	for _, p := range m.Parts {
		if p.Image != nil {
			parts = append(parts, openAIContentPart{
				Type:     "image_url",
				ImageURL: &openAIImageURL{URL: imageDataURL(p.Image)},
			})
			continue
		}
		parts = append(parts, openAIContentPart{Type: "text", Text: p.Text})
	}
	return parts, nil
}

// Anthropic wire types.
type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicContentPart struct {
	Type   string                `json:"type"`
	Text   string                `json:"text,omitempty"`
	Source *anthropicImageSource `json:"source,omitempty"`
}

type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// anthropicWireContent mirrors openAIWireContent for the Messages API.
func anthropicWireContent(m Message) (any, error) {
	if len(m.Parts) == 0 {
		return m.Content, nil
	}
	if err := validateParts(m.Parts); err != nil {
		return nil, err
	}
	parts := make([]anthropicContentPart, 0, len(m.Parts)+1)
	if strings.TrimSpace(m.Content) != "" {
		parts = append(parts, anthropicContentPart{Type: "text", Text: m.Content})
	}
	for _, p := range m.Parts {
		if p.Image != nil {
			parts = append(parts, anthropicContentPart{
				Type: "image",
				Source: &anthropicImageSource{
					Type:      "base64",
					MediaType: p.Image.MIME,
					Data:      encodeBase64(p.Image.Data),
				},
			})
			continue
		}
		parts = append(parts, anthropicContentPart{Type: "text", Text: p.Text})
	}
	return parts, nil
}

// anthropicTurns shapes a transcript for the Messages API: system pulled out,
// same-role turns merged, user first. It is shared by the streaming and
// non-streaming paths. Merging two plain text turns concatenates their strings
// exactly as before; a turn carrying parts is merged as a part list instead.
func anthropicTurns(msgs []Message) (system string, turns []anthropicMessage, err error) {
	var systemParts []string
	for _, m := range msgs {
		content := strings.TrimSpace(m.Content)
		role := strings.ToLower(strings.TrimSpace(m.Role))
		switch role {
		case "system", "developer":
			// The system slot is text-only: an image does not belong there in
			// either API, and the decider never puts one there.
			if content != "" {
				systemParts = append(systemParts, m.Content)
			}
		case "assistant", "user":
			if content == "" && len(m.Parts) == 0 {
				continue
			}
			if n := len(turns); n > 0 && turns[n-1].Role == role {
				merged, mergeErr := mergeAnthropicContent(turns[n-1].Content, m)
				if mergeErr != nil {
					return "", nil, mergeErr
				}
				turns[n-1].Content = merged
				continue
			}
			wire, wireErr := anthropicWireContent(m)
			if wireErr != nil {
				return "", nil, wireErr
			}
			turns = append(turns, anthropicMessage{Role: role, Content: wire})
		}
	}
	if len(turns) == 0 {
		return "", nil, fmt.Errorf("空对话：没有 user/assistant 消息")
	}
	// The Messages API starts with a user turn; this only protects an odd
	// transcript from a confusing 400.
	if turns[0].Role != "user" {
		turns = append([]anthropicMessage{{Role: "user", Content: "(continue)"}}, turns...)
	}
	return strings.Join(systemParts, "\n\n"), turns, nil
}

// mergeAnthropicContent folds one more message into the previous same-role
// turn. Two plain strings concatenate (the historic bytes); anything carrying
// parts becomes a part list.
func mergeAnthropicContent(prev any, m Message) (any, error) {
	if text, isText := prev.(string); isText && len(m.Parts) == 0 {
		return text + "\n\n" + m.Content, nil
	}
	prevParts, err := anthropicPartsOf(prev)
	if err != nil {
		return nil, err
	}
	next, err := anthropicWireContent(m)
	if err != nil {
		return nil, err
	}
	nextParts, err := anthropicPartsOf(next)
	if err != nil {
		return nil, err
	}
	return append(append([]anthropicContentPart{}, prevParts...), nextParts...), nil
}

// anthropicPartsOf renders a turn's content as its part list, so a merge can
// append to either spelling.
func anthropicPartsOf(content any) ([]anthropicContentPart, error) {
	switch value := content.(type) {
	case string:
		return []anthropicContentPart{{Type: "text", Text: value}}, nil
	case []anthropicContentPart:
		return value, nil
	default:
		return nil, fmt.Errorf("模型消息内容形状不可识别")
	}
}

func validateParts(parts []Part) error {
	for i, p := range parts {
		if p.Image != nil {
			if strings.TrimSpace(p.Image.MIME) == "" {
				return fmt.Errorf("第 %d 段图片缺少 MIME 类型", i+1)
			}
			if !strings.HasPrefix(strings.ToLower(p.Image.MIME), "image/") {
				return fmt.Errorf("第 %d 段不是图片 MIME：%s", i+1, p.Image.MIME)
			}
			if len(p.Image.Data) == 0 {
				return fmt.Errorf("第 %d 段图片没有数据", i+1)
			}
			continue
		}
		if strings.TrimSpace(p.Text) == "" {
			return fmt.Errorf("第 %d 段内容为空", i+1)
		}
	}
	return nil
}

func imageDataURL(img *Image) string {
	return "data:" + img.MIME + ";base64," + encodeBase64(img.Data)
}

func encodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}
