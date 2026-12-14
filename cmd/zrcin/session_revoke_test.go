package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/account"
	"github.com/c1ayooo/4zrcin/internal/testutil"
)

// The console session revocation contract: the signing key is derived from the
// instance secret and a persisted epoch, so a password change revokes every
// token minted under the old epoch while the instance secret (and the Hub
// credential derived from it) stays untouched.

func consoleStatus(t *testing.T, base, token string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, base+"/api/board", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode
}

func loginToken(t *testing.T, base, username, password string) string {
	t.Helper()
	res, err := http.Post(base+"/api/auth/login", "application/json",
		strings.NewReader(`{"username":"`+username+`","password":"`+password+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || out.Data.Token == "" {
		t.Fatalf("login %s: %v", username, err)
	}
	return out.Data.Token
}

func accountChange(t *testing.T, base, token, body string) (int, map[string]any, []*http.Cookie) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/api/auth/account", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out, res.Cookies()
}

func accountToken(t *testing.T, out map[string]any) string {
	t.Helper()
	data, _ := out["data"].(map[string]any)
	token, _ := data["token"].(string)
	if token == "" {
		t.Fatalf("account response carries no token: %v", out)
	}
	return token
}

func newTestConsoleAuth(t *testing.T, accounts *account.Store, secret []byte, epoch *account.ConsoleEpoch) *consoleAuth {
	t.Helper()
	return newConsoleAuth(accounts, secret, epoch, nil)
}

// newPasswordChangeGate starts a gate over a fresh account ("operator" /
// "old-pass-11") and a fresh epoch file. The server is closed by cleanup.
func newPasswordChangeGate(t *testing.T) string {
	t.Helper()
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	epoch, err := account.OpenConsoleEpoch(account.ConsoleEpochPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, testJWTSecret, epoch)))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestPasswordChangeRevokesOlderSessions: a token issued before the password
// change is rejected on its very next request on another device. The
// credential that authorized the change is an old-epoch token too, so it is
// rejected as well; only the response's fresh token survives.
func TestPasswordChangeRevokesOlderSessions(t *testing.T) {
	base := newPasswordChangeGate(t)
	older := loginToken(t, base, "operator", "old-pass-11")   // the other device
	current := loginToken(t, base, "operator", "old-pass-11") // the device changing the password
	if code := consoleStatus(t, base, older); code != http.StatusOK {
		t.Fatalf("older token before the change = %d, want 200", code)
	}

	if code, out, _ := accountChange(t, base, current, `{"currentPassword":"old-pass-11","newPassword":"new-pass-42"}`); code != http.StatusOK {
		t.Fatalf("password change = %d %v, want 200", code, out)
	}
	if code := consoleStatus(t, base, older); code != http.StatusUnauthorized {
		t.Fatalf("older token after the change = %d, want 401", code)
	}
	if code := consoleStatus(t, base, current); code != http.StatusUnauthorized {
		t.Fatalf("pre-change token of the changing device = %d, want 401", code)
	}
}

// TestPasswordChangeIssuesFreshSession: the token in the change response is
// signed under the new epoch, and the browser cookie is re-issued with it, so
// the changing session continues without a re-login.
func TestPasswordChangeIssuesFreshSession(t *testing.T) {
	base := newPasswordChangeGate(t)
	token := loginToken(t, base, "operator", "old-pass-11")
	code, out, cookies := accountChange(t, base, token, `{"currentPassword":"old-pass-11","newPassword":"new-pass-42"}`)
	if code != http.StatusOK {
		t.Fatalf("password change = %d %v, want 200", code, out)
	}
	fresh := accountToken(t, out)
	if code := consoleStatus(t, base, fresh); code != http.StatusOK {
		t.Fatalf("fresh token after the change = %d, want 200", code)
	}
	if len(cookies) == 0 || cookies[0].Name != consoleCookie || cookies[0].Value != fresh {
		t.Fatalf("password change did not re-issue the session cookie: %v", cookies)
	}
}

// TestPasswordChangeKeepsHubAccessToken is the regression guard for remote
// scans: the Hub credential is derived from the instance secret, so revoking
// console sessions must not touch `<data>/jwt.key`.
func TestPasswordChangeKeepsHubAccessToken(t *testing.T) {
	dir := t.TempDir()
	secret, secretPath, _, err := ensureInstanceSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	before := hubAccessToken(secret, dir)

	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	epoch, err := account.OpenConsoleEpoch(account.ConsoleEpochPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, []byte(secret), epoch)))
	defer srv.Close()

	token := loginToken(t, srv.URL, "operator", "old-pass-11")
	if code, out, _ := accountChange(t, srv.URL, token, `{"currentPassword":"old-pass-11","newPassword":"new-pass-42"}`); code != http.StatusOK {
		t.Fatalf("password change = %d %v, want 200", code, out)
	}

	// The instance secret file is byte-identical, so a restart derives the same
	// Hub credential and remote scans reconnect.
	raw, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(raw)) != secret {
		t.Fatal("password change rewrote the instance secret")
	}
	reread, _, generated, err := ensureInstanceSecret(dir)
	if err != nil || generated || reread != secret {
		t.Fatalf("restart secret: generated=%t err=%v", generated, err)
	}
	if got := hubAccessToken(reread, dir); got != before {
		t.Fatalf("Hub access token changed across a password change: %s != %s", got, before)
	}
}

