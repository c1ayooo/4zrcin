package vulnlib

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Old index files written before labels existed have no label field and may
// still carry legacy "status" fields; Open must normalize missing labels to
// pending, ignore unknown fields, keep unrecognized future labels intact, and
// round-trip written labels and timestamps across restarts.
func TestOpenLabelNormalizationAndRoundTrip(t *testing.T) {
	root := t.TempDir()
	raw := `{
  "version": 1,
  "vulns": [
    {
      "id": "gv_old1",
      "project_id": "acme",
      "source_id": "f_1",
      "title": "旧条目无标签",
      "status": "unverified",
      "created_at": "2026-10-01T00:00:00Z",
      "updated_at": "2026-10-01T00:00:00Z"
    },
    {
      "id": "gv_future",
      "project_id": "acme",
      "source_id": "f_2",
      "title": "来自新版本的标签",
      "label": "future_label",
      "created_at": "2026-10-01T00:00:00Z",
      "updated_at": "2026-10-01T00:00:00Z"
    }
  ]
}
`
	if err := os.WriteFile(filepath.Join(root, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	l, err := Open(root)
	if err != nil {
		t.Fatalf("Open legacy index: %v", err)
	}

	bySource := map[string]Entry{}
	for _, e := range l.List("", "", 0) {
		bySource[e.SourceID] = e
	}
	if got := bySource["f_1"]; got.Label != LabelPending || !got.LabeledAt.IsZero() {
		t.Fatalf("legacy entry without label = %+v, want pending with zero labeled_at", got)
	}
	if got := bySource["f_2"]; got.Label != "future_label" {
		t.Fatalf("unknown future label = %q, want preserved", got.Label)
	}

	at := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	if _, err := l.SetLabels(LabelChange{IDs: []string{"gv_old1"}, Label: LabelConfirmed}, at); err != nil {
		t.Fatalf("SetLabels: %v", err)
	}

	l2, err := Open(root)
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	for _, e := range l2.List("", "", 0) {
		if e.SourceID == "f_1" {
			if e.Label != LabelConfirmed || !e.LabeledAt.Equal(at) {
				t.Fatalf("round-trip f_1 = (%q, %v), want (%q, %v)", e.Label, e.LabeledAt, LabelConfirmed, at)
			}
		}
	}
}

// Re-declaring the same fact updates its content to the latest declaration, but
// must never wipe the operator's classification label or timestamp.
func TestUpsertPreservesLabelAcrossRedeclaration(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := l.Upsert(Entry{
		ProjectID: "acme",
		SourceID:  "f_1",
		Title:     "旧标题",
	})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	if _, err := l.SetLabels(LabelChange{IDs: []string{first.ID}, Label: LabelInProgress}, at); err != nil {
		t.Fatal(err)
	}

	second, err := l.Upsert(Entry{
		ProjectID: "acme",
		SourceID:  "f_1",
		Title:     "新标题",
		Label:     LabelFixed, // must be ignored on mirror write
		LabeledAt: at.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Title != "新标题" {
		t.Fatalf("title = %q, want 新标题", second.Title)
	}
	if second.Label != LabelInProgress || !second.LabeledAt.Equal(at) {
		t.Fatalf("re-declaration overwrote label: got (%q, %v), want (%q, %v)", second.Label, second.LabeledAt, LabelInProgress, at)
	}
}

// New entries always start as pending; caller-supplied Label/LabeledAt on Upsert
// must be ignored so invalid or forged labels cannot enter through the mirror path.
func TestUpsertNewEntryStartsPendingAndIgnoresCallerLabel(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Upsert(Entry{
		ProjectID: "acme",
		SourceID:  "f_1",
		Title:     "SQL 注入",
		Label:     "not_a_real_label",
		LabeledAt: time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != LabelPending {
		t.Fatalf("new entry label = %q, want %q", got.Label, LabelPending)
	}
	if !got.LabeledAt.IsZero() {
		t.Fatalf("new entry labeled_at = %v, want zero", got.LabeledAt)
	}
}

// Setting a label records the timestamp; setting the same label again must be a
// no-op (Changed=0) and must not move labeled_at.
func TestSetLabelsIdempotentWhenUnchanged(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "弱口令"})
	if err != nil {
		t.Fatal(err)
	}

	t1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	res1, err := l.SetLabels(LabelChange{IDs: []string{e.ID}, Label: LabelConfirmed}, t1)
	if err != nil {
		t.Fatalf("first SetLabels: %v", err)
	}
	if res1.Changed != 1 || len(res1.Labeled) != 1 {
		t.Fatalf("first result = %+v, want Changed=1, len=1", res1)
	}
	if res1.Labeled[0].Label != LabelConfirmed || !res1.Labeled[0].LabeledAt.Equal(t1) {
		t.Fatalf("first labeled = %+v", res1.Labeled[0])
	}

	t2 := t1.Add(time.Hour)
	res2, err := l.SetLabels(LabelChange{IDs: []string{e.ID}, Label: LabelConfirmed}, t2)
	if err != nil {
		t.Fatalf("second SetLabels: %v", err)
	}
	if res2.Changed != 0 || len(res2.Labeled) != 1 {
		t.Fatalf("second result = %+v, want Changed=0, len=1", res2)
	}
	if !res2.Labeled[0].LabeledAt.Equal(t1) {
		t.Fatalf("labeled_at moved on no-op: got %v, want %v", res2.Labeled[0].LabeledAt, t1)
	}
}

// Any unknown reference in a batch must fail the whole batch with
// UnknownRefsError and leave the on-disk index bytes untouched.
func TestSetLabelsUnknownRefsAtomicNoDiskChange(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "越权"})
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, FileName)
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		ids     []string
		wantRef []string
	}{
		{"only unknown", []string{"gv_missing"}, []string{"gv_missing"}},
		{"valid plus unknown", []string{e.ID, "gv_missing"}, []string{"gv_missing"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := l.SetLabels(LabelChange{IDs: tc.ids, Label: LabelConfirmed}, time.Now())
			var uerr *UnknownRefsError
			if !errors.As(err, &uerr) {
				t.Fatalf("err = %v, want *UnknownRefsError", err)
			}
			if !reflect.DeepEqual(uerr.Refs, tc.wantRef) {
				t.Fatalf("UnknownRefsError.Refs = %v, want %v", uerr.Refs, tc.wantRef)
			}
			after, err := os.ReadFile(indexPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("index file bytes changed after failed SetLabels")
			}
			if got := l.List("", "", 0)[0]; got.Label != LabelPending {
				t.Fatalf("in-memory label changed to %q", got.Label)
			}
		})
	}
}

