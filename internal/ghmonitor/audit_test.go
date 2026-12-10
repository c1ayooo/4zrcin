package ghmonitor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zops/github"
	"github.com/c1ayooo/4zops/github/audit"
)

// TestAuditFindingFailClosedWritesVerdict reproduces the real failure: code
// search findings carry a blob SHA, every File read answers 404, so the audit
// fails closed. The verdict must still be appended to the lead journal via
// SetAudit; an early return used to leave it only in the HTTP response while
// the console kept showing a blank audit level.
func TestAuditFindingFailClosedWritesVerdict(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	root := t.TempDir()
	s, err := New(root, Options{Base: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveTokens(root, []github.Token{{Label: "test", Value: "ghp_testtoken"}}); err != nil {
		t.Fatal(err)
	}
	f := github.Finding{
		ID: "lead-1", QueryID: "q1", Kind: github.KindCode,
		Repo: "org/repo", Path: ".env.txt", SHA: "deadbeefblob",
		URL: "https://example.test", Status: github.StatusNew,
	}
	if err := s.Record(f); err != nil {
		t.Fatal(err)
	}

	verdict, err := s.AuditFinding(context.Background(), "lead-1")
	if err != nil {
		t.Fatal(err)
	}
	if verdict.Level != audit.LevelDangerous {
		t.Fatalf("level = %q, want dangerous", verdict.Level)
	}
	if !strings.Contains(verdict.Summary, "HTTP 404") {
		t.Fatalf("summary = %q, want the HTTP 404 reason", verdict.Summary)
	}

	view, ok, err := s.Find("lead-1")
	if err != nil || !ok {
		t.Fatalf("Find = %+v, %v, %v", view, ok, err)
	}
	if view.AuditLevel != string(audit.LevelDangerous) || view.AuditSummary != verdict.Summary {
		t.Fatalf("folded audit = %q / %q, want %q / %q", view.AuditLevel, view.AuditSummary, audit.LevelDangerous, verdict.Summary)
	}

	raw, err := os.ReadFile(findingsPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"type":"audit"`) || !strings.Contains(string(raw), `"level":"dangerous"`) {
		t.Fatalf("lead journal has no fail-closed audit row: %s", raw)
	}
}

// TestFetchAuditFileFallsBackToDefaultBranch checks the fix for code search
// hits: a blob SHA is not a valid GitHub ref, so the first read 404s and the
// second must use the default branch. The ref recorded in quarantine comes
// from the successful attempt, not from the rejected SHA.
func TestFetchAuditFileFallsBackToDefaultBranch(t *testing.T) {
	var mu sync.Mutex
	var refs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref := r.URL.Query().Get("ref")
		mu.Lock()
		refs = append(refs, ref)
		mu.Unlock()
		if ref != "" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte("AKIAIOSFODNN7EXAMPLE\n"))
	}))
	defer server.Close()

	client, err := github.New(github.Config{Base: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	body, ref, err := fetchAuditFile(context.Background(), client, github.Finding{
		Repo: "org/repo", Path: ".env.txt", SHA: "deadbeefblob",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "AKIAIOSFODNN7EXAMPLE\n" {
		t.Fatalf("body = %q", body)
	}
	if ref != "" {
		t.Fatalf("ref = %q, want empty for the default branch", ref)
	}
	mu.Lock()
	got := append([]string(nil), refs...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "deadbeefblob" || got[1] != "" {
		t.Fatalf("refs = %v, want [deadbeefblob, default branch]", got)
	}
}

// TestFetchAuditFileUsesRecordedRef keeps the normal path: an explicit ref is
// used as-is, with no fallback read.
func TestFetchAuditFileUsesRecordedRef(t *testing.T) {
	var mu sync.Mutex
	var refs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		refs = append(refs, r.URL.Query().Get("ref"))
		mu.Unlock()
		_, _ = w.Write([]byte("from a named branch\n"))
	}))
	defer server.Close()

	client, err := github.New(github.Config{Base: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	body, ref, err := fetchAuditFile(context.Background(), client, github.Finding{
		Repo: "org/repo", Path: "notes.txt", Ref: "release/1.2", SHA: "deadbeefblob",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "from a named branch\n" || ref != "release/1.2" {
		t.Fatalf("body = %q, ref = %q", body, ref)
	}
	mu.Lock()
	got := append([]string(nil), refs...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "release/1.2" {
		t.Fatalf("refs = %v, want exactly one named-branch read", got)
	}
}