// TestPasswordChangeRevocationSurvivesRestart: the epoch is the source a
// restart reads, so the new token still works and the old one stays dead.
func TestPasswordChangeRevocationSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	secret, _, _, err := ensureInstanceSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	epochPath := account.ConsoleEpochPath(dir)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

	first, err := account.OpenConsoleEpoch(epochPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, []byte(secret), first)))
	old := loginToken(t, srv.URL, "operator", "old-pass-11")
	code, out, _ := accountChange(t, srv.URL, old, `{"currentPassword":"old-pass-11","newPassword":"new-pass-42"}`)
	if code != http.StatusOK {
		t.Fatalf("password change = %d %v, want 200", code, out)
	}
	fresh := accountToken(t, out)
	srv.Close()

	// Restart: same instance secret, same account store, epoch read from disk.
	restarted, err := account.OpenConsoleEpoch(epochPath)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Value() == 0 {
		t.Fatal("password change did not persist an epoch")
	}
	again := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, []byte(secret), restarted)))
	defer again.Close()

	if code := consoleStatus(t, again.URL, fresh); code != http.StatusOK {
		t.Fatalf("fresh token after restart = %d, want 200", code)
	}
	if code := consoleStatus(t, again.URL, old); code != http.StatusUnauthorized {
		t.Fatalf("pre-change token after restart = %d, want 401", code)
	}
}

// TestLegacyEpochZeroTokenStillVerifies is the upgrade path: with no epoch
// file, the signing key is the instance secret itself, so a token signed by
// the previous version keeps working.
func TestLegacyEpochZeroTokenStillVerifies(t *testing.T) {
	dir := t.TempDir()
	secret, _, _, err := ensureInstanceSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := account.OpenConsoleEpoch(account.ConsoleEpochPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if epoch.Value() != 0 {
		t.Fatalf("fresh instance epoch = %d, want 0", epoch.Value())
	}
	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, []byte(secret), epoch)))
	defer srv.Close()

	legacy := operatorJWTWithSecret(t, []byte(secret), "operator")
	if code := consoleStatus(t, srv.URL, legacy); code != http.StatusOK {
		t.Fatalf("pre-epoch token at epoch 0 = %d, want 200", code)
	}
}

// TestUsernameOnlyChangeKeepsSessions: renaming is not a password change, so
// the epoch stays put and other devices keep their sessions.
func TestUsernameOnlyChangeKeepsSessions(t *testing.T) {
	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	epochPath := account.ConsoleEpochPath(t.TempDir())
	epoch, err := account.OpenConsoleEpoch(epochPath)
	if err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, testJWTSecret, epoch)))
	defer srv.Close()

	deviceA := loginToken(t, srv.URL, "operator", "old-pass-11")
	deviceB := loginToken(t, srv.URL, "operator", "old-pass-11")
	code, out, _ := accountChange(t, srv.URL, deviceA, `{"currentPassword":"old-pass-11","username":"chief"}`)
	if code != http.StatusOK {
		t.Fatalf("rename = %d %v, want 200", code, out)
	}
	fresh := accountToken(t, out)

	if reopened, err := account.OpenConsoleEpoch(epochPath); err != nil {
		t.Fatal(err)
	} else if reopened.Value() != 0 {
		t.Fatalf("rename advanced the signing epoch to %d", reopened.Value())
	}
	if code := consoleStatus(t, srv.URL, deviceB); code != http.StatusOK {
		t.Fatalf("other device after a rename = %d, want 200", code)
	}
	if code := consoleStatus(t, srv.URL, fresh); code != http.StatusOK {
		t.Fatalf("rename response token = %d, want 200", code)
	}
	if _, err := st.ByUsername("chief"); err != nil {
		t.Fatalf("rename did not reach the store: %v", err)
	}
}

// TestPasswordChangeReportsUnwritableEpoch: when the epoch cannot be written
// the change fails loudly, names the file, and does not swap the signer — the
// old session still verifies because no revocation silently happened.
func TestPasswordChangeReportsUnwritableEpoch(t *testing.T) {
	epochPath := filepath.Join(t.TempDir(), "missing-dir", "console.epoch")
	epoch, err := account.OpenConsoleEpoch(epochPath)
	if err != nil {
		t.Fatalf("missing file must read as epoch 0: %v", err)
	}
	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := testutil.NewServer(t, withConsoleAuth(ok, newTestConsoleAuth(t, st, testJWTSecret, epoch)))
	defer srv.Close()

	token := loginToken(t, srv.URL, "operator", "old-pass-11")
	code, out, _ := accountChange(t, srv.URL, token, `{"currentPassword":"old-pass-11","newPassword":"new-pass-42"}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("unwritable epoch = %d %v, want 500", code, out)
	}
	msg, _ := out["error"].(string)
	if !strings.Contains(msg, epochPath) {
		t.Fatalf("error does not name the epoch file %s: %q", epochPath, msg)
	}
	// The signer was not swapped: the current session stays valid rather than
	// the server pretending a revocation happened.
	if code := consoleStatus(t, srv.URL, token); code != http.StatusOK {
		t.Fatalf("session after a failed epoch write = %d, want 200", code)
	}
}

// TestSessionSignerRotationIsRaceFree exercises the read side the gate runs on
// every request while rotations replace the signer. Run with -race this pins
// the atomic swap; without it, it still pins that the final key is the one the
// last epoch derives.
func TestSessionSignerRotationIsRaceFree(t *testing.T) {
	st := testAccountStore(t)
	if _, err := st.Create("operator", "old-pass-11"); err != nil {
		t.Fatal(err)
	}
	epoch, err := account.OpenConsoleEpoch(account.ConsoleEpochPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	auth := newTestConsoleAuth(t, st, testJWTSecret, epoch)
	token, _, err := auth.currentSigner().Sign(&account.User{ID: 1, Username: "operator"})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = auth.currentSigner().Parse(token)
				}
			}
		}()
	}
	for i := 0; i < 8; i++ {
		if err := auth.rotateSessionSigner(); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()

	if _, err := auth.currentSigner().Parse(token); err == nil {
		t.Fatal("token minted before rotation still verifies")
	}
}
