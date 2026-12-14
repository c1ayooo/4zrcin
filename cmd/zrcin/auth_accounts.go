package main

// 4z fork-owned. The operator account gate's own functions: the session signer,
// the first-boot setup and the JSON face of the login gate. The gate itself
// (the credential check, the route visibility, the harness-session surface) is
// the kernel's auth.go; this file only adds what an account needs beyond a
// token.

import (
	"encoding/json"
	"errors"
	"html"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/account"
)

// currentSigner is the request path's read side. The atomic load pairs with
// rotateSessionSigner's swap: a request either verifies under the old epoch or
// the new one, never under a half-installed key.
func (a *consoleAuth) currentSigner() *account.Signer {
	return a.signer.Load()
}

// rotateSessionSigner bumps the console signing epoch and installs the signer
// derived from it. Bump-then-swap runs under rotateMu so concurrent password
// changes cannot interleave; readers never take that lock.
func (a *consoleAuth) rotateSessionSigner() error {
	a.rotateMu.Lock()
	defer a.rotateMu.Unlock()
	epoch, err := a.epoch.Bump()
	if err != nil {
		return err
	}
	signer, err := account.NewSigner(account.ConsoleSigningKey(a.instanceSecret, epoch), consoleTTL)
	if err != nil {
		return err
	}
	a.signer.Store(signer)
	return nil
}

// needsSetup reports whether the instance has no operator account yet — the
// only state in which /setup is open. A store error counts as "no": failing
// closed keeps /login working (Verify reports its own error) instead of
// bouncing the operator into a page that may refuse to serve.
func (a *consoleAuth) needsSetup() bool {
	if a.accounts == nil {
		return false
	}
	exists, err := a.accounts.Has()
	return err == nil && !exists
}

// welcomeTarget appends a one-shot welcome=1 to a post-login redirect. next is
// already safeNext-checked (an absolute path on this console), but it may carry
// its own query or hash (?view=, ?tab=, #…): parsing keeps all of them intact.
func welcomeTarget(next string) string {
	u, err := url.Parse(next)
	if err != nil {
		return "/?welcome=1"
	}
	q := u.Query()
	q.Set("welcome", "1")
	u.RawQuery = q.Encode()
	return u.String()
}

// authRequest is the JSON body of /api/auth/register and /api/auth/login.
type authRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// writeAuthErr is the envelope every auth endpoint answers with: a stable
// reason code next to the human message, HTTP status carrying the semantics.
func writeAuthErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]string{"code": code, "error": msg})
}

func writeAuthOK(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"code": "OK", "data": data})
}

// decodeAuth reads and caps the request body of both JSON endpoints. A body
// bigger than a few KiB was not a login; the unauthenticated surface pays for
// nothing larger.
func decodeAuth(w http.ResponseWriter, r *http.Request) (authRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req authRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "参数缺失或格式错误")
		return req, false
	}
	if req.Username == "" || req.Password == "" {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "username 与 password 均不能为空")
		return req, false
	}
	return req, true
}

// mapAccountError renders the account store's failures as the auth envelope.
// Unknown username and wrong password land on the same code: the response
// never says which one was true (username enumeration).
func mapAccountError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, account.ErrUsernameTaken):
		writeAuthErr(w, http.StatusConflict, "USERNAME_TAKEN", "用户名已存在")
	case errors.Is(err, account.ErrInvalidUsername):
		writeAuthErr(w, http.StatusBadRequest, "INVALID_USERNAME", err.Error())
	case errors.Is(err, account.ErrWeakPassword):
		writeAuthErr(w, http.StatusBadRequest, "WEAK_PASSWORD", err.Error())
	case errors.Is(err, account.ErrAuthFailed):
		writeAuthErr(w, http.StatusUnauthorized, "USER_OR_PASSWORD_WRONG", "用户名或密码错误")
	default:
		log.Printf("账号存储错误：%v", err)
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "内部错误")
	}
}

