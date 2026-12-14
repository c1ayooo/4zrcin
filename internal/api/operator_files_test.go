package api

// 4z: 操作员上传的文件（operator_files.go）。

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/decider"
)

func uploadBody(t *testing.T, field, name string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, form.FormDataContentType()
}

// 2026-12-14，操作员要求会话页的指挥官对话能上传文件。指挥官隔着控制面工作，没有
// 读本地文件的工具，所以文件除了落在项目目录，还要有它能调用的读取接口。这里锁住：
// 操作员上传后文件在项目目录、记录带读取路径；参与者面读得到、写与删不在；id 不是
// 本包生成的一律 404；内容永远按附件下发，不在控制台源上渲染成页面。
func TestOperatorFilesUploadReadAndParticipantBoundary(t *testing.T) {
	s, p := newBindingServer(t)
	text := []byte("目标清单\n10.0.0.1\n10.0.0.2\n")
	body, ctype := uploadBody(t, "file", "targets.txt", text)
	upload := httptest.NewRequest(http.MethodPost, "/api/files", body)
	upload.Header.Set("Content-Type", ctype)
	rec := serveMux(t, s, upload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var file operatorFileView
	if err := json.Unmarshal(rec.Body.Bytes(), &file); err != nil {
		t.Fatal(err)
	}
	if !operatorFileID(file.ID) || file.Name != "targets.txt" || file.Size != int64(len(text)) || len(file.SHA256) != 64 {
		t.Fatalf("record = %+v", file)
	}
	if file.Text != string(text) {
		t.Fatalf("small text file did not ride along: %q", file.Text)
	}
	// 落在项目目录：路径相对项目根，正文里带的就是它。
	if file.Path != operatorFilesDir+"/"+file.ID {
		t.Fatalf("path = %q", file.Path)
	}
	raw, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(file.Path)))
	if err != nil || !bytes.Equal(raw, text) {
		t.Fatalf("file on disk = %v %q", err, raw)
	}

	// 操作员面：列表、元数据、内容。
	list := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/files", nil))
	var listed struct {
		Files []operatorFileView `json:"files"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed.Files) != 1 || listed.Files[0].ID != file.ID {
		t.Fatalf("list = %d %s (%v)", list.Code, list.Body.String(), err)
	}
	content := serveMux(t, s, httptest.NewRequest(http.MethodGet, file.ContentURL, nil))
	if content.Code != http.StatusOK || !bytes.Equal(content.Body.Bytes(), text) {
		t.Fatalf("content: %d %q", content.Code, content.Body.String())
	}
	if got := content.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("content type = %q", got)
	}
	if got := content.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") || !strings.Contains(got, "targets.txt") {
		t.Fatalf("disposition = %q", got)
	}
	if content.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("content is sniffable: %v", content.Header())
	}

	// 参与者面（指挥官的 http 工具走这里）：读得到，写与删不存在。
	agent := http.NewServeMux()
	s.registerAgent(agent)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		agent.ServeHTTP(rec, req)
		return rec
	}
	if rec := serve(agentRequest(s, http.MethodGet, file.URL)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), file.ContentURL) {
		t.Fatalf("participant metadata: %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(agentRequest(s, http.MethodGet, file.ContentURL)); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), text) {
		t.Fatalf("participant content: %d %q", rec.Code, rec.Body.String())
	}
	// 写与删不在参与者面：路由没有挂，ServeMux 按同路径的其他方法答 405/404。
	for _, req := range []*http.Request{agentRequest(s, http.MethodPost, "/api/files"), agentRequest(s, http.MethodDelete, file.URL)} {
		rec := serve(req)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("participant %s answered %d %s", req.Method, rec.Code, rec.Body.String())
		}
	}

	// 删除后两边都是 404：记录先走，读不到就如实说没有。
	if rec := serveMux(t, s, httptest.NewRequest(http.MethodDelete, file.URL, nil)); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, file.URL, nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted file still answers %d", rec.Code)
	}
	if rec := serve(agentRequest(s, http.MethodGet, file.ContentURL)); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted file still answers on the participant face: %d", rec.Code)
	}
}

// A binary upload carries no inline text, and an id that is not one of ours
// never reaches the filesystem.
func TestOperatorFilesRefuseWhatTheyCannotRepresent(t *testing.T) {
	s, _ := newBindingServer(t)
	binary := []byte{0x00, 0x01, 0xff, 0xfe, 'P', 'K'}
	body, ctype := uploadBody(t, "file", "archive.zip", binary)
	req := httptest.NewRequest(http.MethodPost, "/api/files", body)
	req.Header.Set("Content-Type", ctype)
	rec := serveMux(t, s, req)
	var file operatorFileView
	if err := json.Unmarshal(rec.Body.Bytes(), &file); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	if file.Text != "" {
		t.Fatalf("binary file got inline text %q", file.Text)
	}
	// 只带基名：路径分隔符进不了文件名。
	traversal, tType := uploadBody(t, "file", "../../escape.sh", []byte("x"))
	req = httptest.NewRequest(http.MethodPost, "/api/files", traversal)
	req.Header.Set("Content-Type", tType)
	rec = serveMux(t, s, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &file); err != nil || file.Name != "escape.sh" {
		t.Fatalf("uploaded name = %q (%d)", file.Name, rec.Code)
	}
	for _, id := range []string{"..%2F..%2Fledger", "file_../../x", "file_ABCDEFG", "ledger", "file_"} {
		rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/files/"+id+"/content", nil))
		// 带分隔符的 id 被 ServeMux 规范化后重定向，落点没有文件；总之拿不到内容。
		if rec.Code == http.StatusOK {
			t.Fatalf("id %q reached a file: %q", id, rec.Body.String())
		}
	}
	// 不是 multipart 的请求体：400，不是 500。
	req = httptest.NewRequest(http.MethodPost, "/api/files", strings.NewReader("not a form"))
	req.Header.Set("Content-Type", "text/plain")
	if rec := serveMux(t, s, req); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-multipart upload answered %d %s", rec.Code, rec.Body.String())
	}
}

// 2026-12-14，操作员要求对话「在回复之前显示思考中」。发给指挥官的消息此前只落
// 账、不唤醒指挥官：回复要等下一次心跳。这里锁住：发给指挥官的下发立即排一轮
// 决策；指挥官暂停时唤醒不动作，消息照旧入账。
func TestCommanderDirectiveWakesTheDecider(t *testing.T) {
	s, _ := newBindingServer(t)
	installPostRecorder(s)
	r := decider.NewRunner(s.Store, nil, "")
	r.ModelName, r.Debounce, r.Heartbeat = "fixture", time.Millisecond, time.Hour
	rounds := make(chan struct{}, 4)
	r.Commander = func(context.Context, string, bool) (decider.RoundResult, error) {
		rounds <- struct{}{}
		return decider.RoundResult{}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Decider = r
	r.Start(ctx)

	send := func() int {
		t.Helper()
		rec := serveMux(t, s, httptest.NewRequest(http.MethodPost, "/api/directives", strings.NewReader(
			`{"text":"把日志审计也纳入范围","target":"commander","persistent":false,"steer":false,"idempotency_key":"k1"}`)))
		return rec.Code
	}
	if code := send(); code != http.StatusAccepted {
		t.Fatalf("directive answered %d", code)
	}
	select {
	case <-rounds:
	case <-time.After(5 * time.Second):
		t.Fatal("the directive did not start a commander round")
	}

	// 暂停：消息仍然入账（202），但不排决策。
	r.Pause()
	code := send()
	if code != http.StatusAccepted {
		t.Fatalf("directive while paused answered %d", code)
	}
	select {
	case <-rounds:
		t.Fatal("a paused commander was woken")
	case <-time.After(300 * time.Millisecond):
	}
}
