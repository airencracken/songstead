// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/airencracken/comfylib/clientip"
	"github.com/airencracken/comfylib/join"
	"github.com/airencracken/comfylib/join/jointest"
	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
)

const joinPassword = jointest.Password

// requestsFixture is an instance in the requests mode with one owner, three
// members and a recommendation only members may read.
func requestsFixture(t *testing.T) (*App, []int64, int64, *browser) {
	t.Helper()
	a, u := fixture(t)
	ownerID, err := a.store.CreateOwner(t.Context(), "owner", "a-long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	setJoinMode(t, a, ownerID, "requests")
	// Tests send many requests from one address.
	if err := a.store.SaveJoinLimits(t.Context(), ownerID, join.Limits{Waiting: 50, PerHour: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.Recommend(t.Context(), u[1], u[2], "https://example.org/secret-song", "listen on your next walk"); err != nil {
		t.Fatal(err)
	}
	return a, u, ownerID, login(t, a, "owner")
}

func setJoinMode(t *testing.T, a *App, owner int64, mode string) {
	t.Helper()
	v, err := a.store.Settings(t.Context(), store.DefaultSettings("", ""))
	if err != nil {
		t.Fatal(err)
	}
	v.JoinMode, v.Mascot, v.Favicon = mode, false, false
	if err := a.store.SaveSettings(t.Context(), owner, &v); err != nil {
		t.Fatal(err)
	}
}

func guest(t *testing.T, a *App) *browser {
	return &browser{t: t, a: a, cookies: map[string]*http.Cookie{}}
}

var joinCSRF = regexp.MustCompile(`name="` + join.CSRFField + `" value="([^"]+)"`)

func joinToken(t *testing.T, body string) string {
	t.Helper()
	m := joinCSRF.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no request form token on the page", body)
	}
	return m[1]
}

// ask fills in the request form as a new visitor and returns the browser,
// holding its waiting ticket when the request went through.
func ask(t *testing.T, a *App, values url.Values) (*browser, *httptest.ResponseRecorder) {
	t.Helper()
	b := guest(t, a)
	form := b.request("GET", "/join", nil)
	if form.Code != 200 {
		t.Fatal("request form", form.Code, form.Body.String())
	}
	values.Set(join.CSRFField, joinToken(t, form.Body.String()))
	return b, b.request("POST", "/join", values)
}

func askAs(t *testing.T, a *App, name, message string) *browser {
	t.Helper()
	b, w := ask(t, a, url.Values{"username": {name}, "password": {joinPassword}, "confirm": {joinPassword}, "message": {message}})
	if w.Code != 303 || w.Header().Get("Location") != "/join/waiting" {
		t.Fatal("asking to join", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	return b
}

func loginWith(t *testing.T, a *App, name, secret string) *browser {
	t.Helper()
	b := guest(t, a)
	b.request("GET", "/login", nil)
	if w := b.request("POST", "/login", url.Values{"username": {name}, "password": {secret}}); w.Code != 303 || w.Header().Get("Location") != "/shelf" {
		t.Fatal("sign in", name, w.Code, w.Header().Get("Location"))
	}
	return b
}

func pendingID(t *testing.T, a *App, name string) join.Request {
	t.Helper()
	list, err := a.joinRequests.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Username == name {
			return r
		}
	}
	t.Fatal("no request from", name)
	return join.Request{}
}

// handlerRoutes lists the patterns web.go and admin.go register for a
// method whose handlers need a member session.
func handlerRoutes(t *testing.T, method string) []string {
	t.Helper()
	var out []string
	for _, file := range []string{"web.go", "admin.go"} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		pattern := regexp.MustCompile(`mux\.HandleFunc\("` + method + ` ([^"]+)", a\.(signedIn|owner|inviter)\(`)
		for _, m := range pattern.FindAllStringSubmatch(string(source), -1) {
			out = append(out, m[1])
		}
		// The invitation pages register in a loop over two bases.
		if file == "admin.go" {
			for _, base := range []string{"/invites", "/admin/invites"} {
				switch method {
				case "GET":
					out = append(out, base)
				case "POST":
					out = append(out, base, base+"/1/revoke")
				}
			}
		}
	}
	if len(out) < 10 {
		t.Fatal("member routes not found", out)
	}
	return out
}

func concretePath(pattern string) string {
	path := strings.ReplaceAll(pattern, "{$}", "")
	return regexp.MustCompile(`\{[a-z]+\}`).ReplaceAllString(path, "1")
}

func memberGETRoutes(t *testing.T) []string {
	routes := []string{"/shelf"}
	for _, p := range handlerRoutes(t, "GET") {
		if path := concretePath(p); path != "/shelf" {
			routes = append(routes, path)
		}
	}
	return routes
}

func plantKey(t *testing.T, a *App, id int64) string {
	t.Helper()
	gen := apikeys.Generate()
	if _, err := a.store.DB().Exec("INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,?,1)", id, "planted", gen.Prefix, gen.Hash, "read"); err != nil {
		t.Fatal(err)
	}
	return gen.Full
}

func TestJoinRoutesContract(t *testing.T) {
	t.Parallel()
	a, _, ownerID, _ := requestsFixture(t)
	var mu sync.Mutex
	offset := time.Duration(0)
	a.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(offset)
	}
	var api []jointest.Route
	for _, route := range a.api.Routes() {
		method, path, _ := strings.Cut(route.Pattern(), " ")
		api = append(api, jointest.Route{Method: method, Path: path})
	}
	jointest.CheckRoutes(t, jointest.RoutesSetup{
		Handler: a, Requests: a.joinRequests, Pages: a.joinPlain,
		Open: func(t *testing.T) { setJoinMode(t, a, ownerID, "requests") },
		SignIn: func(t *testing.T, username, password string) []*http.Cookie {
			b := guest(t, a)
			b.request("GET", "/login", nil)
			w := b.request("POST", "/login", url.Values{"username": {username}, "password": {password}})
			return w.Result().Cookies()
		},
		MemberRoutes: memberGETRoutes(t),
		APIRoutes:    api,
		APICredential: func(t *testing.T, id int64) func(*http.Request) {
			key := plantKey(t, a, id)
			return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }
		},
		Owner: ownerID,
		Privileged: func(t *testing.T, id int64) bool {
			var role string
			if err := a.store.DB().QueryRow("SELECT role FROM users WHERE id=?", id).Scan(&role); err != nil {
				t.Fatal(err)
			}
			return role != "member"
		},
		Advance: func(t *testing.T, d time.Duration) {
			mu.Lock()
			defer mu.Unlock()
			offset += d
		},
		Forbidden: []string{"bobby", "carol", "listen on your next walk", "secret-song"},
	})
}

