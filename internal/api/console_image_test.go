package api

// 图片输入的回归：操作员把截图丢给助手，图片以多段内容的图像段进模型请求，
// 不再写成「未读取」；同一张图只带一次；非图片二进制维持现状；上传按内容
// 识别图片 MIME。

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/store"
)

var pngMagic = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01, 0x02}

// consoleImageTestServer 在 consoleTestServer 的骨架上捕获模型请求体。
func consoleImageTestServer(t *testing.T, reply string) (*Server, *httptest.Server, string, *[]byte) {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	s := New(st, nil, dataDir, caseRoot)
	var captured []byte
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(io.LimitReader(r.Body, 8<<20))
		w.Header().Set("Content-Type", "text/event-stream")
		frame, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}},
		})
		_, _ = w.Write([]byte("data: " + string(frame) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(modelSrv.Close)
	s.ModelClient = func() (*modelclient.Client, error) {
		return modelclient.NewWithProvider(modelSrv.URL, "k", "m", "openai")
	}
	mux := http.NewServeMux()
	s.Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, ts, caseRoot, &captured
}

// 截图附件进模型请求的图像段（data URL 内联），附件块不再写「未读取」。
func TestConsoleImageAttachmentReachesTheModelRequest(t *testing.T) {
	s, ts, caseRoot, captured := consoleImageTestServer(t, `{"reply":"看到了。"}`)
	rel := "_console/uploads/shot.png"
	abs := filepath.Join(caseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, pngMagic, 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"text":"这张截图里是什么","attachments":[{"path":"` + rel + `","name":"shot.png","mime":"image/png","bytes":11}]}`
	runID := postConsoleMessage(t, ts, body)
	if run := waitRoundSettled(t, s, runID); run.Status != model.RunDone {
		t.Fatalf("round = %+v", run)
	}

	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(*captured, &req); err != nil {
		t.Fatalf("model request is not JSON: %v", err)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("messages = %d", len(req.Messages))
	}
	var parts []map[string]any
	if err := json.Unmarshal(req.Messages[1].Content, &parts); err != nil {
		t.Fatalf("user content = %s, want a part array", req.Messages[1].Content)
	}
	if parts[0]["type"] != "text" {
		t.Fatalf("first part = %v, want the prompt text", parts[0])
	}
	var found bool
	for _, part := range parts {
		if part["type"] != "image_url" {
			continue
		}
		url := part["image_url"].(map[string]any)["url"].(string)
		if !strings.HasPrefix(url, "data:image/png;base64,") {
			t.Fatalf("image url = %q", url)
		}
		if !strings.HasSuffix(url, base64.StdEncoding.EncodeToString(pngMagic)) {
			t.Fatalf("image payload lost: %q", url)
		}
		found = true
	}
	if !found {
		t.Fatalf("no image part in %v", parts)
	}

	// 账本诚实：输入行记录了图片已附带，且不再声称未读取。
	inputLine := ""
	for _, ev := range journalKinds(t, s, runID) {
		if ev["kind"] == "input" {
			inputLine, _ = ev["text"].(string)
		}
	}
	if !strings.Contains(inputLine, "shot.png") || !strings.Contains(inputLine, "已作为图像内容附带") {
		t.Fatalf("journal input lost the image record: %q", inputLine)
	}
	if strings.Contains(inputLine, "未读取") {
		t.Fatalf("journal still claims the image was unread: %q", inputLine)
	}
}

// 同一附件路径被引用两次：图像段只有一份，账本里写明合并。
func TestConsoleDuplicateImageRidesOnce(t *testing.T) {
	s, ts, caseRoot, captured := consoleImageTestServer(t, `{"reply":"ok"}`)
	rel := "_console/uploads/dup.png"
	abs := filepath.Join(caseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, pngMagic, 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"text":"看两次","attachments":[` +
		`{"path":"` + rel + `","name":"dup.png","mime":"image/png","bytes":11},` +
		`{"path":"` + rel + `","name":"dup.png","mime":"image/png","bytes":11}]}`
	runID := postConsoleMessage(t, ts, body)
	waitRoundSettled(t, s, runID)

	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(*captured, &req); err != nil {
		t.Fatal(err)
	}
	var parts []map[string]any
	if err := json.Unmarshal(req.Messages[1].Content, &parts); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, part := range parts {
		if part["type"] == "image_url" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("image parts = %d, want 1 (同一张图只带一次)", count)
	}
}

// 非图片二进制维持现状：附件块仍写「未读取」，模型请求的 user content 是纯
// 字符串，没有图像段。
func TestConsoleNonImageBinaryStaysUnread(t *testing.T) {
	s, ts, caseRoot, captured := consoleImageTestServer(t, `{"reply":"ok"}`)
	rel := "_console/uploads/blob.bin"
	abs := filepath.Join(caseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"text":"这是什么","attachments":[{"path":"` + rel + `","name":"blob.bin","mime":"application/octet-stream","bytes":3}]}`
	runID := postConsoleMessage(t, ts, body)
	waitRoundSettled(t, s, runID)

	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(*captured, &req); err != nil {
		t.Fatal(err)
	}
	var userText string
	if err := json.Unmarshal(req.Messages[1].Content, &userText); err != nil {
		t.Fatalf("user content = %s, want a plain string", req.Messages[1].Content)
	}
	if !strings.Contains(userText, "二进制内容未读取") {
		t.Fatalf("binary attachment line missing: %q", userText)
	}

	inputLine := ""
	for _, ev := range journalKinds(t, s, runID) {
		if ev["kind"] == "input" {
			inputLine, _ = ev["text"].(string)
		}
	}
	if !strings.Contains(inputLine, "二进制内容未读取") {
		t.Fatalf("journal lost the binary line: %q", inputLine)
	}
}

// 超限的图片附件在创建回合前拒绝（8 MiB 上限不变）。
func TestConsoleImageAttachmentOversizeRefused(t *testing.T) {
	_, ts, caseRoot, _ := consoleImageTestServer(t, `{"reply":"ok"}`)
	rel := "_console/uploads/big.png"
	abs := filepath.Join(caseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, append(pngMagic, make([]byte, 8<<20)...), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"text":"看大图","attachments":[{"path":"` + rel + `","name":"big.png","mime":"image/png","bytes":8388619}]}`
	req, _ := http.NewRequest("POST", ts.URL+"/api/console/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversize image = %d %s, want 400", resp.StatusCode, readRespBody(resp))
	}
}

