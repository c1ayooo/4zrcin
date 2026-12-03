package api

// File transfer over the node terminal bridge (4zrcin ticket 35-09). The
// browser and the node speak two layers: transfer frames on the AOP stream
// (direction/path/size, data chunks, progress, one terminal result) and, on the
// browser socket, binary file bytes plus text JSON events. File content never
// enters probe.Task or a Receipt.
//
// An upload writes a temporary name on the node and renames on Finish; if the
// socket drops, the input stream ends and the node removes the temporary file,
// so the requested path is never a partial file. The control plane accounts one
// action per transfer with direction, path, bytes and result, never content.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/opsprobe"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/ws"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zops/ops/transfer"
)

type opsTransferEvent struct {
	Type      string `json:"type"`
	Direction string `json:"direction,omitempty"`
	Path      string `json:"path,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Max       int64  `json:"max,omitempty"`
	Sent      int64  `json:"sent,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Bytes     int64  `json:"bytes,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
}

type opsTransferSession struct {
	server    *Server
	entry     opsledger.Entry
	nodeID    string
	direction transfer.Direction
	path      string
	declared  int64

	conn *ws.Conn
	term *aop.Terminal

	bytes     atomic.Int64
	aborted   atomic.Bool
	finished  atomic.Bool
	finishOne sync.Once
	done      chan struct{}
}

func (s *Server) opsTransferWS(w http.ResponseWriter, r *http.Request) {
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	if entry.Connection.Kind() != ops.KindSSH {
		writeErr(w, http.StatusBadRequest, "这条连接不是 SSH 连接")
		return
	}
	direction := transfer.Direction(r.URL.Query().Get("direction"))
	if !direction.Valid() {
		writeErr(w, http.StatusBadRequest, "direction 必须是 upload 或 download")
		return
	}
	remotePath := r.URL.Query().Get("path")
	if err := ops.ValidatePath(remotePath); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var declared int64
	if direction == transfer.Upload {
		raw, present := r.URL.Query()["size"]
		if !present {
			writeErr(w, http.StatusBadRequest, "上传必须声明 size（字节）")
			return
		}
		value, err := strconv.ParseInt(raw[0], 10, 64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "size 必须是字节数")
			return
		}
		declared = value
	}
	nodeID := s.opsNodeID(r.URL.Query().Get("node"))
	if nodeID == "" {
		writeErr(w, http.StatusBadRequest, "没有可用的执行节点：请指定 node")
		return
	}
	terminalNode, ok := s.Exec.(executor.TerminalNode)
	if !ok {
		writeErr(w, http.StatusBadRequest, "这个实例没有 AOP 节点，也就没有文件传输通道")
		return
	}
	base, token, agent, ok := terminalNode.TerminalEndpoint(nodeID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "节点没有 AOP 终端端点："+nodeID)
		return
	}

	task := transfer.Task{
		RequestID:  store.NewID("opfx"),
		Direction:  direction,
		Path:       remotePath,
		Size:       declared,
		Connection: entry.Connection.Spec(),
		Credential: transfer.Credential{
			Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
		},
	}
	if err := task.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	conn, err := ws.Upgrade(w, r)
	if err != nil {
		// A plain HTTP client gets a real status, not a silent 200.
		writeErr(w, http.StatusBadRequest, "不是 WebSocket 连接："+err.Error())
		return
	}
	defer conn.Close()
	session := &opsTransferSession{
		server: s, entry: entry, nodeID: nodeID, direction: direction,
		path: remotePath, declared: declared, conn: conn, done: make(chan struct{}),
	}
	event := func(value opsTransferEvent) {
		raw, err := json.Marshal(value)
		if err == nil {
			_ = conn.WriteMessage(raw)
		}
	}
	fail := func(code, message string) {
		status := "failed"
		if code != transfer.CodeFailed {
			status = "failed:" + code
		}
		session.finish(status, 0)
		event(opsTransferEvent{Type: "error", Code: code, Message: message})
	}

	ticket, cleanup, err := opsprobe.WriteTicket(s.CaseRoot, task)
	// The ticket is the only transport for the credential; the handler's copy
	// is cleared before any node call.
	task.Credential = transfer.Credential{}
	if err != nil {
		fail(transfer.CodeFailed, err.Error())
		return
	}
	defer cleanup()
	agentID, err := aop.New(base, token).NodeID(r.Context(), agent)
	if err != nil {
		fail(transfer.CodeNetwork, err.Error())
		return
	}
	// A file session has no terminal geometry; zero keeps the PTY router from
	// trying to resize a non-resizable session.
	term, err := aop.OpenTerminalKindArgs(r.Context(), base, token, agentID, 0, 0, "file",
		"ops-file-"+entry.ID+"-"+task.RequestID, false, []string{ticket})
	if err != nil {
		fail(transfer.CodeNetwork, err.Error())
		return
	}
	session.term = term
	defer term.Close()

	event(opsTransferEvent{
		Type: "ready", Direction: string(direction), Path: remotePath,
		Size: declared, Max: transfer.MaxFileBytes,
	})
	reader, writer := io.Pipe()
	go opsTransferPipe(term, writer)
	go session.pump(reader)
	if direction == transfer.Upload {
		if err := term.Write(opsTransferFrame(transfer.FrameBegin, nil)); err != nil {
			detail := err.Error()
			if termErr := terminalErr(term); termErr != nil {
				detail += "（" + termErr.Error() + "）"
			}
			session.finish("failed:network", 0)
			event(opsTransferEvent{Type: "error", Code: transfer.CodeNetwork, Message: "无法把上传开始帧交给节点：" + detail})
			return
		}
	}
	session.readBrowser()
}

