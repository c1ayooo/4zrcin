package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zops/ops/transfer"
	"github.com/c1ayooo/4zrcin/internal/ws"
	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/aop/pty"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// transferNode is a loopback AOP host standing in for the node's file source.
// It reads the one-time ticket it is handed, so the test sees exactly what the
// control plane sent (direction, path, declared size) and replays the frames a
// real upload/download would produce.
type transferNode struct {
	mu           sync.Mutex
	tickets      []transfer.Task
	opens        []*pty.Open
	frames       []transfer.Frame
	data         []byte
	abortFailure *transfer.Failure
	doneBytes    *int64
}

func (n *transferNode) recordTicket(node *pty.Open) transfer.Task {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.opens = append(n.opens, node)
	var task transfer.Task
	if len(node.Args) == 1 {
		if raw, err := os.ReadFile(node.Args[0]); err == nil {
			_ = json.Unmarshal(raw, &task)
			n.tickets = append(n.tickets, task)
		}
	}
	return task
}

func (n *transferNode) addFrame(frame transfer.Frame) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if frame.Type == transfer.FrameData {
		n.data = append(n.data, frame.Payload...)
	}
	n.frames = append(n.frames, frame)
}

func (n *transferNode) snapshot() ([]transfer.Frame, []byte, []transfer.Task, []*pty.Open) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]transfer.Frame(nil), n.frames...), append([]byte(nil), n.data...),
		append([]transfer.Task(nil), n.tickets...), append([]*pty.Open(nil), n.opens...)
}

func transferHost(t *testing.T, node *transferNode) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cyber.rpc.agent.AgentService/ListAgents" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"agents":[{"hello":{"nodeId":"0123456789abcdef0123456789abcdef","name":"local"}}]}`))
			return
		}
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		send := func(msg *pty.ProtocolMessage) {
			payload, _ := anypb.New(msg)
			raw, _ := proto.Marshal(&pb.Envelope{Id: msgStream(msg), Payload: payload})
			_ = conn.WriteBinary(raw)
		}
		var pending []byte
		var uploadTotal int64
		var task transfer.Task
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(raw, &env) != nil || env.Payload == nil {
				continue
			}
			var msg pty.ProtocolMessage
			if env.Payload.UnmarshalTo(&msg) != nil {
				continue
			}
			switch v := msg.Message.(type) {
			case *pty.ProtocolMessage_Open:
				stream := v.Open.GetStreamId()
				task = node.recordTicket(v.Open)
				send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Opened{Opened: &pty.Opened{StreamId: stream}}})
				if task.Direction == transfer.Download {
					done := int64(11)
					if node.doneBytes != nil {
						done = *node.doneBytes
					}
					send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Output{Output: &pty.Output{
						StreamId: stream, Data: transferFrames(
							metaFrame(t, 11), dataFrame(t, []byte("hello world")),
							progressFrame(t, 11, 11), doneFrame(t, done, task.Path),
						),
					}}})
				}
			case *pty.ProtocolMessage_Input:
				stream := v.Input.GetStreamId()
				pending = append(pending, v.Input.GetData()...)
				for {
					frame, rest, ok := nextTransferFrame(pending)
					if !ok {
						break
					}
					pending = rest
					node.addFrame(frame)
					switch frame.Type {
					case transfer.FrameData:
						uploadTotal += int64(len(frame.Payload))
					case transfer.FrameFinish:
						send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Output{Output: &pty.Output{
							StreamId: stream, Data: transferFrames(
								progressFrame(t, uploadTotal, task.Size), doneFrame(t, uploadTotal, task.Path),
							),
						}}})
					case transfer.FrameAbort:
						failure := transfer.Failure{Code: transfer.CodeAborted, Message: "上传已取消"}
						if len(frame.Payload) > 0 {
							_ = json.Unmarshal(frame.Payload, &failure)
						}
						if node.abortFailure != nil {
							failure = *node.abortFailure
						}
						send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Output{Output: &pty.Output{
							StreamId: stream, Data: transferFrames(failureFrame(t, failure.Code, failure.Message)),
						}}})
					}
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func nextTransferFrame(buffer []byte) (transfer.Frame, []byte, bool) {
	if len(buffer) < 5 {
		return transfer.Frame{}, buffer, false
	}
	size := int(binary.BigEndian.Uint32(buffer[1:5]))
	if size > transfer.MaxFramePayload {
		return transfer.Frame{}, buffer, false
	}
	if len(buffer) < 5+size {
		return transfer.Frame{}, buffer, false
	}
	return transfer.Frame{Type: buffer[0], Payload: append([]byte(nil), buffer[5:5+size]...)}, buffer[5+size:], true
}