func TestJoinRouteTable(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("admin.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"POST /admin/requests", a.owner(a.decideJoin)`, `"POST /admin/requests/limits", a.owner(a.saveJoinLimits)`} {
		if !strings.Contains(string(source), want) {
			t.Error("missing owner route", want)
		}
	}
	a, _, _, owner := requestsFixture(t)
	visitor := guest(t, a)
	for _, c := range []struct {
		method, path string
		status       int
		location     string
	}{
		{"GET", "/join", 200, ""},
		{"HEAD", "/join", 200, ""},
		{"GET", "/join/", 200, ""},
		{"GET", "/join/waiting", 303, "/login"},
		{"HEAD", "/join/waiting", 303, "/login"},
		{"GET", "/join/unknown", 404, ""},
		{"GET", "/join/withdraw", 405, ""},
		{"GET", "/join/leave", 405, ""},
	} {
		w := visitor.request(c.method, c.path, nil)
		if w.Code != c.status || w.Header().Get("Location") != c.location {
			t.Errorf("%s %s = %d to %q, want %d to %q", c.method, c.path, w.Code, w.Header().Get("Location"), c.status, c.location)
		}
	}
	for _, path := range []string{"/join/withdraw", "/join/leave"} {
		if w := visitor.request("POST", path, url.Values{}); w.Code != 303 || w.Header().Get("Location") != "/login" {
			t.Errorf("POST %s without a ticket = %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	// The owners' routes need an owner.
	member := login(t, a, "alice")
	for _, path := range []string{"/admin/requests", "/admin/requests/limits"} {
		if w := member.request("POST", path, url.Values{}); w.Code != 403 {
			t.Errorf("a member: POST %s = %d", path, w.Code)
		}
		if w := visitor.request("POST", path, url.Values{}); w.Code != 303 || w.Header().Get("Location") != "/login" {
			t.Errorf("a visitor: POST %s = %d to %q", path, w.Code, w.Header().Get("Location"))
		}
		if w := owner.request("GET", path, nil); w.Code != 405 {
			t.Errorf("GET %s = %d, want 405", path, w.Code)
		}
	}
}

func TestJoinRequestsThroughTheBrowser(t *testing.T) {
	t.Parallel()
	a, _, _, owner := requestsFixture(t)
	if w := guest(t, a).request("GET", "/login", nil); !strings.Contains(w.Body.String(), `<a href="/join">Ask to join</a>`) {
		t.Fatal("the sign-in page does not offer requests", w.Body.String())
	}
	petra := askAs(t, a, "petra", "Sam's cousin.\nI like <b>folk</b>.")
	w := petra.request("GET", "/join/waiting", nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "waiting for an owner to approve it") || !strings.Contains(body, `hx-boost="false"`) {
		t.Fatal("waiting page", w.Code, body)
	}
	if strings.Contains(body, `href="/shelf" aria-current`) || strings.Contains(body, "Listening queue") {
		t.Fatal("the waiting page shows member navigation", body)
	}
	// Owners see a badge everywhere; members never do.
	if w := owner.request("GET", "/shelf", nil); !strings.Contains(w.Body.String(), "1 request to join") {
		t.Fatal("owner has no badge", w.Body.String())
	}
	if w := login(t, a, "alice").request("GET", "/shelf", nil); strings.Contains(w.Body.String(), "request to join") {
		t.Fatal("a member sees the badge")
	}
	w = owner.request("GET", "/admin/users", nil)
	body = w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "petra") || !strings.Contains(body, "Sam&#39;s cousin.") || !strings.Contains(body, "&lt;b&gt;folk&lt;/b&gt;") || strings.Contains(body, "<b>folk</b>") {
		t.Fatal("queue", body)
	}
	r := pendingID(t, a, "petra")
	field := join.RequestField(r.Key())
	if !strings.Contains(body, `value="`+field+`"`) {
		t.Fatal("the queue has no decision for petra", body)
	}
	// Missing CSRF is refused and changes nothing.
	missing := &browser{t: t, a: a, cookies: owner.cookies, csrf: "0000000000000000000000000000000000000000000000000000000000000000"}
	if w := missing.request("POST", "/admin/requests", url.Values{"request": {field}, "decision": {"approve"}}); w.Code != 403 {
		t.Fatal("a decision without CSRF", w.Code)
	}
	if got, _ := a.joinRequests.Lookup(t.Context(), r.ID); got.State != join.Pending {
		t.Fatal("a refused decision changed the request")
	}
	// Spoofed and malformed decisions are refused.
	for _, values := range []url.Values{
		{"request": {strconv.FormatInt(r.ID, 10) + "." + join.NewNonce()}, "decision": {"approve"}},
		{"request": {"1." + r.Nonce}, "decision": {"approve"}},
		{"request": {field}, "decision": {"promote"}},
		{"request": {"petra"}, "decision": {"approve"}},
		{"decision": {"approve"}},
	} {
		if w := owner.request("POST", "/admin/requests", values); w.Code != 422 || !strings.Contains(w.Body.String(), joinGone) {
			t.Fatal("spoofed decision", values, w.Code)
		}
	}
	if got, _ := a.joinRequests.Lookup(t.Context(), r.ID); got.State != join.Pending {
		t.Fatal("a spoofed decision changed the request")
	}
	w = owner.request("POST", "/admin/requests", url.Values{"request": {field}, "decision": {"approve"}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Approved petra") {
		t.Fatal("approve", w.Code, w.Body.String())
	}
	// A replayed decision changes nothing.
	for _, decision := range []string{"approve", "decline"} {
		if w := owner.request("POST", "/admin/requests", url.Values{"request": {field}, "decision": {decision}}); w.Code != 422 || !strings.Contains(w.Body.String(), joinGone) {
			t.Fatal("replayed", decision, w.Code)
		}
	}
	// The member can use the app, and the owners see how they joined.
	if w := petra.request("GET", "/join/waiting", nil); !strings.Contains(w.Body.String(), "approved") {
		t.Fatal("the waiting page does not say approved", w.Body.String())
	}
	member := loginWith(t, a, "petra", joinPassword)
	if w := member.request("GET", "/shelf", nil); w.Code != 200 {
		t.Fatal("approved member", w.Code)
	}
	if w := member.request("GET", "/admin/users", nil); w.Code != 403 {
		t.Fatal("an approved account is an owner", w.Code)
	}
	w = owner.request("GET", "/admin/users", nil)
	body = w.Body.String()
	if !strings.Contains(body, "Joined by request") || !strings.Contains(body, "owner") || strings.Contains(body, "1 request to join") {
		t.Fatal("record or badge after approval", body)
	}
	// Decline deletes and frees the username.
	askAs(t, a, "quinn", "")
	q := pendingID(t, a, "quinn")
	w = owner.request("POST", "/admin/requests", url.Values{"request": {join.RequestField(q.Key())}, "decision": {"decline"}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Declined quinn") {
		t.Fatal("decline", w.Code, w.Body.String())
	}
	if _, err := a.joinRequests.Lookup(t.Context(), q.ID); !errors.Is(err, join.ErrNotFound) {
		t.Fatal("a declined request is still there", err)
	}
	askAs(t, a, "quinn", "again")
}

func TestJoinModesAndInvitations(t *testing.T) {
	t.Parallel()
	a, u, ownerID, owner := requestsFixture(t)
	if err := a.store.ChangeAccount(t.Context(), ownerID, u[0], "can_invite", "1"); err != nil {
		t.Fatal(err)
	}
	invite := func(by *browser) string {
		w := by.request("POST", "/invites", url.Values{"label": {"friend"}, "max_uses": {"5"}, "days": {"7"}})
		if w.Code != 200 {
			t.Fatal("invite", w.Code, w.Body.String())
		}
		raw, err := url.Parse(secretFromPage(t, w.Body.String(), "join"))
		if err != nil {
			t.Fatal(err)
		}
		return raw.Query().Get("invite")
	}
	join1 := func(code, name string) int {
		b := guest(t, a)
		b.request("GET", "/join?"+url.Values{"invite": {code}}.Encode(), nil)
		return b.request("POST", "/join", url.Values{"invite": {code}, "username": {name}, "password": {"a-long-test-password"}, "confirmation": {"a-long-test-password"}}).Code
	}
	// In the requests mode an invitation, even a member's, skips approval.
	code := invite(login(t, a, "alice"))
	if w := guest(t, a).request("GET", "/join?invite="+url.QueryEscape(code), nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Create account") || strings.Contains(w.Body.String(), join.CSRFField) {
		t.Fatal("invitation form in the requests mode", w.Code, w.Body.String())
	}
	if status := join1(code, "invited1"); status != 303 {
		t.Fatal("invitation in the requests mode", status)
	}
	if w := login(t, a, "invited1").request("GET", "/shelf", nil); w.Code != 200 {
		t.Fatal("an invited account must be a member at once", w.Code)
	}
	if n, _ := a.joinRequests.Count(t.Context()); n != 0 {
		t.Fatal("an invitation made a request", n)
	}
	// An invitation link never shows the request form, and the request form
	// never registers without approval.
	ownerCode := invite(owner)
	// Invitation only: no request form.
	setJoinMode(t, a, ownerID, "invite")
	if w := guest(t, a).request("GET", "/join", nil); w.Code != 422 || strings.Contains(w.Body.String(), join.CSRFField) {
		t.Fatal("invitation only shows a request form", w.Code)
	}
	if status := join1(ownerCode, "invited2"); status != 303 {
		t.Fatal("invitation in invitation-only mode", status)
	}
	if w := guest(t, a).request("GET", "/login", nil); strings.Contains(w.Body.String(), "Ask to join") {
		t.Fatal("the sign-in page offers requests outside the requests mode")
	}
	// Open: the old account form.
	setJoinMode(t, a, ownerID, "open")
	if w := guest(t, a).request("GET", "/join", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Create account") || strings.Contains(w.Body.String(), join.CSRFField) {
		t.Fatal("open mode", w.Code)
	}
	// Closed: nobody joins, not even with an invitation, and nobody asks.
	setJoinMode(t, a, ownerID, "closed")
	if status := join1(ownerCode, "invited3"); status != 422 {
		t.Fatal("an invitation worked in the closed mode", status)
	}
	if w := guest(t, a).request("GET", "/join?invite="+url.QueryEscape(ownerCode), nil); w.Code != 422 {
		t.Fatal("closed invitation form", w.Code)
	}
	if w := guest(t, a).request("GET", "/join", nil); w.Code != 422 {
		t.Fatal("closed request form", w.Code)
	}
	if w := guest(t, a).request("GET", "/join/", nil); w.Code != 404 || !strings.Contains(w.Body.String(), "not taking requests") {
		t.Fatal("closed request pages", w.Code)
	}
	if _, err := a.store.CreateInvitation(t.Context(), ownerID, "", 1, 1); !errors.Is(err, store.ErrInvalid) {
		t.Fatal("closed made an invitation", err)
	}
	// Owners see every mode on the settings page.
	w := owner.request("GET", "/admin/settings", nil)
	for _, value := range []string{"closed", "invite", "requests", "open"} {
		if !strings.Contains(w.Body.String(), `<option value="`+value+`"`) {
			t.Error("missing mode", value)
		}
	}
	values := settingsValues()
	values.Set("join_mode", "requests")
	if w := owner.request("POST", "/admin/settings", values); w.Code != 303 {
		t.Fatal("saving the requests mode", w.Code, w.Body.String())
	}
	values.Set("join_mode", "invite-only")
	if w := owner.request("POST", "/admin/settings", values); w.Code != 422 {
		t.Fatal("an unknown mode was saved", w.Code)
	}
}

func TestJoinAdversarialInput(t *testing.T) {
	t.Parallel()
	a, _, _, owner := requestsFixture(t)
	good := func() url.Values {
		return url.Values{"username": {"valid"}, "password": {joinPassword}, "confirm": {joinPassword}, "message": {"hi"}}
	}
	cases := []struct {
		name   string
		change func(url.Values)
		status int
		text   string
	}{
		{"long message", func(v url.Values) { v.Set("message", strings.Repeat("é", 501)) }, 400, "500 characters"},
		{"bidi username", func(v url.Values) { v.Set("username", "pe\u202etra") }, 400, "invisible characters"},
		{"space in username", func(v url.Values) { v.Set("username", "pe tra") }, 400, "without spaces"},
		{"unicode username", func(v url.Values) { v.Set("username", "pétra") }, 400, "3 to 24 letters"},
		{"long username", func(v url.Values) { v.Set("username", strings.Repeat("a", 25)) }, 400, "3 to 24 letters"},
		{"oversized username", func(v url.Values) { v.Set("username", strings.Repeat("a", 65)) }, 400, "invisible characters"},
		{"short password", func(v url.Values) { v.Set("password", "short"); v.Set("confirm", "short") }, 400, "12"},
		{"long password", func(v url.Values) {
			v.Set("password", strings.Repeat("p", 73))
			v.Set("confirm", strings.Repeat("p", 73))
		}, 400, "shorter password"},
		{"mismatch", func(v url.Values) { v.Set("confirm", "something else 1") }, 400, "do not match"},
		{"taken by a member", func(v url.Values) { v.Set("username", "ALICE") }, 409, joinTaken},
		{"taken by the owner", func(v url.Values) { v.Set("username", "owner") }, 409, joinTaken},
	}
	for _, c := range cases {
		values := good()
		c.change(values)
		_, w := ask(t, a, values)
		if w.Code != c.status || !strings.Contains(html.UnescapeString(w.Body.String()), c.text) {
			t.Errorf("%s = %d, want %d with %q:\n%s", c.name, w.Code, c.status, c.text, w.Body.String())
		}
	}
	if n, _ := a.joinRequests.Count(t.Context()); n != 0 {
		t.Fatal("refused requests made accounts", n)
	}
	// A pending account holds its username against requests and invitations.
	askAs(t, a, "held", "")
	values := good()
	values.Set("username", "HELD")
	if _, w := ask(t, a, values); w.Code != 409 {
		t.Fatal("a held username", w.Code)
	}
	if _, err := a.store.Join(t.Context(), "", "held", "a-long-test-password"); err == nil {
		t.Fatal("registration took a held username")
	}
	// Repeated fields and oversized bodies are refused before comfylib.
	b := guest(t, a)
	token := joinToken(t, b.request("GET", "/join", nil).Body.String())
	r := httptest.NewRequest("POST", "/join", strings.NewReader(join.CSRFField+"="+token+"&username=a1x&username=b2y&password=x&confirm=x"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal("repeated fields", w.Code)
	}
	huge := good()
	huge.Set("message", strings.Repeat("x", 17<<10))
	if _, w := ask(t, a, huge); w.Code != 413 {
		t.Fatal("oversized body", w.Code)
	}
	// Markup in a message is shown as text to owners.
	values = good()
	values.Set("username", "markup")
	values.Set("message", `<script>alert(1)</script><img src=x onerror=alert(2)>`)
	if _, w := ask(t, a, values); w.Code != 303 {
		t.Fatal("markup message", w.Code, w.Body.String())
	}
	page := owner.request("GET", "/admin/users", nil).Body.String()
	if strings.Contains(page, "<script>alert") || strings.Contains(page, "<img src=x") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("a message was not escaped", page)
	}
}

// A pending account gets no further than the waiting page: every member
// page and form, every owner route, and the API refuse it.
func TestPendingAccountRefusedEverywhere(t *testing.T) {
	t.Parallel()
	a, _, _, _ := requestsFixture(t)
	askAs(t, a, "petra", "")
	r := pendingID(t, a, "petra")
	b := guest(t, a)
	b.request("GET", "/login", nil)
	w := b.request("POST", "/login", url.Values{"username": {"petra"}, "password": {joinPassword}})
	if w.Code != 303 || w.Header().Get("Location") != "/join/waiting" {
		t.Fatal("signing in a pending account", w.Code, w.Header().Get("Location"))
	}
	for name := range b.cookies {
		if strings.HasSuffix(name, "_session") {
			t.Fatal("a pending account got a session cookie")
		}
	}
	// A wrong password looks like any other failure.
	other := guest(t, a)
	other.request("GET", "/login", nil)
	if w := other.request("POST", "/login", url.Values{"username": {"petra"}, "password": {"not the password 1"}}); w.Code != 422 || !strings.Contains(w.Body.String(), "did not match") {
		t.Fatal("wrong password for a pending account", w.Code)
	}
	for _, path := range memberGETRoutes(t) {
		if w := b.request("GET", path, nil); w.Code != 303 || w.Header().Get("Location") != "/join/waiting" {
			t.Errorf("GET %s = %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	before := rowCounts(t, a)
	for _, pattern := range handlerRoutes(t, "POST") {
		path := concretePath(pattern)
		w := b.request("POST", path, url.Values{"username": {"x"}, "url": {"https://example.org/x"}, "recipient": {"1"}})
		if w.Code != 303 || w.Header().Get("Location") != "/join/waiting" {
			t.Errorf("POST %s = %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if after := rowCounts(t, a); after != before {
		t.Fatal("a pending account changed data", before, after)
	}
	key := plantKey(t, a, r.ID)
	if w := apiRequest(a, "GET", "/api/v1/queue", withKey(key)); w.Code != 401 {
		t.Fatal("a pending account's API key", w.Code)
	}
	// Withdrawing deletes the request and frees the name.
	page := b.request("GET", "/join/waiting", nil)
	if w := b.request("POST", "/join/withdraw", url.Values{join.CSRFField: {joinToken(t, page.Body.String())}}); w.Code != 200 || !strings.Contains(w.Body.String(), "withdrawn") {
		t.Fatal("withdraw", w.Code, w.Body.String())
	}
	if _, err := a.joinRequests.Lookup(t.Context(), r.ID); !errors.Is(err, join.ErrNotFound) {
		t.Fatal("a withdrawn request remains", err)
	}
}

func rowCounts(t *testing.T, a *App) string {
	t.Helper()
	var out []string
	for _, table := range []string{"recommendations", "comments", "groups", "playlists", "invitations", "api_keys", "sessions", "music_states", "member_profiles", "password_resets"} {
		var n int
		if err := a.store.DB().QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s=%d", table, n))
	}
	return strings.Join(out, " ")
}

func TestJoinLimitsForm(t *testing.T) {
	t.Parallel()
	a, _, ownerID, owner := requestsFixture(t)
	if err := a.store.SaveJoinLimits(t.Context(), ownerID, join.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	w := owner.request("GET", "/admin/settings", nil)
	if !strings.Contains(w.Body.String(), `action="/admin/requests/limits"`) || !strings.Contains(w.Body.String(), `name="waiting_limit"`) || !strings.Contains(w.Body.String(), `value="50"`) {
		t.Fatal("limits form", w.Body.String())
	}
	if w := login(t, a, "alice").request("GET", "/admin/settings", nil); w.Code != 403 {
		t.Fatal("a member opened settings", w.Code)
	}
	for _, values := range []url.Values{
		{"waiting_limit": {"0"}, "hourly_limit": {"5"}},
		{"waiting_limit": {"1001"}, "hourly_limit": {"5"}},
		{"waiting_limit": {"50"}, "hourly_limit": {"61"}},
		{"waiting_limit": {"abc"}, "hourly_limit": {"5"}},
		{"waiting_limit": {"-1"}, "hourly_limit": {"5"}},
		{"waiting_limit": {"１０"}, "hourly_limit": {"5"}},
	} {
		w := owner.request("POST", "/admin/requests/limits", values)
		if w.Code != 422 || !strings.Contains(w.Body.String(), "Choose 1 to 1000") {
			t.Error("limits", values, w.Code)
		}
	}
	if got, _ := a.store.Settings(t.Context(), store.DefaultSettings("", "")); got.JoinLimits() != join.DefaultLimits() {
		t.Fatal("refused limits were stored", got.JoinLimits())
	}
	w = owner.request("POST", "/admin/requests/limits", url.Values{"waiting_limit": {"1"}, "hourly_limit": {"60"}})
	if w.Code != 303 || w.Header().Get("Location") != "/admin/settings?limits=1#join-limits" {
		t.Fatal("saving limits", w.Code, w.Header().Get("Location"))
	}
	if w := owner.request("GET", "/admin/settings?limits=1", nil); !strings.Contains(w.Body.String(), "Limits saved") || !strings.Contains(w.Body.String(), `value="1"`) {
		t.Fatal("saved limits", w.Body.String())
	}
	// Saving the other settings keeps the limits.
	values := settingsValues()
	values.Set("join_mode", "requests")
	if w := owner.request("POST", "/admin/settings", values); w.Code != 303 {
		t.Fatal(w.Code)
	}
	// The cap applies at once: one request waits, and then the form says
	// requests are paused, even to a visitor who opened it earlier.
	late := guest(t, a)
	lateToken := joinToken(t, late.request("GET", "/join", nil).Body.String())
	askAs(t, a, "first", "")
	if w := guest(t, a).request("GET", "/join", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "paused") || strings.Contains(w.Body.String(), `name="password"`) {
		t.Fatal("the form is not paused", w.Code, w.Body.String())
	}
	w = late.request("POST", "/join", url.Values{join.CSRFField: {lateToken}, "username": {"second"}, "password": {joinPassword}, "confirm": {joinPassword}})
	if w.Code != 503 || !strings.Contains(w.Body.String(), "paused") {
		t.Fatal("the cap did not apply", w.Code, w.Body.String())
	}
	if w := owner.request("GET", "/admin/users", nil); !strings.Contains(w.Body.String(), "paused") {
		t.Fatal("the queue does not say requests are paused")
	}
	// So does the hourly rate.
	if err := a.store.SaveJoinLimits(t.Context(), ownerID, join.Limits{Waiting: 50, PerHour: 1}); err != nil {
		t.Fatal(err)
	}
	visitor := &browser{t: t, a: a, cookies: map[string]*http.Cookie{}, addr: "198.51.100.7:1"}
	for i, want := range []int{303, 429} {
		token := joinToken(t, visitor.request("GET", "/join", nil).Body.String())
		w := visitor.request("POST", "/join", url.Values{join.CSRFField: {token}, "username": {fmt.Sprintf("rate%d", i)}, "password": {joinPassword}, "confirm": {joinPassword}})
		if w.Code != want {
			t.Fatal("hourly rate", i, w.Code)
		}
	}
}

// Concurrent requests never pass the cap, and an approval racing a decline
// has exactly one winner.
func TestJoinConcurrency(t *testing.T) {
	t.Parallel()
	a, _, ownerID, _ := requestsFixture(t)
	if err := a.store.SaveJoinLimits(t.Context(), ownerID, join.Limits{Waiting: 3, PerHour: 60}); err != nil {
		t.Fatal(err)
	}
	type visitor struct {
		b     *browser
		token string
	}
	visitors := make([]visitor, 12)
	for i := range visitors {
		b := &browser{t: t, a: a, cookies: map[string]*http.Cookie{}, addr: fmt.Sprintf("10.%d.0.1:1", i)}
		visitors[i] = visitor{b, joinToken(t, b.request("GET", "/join", nil).Body.String())}
	}
	codes := make([]int, len(visitors))
	var wg sync.WaitGroup
	for i, v := range visitors {
		wg.Go(func() {
			codes[i] = v.b.request("POST", "/join", url.Values{join.CSRFField: {v.token}, "username": {fmt.Sprintf("racer%d", i)}, "password": {joinPassword}, "confirm": {joinPassword}}).Code
		})
	}
	wg.Wait()
	made := 0
	for _, code := range codes {
		switch code {
		case 303:
			made++
		case 503:
		default:
			t.Fatal("unexpected answer", codes)
		}
	}
	if n, _ := a.joinRequests.Count(t.Context()); made != 3 || n != 3 {
		t.Fatal("the cap was passed", made, n, codes)
	}
	owners := []*browser{login(t, a, "owner"), login(t, a, "owner")}
	for _, r := range mustList(t, a) {
		field := join.RequestField(r.Key())
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i, decision := range []string{"approve", "decline"} {
			wg.Go(func() {
				codes[i] = owners[i].request("POST", "/admin/requests", url.Values{"request": {field}, "decision": {decision}}).Code
			})
		}
		wg.Wait()
		if (codes[0] != 200 || codes[1] != 422) && (codes[0] != 422 || codes[1] != 200) {
			t.Fatal("approve against decline", codes)
		}
		got, err := a.joinRequests.Lookup(t.Context(), r.ID)
		if codes[0] == 200 && (err != nil || got.State != join.Member) {
			t.Fatal("approval won but the account is not a member", got, err)
		}
		if codes[1] == 200 && !errors.Is(err, join.ErrNotFound) {
			t.Fatal("decline won but the account remains", got, err)
		}
	}
}

func mustList(t *testing.T, a *App) []join.Request {
	t.Helper()
	list, err := a.joinRequests.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestJoinRequestsExpire(t *testing.T) {
	t.Parallel()
	a, _, _, owner := requestsFixture(t)
	askAs(t, a, "petra", "")
	r := pendingID(t, a, "petra")
	if n, err := a.ExpireJoinRequests(context.Background()); err != nil || n != 0 {
		t.Fatal("expired a live request", n, err)
	}
	later := time.Now().Add(join.Lifetime)
	a.now = func() time.Time { return later }
	if w := owner.request("GET", "/admin/users", nil); strings.Contains(w.Body.String(), "petra") {
		t.Fatal("an expired request is still in the queue")
	}
	if _, err := a.joinRequests.Lookup(t.Context(), r.ID); !errors.Is(err, join.ErrNotFound) {
		t.Fatal("opening the queue did not delete the expired request", err)
	}
	if n, err := a.ExpireJoinRequests(context.Background()); err != nil || n != 0 {
		t.Fatal("expiry twice", n, err)
	}
}

// The request form's and waiting page's cookies follow Songstead's own rule:
// Secure with the __Host- prefix behind a trusted proxy that forwards HTTPS
// or with SONGSTEAD_SECURE_COOKIES, plain on loopback HTTP, and a forwarded
// header from an untrusted peer changes nothing.
func TestJoinCookiesFollowTheSecureRule(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, peer string
		forwarded  bool
		config     bool
		secure     bool
	}{
		{"forwarded HTTPS from a trusted proxy", "127.0.0.1:1234", true, false, true},
		{"plain HTTP on loopback", "127.0.0.1:1234", false, false, false},
		{"spoofed forwarded header", "192.0.2.1:1234", true, false, false},
		{"secure cookies setting", "192.0.2.1:1234", false, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, _, _, _ := requestsFixture(t)
			trusted, err := clientip.ParseTrusted("127.0.0.1", "test")
			if err != nil {
				t.Fatal(err)
			}
			a.config.TrustedProxies, a.config.SecureCookies = trusted, c.config
			jar := map[string]*http.Cookie{}
			do := func(method, path string, values url.Values) *httptest.ResponseRecorder {
				var body *strings.Reader
				if values != nil {
					body = strings.NewReader(values.Encode())
				} else {
					body = strings.NewReader("")
				}
				r := httptest.NewRequest(method, path, body)
				r.RemoteAddr = c.peer
				if values != nil {
					r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				}
				if c.forwarded {
					r.Header.Set("X-Forwarded-Proto", "https")
				}
				for _, k := range jar {
					r.AddCookie(k)
				}
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				for _, k := range w.Result().Cookies() {
					if strings.Contains(k.Name, "_join_") {
						if k.Secure != c.secure || strings.HasPrefix(k.Name, "__Host-") != c.secure || !k.HttpOnly || k.SameSite != http.SameSiteStrictMode || k.Path != "/" {
							t.Fatalf("join cookie %s: Secure %v, want %v", k.Name, k.Secure, c.secure)
						}
					}
					if k.MaxAge < 0 {
						delete(jar, k.Name)
					} else {
						jar[k.Name] = k
					}
				}
				return w
			}
			prefix := ""
			if c.secure {
				prefix = "__Host-"
			}
			form := do("GET", "/join", nil)
			if form.Code != 200 || jar[prefix+"songstead_join_form"] == nil {
				t.Fatal("request form", form.Code, jar)
			}
			w := do("POST", "/join", url.Values{join.CSRFField: {joinToken(t, form.Body.String())}, "username": {"petra"}, "password": {joinPassword}, "confirm": {joinPassword}})
			if w.Code != 303 || jar[prefix+"songstead_join_wait"] == nil {
				t.Fatal("asking", w.Code, w.Body.String())
			}
			if w := do("GET", "/shelf", nil); w.Code != 303 || w.Header().Get("Location") != "/join/waiting" {
				t.Fatal("member page", w.Code, w.Header().Get("Location"))
			}
			if w := do("GET", "/join/waiting", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "waiting for an owner") {
				t.Fatal("waiting page", w.Code)
			}
			// Signing in again sets the same kind of ticket.
			delete(jar, prefix+"songstead_join_wait")
			do("GET", "/login", nil)
			csrf := jar[a.cookieName(httptest.NewRequest("GET", "/", nil), "csrf")]
			if c.secure {
				csrf = jar["__Host-songstead_csrf"]
			}
			if csrf == nil {
				t.Fatal("no CSRF cookie", jar)
			}
			if w := do("POST", "/login", url.Values{"csrf": {csrf.Value}, "username": {"petra"}, "password": {joinPassword}}); w.Code != 303 || w.Header().Get("Location") != "/join/waiting" || jar[prefix+"songstead_join_wait"] == nil {
				t.Fatal("signing in", w.Code, w.Header().Get("Location"))
			}
		})
	}
}
