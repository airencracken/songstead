// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/comfylib/connect"
	"github.com/airencracken/comfylib/connect/connecttest"
	"github.com/airencracken/comfylib/totp"
	"github.com/airencracken/songstead/internal/apikeys"
)

const memberPassword = "a-long-test-password"

func TestConnectContract(t *testing.T) {
	t.Parallel()
	a, ids := queueFixture(t, 2)
	server := httptest.NewServer(a)
	t.Cleanup(server.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range login(t, a, "alice").cookies {
		jar.SetCookies(address, []*http.Cookie{{Name: c.Name, Value: c.Value, Path: "/"}})
	}
	connecttest.Check(t, connecttest.App{
		ID: "songstead", URL: server.URL, Member: &http.Client{Jar: jar},
		Username: "alice", Password: memberPassword, ReadPath: "/api/v1/queue", SignIn: "/login",
		ChangePassword: func(t *testing.T) {
			// As songstead set-password does, outside the running server.
			if err := a.store.SetPassword(t.Context(), "alice", "a-new-test-password"); err != nil {
				t.Fatal(err)
			}
		},
	})
	if keys, err := a.store.APIKeys(t.Context(), ids[0]); err != nil || len(keys) != 0 {
		t.Fatal("the checks left keys", keys, err)
	}
}

// connection is one attempt to connect alice's account to Overlook.
type connection struct {
	t                *testing.T
	verifier, target string
	fields           url.Values
}

func newConnection(t *testing.T) *connection {
	t.Helper()
	random := func() string {
		raw := make([]byte, 32)
		_, _ = rand.Read(raw) // never fails
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	verifier := random()
	digest := sha256.Sum256([]byte(verifier))
	fields := connect.Request{Reader: "overlook", From: connecttest.Reader, State: random(),
		Challenge: base64.RawURLEncoding.EncodeToString(digest[:])}.Values()
	return &connection{t: t, verifier: verifier, fields: fields, target: connect.Path + "?" + fields.Encode()}
}

// decide posts the approval form with the browser's session.
func (c *connection) decide(b *browser, password string) *httptest.ResponseRecorder {
	c.t.Helper()
	form := url.Values{"csrf": {b.csrf}, "decision": {"allow"}, "current_password": {password}}
	for name, values := range c.fields {
		form[name] = values
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1"+connect.Path, strings.NewReader(form.Encode()))
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://127.0.0.1")
	for _, cookie := range b.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	b.a.ServeHTTP(w, r)
	return w
}

// approve allows the connection and returns the exchange a server would send.
func (c *connection) approve(b *browser) string {
	c.t.Helper()
	b.request("GET", c.target, nil)
	w := c.decide(b, memberPassword)
	back, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != 303 {
		c.t.Fatal("approve", w.Code, err, w.Body.String())
	}
	body, err := json.Marshal(map[string]string{"code": back.Query().Get("code"), "verifier": c.verifier, "from": connecttest.Reader})
	if err != nil {
		c.t.Fatal(err)
	}
	return string(body)
}

func exchange(a *App, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", connect.TokenPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

func endKey(a *App, key string) int {
	return apiRequest(a, "POST", connect.EndPath, withKey(key)).Code
}

func keyCountOf(t *testing.T, a *App, user int64) int {
	t.Helper()
	keys, err := a.store.APIKeys(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

func TestConnectPageKeepsItsOwnHeaders(t *testing.T) {
	t.Parallel()
	a, _ := fixture(t)
	alice := login(t, a, "alice")
	w := alice.request("GET", newConnection(t).target, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "See your listening queue") {
		t.Fatal(w.Code, w.Body.String())
	}
	if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "form-action 'self' "+connecttest.Reader) || strings.Contains(policy, "script-src") {
		t.Error("policy", policy)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Error("Referrer-Policy hides the form's origin:", got)
	}
	// Another app's server has no session and gets no cookies.
	if w := exchange(a, `{}`); w.Code != 400 || len(w.Result().Cookies()) != 0 {
		t.Error("exchange", w.Code, w.Result().Cookies())
	}
}

func TestConnectRefusesAccountsThatCannotSignIn(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"suspended": "UPDATE users SET suspended=1 WHERE id=?",
		"pending":   "UPDATE users SET join_nonce='" + strings.Repeat("a", 32) + "' WHERE id=?",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, ids := fixture(t)
			alice := login(t, a, "alice")
			body := newConnection(t).approve(alice)
			if _, err := a.store.DB().ExecContext(t.Context(), change, ids[0]); err != nil {
				t.Fatal(err)
			}
			if w := exchange(a, body); w.Code != 409 || !strings.Contains(w.Body.String(), "can no longer sign in") || strings.Contains(w.Body.String(), "sgs_") {
				t.Error("exchange", w.Code, w.Body.String())
			}
			c := newConnection(t)
			if w := alice.request("GET", c.target, nil); w.Code != 303 || w.Header().Get("Location") != "/login" {
				t.Error("page", w.Code, w.Header().Get("Location"))
			}
			if w := c.decide(alice, memberPassword); w.Header().Get("Location") != "/login" {
				t.Error("approval", w.Code, w.Header().Get("Location"))
			}
			if n := keyCountOf(t, a, ids[0]); n != 0 {
				t.Error("keys made", n)
			}
		})
	}
}

func TestConnectEndNeedsTheWholeKey(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	key, other := createKey(t, alice, "Kitchen", "read"), createKey(t, alice, "Office", "read")
	wrong := key[:len(key)-32] + strings.Repeat("0", 32)
	for _, bad := range []string{wrong, "sgs_nothing", "not-a-key"} {
		if code := endKey(a, bad); code != 204 && code != 401 {
			t.Error(bad, code)
		}
	}
	if n := keyCountOf(t, a, ids[0]); n != 2 {
		t.Fatal("a wrong secret ended a key", n)
	}
	// A suspended member's key ends too, so it can't return with the account.
	if _, err := a.store.DB().ExecContext(t.Context(), "UPDATE users SET suspended=1 WHERE id=?", ids[0]); err != nil {
		t.Fatal(err)
	}
	if code := endKey(a, key); code != 204 {
		t.Fatal(code)
	}
	keys, err := a.store.APIKeys(t.Context(), ids[0])
	if err != nil || len(keys) != 1 || !strings.Contains(other, keys[0].Prefix) {
		t.Fatal("ended the wrong key", keys, err)
	}
}

func TestConnectStopsAtTheKeyLimit(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	approved := newConnection(t).approve(alice)
	read := apikeys.Scopes.MustGrant(apikeys.ScopeRead)
	for range apikeys.MaxPerMember {
		seedKey(t, a, ids[0], read)
	}
	// The limit also holds for an approval made before it was reached.
	if w := exchange(a, approved); w.Code != 409 || !strings.Contains(w.Body.String(), "You already have 10 keys") {
		t.Error("exchange", w.Code, w.Body.String())
	}
	c := newConnection(t)
	body := alice.request("GET", c.target, nil).Body.String()
	if !strings.Contains(body, "You already have 10 keys") || !strings.Contains(body, `href="/account#api-keys"`) || strings.Contains(body, `value="allow"`) {
		t.Error("page", body)
	}
	if w := c.decide(alice, memberPassword); w.Code != 403 || w.Header().Get("Location") != "" {
		t.Error("approval", w.Code, w.Header().Get("Location"))
	}
	if n := keyCountOf(t, a, ids[0]); n != apikeys.MaxPerMember {
		t.Error("keys", n)
	}
}

// Guesses on the approval page and the API keys form spend one limit.
func TestConnectSharesTheWrongPasswordLimit(t *testing.T) {
	t.Parallel()
	wrongKey := url.Values{"label": {"Guess"}, "scope_read": {"1"}, "current_password": {"guess"}}
	t.Run("from the approval page", func(t *testing.T) {
		t.Parallel()
		a, _ := fixture(t)
		alice, c := login(t, a, "alice"), newConnection(t)
		if w := c.decide(alice, "guess"); w.Code != 422 || !strings.Contains(w.Body.String(), "current password didn&#39;t match") {
			t.Fatal(w.Code, w.Body.String())
		}
		for range 20 {
			c.decide(alice, "guess")
		}
		if w := c.decide(alice, memberPassword); w.Code != 422 || !strings.Contains(w.Body.String(), "Too many attempts") {
			t.Error("approval not limited", w.Code)
		}
		if w := alice.request("POST", "/account/api-keys", wrongKey); w.Code != 429 {
			t.Error("keys form not limited", w.Code)
		}
	})
	t.Run("from the keys form", func(t *testing.T) {
		t.Parallel()
		a, _ := fixture(t)
		alice := login(t, a, "alice")
		for range 20 {
			alice.request("POST", "/account/api-keys", wrongKey)
		}
		if w := newConnection(t).decide(alice, memberPassword); w.Code != 422 || !strings.Contains(w.Body.String(), "Too many attempts") {
			t.Error("approval not limited", w.Code)
		}
	})
}

// startSignedOut opens an approval page signed out and lands on sign-in.
func startSignedOut(t *testing.T, a *App) (*browser, *connection) {
	t.Helper()
	b, c := guest(t, a), newConnection(t)
	if w := b.request("GET", c.target, nil); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatal(w.Code, w.Header().Get("Location"))
	}
	b.request("GET", "/login", nil)
	return b, c
}

// returned checks that a sign-in went back to the approval page, and that the
// page then forgets the way back.
func (c *connection) returned(b *browser, w *http.Response) {
	c.t.Helper()
	at := w.Header.Get("Location")
	if w.StatusCode != 303 || !strings.HasPrefix(at, connect.Path+"?") {
		c.t.Fatal("sign-in went to", w.StatusCode, at)
	}
	if u, err := url.Parse(at); err != nil || u.Query().Get("state") != c.fields.Get("state") {
		c.t.Fatal("a different approval", at, err)
	}
	if page := b.request("GET", at, nil); page.Code != 200 || !strings.Contains(page.Body.String(), "home.example.org") {
		c.t.Fatal("approval page", page.Code)
	}
	if _, kept := b.cookies["songstead_connect"]; kept {
		c.t.Error("the way back outlived its use")
	}
}

func TestSignInReturnsToTheApprovalPage(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	b, c := startSignedOut(t, a)
	c.returned(b, loginAs(t, b, "alice", memberPassword, nil))

	// An explicit destination still wins.
	b, _ = startSignedOut(t, a)
	if w := loginAs(t, b, "alice", memberPassword, url.Values{"next": {"api-keys"}}); w.Header.Get("Location") != "/account#api-keys" {
		t.Error("next lost to the approval page", w.Header.Get("Location"))
	}

	// Community sign-in finishes in its own handler.
	b, c = startSignedOut(t, a)
	r := httptest.NewRequest("GET", "/auth/shared/callback", nil)
	for _, cookie := range b.cookies {
		r.AddCookie(cookie)
	}
	if target, err := a.sharedSignIn(httptest.NewRecorder(), r, ids[0]); err != nil || !strings.HasPrefix(target, connect.Path+"?") || !strings.Contains(target, c.fields.Get("state")) {
		t.Error("community sign-in went to", target, err)
	}
}

// The sign-in form is sent by htmx, which would otherwise put the approval
// page inside the sign-in page and its stricter form policy.
func TestApprovalPageLoadsAsItsOwnPage(t *testing.T) {
	t.Parallel()
	a, _ := fixture(t)
	alice, c := login(t, a, "alice"), newConnection(t)
	r := httptest.NewRequest("GET", c.target, nil)
	r.Header.Set("HX-Request", "true")
	for _, cookie := range alice.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("HX-Redirect") != c.target || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
}

func TestSecondFactorReturnsToTheApprovalPage(t *testing.T) {
	t.Setenv("SONGSTEAD_TOTP_KEY", strings.Repeat("ab", 32))
	a, _ := fixture(t)
	alice := login(t, a, "alice")
	alice.request("GET", "/account/two-factor", nil)
	alice.request("POST", "/account/two-factor", url.Values{"action": {"start"}, "password": {memberPassword}})
	setup := regexp.MustCompile(`id="authenticator-key">([^<]+)`).FindStringSubmatch(alice.request("GET", "/account/two-factor", nil).Body.String())
	if setup == nil {
		t.Fatal("no setup key")
	}
	code, err := totp.Code(setup[1], time.Now())
	if err != nil {
		t.Fatal(err)
	}
	enabled := alice.request("POST", "/account/two-factor", url.Values{"action": {"enable"}, "code": {code}}).Body.String()
	recovery := regexp.MustCompile(`<li><code>([A-Z2-9]{5}-[A-Z2-9]{5})</code></li>`).FindAllStringSubmatch(enabled, -1)
	if len(recovery) < 2 {
		t.Fatal("no recovery codes", enabled)
	}

	second := func(b *browser, code string) *http.Response {
		if w := loginAs(t, b, "alice", memberPassword, nil); w.Header.Get("Location") != "/login/2fa" {
			t.Fatal("first step went to", w.Header.Get("Location"))
		}
		b.request("GET", "/login/2fa", nil)
		if w := b.request("POST", "/login/2fa", url.Values{"code": {"000000"}}); w.Code != 401 || w.Header().Get("Location") != "" {
			t.Fatal("wrong code", w.Code, w.Header().Get("Location"))
		}
		return b.request("POST", "/login/2fa", url.Values{"code": {code}}).Result()
	}
	b, c := startSignedOut(t, a)
	c.returned(b, second(b, recovery[0][1]))

	// Without an approval waiting, the second step still ends at the shelf.
	b = guest(t, a)
	b.request("GET", "/login", nil)
	if w := second(b, recovery[1][1]); w.StatusCode != 303 || w.Header.Get("Location") != "/shelf" {
		t.Error("second step went to", w.StatusCode, w.Header.Get("Location"))
	}
}

func TestConnectRoutesAnswerOnlyTheirMethods(t *testing.T) {
	t.Parallel()
	a, _ := fixture(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", connect.AboutPath, 200}, {"POST", connect.AboutPath, 405},
		{"GET", connect.TokenPath, 405}, {"GET", connect.EndPath, 405}, {"POST", connect.EndPath, 401},
		{"DELETE", connect.Path, 405}, {"GET", connect.Path, 400}, {"GET", connect.Path + "/other", 404},
	} {
		if w := apiRequest(a, tc.method, tc.path, nil); w.Code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	for i, body := range []string{"", "[]", `{"code":1}`, strings.Repeat("a", 1<<20), fmt.Sprintf(`{"code":%s}`, strconv.Quote("' OR 1=1 --"))} {
		if w := exchange(a, body); w.Code != 400 {
			t.Error("bad exchange", i, w.Code)
		}
	}
	alice := login(t, a, "alice")
	if body := alice.request("GET", "/account", nil).Body.String(); !strings.Contains(body, "To connect Overlook, start from Overlook itself: there is no key to copy.") {
		t.Error("the keys section does not mention connecting")
	}
}

func TestConnectOnAHomeNetwork(t *testing.T) {
	t.Parallel()
	for mode, allowed := range map[connect.PlainHTTP]bool{connect.ThisMachine: false, connect.HomeNetwork: true} {
		old, _ := queueFixture(t, 1)
		config := old.config
		config.PlainHTTP = mode
		a, err := New(old.store, config)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(a)
		t.Cleanup(server.Close)
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		address, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range login(t, a, "alice").cookies {
			jar.SetCookies(address, []*http.Cookie{{Name: c.Name, Value: c.Value, Path: "/"}})
		}
		connecttest.CheckHome(t, connecttest.App{ID: "songstead", SignIn: "/login", URL: server.URL, Member: &http.Client{Jar: jar}}, allowed)
	}
}
