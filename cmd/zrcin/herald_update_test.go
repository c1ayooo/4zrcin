package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/c1ayooo/4zherald"
)

// 发布检测的失败模式：当前版本 dev 不能误报更新；发布资产下载后必须校验
// SHA-256 才落到 staging。这里用本地假 GitHub 回放 release，不打外网。
func TestUpdateServiceChecksAndPreparesVerifiedAsset(t *testing.T) {
	assetName := "zrcin_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	payload := []byte("fake release payload")
	sum := sha256.Sum256(payload)
	sumText := hex.EncodeToString(sum[:]) + "  " + assetName + "\n"

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/c1ayooo/4zrcin/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v9.9.9",
				"html_url": server.URL + "/release",
				"body":     "发布说明原文",
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": server.URL + "/asset"},
					{"name": "SHA256SUMS", "browser_download_url": server.URL + "/sums"},
				},
			})
		case "/asset":
			_, _ = w.Write(payload)
		case "/sums":
			_, _ = w.Write([]byte(sumText))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	src, err := newGitHubReleaseSource(heraldRepo, "")
	if err != nil {
		t.Fatal(err)
	}
	src.client.Base = server.URL
	svc := &updateService{
		dataDir: t.TempDir(),
		source:  src,
		checker: herald.NewChecker(src, time.Hour),
	}

	oldVersion := buildVersion
	buildVersion = "v1.0.0"
	defer func() { buildVersion = oldVersion }()

	st, err := svc.Check(context.Background(), false)
	if err != nil || st.State != herald.StateUpdateAvailable || !st.UpdateAvailable {
		t.Fatalf("check = %+v, %v", st, err)
	}
	st, err = svc.Prepare(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Verified || st.Prepared == "" {
		t.Fatalf("prepare did not verify artifact: %+v", st)
	}
	got, err := os.ReadFile(st.Prepared)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("staged artifact = %q, %v", got, err)
	}
	if filepath.Dir(st.Prepared) != filepath.Join(svc.dataDir, "update", "staging") {
		t.Fatalf("artifact escaped staging dir: %s", st.Prepared)
	}
}

func TestUpdateServiceRefusesDevBuildUpdateClaim(t *testing.T) {
	src, err := newGitHubReleaseSource(heraldRepo, "")
	if err != nil {
		t.Fatal(err)
	}
	svc := &updateService{dataDir: t.TempDir(), source: src, checker: herald.NewChecker(src, time.Hour)}
	st := herald.Status{Current: herald.Version{Tag: "dev"}, Latest: herald.Release{Tag: "v9.9.9"}}
	if herald.UpdateAvailable(st.Current, st.Latest) {
		t.Fatal("dev build must not claim an update")
	}
	_ = svc
}