// readBrowser turns browser messages into upload frames. For a download the
// only accepted control is abort; the node streams data on its own.
func (t *opsTransferSession) readBrowser() {
	finishedInput := false
	for {
		op, payload, err := t.conn.ReadMessageType()
		if err != nil {
			if t.finished.Load() {
				return
			}
			if finishedInput {
				// The browser sent Finish and then closed. The node still owns
				// the rename and its result; wait for that instead of calling
				// the upload aborted at the last moment.
				select {
				case <-t.done:
				case <-time.After(10 * time.Second):
					t.finish("failed:timeout", t.bytes.Load())
					_ = t.term.Close()
				}
				return
			}
			t.abort(false)
			return
		}
		if op == ws.OpText {
			var control struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(payload, &control) != nil {
				t.protocolError("invalid", "控制帧必须是 JSON")
				return
			}
			switch control.Type {
			case "abort":
				t.abort(true)
				return
			case "finish":
				if t.direction != transfer.Upload || finishedInput {
					t.protocolError("invalid", "finish 只能结束一次上传")
					return
				}
				if err := t.term.Write(opsTransferFrame(transfer.FrameFinish, nil)); err != nil {
					t.finish("failed:network", t.bytes.Load())
					t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeNetwork, Message: "无法结束上传：" + err.Error()})
					return
				}
				finishedInput = true
			default:
				t.protocolError("invalid", "未知的控制类型 "+control.Type)
				return
			}
			continue
		}
		if t.direction != transfer.Upload {
			t.protocolError("invalid", "下载不接受二进制输入")
			return
		}
		if finishedInput {
			t.protocolError("invalid", "上传结束帧之后又收到数据")
			return
		}
		if len(payload) == 0 {
			continue
		}
		if total := t.bytes.Load() + int64(len(payload)); total > t.declared {
			t.aborted.Store(true)
			message := fmt.Sprintf("上传内容超过声明的 %d 字节，未生成目标文件", t.declared)
			if err := t.term.Write(opsTransferAbortFrame(transfer.CodeTooLarge, message)); err != nil {
				t.finish("failed:too_large", t.bytes.Load())
				t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeTooLarge, Message: message})
				_ = t.term.Close()
				return
			}
			select {
			case <-t.done:
			case <-time.After(5 * time.Second):
				t.finish("failed:too_large", t.bytes.Load())
				t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeTooLarge, Message: message})
				_ = t.term.Close()
			}
			return
		}
		for start := 0; start < len(payload); start += transfer.MaxFramePayload {
			end := min(start+transfer.MaxFramePayload, len(payload))
			if err := t.term.Write(opsTransferFrame(transfer.FrameData, payload[start:end])); err != nil {
				t.finish("failed:network", t.bytes.Load())
				t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeNetwork, Message: "上传数据没有送到节点：" + err.Error()})
				return
			}
			t.bytes.Add(int64(end - start))
		}
	}
}