func transferFrames(frames ...[]byte) []byte {
	var out bytes.Buffer
	for _, frame := range frames {
		out.Write(frame)
	}
	return out.Bytes()
}

func metaFrame(t *testing.T, size int64) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := transfer.JSONFrame(&buffer, transfer.FrameMeta, transfer.Meta{Size: size}); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func progressFrame(t *testing.T, sent, total int64) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := transfer.JSONFrame(&buffer, transfer.FrameProgress, transfer.Progress{Sent: sent, Total: total}); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func dataFrame(t *testing.T, data []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := transfer.WriteFrame(&buffer, transfer.FrameData, data); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func doneFrame(t *testing.T, count int64, path string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := transfer.JSONFrame(&buffer, transfer.FrameDone, transfer.Done{Bytes: count, Path: path}); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func failureFrame(t *testing.T, code, message string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := transfer.JSONFrame(&buffer, transfer.FrameError, transfer.Failure{Code: code, Message: message}); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func transferURL(t *testing.T, serverURL, id string, query url.Values) string {
	t.Helper()
	return "ws" + strings.TrimPrefix(serverURL, "http") + "/api/ops/connections/" + id + "/files/transfer?" + query.Encode()
}

func openTransferWS(t *testing.T, s *Server, rowID string, query url.Values) *ws.Conn {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	front := httptest.NewServer(mux)
	t.Cleanup(front.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := ws.Dial(ctx, transferURL(t, front.URL, rowID, query), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

type transferRead struct {
	events map[string]opsTransferEvent
	data   []byte
}

// readTransfer reads browser frames until one of the terminal event types
// arrives. Binary messages are file content; text messages are JSON events.
func readTransfer(t *testing.T, conn *ws.Conn, terminal ...string) transferRead {
	t.Helper()
	result := transferRead{events: map[string]opsTransferEvent{}}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		op, payload, err := conn.ReadMessageType()
		if err != nil {
			if strings.Contains(err.Error(), "timeout") {
				continue
			}
			t.Fatalf("读取传输事件失败: %v", err)
		}
		if op == ws.OpText {
			var event opsTransferEvent
			if err := json.Unmarshal(payload, &event); err != nil {
				t.Fatalf("事件不是 JSON: %q", payload)
			}
			result.events[event.Type] = event
			for _, want := range terminal {
				if event.Type == want {
					return result
				}
			}
			continue
		}
		result.data = append(result.data, payload...)
	}
	t.Fatalf("没有等到终止事件 %v（已收到 %v）", terminal, result.events)
	return result
}

func TestOpsTransferUploadBridgesChunksAndAccounts(t *testing.T) {
	node := &transferNode{}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"upload"}, "path": {"/incoming.txt"}, "size": {"10"}}
	conn := openTransferWS(t, s, row.ID, query)

	ready := readTransfer(t, conn, "ready")
	if ready.events["ready"].Max != transfer.MaxFileBytes || ready.events["ready"].Path != "/incoming.txt" {
		t.Fatalf("就绪事件不对: %+v", ready.events["ready"])
	}
	if err := conn.WriteBinary([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteBinary([]byte("world")); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage([]byte(`{"type":"finish"}`)); err != nil {
		t.Fatal(err)
	}
	result := readTransfer(t, conn, "done")
	if result.events["done"].Bytes != 10 || result.events["done"].Path != "/incoming.txt" {
		t.Fatalf("完成事件不对: %+v", result.events["done"])
	}
	waitForAction(t, s, "ops_file_upload", "bytes=10 ok")
	for _, action := range allActions(s) {
		if action.Kind == "ops_file_upload" {
			if !strings.Contains(action.Text, "path=/incoming.txt") || strings.Contains(action.Text, "hello") {
				t.Fatalf("上传记账泄露内容或缺少路径: %q", action.Text)
			}
		}
	}
	frames, data, tickets, opens := node.snapshot()
	if len(tickets) != 1 || tickets[0].Direction != transfer.Upload || tickets[0].Path != "/incoming.txt" || tickets[0].Size != 10 {
		t.Fatalf("节点票据不对: %+v", tickets)
	}
	if len(opens) != 1 || opens[0].Kind != "file" || opens[0].Singleton ||
		opens[0].Cols != 0 || opens[0].Rows != 0 {
		t.Fatalf("节点打开参数不对（file 会话不应带终端尺寸）: %+v", opens)
	}
	if string(data) != "helloworld" {
		t.Fatalf("节点收到的内容不对: %q", data)
	}
	var types []byte
	for _, frame := range frames {
		types = append(types, frame.Type)
	}
	if !bytes.Equal(types, []byte{transfer.FrameBegin, transfer.FrameData, transfer.FrameData, transfer.FrameFinish}) {
		t.Fatalf("节点收到的帧序列不对: %v", types)
	}
}

func TestOpsTransferDownloadStreamsMetaDataAndDone(t *testing.T) {
	node := &transferNode{}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"download"}, "path": {"/outgoing.txt"}}
	conn := openTransferWS(t, s, row.ID, query)

	result := readTransfer(t, conn, "done")
	if string(result.data) != "hello world" {
		t.Fatalf("下载内容不对: %q", result.data)
	}
	if result.events["meta"].Size != 11 || result.events["progress"].Sent != 11 || result.events["done"].Bytes != 11 {
		t.Fatalf("下载事件不对: %+v", result.events)
	}
	waitForAction(t, s, "ops_file_download", "bytes=11 ok")
	if _, _, tickets, _ := node.snapshot(); len(tickets) != 1 || tickets[0].Direction != transfer.Download {
		t.Fatalf("下载票据不对: %+v", tickets)
	}
}

// A node that reports a different byte count than its Meta must not be
// accounted as a successful download.
func TestOpsTransferRejectsADoneSizeThatDisagreesWithMeta(t *testing.T) {
	short := int64(10)
	node := &transferNode{doneBytes: &short}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"download"}, "path": {"/shrunk.txt"}}
	conn := openTransferWS(t, s, row.ID, query)
	result := readTransfer(t, conn, "error")
	if result.events["error"].Code != transfer.CodeFailed || !strings.Contains(result.events["error"].Message, "不一致") {
		t.Fatalf("完成字节数不一致没有按失败收尾: %+v", result.events["error"])
	}
	waitForAction(t, s, "ops_file_download", "failed")
}

func TestOpsTransferAbortRecordsTheDirectionAndBytes(t *testing.T) {
	node := &transferNode{}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"upload"}, "path": {"/aborted.txt"}, "size": {"10"}}
	conn := openTransferWS(t, s, row.ID, query)
	readTransfer(t, conn, "ready")
	if err := conn.WriteBinary([]byte("12345")); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage([]byte(`{"type":"abort"}`)); err != nil {
		t.Fatal(err)
	}
	result := readTransfer(t, conn, "error")
	if result.events["error"].Code != transfer.CodeAborted {
		t.Fatalf("取消事件不对: %+v", result.events["error"])
	}
	waitForAction(t, s, "ops_file_upload", "aborted")
	for _, action := range allActions(s) {
		if action.Kind == "ops_file_upload" && !strings.Contains(action.Text, "bytes=5") {
			t.Fatalf("取消记账没有字节数: %q", action.Text)
		}
	}
}

