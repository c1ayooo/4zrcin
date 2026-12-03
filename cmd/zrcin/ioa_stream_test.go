package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/ioa"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// Empty history must connect immediately. A durable message then arrives over
// the same connection and reconnecting recovers it without another delivery.
func TestProjectIOAStream(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("stream fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	dir := filepath.Join(root, "ioa")
	observer, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), dir)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	hubContext, stopHub := context.WithCancel(context.Background())
	defer stopHub()
	h := &hub{ctx: hubContext, cfg: hubConfig{IOA: observer}, kits: map[string]*kit{p.ID: k}}
	server := httptest.NewServer(http.HandlerFunc(h.serveProject))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	connect := func() (*http.Response, *bufio.Scanner) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/p/"+p.ID+"/api/ioa/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
			resp.Body.Close()
			t.Fatalf("stream response: %s, headers %v", resp.Status, resp.Header)
		}
		return resp, bufio.NewScanner(resp.Body)
	}
	read := func(scanner *bufio.Scanner) []projectedMessage {
		t.Helper()
		var snapshot ioaConversation
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
				if err := json.Unmarshal([]byte(data), &snapshot); err != nil {
					t.Fatal(err)
				}
				return snapshot.Messages
			}
		}
		t.Fatalf("missing snapshot: %v", scanner.Err())
		return nil
	}
	res, scanner := connect()
	defer res.Body.Close()
	if initial := read(scanner); len(initial) != 0 {
		t.Fatalf("expected empty snapshot, got %+v", initial)
	}
	appendRecord := func(id, projectID string) ioa.Record {
		t.Helper()
		record := ioa.Record{
			IOAMessageID: id,
			Envelope: &ioa.Envelope{
				Version: 1, Event: ioa.EventMessage,
				Target: ioa.Address{SessionID: commanderSentinel(projectID)},
			},
			Content: map[string]any{"text": "第一行\n第二行"},
		}
		f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		err = json.NewEncoder(f).Encode(record)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			t.Fatalf("record append: %v / %v", err, closeErr)
		}
		return record
	}
	appendRecord("foreign", "other-project")
	record := appendRecord("local", p.ID)
	if err := h.onNativeIOA(record); err != nil {
		t.Fatal(err)
	}
	check := func(messages []projectedMessage) {
		t.Helper()
		if len(messages) != 1 || messages[0].IOAMessageID != "local" || messages[0].Text != "第一行\n第二行" {
			t.Fatalf("unexpected conversation: %+v", messages)
		}
	}
	check(read(scanner))
	res.Body.Close()
	reconnected, next := connect()
	defer reconnected.Body.Close()
	check(read(next))
	stopHub()
	// An open browser stream must end during graceful console shutdown.
	for next.Scan() {
	}
	if err := next.Err(); err != nil {
		t.Fatalf("stream did not close cleanly at shutdown: %v", err)
	}
}