// abort asks the node to remove an upload's temporary file and waits for its
// terminal frame, so a cleanup failure can be named instead of hidden behind a
// generic aborted result. A node that never answers is recorded as aborted.
func (t *opsTransferSession) abort(notify bool) {
	t.aborted.Store(true)
	if err := t.term.Write(opsTransferFrame(transfer.FrameAbort, nil)); err != nil {
		if t.finish("aborted", t.bytes.Load()) && notify {
			t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeAborted, Message: "传输已取消"})
		}
		_ = t.term.Close()
		return
	}
	select {
	case <-t.done:
		return
	case <-time.After(5 * time.Second):
		if t.finish("aborted", t.bytes.Load()) && notify {
			t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeAborted, Message: "传输已取消"})
		}
		_ = t.term.Close()
	}
}

func (t *opsTransferSession) protocolError(code, message string) {
	t.finish("failed:"+code, t.bytes.Load())
	t.sendEvent(opsTransferEvent{Type: "error", Code: code, Message: message})
	_ = t.term.Write(opsTransferFrame(transfer.FrameAbort, nil))
	_ = t.conn.Close()
}

// pump forwards node frames. Any stream end without a terminal frame is a
// failure, never a success: the node has not said the file is complete.
func (t *opsTransferSession) pump(reader *io.PipeReader) {
	defer close(t.done)
	defer reader.Close()
	metaSize := int64(-1)
	for {
		frame, err := transfer.ReadFrame(reader)
		if err != nil {
			if t.finished.Load() {
				return
			}
			status := "failed:interrupted"
			if t.aborted.Load() {
				status = "aborted"
			}
			if t.finish(status, t.bytes.Load()) && !t.aborted.Load() {
				t.sendEvent(opsTransferEvent{Type: "error", Code: transfer.CodeFailed, Message: "节点传输中断"})
			}
			_ = t.term.Close()
			_ = t.conn.Close()
			return
		}
		switch frame.Type {
		case transfer.FrameMeta:
			var meta transfer.Meta
			if err := json.Unmarshal(frame.Payload, &meta); err != nil {
				t.protocolError("invalid", "节点的元数据帧无效")
				return
			}
			metaSize = meta.Size
			t.sendEvent(opsTransferEvent{Type: "meta", Size: meta.Size, Path: t.path})
		case transfer.FrameData:
			if t.direction != transfer.Download {
				t.protocolError("invalid", "上传过程中节点返回了文件内容")
				return
			}
			if err := t.conn.WriteBinary(frame.Payload); err != nil {
				t.aborted.Store(true)
				t.finish("aborted", t.bytes.Load())
				_ = t.term.Close()
				return
			}
			t.bytes.Add(int64(len(frame.Payload)))
		case transfer.FrameProgress:
			var progress transfer.Progress
			if err := json.Unmarshal(frame.Payload, &progress); err != nil {
				t.protocolError("invalid", "节点的进度帧无效")
				return
			}
			t.sendEvent(opsTransferEvent{Type: "progress", Sent: progress.Sent, Total: progress.Total})
		case transfer.FrameDone:
			var done transfer.Done
			if err := json.Unmarshal(frame.Payload, &done); err != nil {
				t.protocolError("invalid", "节点的完成帧无效")
				return
			}
			if metaSize >= 0 && done.Bytes != metaSize {
				t.finish("failed", done.Bytes)
				t.sendEvent(opsTransferEvent{
					Type: "error", Code: transfer.CodeFailed,
					Message: fmt.Sprintf("节点报告的完成字节数 %d 与元数据 %d 不一致，未按成功记账", done.Bytes, metaSize),
				})
				_ = t.term.Close()
				_ = t.conn.Close()
				return
			}
			t.finish("ok", done.Bytes)
			t.sendEvent(opsTransferEvent{Type: "done", Bytes: done.Bytes, Path: done.Path})
			_ = t.term.Close()
			_ = t.conn.Close()
			return
		case transfer.FrameError:
			var failure transfer.Failure
			if err := json.Unmarshal(frame.Payload, &failure); err != nil {
				t.protocolError("invalid", "节点的错误帧无效")
				return
			}
			code := failure.Code
			if !transfer.KnownFailure(code) {
				code = transfer.CodeFailed
			}
			status := "failed"
			switch code {
			case transfer.CodeAborted:
				status = "aborted"
			case transfer.CodeFailed:
			default:
				status = "failed:" + code
			}
			t.finish(status, t.bytes.Load())
			t.sendEvent(opsTransferEvent{Type: "error", Code: code, Message: failure.Message})
			_ = t.term.Close()
			_ = t.conn.Close()
			return
		default:
			t.protocolError("invalid", fmt.Sprintf("节点返回了未知帧类型 %d", frame.Type))
			return
		}
	}
}