// registerAPI is POST /api/auth/register: first-boot initialization only. Once
// one account exists the endpoint closes with 403 for every future request —
// the design's "注册一次，之后关闭".
func (a *consoleAuth) registerAPI(w http.ResponseWriter, r *http.Request) {
	if a.accounts == nil {
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "账号存储未初始化")
		return
	}
	req, ok := decodeAuth(w, r)
	if !ok {
		return
	}
	exists, err := a.accounts.Has()
	if err != nil {
		mapAccountError(w, err)
		return
	}
	if exists {
		writeAuthErr(w, http.StatusForbidden, "REGISTRATION_CLOSED", "系统已完成初始化，不允许再次注册")
		return
	}
	u, err := a.accounts.Create(req.Username, req.Password)
	if err != nil {
		mapAccountError(w, err)
		return
	}
	// The unique index is the race backstop behind Has(); its failure surfaces
	// as ErrUsernameTaken above.
	writeAuthOK(w, http.StatusCreated, map[string]any{
		"uid":        u.ID,
		"username":   u.Username,
		"created_at": u.CreatedAt,
	})
}

// loginAPI is POST /api/auth/login: verify the pair, mint the session JWT.
// Browsers also get the session cookie; scripts take the token field.
func (a *consoleAuth) loginAPI(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if retry := a.limiter.retryAfter(ip, time.Now()); retry > 0 {
		a.throttled(w, retry, true)
		return
	}
	if a.accounts == nil {
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "账号存储未初始化")
		return
	}
	req, ok := decodeAuth(w, r)
	if !ok {
		return
	}
	u, err := a.accounts.Verify(req.Username, req.Password)
	if err != nil {
		a.limiter.fail(ip, time.Now())
		mapAccountError(w, err)
		return
	}
	a.limiter.reset(ip)
	token, expires := a.issue(w, u)
	writeAuthOK(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": expires.Unix(),
		"user":       map[string]any{"uid": u.ID, "username": u.Username},
	})
}

// setupPage is GET /setup: the one-time initialization form. Once an account
// exists the page is gone — a redirect to /login, not a 404, so a bookmarked
// /setup lands somewhere sane.
func (a *consoleAuth) setupPage(w http.ResponseWriter, r *http.Request) {
	if !a.needsSetup() {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(renderSetup(next, "")))
}

// setupSubmit is POST /setup: create the operator account and sign the
// browser in. The confirm-password field catches typos before they become a
// locked-out operator. The unique index is the race backstop: two concurrent
// setups cannot both win, and the loser is sent to /login like everyone else.
func (a *consoleAuth) setupSubmit(w http.ResponseWriter, r *http.Request) {
	if !a.needsSetup() {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	// Three short strings; a bigger body was not filled in by a browser. Cap
	// before ParseForm so the stdlib's 10 MiB allowance is not this
	// unauthenticated endpoint's budget.
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "表单读不出来", http.StatusBadRequest)
		return
	}
	next := safeNext(r.FormValue("next"))
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	confirm := r.FormValue("confirm")
	fail := func(msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(renderSetup(next, `<div class="err">`+html.EscapeString(msg)+`</div>`)))
	}
	if password != confirm {
		fail("两次输入的密码不一致")
		return
	}
	u, err := a.accounts.Create(username, password)
	if err != nil {
		// USERNAME_TAKEN here means another request won the one registration
		// slot: initialization is closed, not invalid.
		if errors.Is(err, account.ErrUsernameTaken) {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		fail(initErrorText(err))
		return
	}
	a.issue(w, u)
	http.Redirect(w, r, next, http.StatusFound)
}

// initErrorText renders a first-boot registration failure for the HTML form.
func initErrorText(err error) string {
	switch {
	case errors.Is(err, account.ErrInvalidUsername):
		return "用户名需为 3–32 位字母、数字、下划线或连字符"
	case errors.Is(err, account.ErrWeakPassword):
		return "密码至少 8 位，且需同时包含字母和数字"
	default:
		log.Printf("初始化账号失败：%v", err)
		return "初始化失败，请重试"
	}
}