// Invalid labels, empty batches, and batches exceeding MaxLabelBatch must be
// rejected before touching the index file.
func TestSetLabelsRejectsBadInputWithoutDiskChange(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "XSS"})
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, FileName)
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	overLimit := make([]string, MaxLabelBatch+1)
	for i := range overLimit {
		overLimit[i] = fmt.Sprintf("gv_%d", i)
	}

	cases := []struct {
		name    string
		change  LabelChange
		wantErr error
	}{
		{"invalid label", LabelChange{IDs: []string{e.ID}, Label: "unverified"}, ErrBadLabel},
		{"empty label", LabelChange{IDs: []string{e.ID}, Label: ""}, ErrBadLabel},
		{"empty ids", LabelChange{IDs: nil, Label: LabelFixed}, ErrBadBatch},
		{"whitespace only ids", LabelChange{IDs: []string{" ", "\t"}, Label: LabelFixed}, ErrBadBatch},
		{"over max batch", LabelChange{IDs: overLimit, Label: LabelFixed}, ErrBadBatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := l.SetLabels(tc.change, time.Now())
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			after, err := os.ReadFile(indexPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("index file bytes changed after rejected SetLabels")
			}
		})
	}
}

// When Project is set, SetLabels resolves that project's source fact ids,
// rejects another project's source fact id as unknown, still resolves library
// ids, and deduplicates an entry referenced by both ids in one call.
func TestSetLabelsProjectScopedResolutionAndDedup(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eA, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_a", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	eB, err := l.Upsert(Entry{ProjectID: "beta", SourceID: "f_b", Title: "B"})
	if err != nil {
		t.Fatal(err)
	}

	// Another project's source_id must not resolve under project "acme".
	_, err = l.SetLabels(LabelChange{
		Project: "acme",
		IDs:     []string{"f_b"},
		Label:   LabelConfirmed,
	}, time.Now())
	var uerr *UnknownRefsError
	if !errors.As(err, &uerr) || !reflect.DeepEqual(uerr.Refs, []string{"f_b"}) {
		t.Fatalf("cross-project source_id err = %v, want UnknownRefsError([f_b])", err)
	}

	// Same entry referenced by both source_id and library id counts once.
	at := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)
	res, err := l.SetLabels(LabelChange{
		Project: "acme",
		IDs:     []string{"f_a", eA.ID, eB.ID},
		Label:   LabelResolved,
	}, at)
	if err != nil {
		t.Fatalf("SetLabels with project: %v", err)
	}
	if res.Changed != 2 {
		t.Fatalf("Changed = %d, want 2", res.Changed)
	}
	if len(res.Labeled) != 2 || res.Labeled[0].ID != eA.ID || res.Labeled[1].ID != eB.ID {
		t.Fatalf("Labeled = %+v, want [%s, %s]", res.Labeled, eA.ID, eB.ID)
	}
}

