package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// M5: two concurrent promotions each read the old .provenance.json and write
// it back; without a lock the later write drops the earlier history. Every
// promotion must survive.
func TestConcurrentPromotionsKeepEveryHistoryEntry(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	const count = 48
	paths := make([]string, 0, count)
	revisions := make([]string, 0, count)
	for i := 0; i < count; i++ {
		path := fmt.Sprintf("dicts/gen/p%d.txt", i)
		if _, err := store.Put(path, fmt.Sprintf("word-%d\n", i), ""); err != nil {
			t.Fatal(err)
		}
		revision, exists, err := revisionOf(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil || !exists {
			t.Fatalf("%s: %v (exists=%v)", path, err, exists)
		}
		paths = append(paths, path)
		revisions = append(revisions, revision)
	}
	start := make(chan struct{})
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := range paths {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if _, err := store.Promote(paths[i], revisions[i]); err != nil {
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	promotions, err := readPromotions(filepath.Join(dir, provenanceFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(promotions) != count {
		t.Fatalf("promotion history has %d entries, want %d", len(promotions), count)
	}
}

// M7: one unreadable file must not fail the whole list; the row says why.
func TestAnUnreadableFileDegradesToAReportedRow(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	if _, err := store.Put("dicts/gen/secret.txt", "secret\n", ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "dicts", "gen", "secret.txt")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	rows, matched, err := store.List(ListOptions{Kind: "dicts"})
	if err != nil {
		t.Fatalf("List failed on one unreadable file: %v", err)
	}
	if matched != 1 {
		t.Fatalf("matched = %d, want the degraded row", matched)
	}
	row := rows[0]
	if row.Path != "dicts/gen/secret.txt" || row.State != "failed" || row.Reason == "" {
		t.Fatalf("row = %+v, want a failed row with a reason", row)
	}
}

// M7: the console and the brick agree on <kind>/gen/ at any depth. List,
// content, delete and promote accept the same nested generated path.
func TestNestedGeneratedPathsAreConsistentAcrossOperations(t *testing.T) {
	dir := t.TempDir()
	writeNested := func(rel, body string) string {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	contentPath := "dicts/gen/sub/content.txt"
	deletePath := "dicts/gen/sub/delete.txt"
	promotePath := "dicts/gen/sub/promote.txt"
	writeNested(contentPath, "content\n")
	writeNested(deletePath, "delete\n")
	writeNested(promotePath, "promote\n")
	store := New(dir)

	rows, _, err := store.List(ListOptions{Kind: "dicts"})
	if err != nil {
		t.Fatal(err)
	}
	revisions := map[string]string{}
	for _, row := range rows {
		revisions[row.Path] = row.Revision
	}
	for _, path := range []string{contentPath, deletePath, promotePath} {
		if _, ok := revisions[path]; !ok {
			t.Fatalf("nested generated path %s is missing from the list", path)
		}
	}

	content, err := store.Content(ContentRef{Kind: "dicts", Origin: OriginGenerated, Path: contentPath})
	if err != nil || content != "content\n" {
		t.Fatalf("content = %q, %v", content, err)
	}
	if err := store.Delete(deletePath, revisions[deletePath]); err != nil {
		t.Fatalf("delete nested generated path: %v", err)
	}
	if _, err := store.Promote(promotePath, revisions[promotePath]); err != nil {
		t.Fatalf("promote nested generated path: %v", err)
	}

	// A nested path outside gen/ is outside the kind layout: it is neither
	// listed nor accepted by the operations.
	writeNested("dicts/sub/ignored.txt", "ignored\n")
	rows, _, err = store.List(ListOptions{Kind: "dicts"})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Path == "dicts/sub/ignored.txt" {
			t.Fatalf("an out-of-layout nested path was listed: %+v", row)
		}
	}
	if _, err := store.Content(ContentRef{Kind: "dicts", Origin: OriginInstance, Path: "dicts/sub/ignored.txt"}); err == nil {
		t.Fatal("content accepted an out-of-layout nested path")
	}
}