// 上传按内容识别图片：声明 octet-stream 的 PNG 改记 image/png；文本与真正的
// 二进制维持声明值。
func TestUploadSniffsImageMIME(t *testing.T) {
	_, ts, _ := consoleTestServer(t, "")
	parts := []struct {
		name     string
		content  []byte
		declared string
		want     string
	}{
		{"png-as-octet.bin", pngMagic, "application/octet-stream", "image/png"},
		{"jpeg-as-octet.bin", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}, "application/octet-stream", "image/jpeg"},
		{"png-declared.bin", pngMagic, "application/octet-stream", "image/png"},
		{"text-stays.txt", []byte("hello"), "application/octet-stream", "application/octet-stream"},
	}
	var body strings.Builder
	for i, p := range parts {
		if i == 0 {
			body.WriteString("--B\r\n")
		} else {
			body.WriteString("\r\n--B\r\n")
		}
		body.WriteString("Content-Disposition: form-data; name=\"files\"; filename=\"" + p.name + "\"\r\n")
		body.WriteString("Content-Type: " + p.declared + "\r\n\r\n")
		body.Write(p.content)
	}
	body.WriteString("\r\n--B--\r\n")
	req, _ := http.NewRequest("POST", ts.URL+"/api/uploads", strings.NewReader(body.String()))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=B")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload = %d %s", resp.StatusCode, readRespBody(resp))
	}
	var out struct {
		Files []uploadedFile `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != len(parts) {
		t.Fatalf("files = %d, want %d", len(out.Files), len(parts))
	}
	for i, p := range parts {
		if got := out.Files[i].MIME; got != p.want {
			t.Fatalf("%s mime = %q, want %q", p.name, got, p.want)
		}
	}
}

func readRespBody(resp *http.Response) string {
	var buf strings.Builder
	data := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(data)
		buf.Write(data[:n])
		if err != nil {
			break
		}
	}
	return buf.String()
}