// operatorOnly gates a handler to the operator session: anonymous, harness
// and reviewer credentials all get 404 — the route is operator-only, and its
// existence is not something a probing model should learn (D109).
func (a *consoleAuth) operatorOnly(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if role, _, ok := a.authorize(r); !ok || role != roleOperator {
			http.NotFound(w, r)
			return
		}
		next(w, r)
	})
}

// sessionClaims re-reads the JWT that authorized the request, for handlers
// that need the session's identity (the account updater stamps its writes
// with the row id from the token).
func (a *consoleAuth) sessionClaims(r *http.Request) (account.Claims, bool) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if claims, err := a.currentSigner().Parse(strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))); err == nil {
			return claims, true
		}
	}
	if c, err := r.Cookie(consoleCookie); err == nil {
		if claims, err := a.currentSigner().Parse(c.Value); err == nil {
			return claims, true
		}
	}
	return account.Claims{}, false
}

// accountUpdate is POST /api/auth/account: the operator's self-service
// account management. The current password is required for every change, so
// a borrowed-but-active session cannot silently take over the account.
// username and newPassword are each optional; at least one must be given.
// A password change bumps the console signing epoch, which revokes every
// token issued before it (other devices return to the login page) while the
// changing session continues on a freshly signed token; a rename alone does
// not revoke anything. Success re-issues the session (fresh claims, fresh
// cookie) and returns the new bearer token alongside, mirroring the login
// response.
func (a *consoleAuth) accountUpdate(w http.ResponseWriter, r *http.Request) {
	if a.accounts == nil {
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "账号存储未初始化")
		return
	}
	claims, ok := a.sessionClaims(r)
	if !ok {
		writeAuthErr(w, http.StatusUnauthorized, "USER_OR_PASSWORD_WRONG", "会话无效，请重新登录")
		return
	}
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		Username        string `json:"username"`
		NewPassword     string `json:"newPassword"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "参数缺失或格式错误")
		return
	}
	if req.Username == "" && req.NewPassword == "" {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "username 与 newPassword 至少填写一项")
		return
	}
	// The current-password check is the gate on the gate: whoever holds the
	// browser must still prove the secret before rewriting it.
	if _, err := a.accounts.Verify(claims.Username, req.CurrentPassword); err != nil {
		writeAuthErr(w, http.StatusUnauthorized, "USER_OR_PASSWORD_WRONG", "当前密码错误")
		return
	}
	username := claims.Username
	if req.Username != "" && req.Username != username {
		renamed, err := a.accounts.UpdateUsername(claims.UID, req.Username)
		if err != nil {
			mapAccountError(w, err)
			return
		}
		username = renamed
	}
	if req.NewPassword != "" {
		if err := a.accounts.UpdatePassword(claims.UID, req.NewPassword); err != nil {
			mapAccountError(w, err)
			return
		}
		// The password is now changed: revoke every console token minted under
		// the old epoch. A failed epoch write is reported as a failure naming
		// the file — silently keeping the old key would leave other devices
		// logged in, and swapping in a key a restart cannot reproduce would
		// sign everyone out with no explanation.
		if err := a.rotateSessionSigner(); err != nil {
			log.Printf("改密后吊销会话失败：%v", err)
			writeAuthErr(w, http.StatusInternalServerError, "SESSION_EPOCH_FAILED",
				"密码已更新，但会话签名纪元写入失败，其它设备上的旧会话仍然有效："+err.Error())
			return
		}
	}
	// Fresh claims: the username in the token must match the row, or the next
	// account change would verify against a name the store no longer knows.
	token, expires := a.issue(w, &account.User{ID: claims.UID, Username: username})
	writeAuthOK(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": expires.Unix(),
		"user":       map[string]any{"uid": claims.UID, "username": username},
	})
}
