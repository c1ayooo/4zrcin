package settings

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func newKBSourceStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestKBSourceDefaults(t *testing.T) {
	s := newKBSourceStore(t)
	ks := s.KBSource()
	if ks.Repo != DefaultKBSourceRepo || ks.Ref != DefaultKBSourceRef || ks.IntervalHours != DefaultKBSourceIntervalHours {
		t.Fatalf("defaults = %+v", ks)
	}
	view := s.KBSourceView()
	if view.TokenSet || view.Repo != DefaultKBSourceRepo {
		t.Fatalf("view = %+v", view)
	}
}

func TestValidateKBSource(t *testing.T) {
	good := KBSourceInput{Repo: "acme/kb", Ref: "main", IntervalHours: 6}
	if err := ValidateKBSource(good); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	cases := []KBSourceInput{
		{Repo: "not-a-repo", Ref: "main"},
		{Repo: "acme/kb", Ref: "../bad"},
		{Repo: "acme/kb", Ref: "/leading"},
		{Repo: "acme/kb", Ref: "main", IntervalHours: -1},
		{Repo: "acme/kb", Ref: "main", IntervalHours: MaxKBSourceIntervalHours + 1},
	}
	for _, in := range cases {
		if err := ValidateKBSource(in); err == nil {
			t.Fatalf("input accepted: %+v", in)
		}
	}
}

func TestSetKBSourceTokenIsWriteOnly(t *testing.T) {
	s := newKBSourceStore(t)
	if err := s.SetKBSource(KBSourceInput{Repo: "acme/kb", Ref: "main", Token: "secret", IntervalHours: 3}); err != nil {
		t.Fatal(err)
	}
	if got := s.KBSourceView(); !got.TokenSet || got.IntervalHours != 3 {
		t.Fatalf("view = %+v", got)
	}
	// The token never appears in the API view's JSON.
	b, _ := json.Marshal(s.KBSourceView())
	if strings.Contains(string(b), "secret") {
		t.Fatalf("token leaked into view: %s", b)
	}
	// An empty token keeps the stored one.
	if err := s.SetKBSource(KBSourceInput{Repo: "acme/kb", Ref: "main", IntervalHours: 4}); err != nil {
		t.Fatal(err)
	}
	if !s.KBSourceView().TokenSet {
		t.Fatal("empty token save cleared the stored token")
	}
	// ClearToken removes it.
	if err := s.SetKBSource(KBSourceInput{Repo: "acme/kb", Ref: "main", ClearToken: true, IntervalHours: 4}); err != nil {
		t.Fatal(err)
	}
	if s.KBSourceView().TokenSet {
		t.Fatal("ClearToken did not remove the token")
	}
}

func TestSetKBSourcePersistsAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	// The console has no branch field: a source saved without one reads master.
	if err := s.SetKBSource(KBSourceInput{Repo: "acme/kb", Ref: "", IntervalHours: 12}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	ks := reloaded.KBSource()
	if ks.Repo != "acme/kb" || ks.Ref != "master" || ks.IntervalHours != 12 {
		t.Fatalf("reloaded = %+v", ks)
	}
}

func TestModelSavePreservesKBSource(t *testing.T) {
	s := newKBSourceStore(t)
	if err := s.SetKBSource(KBSourceInput{Repo: "acme/kb", Ref: "main", IntervalHours: 9}); err != nil {
		t.Fatal(err)
	}
	// A model-only save (the common console PUT) must not wipe the source.
	model := s.Get().Model
	model.BaseURL = "https://example.com"
	model.APIKey = "k"
	model.Model = "m"
	if err := s.Save(File{Model: model}); err != nil {
		t.Fatal(err)
	}
	ks := s.KBSource()
	if ks.Repo != "acme/kb" || ks.IntervalHours != 9 {
		t.Fatalf("model save wiped the knowledge source: %+v", ks)
	}
}

func TestKBSourceInterval(t *testing.T) {
	s := newKBSourceStore(t)
	if got := s.KBSourceInterval(); got.Hours() != float64(DefaultKBSourceIntervalHours) {
		t.Fatalf("interval = %v", got)
	}
	if err := s.SetKBSource(KBSourceInput{Repo: "acme/kb", Ref: "main", IntervalHours: 0}); err != nil {
		t.Fatal(err)
	}
	if got := s.KBSourceInterval(); got != 0 {
		t.Fatalf("interval 0 = %v", got)
	}
}
