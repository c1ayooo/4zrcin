package retrieval

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A delivery is prompt input, not an audit export. The ledger envelope
// (transaction/at/position) and a create row's schema-sized field list say how
// the write was stored, not what changed; a measured 20-create delivery spent
// ~4 KB repeating the same ten column names. An update keeps its field list
// because there it is the news.
func TestDeliveryDropsLedgerEnvelopeAndCreateFieldLists(t *testing.T) {
	s := ledger(t)
	created, err := s.AddFact(model.Fact{Kind: "note", Title: "before"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(created.ID, func(f *model.Fact) { f.Title = "after" }); err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"transaction"`, `"position"`, `"at"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("delivery kept the ledger envelope %s: %s", key, raw)
		}
	}
	var create, update *DeliveryChange
	for i := range ctx.Changes.Changes {
		c := &ctx.Changes.Changes[i]
		if c.ID != created.ID {
			continue
		}
		switch c.Operation {
		case "create":
			create = c
		case "update":
			update = c
		}
	}
	if create == nil || update == nil {
		t.Fatalf("fixture changes missing: %+v", ctx.Changes.Changes)
	}
	if len(create.Fields) != 0 {
		t.Fatalf("create kept its schema-sized field list: %v", create.Fields)
	}
	if len(update.Fields) == 0 {
		t.Fatal("update lost the field list that says what changed")
	}
}

func TestSessionDeliveryRechecksWithdrawnFactOnReplay(t *testing.T) {
	s := ledger(t)
	kept, err := s.AddFact(model.Fact{Kind: "note", Title: "kept marker"})
	if err != nil {
		t.Fatal(err)
	}
	// A review record must stay out of the delivery: it is a record beside the
	// fact, not fact content.
	if _, err := s.ReviewFact(model.Review{FactID: kept.ID, Verdict: "pass", Notes: "private receipt marker"}); err != nil {
		t.Fatal(err)
	}
	gone, err := s.AddFact(model.Fact{Kind: "note", Title: "withdrawn marker"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, _ := json.Marshal(first)
	if !strings.Contains(string(firstJSON), "kept marker") || !strings.Contains(string(firstJSON), "withdrawn marker") || strings.Contains(string(firstJSON), "private receipt marker") {
		t.Fatalf("wrong initial visibility: %s", firstJSON)
	}
	if _, err := s.WithdrawFact(gone.ID, "test", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	replayJSON, _ := json.Marshal(again)
	if first.DeliveryID != again.DeliveryID || first.Survey.NextCursor != again.Survey.NextCursor || strings.Contains(string(replayJSON), "withdrawn marker") {
		t.Fatalf("replay moved the delivery or exposed withdrawn content: %s", replayJSON)
	}
	page, err := Changes(s, "", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page.Changes {
		if len(c.Value) != 0 {
			t.Fatalf("the change feed carries a historical value: %+v", c)
		}
	}
}

// The survey is a summary layer, not a second copy of the ledger. A changed
// fact used to be restored to its live row by ProjectSessionFacts after the
// caller cleared Doc/Title/Summary, so ten survey facts carried ~23 KB of doc
// bodies per commander round (measured on p-2vacfb). The test pins that the
// projection cannot undo the clip.
func TestSurveyFactsStayInTheSummaryLayer(t *testing.T) {
	s := ledger(t)
	doc := strings.Repeat("命令与原始输出。", 4000)
	f, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "很长的事实", Summary: "摘要",
		Doc:            doc,
		ClaimHash:      strings.Repeat("a", 64),
		DeclarationRef: "structured#call=call_1#decl=d_1",
		Invocation:     &model.DeclarationInvocation{RunID: "r_1", SessionID: "s_1", TurnID: "t_1", CallID: "c_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	var got *model.Fact
	for i := range ctx.Survey.Facts {
		if ctx.Survey.Facts[i].ID == f.ID {
			got = &ctx.Survey.Facts[i]
			break
		}
	}
	if got == nil {
		t.Fatalf("survey missing %s: %+v", f.ID, ctx.Survey.Facts)
	}
	if got.Doc != "" {
		t.Fatalf("survey restored the doc body (%d runes)", len([]rune(got.Doc)))
	}
	if got.Invocation != nil || got.DeclarationRef != "" {
		t.Fatalf("survey kept provenance fields the reader can fetch by id: %+v", got)
	}
	// ClaimHash stays: it is the identity the replay projection uses to tell a
	// current row from a superseded one. It is an opaque 64-char fingerprint,
	// not a body.
	if got.ClaimHash == "" {
		t.Fatal("survey lost the claim hash needed for replay visibility")
	}
	raw, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 4096 {
		t.Fatalf("one summary fact produced %d bytes; the survey is not a body", len(raw))
	}

	// Re-reading the same unacknowledged delivery must not restore the body:
	// projectSessionDelivery replaces survey rows with live ledger rows, and
	// the pending branch used to return without clipping again. The first read
	// was 0 bytes, the second 8192 (the audit case), while the delivery ID and
	// cursor stayed the same.
	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if again.DeliveryID != ctx.DeliveryID || again.Survey.NextCursor != ctx.Survey.NextCursor {
		t.Fatalf("pending replay moved the delivery: %+v -> %+v", ctx.DeliveryID, again.DeliveryID)
	}
	var replay *model.Fact
	for i := range again.Survey.Facts {
		if again.Survey.Facts[i].ID == f.ID {
			replay = &again.Survey.Facts[i]
			break
		}
	}
	if replay == nil {
		t.Fatalf("pending replay lost %s: %+v", f.ID, again.Survey.Facts)
	}
	if replay.Doc != "" {
		t.Fatalf("pending replay restored the doc body (%d runes)", len([]rune(replay.Doc)))
	}
	if replay.Invocation != nil || replay.DeclarationRef != "" {
		t.Fatalf("pending replay kept provenance fields: %+v", replay)
	}
	if replay.ClaimHash != got.ClaimHash || replay.ClaimVersion != got.ClaimVersion {
		t.Fatalf("pending replay changed the claim identity: %+v vs %+v", got, replay)
	}
	rawAgain, err := json.Marshal(again)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawAgain) > 4096 {
		t.Fatalf("pending replay produced %d bytes; the survey is not a body", len(rawAgain))
	}
}
