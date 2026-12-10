package ghmonitor

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/c1ayooo/4zops/github"
)

func TestTokensMaskAddRemoveAndFileMode(t *testing.T) {
	root := t.TempDir()
	s, err := New(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	const secret = "ghp_supersecret1234"
	views, err := s.AddTokens([]github.Token{{Label: "ci-1", Value: secret}})
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].Label != "ci-1" || views[0].Masked != github.MaskToken(secret) {
		t.Fatalf("unexpected token view: %+v", views)
	}
	if views[0].State != "active" {
		t.Fatalf("fresh token state = %q, want active", views[0].State)
	}
	raw, err := json.Marshal(views)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Fatal("token view leaked the original value")
	}
	if _, err := s.AddTokens([]github.Token{{Label: "ci-1", Value: "other"}}); err == nil {
		t.Fatal("duplicate label must be rejected")
	}
	if _, err := s.AddTokens([]github.Token{{Label: "bad\nlabel", Value: "x"}}); err == nil {
		t.Fatal("newline label must be rejected")
	}
	if _, err := s.AddTokens([]github.Token{{Label: "empty", Value: "  "}}); err == nil {
		t.Fatal("empty token must be rejected")
	}

	info, err := os.Stat(tokensPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %o, want 600", info.Mode().Perm())
	}

	views, err = s.RemoveTokens([]string{"ci-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 0 {
		t.Fatalf("token not removed: %+v", views)
	}
	stored, err := LoadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 0 {
		t.Fatalf("stored tokens = %d, want 0", len(stored))
	}
}