// If flushing the index to disk fails, SetLabels must roll back every modified
// entry in memory so List never reports a label that did not reach disk.
func TestSetLabelsRollsBackOnFlushFailure(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "SSRF"})
	if err != nil {
		t.Fatal(err)
	}

	// Block flush by placing a directory at the temp file path.
	if err := os.Mkdir(filepath.Join(root, FileName+".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err = l.SetLabels(LabelChange{IDs: []string{e.ID}, Label: LabelFixed}, time.Now())
	if err == nil {
		t.Fatal("expected flush failure, got nil")
	}

	got := l.List("", "", 0)
	if len(got) != 1 || got[0].Label != LabelPending || !got[0].LabeledAt.IsZero() {
		t.Fatalf("in-memory state not rolled back: %+v", got)
	}
}

// ValidLabel must accept exactly the 9 closed keys (case-sensitive) and reject
// empty/legacy/cased variants; LabelText must return the Chinese text for each
// known key and pass unknown keys through unchanged.
func TestValidLabelAndLabelText(t *testing.T) {
	if len(Labels) != 9 {
		t.Fatalf("len(Labels) = %d, want 9", len(Labels))
	}
	validCases := []struct {
		key  string
		text string
	}{
		{LabelPending, "未处理"},
		{LabelInProgress, "处理中"},
		{LabelConfirmed, "已确认"},
		{LabelResolved, "已处理"},
		{LabelFixed, "已修复"},
		{LabelFalsePositive, "误报"},
		{LabelIgnored, "忽略"},
		{LabelDuplicate, "重复"},
		{LabelRiskAccepted, "风险接受"},
	}
	for i, tc := range validCases {
		if Labels[i] != tc.key {
			t.Errorf("Labels[%d] = %q, want %q", i, Labels[i], tc.key)
		}
		if !ValidLabel(tc.key) {
			t.Errorf("ValidLabel(%q) = false, want true", tc.key)
		}
		if got := LabelText(tc.key); got != tc.text {
			t.Errorf("LabelText(%q) = %q, want %q", tc.key, got, tc.text)
		}
	}

	invalidCases := []string{"", "unverified", "verified", "Pending", "FIXED", "in-progress", "unknown"}
	for _, key := range invalidCases {
		if ValidLabel(key) {
			t.Errorf("ValidLabel(%q) = true, want false", key)
		}
		if got := LabelText(key); got != key {
			t.Errorf("LabelText(%q) = %q, want %q", key, got, key)
		}
	}
}

// Deleting a project marks its library entries as orphaned, which must not
// alter their operator classification label or labeled_at timestamp.
func TestMarkOrphanedPreservesLabel(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "命令注入"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	if _, err := l.SetLabels(LabelChange{IDs: []string{e.ID}, Label: LabelRiskAccepted}, at); err != nil {
		t.Fatal(err)
	}
	n, err := l.MarkOrphaned("acme")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("MarkOrphaned = %d, want 1", n)
	}
	got := l.List("acme", "", 0)
	if len(got) != 1 || !got[0].Orphaned || got[0].Label != LabelRiskAccepted || !got[0].LabeledAt.Equal(at) {
		t.Fatalf("after MarkOrphaned: %+v", got)
	}
}

// When two entries in the index share the same library id, Open must treat that
// id as ambiguous and omit it from byID so SetLabels fails with UnknownRefsError
// instead of silently updating one of the colliding rows.
func TestOpenDropsAmbiguousDuplicateIDsFromIndex(t *testing.T) {
	root := t.TempDir()
	raw := `{
  "version": 1,
  "vulns": [
    {
      "id": "gv_dup1",
      "project_id": "acme",
      "source_id": "f_1",
      "title": "第一条",
      "created_at": "2026-10-01T00:00:00Z",
      "updated_at": "2026-10-01T00:00:00Z"
    },
    {
      "id": "gv_dup1",
      "project_id": "beta",
      "source_id": "f_2",
      "title": "第二条",
      "created_at": "2026-10-02T00:00:00Z",
      "updated_at": "2026-10-02T00:00:00Z"
    }
  ]
}
`
	if err := os.WriteFile(filepath.Join(root, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Open(root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = l.SetLabels(LabelChange{IDs: []string{"gv_dup1"}, Label: LabelConfirmed}, time.Now())
	var uerr *UnknownRefsError
	if !errors.As(err, &uerr) || !reflect.DeepEqual(uerr.Refs, []string{"gv_dup1"}) {
		t.Fatalf("err = %v, want UnknownRefsError([gv_dup1])", err)
	}
	for _, e := range l.List("", "", 0) {
		if e.Label != LabelPending {
			t.Fatalf("colliding entry %s was mutated to %q", e.SourceID, e.Label)
		}
	}
}

// New entries must use 128-bit random ids (gv_ + 32 hex chars) so ids do not
// collide as the library grows.
func TestNewEntryIDHas32HexChars(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.ID) != 3+32 || e.ID[:3] != "gv_" {
		t.Fatalf("new entry ID = %q (len %d), want gv_ + 32 hex chars", e.ID, len(e.ID))
	}
	for _, c := range e.ID[3:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Fatalf("non-hex char %q in ID %q", c, e.ID)
		}
	}
}
