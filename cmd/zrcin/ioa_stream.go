package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// The observer publishes a wakeup after the record is durable. Readers always
// rebuild from the projection so reconnects also recover delivery and reply edges.
type ioaChangeSignal struct {
	mu   sync.Mutex
	next chan struct{}
}

func (s *ioaChangeSignal) watch() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.next == nil {
		s.next = make(chan struct{})
	}
	return s.next
}

func (s *ioaChangeSignal) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.next != nil {
		close(s.next)
		s.next = nil
	}
}

func (h *hub) serveProjectIOAStream(w http.ResponseWriter, r *http.Request, k *kit) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(w)
	var shutdown <-chan struct{}
	if h.ctx != nil {
		shutdown = h.ctx.Done()
	}
	// Reconcile initial IOA backfills and newly associated sessions, which can
	// change the projection without an incremental message notification.
	reconcile := time.NewTicker(15 * time.Second)
	defer reconcile.Stop()
	// 4z: 轮次开始帧。指挥官一轮的 run 行落账即推一帧 commander_round，前端
	// 立即重读 runs 并连上这一轮的事件流，不再靠期待窗口轮询。
	roundStarted := h.roundStarted.watch()
	defer h.roundStarted.leave(roundStarted)
	var previous []byte
	var previousEvent string
	for {
		if r.Context().Err() != nil || h.kit(k.proj.ID) != k {
			return
		}
		changed := h.ioaChanges.watch()
		event, payload := h.ioaStreamFrame(k)
		if event != previousEvent || !bytes.Equal(previous, payload) {
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
				return
			}
			previousEvent, previous = event, payload
		} else if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
			return
		}
		if err := out.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-shutdown:
			return
		case <-reconcile.C:
		case <-changed:
		case frame := <-roundStarted:
			// 4z: 这一轮开始了。data 带 run id 与 purpose；run 行已在账上，
			// 前端拿它直接连 /api/runs/{id}/events/stream。
			data, err := json.Marshal(frame)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: commander_round\ndata: %s\n\n", data); err != nil {
				return
			}
			if err := out.Flush(); err != nil {
				return
			}
		}
	}
}

func (h *hub) ioaStreamFrame(k *kit) (string, []byte) {
	records, err := h.nativeIOARecords()
	if err == nil {
		var data []byte
		data, err = json.Marshal(h.projectIOAConversation(k, records))
		if err == nil {
			return "snapshot", data
		}
	}
	message, _ := json.Marshal(err.Error())
	return "projection-error", message
}

// 4z: roundStartedSignal broadcasts one commander round's start to the
// project's console streams. It follows ioaChangeSignal's shape: subscribers
// get their own channel, notify never blocks (a page that is not reading must
// not slow the round that just started), and a missed frame costs one runs
// poll at most — the 5s fallback the frame exists to shorten.
type roundStartedSignal struct {
	mu   sync.Mutex
	subs map[chan commanderRoundFrame]struct{}
}

// 4z: 订阅与退订，事件流的循环持有自己的通道。
func (s *roundStartedSignal) watch() chan commanderRoundFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs == nil {
		s.subs = make(map[chan commanderRoundFrame]struct{})
	}
	ch := make(chan commanderRoundFrame, 1)
	s.subs[ch] = struct{}{}
	return ch
}

func (s *roundStartedSignal) notify(frame commanderRoundFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- frame:
		default:
		}
	}
}

// leave unsubscribes a channel from watch once its stream ends. 4z
func (s *roundStartedSignal) leave(ch chan commanderRoundFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subs, ch)
}

// 4z: commanderRoundFrame is the one payload of the commander_round event.
type commanderRoundFrame struct {
	RunID   string `json:"run_id"`
	Purpose string `json:"purpose"`
}