// If the node cannot remove its temporary file, the operator must see the
// residual code and path, and the ledger must not say plainly aborted.
func TestOpsTransferReportsATemporaryFileThatCouldNotBeRemoved(t *testing.T) {
	node := &transferNode{abortFailure: &transfer.Failure{
		Code: transfer.CodeResidual, Message: "上传已取消；临时文件 /.zrcin-dead.part 未能删除（权限），请在目标上按此路径清理",
	}}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"upload"}, "path": {"/residual.txt"}, "size": {"10"}}
	conn := openTransferWS(t, s, row.ID, query)
	readTransfer(t, conn, "ready")
	if err := conn.WriteBinary([]byte("123")); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage([]byte(`{"type":"abort"}`)); err != nil {
		t.Fatal(err)
	}
	result := readTransfer(t, conn, "error")
	if result.events["error"].Code != transfer.CodeResidual || !strings.Contains(result.events["error"].Message, ".zrcin-dead.part") {
		t.Fatalf("残留临时文件没有被如实告知: %+v", result.events["error"])
	}
	waitForAction(t, s, "ops_file_upload", "failed:residual")
}

// The bridge must not send a chunk that exceeds the declared size to the node;
// the node still owns the cleanup and the named rejection.
func TestOpsTransferRejectsContentOverTheDeclaredSize(t *testing.T) {
	node := &transferNode{}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"upload"}, "path": {"/small.txt"}, "size": {"4"}}
	conn := openTransferWS(t, s, row.ID, query)
	readTransfer(t, conn, "ready")
	if err := conn.WriteBinary([]byte("12345")); err != nil {
		t.Fatal(err)
	}
	result := readTransfer(t, conn, "error")
	if result.events["error"].Code != transfer.CodeTooLarge {
		t.Fatalf("超限事件不对: %+v", result.events["error"])
	}
	waitForAction(t, s, "ops_file_upload", "failed:too_large")
	if _, data, _, _ := node.snapshot(); len(data) != 0 {
		t.Fatalf("超限内容仍被送给节点: %q", data)
	}
}

