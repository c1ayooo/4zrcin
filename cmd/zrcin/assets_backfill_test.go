package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	assetstore "github.com/c1ayooo/4zassets/store"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func model2Fact(kind, title string) shellmodel.Fact {
	return shellmodel.Fact{Kind: kind, Title: title, DeclaredConfidence: "observed"}
}

// assetsHubFixture attaches a real project runtime, so the library the tests
// see is the one attach opened — the project's own (docs/assets.md), not a
// standalone handle.
func assetsHubFixture(t *testing.T) (*hub, *project.Project) {
	t.Helper()
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := newBootHub(ctx, m)
	k := h.attach(p)
	if k == nil || k.srv.ProductState().AssetLibrary == nil || k.assets == nil {
		t.Fatal("attach must open the project's own asset library")
	}
	t.Cleanup(func() {
		// 回填 goroutine 先收尾，再关卡与删目录，否则它会往已关闭的库里写。
		waitAssetBackfill(k, 5*time.Second)
		_ = k.assets.Store.Close()
		_ = p.Store.Close()
	})
	return h, p
}

// The library is project-owned: attach opens it at <项目目录>/assets/assets.db
// (same level as the ledger), the boot backfill runs against this project's
// ledger with its marker in this project's store, and the OnFact hook mirrors
// new facts into the same store. The project directory leaving (delete) takes
// the library with it — no separate cleanup.
func TestAttachOpensTheProjectsOwnLibrary(t *testing.T) {
	h, p := assetsHubFixture(t)
	k := h.kit(p.ID)
	if _, err := os.Stat(filepath.Join(p.Dir, "assets", "assets.db")); err != nil {
		t.Fatalf("library file is not beside the ledger: %v", err)
	}

	// The attach-time backfill of the fresh library converges on its marker.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok, _ := k.assets.Store.GetMeta("backfill_done_v2"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("attach did not run the fresh library's backfill (no marker)")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A fact write lands in the project's own library through the OnFact hook.
	// The source row hangs off the mirrored leaf (the subdomain under its root
	// domain), so the poll watches the whole membership, not just the roots.
	if _, err := p.Store.AddFact(model2Fact("host", "hook.example.com")); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for {
		done := false
		res, err := k.assets.Store.Search(p.ID, "", assetstore.SearchOptions{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range res.Items {
			sources, err := k.assets.Store.Sources(a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(sources) == 1 && sources[0].ProjectID == p.ID {
				done = true
				break
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fact write was not mirrored into the project's own library")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The instance face is gone: every /api/assets route on the instance base
// answers the instance's plain 404 (the same as any unknown instance path) —
// the capability moved to /p/<id>/api/assets/…. Old clients must not get
// stale answers from a face that no longer exists.
func TestInstanceAssetRoutesAreGone(t *testing.T) {
	h, _ := assetsHubFixture(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/assets"},
		{http.MethodGet, "/api/assets/tree"},
		{http.MethodGet, "/api/assets/units"},
		{http.MethodGet, "/api/assets/1"},
		{http.MethodGet, "/api/assets/export"},
		{http.MethodPost, "/api/assets/units"},
		{http.MethodPost, "/api/assets/rebuild?confirm=assets"},
		{http.MethodDelete, "/api/assets/units/1"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d %s, want the instance 404", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
