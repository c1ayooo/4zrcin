package main

import (
	"strings"
	"testing"
)

// list runs entirely locally and in the fixed corpus order.
func TestCmdListPrintsSixSamplesInFixedOrder(t *testing.T) {
	out := captureStdout(func() int { return cmdList(nil) })
	if code := out.code; code != 0 {
		t.Fatalf("cmdList exit = %d", code)
	}
	want := []string{"concurrency", "idor", "incomplete", "injection", "non-http", "session"}
	pos := -1
	for _, id := range want {
		idx := strings.Index(out.text, id+"  ")
		if idx < 0 {
			t.Fatalf("list output missing sample %q:\n%s", id, out.text)
		}
		if idx <= pos {
			t.Errorf("sample %q out of order: %s", id, out.text)
		}
		pos = idx
	}
}

// The gate refuses an unknown sample id before any HTTP: the run only ever
// evaluates the fixed corpus.
func TestCmdRunRejectsUnknownSample(t *testing.T) {
	f := newFakeInstance(t, "")
	t.Setenv(evalBaseURLEnv, f.srv.URL)
	t.Setenv(evalTokenEnv, "t")
	code := cmdRun([]string{"--label", "x", "--out", t.TempDir(), "--samples", "idor,unknown-case"})
	if code == 0 {
		t.Fatal("unknown sample must fail the run")
	}
	if n := len(f.requests); n != 0 {
		t.Fatalf("rejected run sent %d requests, want zero", n)
	}
}
