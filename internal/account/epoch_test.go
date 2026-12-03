package account

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epoch 0 is the pre-epoch format: the console signing key is the instance
// secret itself, byte for byte. This is the upgrade path — sessions minted by
// an older build keep verifying until the first password change.
func TestConsoleSigningKeyEpochZeroIsInstanceSecret(t *testing.T) {
	secret := []byte("instance-secret-0123456789abcdefghij")
	got := ConsoleSigningKey(secret, 0)
	if !bytes.Equal(got, secret) {
		t.Fatalf("epoch 0 key = %x, want the instance secret unchanged", got)
	}
}

// Every later epoch derives a distinct 32-byte key from the instance secret;
// the same inputs always derive the same key, because a restart must reproduce
// exactly what the running process signed with.
func TestConsoleSigningKeyDerivesFromEpoch(t *testing.T) {
	secret := []byte("instance-secret-0123456789abcdefghij")
	k1 := ConsoleSigningKey(secret, 1)
	k2 := ConsoleSigningKey(secret, 2)
	otherSecret := ConsoleSigningKey([]byte("another-instance-secret-0123456789"), 1)
	if len(k1) != 32 {
		t.Fatalf("derived key = %d bytes, want 32", len(k1))
	}
	if bytes.Equal(k1, secret) {
		t.Fatal("epoch 1 key equals the instance secret; the derivation is a no-op")
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("epochs 1 and 2 derive the same key")
	}
	if !bytes.Equal(k1, ConsoleSigningKey(secret, 1)) {
		t.Fatal("derivation is not deterministic")
	}
	if bytes.Equal(k1, otherSecret) {
		t.Fatal("different instance secrets derive the same epoch key")
	}
}

// A missing epoch file is epoch 0, not an error: existing deployments upgrade
// without creating the file.
func TestSessionEpochMissingFileIsZero(t *testing.T) {
	path := ConsoleEpochPath(t.TempDir())
	e, err := OpenConsoleEpoch(path)
	if err != nil {
		t.Fatalf("missing epoch file: %v", err)
	}
	if e.Value() != 0 {
		t.Fatalf("missing epoch file = %d, want 0", e.Value())
	}
}

// Bump persists the next epoch as one decimal integer and reopens to the same
// value: the file, not process memory, is what a restart reads.
func TestSessionEpochBumpPersists(t *testing.T) {
	path := ConsoleEpochPath(t.TempDir())
	e, err := OpenConsoleEpoch(path)
	if err != nil {
		t.Fatal(err)
	}
	next, err := e.Bump()
	if err != nil || next != 1 {
		t.Fatalf("first bump = %d, %v; want 1, nil", next, err)
	}
	if e.Value() != 1 {
		t.Fatalf("in-memory epoch = %d, want 1", e.Value())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "1\n" {
		t.Fatalf("epoch file = %q, want one decimal integer with a trailing newline", raw)
	}
	again, err := OpenConsoleEpoch(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if again.Value() != 1 {
		t.Fatalf("reopened epoch = %d, want 1", again.Value())
	}
	if next, err := again.Bump(); err != nil || next != 2 {
		t.Fatalf("second bump = %d, %v; want 2, nil", next, err)
	}
}

// A file that exists but does not hold a decimal integer is a configuration
// error naming its path: silently reading it as 0 would resurrect every
// session the operator thought was revoked, and silently picking a new value
// would log everyone out without saying why.
func TestSessionEpochRejectsCorruptFile(t *testing.T) {
	for _, content := range []string{"not-a-number\n", "", "-1\n", "1.5\n"} {
		path := ConsoleEpochPath(t.TempDir())
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := OpenConsoleEpoch(path)
		if err == nil {
			t.Fatalf("epoch file %q accepted", content)
		}
		if !strings.Contains(err.Error(), path) {
			t.Fatalf("error does not name the epoch file %s: %v", path, err)
		}
	}
}

// A bump that cannot write must fail, name the path, and leave the in-memory
// epoch where it was — the caller reports the error instead of installing a
// key that a restart would not reproduce.
func TestSessionEpochBumpNamesPathOnWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dir", "console.epoch")
	e, err := OpenConsoleEpoch(path)
	if err != nil {
		t.Fatalf("missing file must read as epoch 0: %v", err)
	}
	if _, err := e.Bump(); err == nil {
		t.Fatal("bump into a missing directory succeeded")
	} else if !strings.Contains(err.Error(), path) {
		t.Fatalf("error does not name the epoch file %s: %v", path, err)
	}
	if e.Value() != 0 {
		t.Fatalf("failed bump advanced the in-memory epoch to %d", e.Value())
	}
}