// finish records the one action for this transfer. It returns false when an
// earlier result already won.
func (t *opsTransferSession) finish(status string, bytes int64) bool {
	first := false
	t.finishOne.Do(func() {
		first = true
		t.finished.Store(true)
		kind := "ops_file_" + string(t.direction)
		t.server.recordAction(kind, t.entry.ID, opsTransferSummary(t.entry, t.nodeID, t.direction, t.path, bytes, status))
	})
	return first
}

func (t *opsTransferSession) sendEvent(event opsTransferEvent) {
	raw, err := json.Marshal(event)
	if err == nil {
		_ = t.conn.WriteMessage(raw)
	}
}

func opsTransferSummary(entry opsledger.Entry, nodeID string, direction transfer.Direction, path string, bytes int64, status string) string {
	return fmt.Sprintf("%s @%s %s %s -> %s bytes=%d %s path=%s",
		collab.OperatorID, time.Now().Format(time.RFC3339),
		entry.Connection.Kind(), entry.Connection.Address(), direction, bytes, status, path)
}

func opsTransferFrame(kind byte, payload []byte) []byte {
	var buffer bytes.Buffer
	_ = transfer.WriteFrame(&buffer, kind, payload)
	return buffer.Bytes()
}

// opsTransferAbortFrame lets the requester name why it aborted. The node uses
// that code when cleanup succeeds and still reports residual when it does not.
func opsTransferAbortFrame(code, message string) []byte {
	payload, err := json.Marshal(transfer.Failure{Code: code, Message: message})
	if err != nil {
		return opsTransferFrame(transfer.FrameAbort, nil)
	}
	return opsTransferFrame(transfer.FrameAbort, payload)
}

// opsTransferPipe feeds raw AOP output bytes to a frame reader. The pipe reader
// is what assembles frames that the transport split across messages.
func opsTransferPipe(term *aop.Terminal, writer *io.PipeWriter) {
	defer writer.Close()
	for {
		select {
		case data := <-term.Output():
			if _, err := writer.Write(data); err != nil {
				return
			}
		case <-term.Done():
			// The AOP reader buffers output and then closes Done; drain what is
			// already buffered so a terminal Done/Error frame is not lost in the
			// select race with the session ending.
			for {
				select {
				case data := <-term.Output():
					if _, err := writer.Write(data); err != nil {
						return
					}
				default:
					return
				}
			}
		}
	}
}
