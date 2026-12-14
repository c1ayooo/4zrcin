package main

// The build-time fetch is a maintainer action with one destructive edge: with
// -commit it rewrites the embedded directory and removes JSON files the remote
// no longer has. These tests pin the preview/commit split, the stale-file
// sweep and the all-or-nothing validation before any write.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func kbFetchEntry(id, detail string) string {
	e := map[string]any{
		"id":          id,
		"title":       "条目 " + id,
		"description": "摘要 " + id,
		"detail":      detail,
		"source":      "测试来源",
	}
	b, _ := json.MarshalIndent(e, "", "  ")
	return string(b) + "\n"
}

func kbFetchTarball(tree map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range tree {
		_ = tw.WriteHeader(&tar.Header{
			Name: "acme-kb-abc/" + name, Mode: 0o644,
			Size: int64(len(body)), Typeflag: tar.TypeReg,
		})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func kbFetchServer(t *testing.T, tree map[string]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/commits"):
			_ = json.NewEncoder(w).Encode([]map[string]string{{"sha": "c1"}})
		case strings.Contains(r.URL.Path, "/tarball/"):
			_, _ = w.Write(kbFetchTarball(tree))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestKBFetchPreviewsWithoutWriting(t *testing.T) {
	server := kbFetchServer(t, map[string]string{"entries/kb001.json": kbFetchEntry("kb001", "first")})
	out := t.TempDir()
	var buf bytes.Buffer
	err := run([]string{
		"-repo", "acme/kb", "-ref", "main",
		"-api-base", server.URL, "-out", out,
	}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "预览") || !strings.Contains(buf.String(), "1 条知识") {
		t.Fatalf("output = %q", buf.String())
	}
	if _, err := os.Stat(filepath.Join(out, "kb001.json")); !os.IsNotExist(err) {
		t.Fatal("preview wrote an entry")
	}
}

func TestKBFetchCommitWritesCanonicalEntriesAndDropsStaleJSON(t *testing.T) {
	server := kbFetchServer(t, map[string]string{"entries/kb001.json": kbFetchEntry("kb001", "first")})
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "stale.json"), []byte(`{"id":"stale"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "README.md"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err := run([]string{
		"-repo", "acme/kb", "-ref", "main",
		"-api-base", server.URL, "-out", out, "-commit",
	}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "写入") || !strings.Contains(buf.String(), "1 个过期文件") {
		t.Fatalf("output = %q", buf.String())
	}
	data, err := os.ReadFile(filepath.Join(out, "kb001.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"id": "kb001"`) || !strings.Contains(string(data), "first") {
		t.Fatalf("written entry = %s", data)
	}
	if _, err := os.Stat(filepath.Join(out, "stale.json")); !os.IsNotExist(err) {
		t.Fatal("stale JSON survived the commit")
	}
	if body, err := os.ReadFile(filepath.Join(out, "README.md")); err != nil || string(body) != "keep me" {
		t.Fatalf("README was touched: %q, %v", body, err)
	}
}

func TestKBFetchRejectsAnInvalidEntryBeforeWriting(t *testing.T) {
	server := kbFetchServer(t, map[string]string{
		"entries/kb001.json": kbFetchEntry("kb001", "first"),
		"entries/bad.json":   `{"id":"bad","title":"t","description":"d"}`,
	})
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "keep.json"), []byte(`{"id":"keep"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err := run([]string{
		"-repo", "acme/kb", "-ref", "main",
		"-api-base", server.URL, "-out", out, "-commit",
	}, &buf)
	if err == nil || !strings.Contains(err.Error(), "知识文件不合法") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(out, "keep.json")); statErr != nil {
		t.Fatal("a rejected batch removed an existing file")
	}
	if _, statErr := os.Stat(filepath.Join(out, "kb001.json")); !os.IsNotExist(statErr) {
		t.Fatal("a rejected batch wrote an entry")
	}
}