func TestOpsTransferDisconnectIsRecordedAsAborted(t *testing.T) {
	node := &transferNode{}
	host := transferHost(t, node)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	query := url.Values{"node": {"lab"}, "direction": {"upload"}, "path": {"/cut.txt"}, "size": {"10"}}
	conn := openTransferWS(t, s, row.ID, query)
	readTransfer(t, conn, "ready")
	if err := conn.WriteBinary([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	waitForAction(t, s, "ops_file_upload", "aborted")
	for _, action := range allActions(s) {
		if action.Kind == "ops_file_upload" && !strings.Contains(action.Text, "bytes=3") {
			t.Fatalf("断开记账字节数不对: %q", action.Text)
		}
	}
}

func TestOpsTransferRefusesBadRequestBeforeUpgrade(t *testing.T) {
	host := transferHost(t, &transferNode{})
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	oversize := strconv.FormatInt(transfer.MaxFileBytes+1, 10)
	rec := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/files/transfer?node=lab&direction=upload&path=%2Fbig&size="+oversize, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "文件大小") {
		t.Fatalf("超过上限的上传没有拒绝: %d %s", rec.Code, rec.Body)
	}
	rec = call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/files/transfer?node=lab&direction=upload&path=relative&size=1", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "绝对路径") {
		t.Fatalf("相对路径没有拒绝: %d %s", rec.Code, rec.Body)
	}
	rec = call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/files/transfer?node=lab&direction=download&path=%2Fout", nil)
	if rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest {
		t.Fatalf("下载请求返回了意外状态: %d %s", rec.Code, rec.Body)
	}
	db := databaseConnection(t, s)
	rec = call(t, s, http.MethodGet, "/api/ops/connections/"+db.ID+"/files/transfer?node=lab&direction=upload&path=%2Fx&size=1", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "SSH") {
		t.Fatalf("数据库连接上的传输没有拒绝: %d %s", rec.Code, rec.Body)
	}
}

func TestOpsTransferRefusesNonWebSocketDownload(t *testing.T) {
	host := transferHost(t, &transferNode{})
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	rec := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/files/transfer?node=lab&direction=download&path=%2Fout", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非 WebSocket 请求没有拒绝: %d %s", rec.Code, rec.Body)
	}
}

func TestOpsTransferRejectsUnknownDirection(t *testing.T) {
	host := transferHost(t, &transferNode{})
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	rec := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/files/transfer?node=lab&direction=sideways&path=%2Fx", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "direction") {
		t.Fatalf("未知方向没有拒绝: %d %s", rec.Code, rec.Body)
	}
}
