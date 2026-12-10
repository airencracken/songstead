// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func loginAs(t *testing.T, b *browser, name, password string, extra url.Values) *http.Response {
	t.Helper()
	values := url.Values{"username": {name}, "password": {password}}
	for k, v := range extra {
		values[k] = v
	}
	return b.request("POST", "/login", values).Result()
}

// A voluntary change keeps the keys, says how many still work, and sends the
// member to the keys after they sign in again.
func TestPasswordChangeKeepsKeysAndSaysSo(t *testing.T) {
	t.Parallel()
	a, _ := queueFixture(t, 1)
	alice := login(t, a, "alice")
	first := createKey(t, alice, "Kitchen", "read")
	createKey(t, alice, "Office", "read")
	w := alice.request("POST", "/account/password", url.Values{"current_password": {"a-long-test-password"}, "password": {"a-new-test-password"}, "confirmation": {"a-new-test-password"}})
	if w.Code != 303 || w.Header().Get("Location") != "/login?reset=1&keys=2" {
		t.Fatal(w.Code, w.Header().Get("Location"))
	}
	if r := apiRequest(a, "GET", "/api/v1/queue", withKey(first)); r.Code != 200 {
		t.Fatal("a voluntary change revoked a key", r.Code)
	}
	body := alice.request("GET", "/login?reset=1&keys=2", nil).Body.String()
	if !strings.Contains(body, "2 API keys still work") || !strings.Contains(body, `href="/account#api-keys"`) || !strings.Contains(body, `name="next" value="api-keys"`) || !strings.Contains(body, `role="status"`) {
		t.Fatal("notice", body)
	}
	if strings.Contains(alice.request("GET", "/login?reset=1&keys=1", nil).Body.String(), "1 API keys") {
		t.Error("singular")
	}
	// A failed attempt keeps the destination; a successful one goes to the keys.
	if res := loginAs(t, alice, "alice", "wrong-password-here", url.Values{"next": {"api-keys"}}); res.StatusCode != 422 {
		t.Fatal(res.StatusCode)
	}
	if !strings.Contains(alice.request("POST", "/login", url.Values{"username": {"alice"}, "password": {"nope-nope-nope"}, "next": {"api-keys"}}).Body.String(), `name="next" value="api-keys"`) {
		t.Error("failed sign-in dropped the destination")
	}
	if res := loginAs(t, alice, "alice", "a-new-test-password", url.Values{"next": {"api-keys"}}); res.StatusCode != 303 || res.Header.Get("Location") != "/account#api-keys" {
		t.Fatal(res.StatusCode, res.Header.Get("Location"))
	}
	if !strings.Contains(alice.request("GET", "/account", nil).Body.String(), "Kitchen") {
		t.Fatal("keys missing after the change")
	}
	// Without keys there is nothing to say.
	bobby := login(t, a, "bobby")
	if w := bobby.request("POST", "/account/password", url.Values{"current_password": {"a-long-test-password"}, "password": {"a-new-test-password"}, "confirmation": {"a-new-test-password"}}); w.Header().Get("Location") != "/login?reset=1" {
		t.Fatal(w.Header().Get("Location"))
	}
}

// A reset by recovery link revokes the keys and says so.
func TestPasswordResetRevokesKeysThroughTheBrowser(t *testing.T) {
	t.Parallel()
	a, u, owner := ownerBrowser(t)
	alice := login(t, a, "alice")
	key := createKey(t, alice, "Kitchen", "read")
	w := owner.request("POST", "/admin/users/"+strconv.FormatInt(u[0], 10)+"/reset", nil)
	parsed, err := url.Parse(secretFromPage(t, w.Body.String(), "reset"))
	if err != nil {
		t.Fatal(err)
	}
	guest := &browser{t: t, a: a, cookies: map[string]*http.Cookie{}}
	guest.request("GET", parsed.RequestURI(), nil)
	w = guest.request("POST", "/reset", url.Values{"token": {parsed.Query().Get("token")}, "password": {"a-new-test-password"}, "confirmation": {"a-new-test-password"}})
	if w.Code != 303 || w.Header().Get("Location") != "/login?reset=1&revoked=1" {
		t.Fatal(w.Code, w.Header().Get("Location"))
	}
	if r := apiRequest(a, "GET", "/api/v1/queue", withKey(key)); r.Code != 401 {
		t.Fatal("a reset left the key working", r.Code)
	}
	body := guest.request("GET", "/login?reset=1&revoked=1", nil).Body.String()
	if !strings.Contains(body, "1 API key was revoked") || strings.Contains(body, `name="next"`) {
		t.Fatal("notice", body)
	}
}

// The login address cannot print arbitrary text or send a sign-in elsewhere.
func TestLoginNoticesRefuseForgedValues(t *testing.T) {
	t.Parallel()
	a, _ := fixture(t)
	guest := &browser{t: t, a: a, cookies: map[string]*http.Cookie{}}
	for _, query := range []string{"keys=0", "keys=11", "keys=01", "keys=-1", "keys=two", "keys=%3Cscript%3E", "revoked=0", "revoked=99", "revoked=1e1", "keys="} {
		body := guest.request("GET", "/login?"+query, nil).Body.String()
		if strings.Contains(body, "API key") || strings.Contains(body, `name="next"`) || strings.Contains(body, "<script>") {
			t.Errorf("%s printed a notice", query)
		}
	}
	login(t, a, "bobby")
	for _, next := range []string{"https://evil.example/", "/admin", "api-keys/../admin", "API-KEYS"} {
		b := &browser{t: t, a: a, cookies: map[string]*http.Cookie{}}
		b.request("GET", "/login", nil)
		if res := loginAs(t, b, "bobby", "a-long-test-password", url.Values{"next": {next}}); res.Header.Get("Location") != "/shelf" {
			t.Errorf("next=%s went to %s", next, res.Header.Get("Location"))
		}
	}
}
