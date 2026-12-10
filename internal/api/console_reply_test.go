package api

// The console round's JSON contract is strict, but the model writes Chinese
// prose inside it. A Chinese IME can put U+FF0C / U+FF1A between fields; the
// parser normalizes only structural punctuation and reports that it did, so
// the operator still sees the assistant's words and the repair is visible.
// Failure mode: the whole reply is discarded and the raw JSON is shown as
// text because one comma was full-width.

import (
	"strings"
	"testing"
)

func TestParseConsoleReplyNormalizesStructuralFullWidthComma(t *testing.T) {
	reply, drafts, normalized, err := parseConsoleReply(`{"reply":"先看 80/443，再定。"，"drafts":[]}`)
	if err != nil {
		t.Fatalf("parse err = %v", err)
	}
	if !normalized {
		t.Fatal("structural full-width comma was not reported")
	}
	if reply != "先看 80/443，再定。" {
		t.Fatalf("reply = %q; text inside the string must stay byte-for-byte", reply)
	}
	if len(drafts) != 0 {
		t.Fatalf("drafts = %+v", drafts)
	}
}

func TestParseConsoleReplyNormalizesFullWidthColonAfterKey(t *testing.T) {
	reply, _, normalized, err := parseConsoleReply(`{"reply"："甲，乙","drafts":[]}`)
	if err != nil || !normalized {
		t.Fatalf("parse = %q normalized=%v err=%v", reply, normalized, err)
	}
	if reply != "甲，乙" {
		t.Fatalf("reply = %q", reply)
	}
}

func TestParseConsoleReplyKeepsFullWidthPunctuationInsideDrafts(t *testing.T) {
	body := `{"reply":"结论","drafts":[{"title":"甲，乙"，"goal":"先 A，后 B","acceptance":["A，B 都能复现"],"sources":[{"kind":"doc","ref":"约束，原文"}]}]}`
	_, drafts, normalized, err := parseConsoleReply(body)
	if err != nil || !normalized {
		t.Fatalf("normalized=%v err=%v", normalized, err)
	}
	if len(drafts) != 1 {
		t.Fatalf("drafts = %+v", drafts)
	}
	d := drafts[0]
	if d.Title != "甲，乙" || d.Goal != "先 A，后 B" || d.Acceptance[0] != "A，B 都能复现" || d.Sources[0].Ref != "约束，原文" {
		t.Fatalf("draft text was rewritten: %+v", d)
	}
}

func TestParseConsoleReplyLeavesValidJSONAndEscapesAlone(t *testing.T) {
	body := `{"reply":"他说\"甲，乙\"","drafts":[]}`
	reply, _, normalized, err := parseConsoleReply(body)
	if err != nil {
		t.Fatalf("parse err = %v", err)
	}
	if normalized {
		t.Fatal("valid JSON was reported as normalized")
	}
	if reply != `他说"甲，乙"` {
		t.Fatalf("reply = %q", reply)
	}
}

func TestParseConsoleReplyStillRejectsBrokenJSON(t *testing.T) {
	body := `{"reply":"甲"`
	reply, drafts, _, err := parseConsoleReply(body)
	if err == nil || !strings.Contains(err.Error(), "输出不是 JSON") {
		t.Fatalf("err = %v", err)
	}
	if reply != body || drafts != nil {
		t.Fatalf("broken JSON must keep the raw reply: %q %+v", reply, drafts)
	}
}
