package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/account"
)

// testJWTSecret is the fixed instance signing secret the auth tests share.
// A real instance generates its own (ensureInstanceSecret); the tests only
// need one stable key so minted operator tokens verify at the gate.
var testJWTSecret = []byte("test-instance-signing-secret-0123456789abcdef")

// testAuth builds the gate the way the tests need it: accounts may be nil
// (the login/register endpoints then answer 500, which those tests never
// touch), and sessions nil means no harness credential is accepted. Each gate
// gets its own epoch file in the test's temp dir, so a password change in one
// test cannot revoke another test's tokens.
func testAuth(t *testing.T, accounts *account.Store, sessions sessionResolver) *consoleAuth {
	t.Helper()
	epoch, err := account.OpenConsoleEpoch(account.ConsoleEpochPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return newConsoleAuth(accounts, testJWTSecret, epoch, sessions)
}

// testAccountStore opens a throwaway account store. Callers Create their own
// account when a test must exercise the login path.
func testAccountStore(t *testing.T) *account.Store {
	t.Helper()
	s, err := account.Open(filepath.Join(t.TempDir(), "account.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// operatorJWT mints a valid operator session token, the successor of the old
// shared console token in these tests.
func operatorJWT(t *testing.T, username string) string {
	t.Helper()
	return operatorJWTWithSecret(t, testJWTSecret, username)
}

// operatorJWTWithSecret mints a token the pre-epoch way: signed directly with
// the instance secret, which is exactly what epoch 0 still verifies.
func operatorJWTWithSecret(t *testing.T, secret []byte, username string) string {
	t.Helper()
	signer, err := account.NewSigner(secret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := signer.Sign(&account.User{ID: 1, Username: username})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
