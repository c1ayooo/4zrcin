package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustPut(t *testing.T, s *Store, path, content string) {
	t.Helper()
	if _, err := s.Put(path, content, ""); err != nil {
		t.Fatalf("put %s: %v", path, err)
	}
}

const fingerA = "- name: rev-a\n  rule:\n    - regexps:\n        body:\n          - rev-a-marker\n"
const fingerB = "- name: rev-b\n  rule:\n    - regexps:\n        body:\n          - rev-b-marker\n"

func readMark(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, RevisionFile))
	if err != nil {
		return "(no mark: " + err.Error() + ")"
	}
	return strings.TrimSpace(string(b))
}

// The revision is the content of what the engines load: a changed finger
// changes it, a touched-but-identical file does not, and a dictionary —
// which engines do not load — does not.
func TestRevisionFollowsEngineFacingContentOnly(t *testing.T) {
	s := New(t.TempDir())
	rev0, err := s.Revision()
	if err != nil || rev0 == "" {
		t.Fatalf("empty library revision = %q, %v", rev0, err)
	}
	mustPut(t, s, "fingers/http/a.yaml", fingerA)
	rev1, err := s.Revision()
	if err != nil || rev1 == rev0 {
		t.Fatalf("adding a finger must change the revision: %q vs %q %v", rev1, rev0, err)
	}
	// Same content, new file times: same revision.
	if err := os.Chtimes(filepath.Join(s.Dir, "fingers/http/a.yaml"), time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rev, _ := s.Revision(); rev != rev1 {
		t.Fatalf("a touched file changed the revision: %q vs %q", rev, rev1)
	}
	// A dictionary is not engine-facing.
	mustPut(t, s, "dicts/words.txt", "alpha\nbeta\n")
	if rev, _ := s.Revision(); rev != rev1 {
		t.Fatalf("a dictionary changed the revision: %q vs %q", rev, rev1)
	}
	// A changed finger does.
	if _, err := s.Put("fingers/http/a.yaml", fingerB, revisionOf2(t, s, "fingers/http/a.yaml")); err != nil {
		t.Fatal(err)
	}
	rev2, _ := s.Revision()
	if rev2 == rev1 {
		t.Fatal("changing a finger did not change the revision")
	}
	// And so does a deleted one.
	if err := s.Delete("fingers/http/a.yaml", revisionOf2(t, s, "fingers/http/a.yaml")); err != nil {
		t.Fatal(err)
	}
	if rev, _ := s.Revision(); rev != rev0 {
		t.Fatalf("deleting the finger should return to the empty revision: %q vs %q", rev, rev0)
	}
}

func revisionOf2(t *testing.T, s *Store, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.Dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return revision(data)
}

// 复现：节点只在库的版本标记与推送的版本一致时才重载。标记必须跟着每一次写入走——
// 操作员写的、远端同步来的——并且等于当时的版本；写完要通知推送方。
func TestEveryWriteMarksTheRevisionAndTellsThePusher(t *testing.T) {
	s := New(t.TempDir())
	var heard []string
	s.SetOnChange(func(rev string) { heard = append(heard, rev) })

	mustPut(t, s, "fingers/http/a.yaml", fingerA)
	rev, _ := s.Revision()
	if got := readMark(t, s.Dir); got != rev {
		t.Fatalf("after Put the mark is %q, the revision %q", got, rev)
	}
	if len(heard) != 1 || heard[0] != rev {
		t.Fatalf("pusher heard %v, want the new revision once", heard)
	}

	// A remote sync's batch write takes the same path.
	prev := rev
	if err := s.ApplyRemote(map[string][]byte{"pocs/p-1.yaml": []byte("id: p-1\ninfo:\n  name: p1\n  severity: info\n")}, nil); err != nil {
		t.Fatal(err)
	}
	rev, _ = s.Revision()
	if rev == prev || readMark(t, s.Dir) != rev {
		t.Fatalf("ApplyRemote did not move the mark: mark %q, revision %q", readMark(t, s.Dir), rev)
	}
	if len(heard) != 2 || heard[1] != rev {
		t.Fatalf("pusher heard %v after the sync, want the new revision", heard)
	}
	// A write that changes nothing engine-facing still leaves a correct mark.
	mustPut(t, s, "dicts/words.txt", "alpha\n")
	if readMark(t, s.Dir) != rev || len(heard) != 3 {
		t.Fatalf("mark %q, heard %v", readMark(t, s.Dir), heard)
	}
	list, _, err := s.List(ListOptions{})
	if err != nil || len(list) != 3 {
		t.Fatalf("the mark must not be listed as a rule: %d %v", len(list), err)
	}
	for _, row := range list {
		if strings.Contains(row.Path, RevisionFile) {
			t.Fatalf("the mark is listed: %+v", row)
		}
	}
}
