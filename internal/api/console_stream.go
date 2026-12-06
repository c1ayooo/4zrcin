package api

// Incremental extraction of the assistant reply from the strict-JSON stream
// (docs/04 M4). The console contract makes the model answer one JSON object
// {"reply": ..., "drafts": [...]}; the operator reads the reply, not the
// JSON. As the model streams raw JSON chunks, this scanner decodes the reply
// string's value incrementally and hands out only the newly decoded text, so
// the journal's message_delta events grow with real generation instead of
// being sliced from the finished reply. The final message event still comes
// from parseConsoleReply, which stays the authority for what the assistant
// said; a stream the scanner cannot follow simply produces no deltas until
// that final event — degradation is visible, never invented.

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// replyKeyRe finds the top-level reply key and its value's opening quote.
// Inside a JSON string every quote is escaped, so an unescaped `"reply":` can
// only be the key itself.
var replyKeyRe = regexp.MustCompile(`"reply"\s*:\s*"`)

// partialUEscapeRe matches a trailing \u escape with fewer than four hex
// digits: the escape is still arriving and cannot be decoded yet.
var partialUEscapeRe = regexp.MustCompile(`\\u[0-9a-fA-F]{0,3}$`)

// loneHighSurrogateRe matches a trailing \u escape in the high-surrogate
// range; a high surrogate pairs with the next \uDC00–\uDFFF escape, so it
// must not be decoded alone (it would emit a replacement character that the
// paired decode can never retract).
var loneHighSurrogateRe = regexp.MustCompile(`\\ud[89ab][0-9a-f]{2}$`)

type replyStreamScanner struct {
	raw     strings.Builder
	openIdx int    // index of the reply value's opening quote inside raw
	emitted string // decoded reply text already handed out
	done    bool   // the reply string closed; nothing more to stream
}

func newReplyStreamScanner() *replyStreamScanner {
	return &replyStreamScanner{openIdx: -1}
}

// feed appends one raw chunk of the model's JSON output and returns the newly
// decoded reply text. Safe to call with chunks that split escapes, surrogate
// pairs or multi-byte runes in half: undecodable tails are held until the
// next feed completes them.
func (rs *replyStreamScanner) feed(chunk string) string {
	if rs.done || chunk == "" {
		return ""
	}
	rs.raw.WriteString(chunk)
	raw := rs.raw.String()
	if rs.openIdx < 0 {
		m := replyKeyRe.FindStringIndex(raw)
		if m == nil {
			return ""
		}
		rs.openIdx = m[1] - 1 // the opening quote of the value
	}
	s := raw[rs.openIdx+1:]
	// Locate the reply string's closing quote (unescaped).
	end := -1
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			end = i
			break
		}
	}
	if end >= 0 {
		rs.done = true
		var out string
		if err := json.Unmarshal([]byte(`"`+s[:end]+`"`), &out); err != nil {
			// A reply string this scanner mis-scans produces no deltas; the
			// final message event still carries the parseConsoleReply result.
			return ""
		}
		return rs.emit(out)
	}
	// Still open: decode the longest prefix that is a complete JSON string.
	cut := partialUEscapeRe.ReplaceAllString(s, "")
	for oddTrailingBackslashes(cut) {
		cut = cut[:len(cut)-1]
	}
	cut = loneHighSurrogateRe.ReplaceAllString(cut, "")
	cut = trimIncompleteUTF8(cut)
	if cut == "" {
		return ""
	}
	var out string
	if err := json.Unmarshal([]byte(`"`+cut+`"`), &out); err != nil {
		return ""
	}
	return rs.emit(out)
}

// emit hands out the part of prefix the caller has not seen. Deltas are
// monotonic: what was emitted is never taken back, so the deltas concatenate
// to exactly the decoded reply the final message event consolidates.
func (rs *replyStreamScanner) emit(prefix string) string {
	if len(prefix) <= len(rs.emitted) || !strings.HasPrefix(prefix, rs.emitted) {
		return ""
	}
	delta := prefix[len(rs.emitted):]
	rs.emitted = prefix
	return delta
}

func oddTrailingBackslashes(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// trimIncompleteUTF8 drops a tail whose last rune is a cut-off multi-byte
// sequence: the next chunk completes it, and decoding the incomplete bytes
// now would emit replacement characters the completion can never retract.
func trimIncompleteUTF8(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeLastRuneInString(s)
		if r != utf8.RuneError || size > 1 {
			return s
		}
		s = s[:len(s)-1]
	}
	return s
}
