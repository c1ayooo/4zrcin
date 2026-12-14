package api

// The anti-dual-truth guard for the message retirement.
//
// IOA is the message store. Every remaining send path (peer API, console chat,
// one-shot directives, broadcast, persistent instructions, mechanical fact
// notices) must write an IOA record and nothing to the ledger message table. If
// a future change reintroduces a ledger write, these rows appear and the test
// fails — the console would then have two histories that can disagree.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func TestEveryMessageSendWritesIOAAndNoLedgerRow(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	s.Collab = collab.NewRegistry(time.Hour)

	first, err := p.Store.CreateIntent(model.Intent{Title: "A", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Store.CreateIntent(model.Intent{Title: "B", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(second.ID, func(i *model.Intent) { i.Attempts = 1 }); err != nil {
		t.Fatal(err)
	}

	// Peer API: one message to a live direction participant and one to the
	// commander.
	ident, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(first.ID),
		IntentID: first.ID, RunID: "r_sender", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(to, text string) {
		t.Helper()
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(sendBody(to, "key-"+to, text)); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/messages", &buf)
		req = req.WithContext(WithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		s.AgentHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("send to %s = %d %s", to, rec.Code, rec.Body.String())
		}
	}
	send(collab.ParticipantID(second.ID), "同伴消息")
	send(collab.CommanderID, "给指挥官的消息")

	// Console chat (operator → commander + every live direction).
	if rec := call(t, s, http.MethodPost, "/api/chat", map[string]any{"to": "all", "text": "控制台群发"}); rec.Code != http.StatusAccepted {
		t.Fatalf("chat = %d %s", rec.Code, rec.Body.String())
	}

	// One-shot directives: commander, one direction (plus escalation), and a
	// broadcast.
	for _, body := range []map[string]any{
		{"text": "给指挥官", "target": "commander", "idempotency_key": "d1"},
		{"text": "给一条意图", "target": "intent", "intent_id": first.ID, "idempotency_key": "d2"},
		{"text": "群发", "target": "executors", "idempotency_key": "d3"},
	} {
		if rec := call(t, s, http.MethodPost, "/api/directives", body); rec.Code != http.StatusAccepted {
			t.Fatalf("directive %v = %d %s", body, rec.Code, rec.Body.String())
		}
	}

	// Persistent instruction: one IOA notice, no ledger message row and no
	// notice outbox row.
	if rec := call(t, s, http.MethodPost, "/api/instructions", map[string]any{"text": "只读优先", "idempotency_key": "i1"}); rec.Code != http.StatusCreated {
		t.Fatalf("instruction = %d %s", rec.Code, rec.Body.String())
	}

	// Operator request resolution is human bookkeeping, not a send path: it must
	// write neither an IOA record nor a ledger row.
	req, _, err := p.Store.CreateOperatorRequest("受控写入", "192.0.2.1", "可能新增文件", "允许写并清理", model.OperatorRequestFromCommander)
	if err != nil {
		t.Fatal(err)
	}
	before := len(posts.all())
	if rec := call(t, s, http.MethodPost, "/api/operator-requests/"+req.ID+"/resolve", map[string]any{"resolution": "允许"}); rec.Code != http.StatusOK {
		t.Fatalf("resolve = %d %s", rec.Code, rec.Body.String())
	}
	if after := len(posts.all()); after != before {
		t.Fatalf("resolving wrote %d IOA records, want none", after-before)
	}

	// Mechanical fact notice: a fact relevant to another live direction routes
	// one pointer record into IOA.
	live, err := p.Store.AddFact(model.Fact{IntentID: first.ID, Title: "共享发现", Summary: "changed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(second.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.FromFactIDs = []string{live.ID}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateFact(live.ID, func(f *model.Fact) { f.Summary = "changed again" }); err != nil {
		t.Fatal(err)
	}
	s.routeAndDeliver()

	if got := len(posts.all()); got == 0 {
		t.Fatal("no IOA write was made by the send flows")
	}
	if n := len(p.Store.Messages(0)); n != 0 {
		t.Fatalf("ledger message rows = %d, want 0: %+v", n, p.Store.Messages(0))
	}
	// Reopen the database: the claim is that nothing was written, not that the
	// in-memory slice happens to be empty.
	reopened, err := store.OpenSQLite(filepath.Join(p.Store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if n := len(reopened.Snapshot().Messages); n != 0 {
		t.Fatalf("reopened ledger has %d message rows", n)
	}

	// The retired message surfaces are gone; 404 (or 405 where the send route
	// still owns the path) is the contract, not an empty 200 that suggests the
	// data still exists.
	for _, route := range []struct {
		method, path string
		gone         []int
	}{
		{http.MethodGet, "/api/messages", []int{http.StatusNotFound, http.StatusMethodNotAllowed}},
		{http.MethodPost, "/api/messages/m_1/ack", []int{http.StatusNotFound}},
		{http.MethodPost, "/api/messages/m_1/retract", []int{http.StatusNotFound}},
		{http.MethodGet, "/api/messages/m_1/thread", []int{http.StatusNotFound}},
		{http.MethodGet, "/api/operator-messages", []int{http.StatusNotFound}},
		{http.MethodPost, "/api/operator-messages/seen", []int{http.StatusNotFound}},
		{http.MethodGet, "/api/inbox", []int{http.StatusNotFound}},
		{http.MethodGet, "/api/communication", []int{http.StatusNotFound}},
	} {
		rec := call(t, s, route.method, route.path, nil)
		ok := false
		for _, code := range route.gone {
			if rec.Code == code {
				ok = true
			}
		}
		if !ok {
			t.Fatalf("%s %s = %d, want one of %v", route.method, route.path, rec.Code, route.gone)
		}
	}
}
