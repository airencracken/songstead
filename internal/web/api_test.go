// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/airencracken/comfylib/apiscope"
	"github.com/airencracken/comfylib/apiscope/apiscopetest"
	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
)

var newKeyField = regexp.MustCompile(`id="new-api-key" value="(sgs_[a-z0-9]{12}_[a-z0-9]{32})"`)

// createKey uses the real account form and returns the secret it shows.
func createKey(t *testing.T, b *browser, label string, scopes ...string) string {
	t.Helper()
	values := url.Values{"label": {label}, "current_password": {"a-long-test-password"}}
	for _, scope := range scopes {
		values.Set("scope_"+scope, "1")
	}
	w := b.request("POST", "/account/api-keys", values)
	match := newKeyField.FindStringSubmatch(w.Body.String())
	if w.Code != 200 || match == nil {
		t.Fatal("create key", w.Code, w.Body.String())
	}
	return match[1]
}

// seedKey stores a key holding exactly grant, for grants the form never makes.
func seedKey(t *testing.T, a *App, user int64, grant apiscope.Grant) string {
	t.Helper()
	gen := apikeys.Generate()
	if _, err := a.store.CreateAPIKey(t.Context(), user, "seeded", gen.Prefix, gen.Hash, grant); err != nil {
		t.Fatal(err)
	}
	return gen.Full
}

func apiRequest(a *App, method, target string, header http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "192.0.2.9:1234"
	for name, values := range header {
		for _, value := range values {
			r.Header.Add(name, value)
		}
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

func withKey(key string) http.Header {
	return http.Header{"Authorization": {"Bearer " + key}}
}

// queueFixture gives alice a queue of n songs from bobby, newest first in the
// queue, alternating saved and revisit.
func queueFixture(t *testing.T, n int) (*App, []int64) {
	t.Helper()
	a, ids := fixture(t)
	for i := range n {
		link := "https://music.example/song-" + strconv.Itoa(i)
		if i%3 == 1 {
			link = "https://www.youtube.com/watch?v=abcdefghij" + strconv.Itoa(i%10)
		}
		id, err := a.store.Recommend(t.Context(), ids[1], ids[0], link, "Song "+strconv.Itoa(i))
		if err != nil {
			t.Fatal(err)
		}
		status := "saved"
		if i%2 == 1 {
			status = "revisit"
		}
		if err := a.store.React(t.Context(), ids[0], id, store.Reaction{Listening: status, Note: "private-note-" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	return a, ids
}

func decodeQueue(t *testing.T, w *httptest.ResponseRecorder) QueuePage {
	t.Helper()
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	decoder := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	decoder.DisallowUnknownFields()
	var page QueuePage
	if err := decoder.Decode(&page); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return page
}

// registeredPatterns reads every pattern web.go registers on the page mux, so
// an API route added there instead of on the scoped router is caught.
func registeredPatterns(t *testing.T) []string {
	t.Helper()
	source, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	var patterns []string
	for _, match := range regexp.MustCompile(`mux\.Handle(?:Func)?\("([^"]+)"`).FindAllStringSubmatch(string(source), -1) {
		patterns = append(patterns, match[1])
	}
	if len(patterns) < 40 {
		t.Fatal("route table not found", len(patterns))
	}
	return patterns
}

// Every API route names a scope and the real middleware enforces it: no key
// gets 401, a key without the scope 403 naming it, and a key with only it
// gets through. Songstead never stores a key with no scopes, so that probe is
// skipped.
func TestEveryAPIRouteDeclaresAScope(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	keys := map[string]string{}
	var mu sync.Mutex
	apiscopetest.Declared(t, a.api, registeredPatterns(t))
	apiscopetest.Coverage(t, a.api, func(_ testing.TB, method, path string, grant apiscope.Grant) *http.Response {
		header := http.Header{}
		if grant.Valid() {
			if grant.Empty() {
				return nil
			}
			mu.Lock()
			key, ok := keys[grant.String()]
			if !ok {
				key = seedKey(t, a, ids[0], grant)
				keys[grant.String()] = key
			}
			mu.Unlock()
			header = withKey(key)
		}
		return apiRequest(a, method, path, header).Result()
	})
}

// The scope of each route is what the API documents. Changing it changes what
// existing keys may do, so it has to be deliberate.
func TestAPIRouteScopes(t *testing.T) {
	t.Parallel()
	a, _ := fixture(t)
	want := map[string]string{"GET /api/v1/for-you": "read", "GET /api/v1/queue": "read", "GET /api/v1/search": "read", "GET /api/v1/shared": "read"}
	got := map[string]string{}
	for _, route := range a.api.Routes() {
		got[route.Pattern()] = route.Scope
	}
	if !maps(got, want) {
		t.Fatalf("API routes %v, want %v", got, want)
	}
	var names []string
	for _, scope := range apikeys.Scopes.Scopes() {
		names = append(names, scope.Name)
		if scope.Label == "" || scope.Description == "" {
			t.Error(scope.Name, "has no wording for the keys page")
		}
	}
	if !slices.Equal(names, []string{"read"}) {
		t.Fatal("declared scopes", names)
	}
}

func maps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestQueueAPIContract(t *testing.T) {
	t.Parallel()
	a, ids := queueFixture(t, 7)
	alice := login(t, a, "alice")
	key := createKey(t, alice, "Overlook", "read")
	w := apiRequest(a, "GET", "/api/v1/queue?limit=3", withKey(key))
	if w.Header().Get("Content-Type") != "application/json; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("headers", w.Header())
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("the API set a cookie", w.Result().Cookies())
	}
	// Schema: exactly these fields with these JSON types.
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	top := []string{}
	for name := range raw {
		top = append(top, name)
	}
	sort.Strings(top)
	if !slices.Equal(top, []string{"items", "limit", "next", "offset", "total"}) {
		t.Fatal("top-level fields", top)
	}
	item := raw["items"].([]any)[0].(map[string]any)
	fields := map[string]string{"position": "float64", "title": "string", "artist": "string", "service": "string", "service_name": "string", "link": "string", "status": "string"}
	if len(item) != len(fields) {
		t.Fatal("item fields", item)
	}
	for name, kind := range fields {
		if fmt.Sprintf("%T", item[name]) != kind {
			t.Errorf("%s is %T, want %s", name, item[name], kind)
		}
	}
	// The pages follow the owner's queue order, positions count from one,
	// and next walks to the end.
	queue, err := a.store.Queue(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	var got []QueueEntry
	target := "/api/v1/queue?limit=3"
	for pages := 0; target != ""; pages++ {
		if pages > 5 {
			t.Fatal("next never ends")
		}
		page := decodeQueue(t, apiRequest(a, "GET", target, withKey(key)))
		if page.Total != 7 || page.Limit != 3 || page.Offset != len(got) {
			t.Fatal("page", page)
		}
		got = append(got, page.Items...)
		target = ""
		if page.Next != nil {
			target = *page.Next
		}
	}
	if len(got) != len(queue) {
		t.Fatal(len(got), len(queue))
	}
	for i, entry := range got {
		want := queue[i]
		if entry.Position != i+1 || entry.Title != want.Title || entry.Link != want.URL || entry.Status != want.Status {
			t.Errorf("entry %d = %+v, want %+v", i, entry, want)
		}
		// queueFixture marks song i revisit when i is odd; i ends the link.
		number := int(entry.Link[len(entry.Link)-1] - '0')
		if wantStatus := []string{"saved", "revisit"}[number%2]; entry.Status != wantStatus {
			t.Error(entry.Link, "status", entry.Status, "want", wantStatus)
		}
		service, name := store.Service(entry.Link)
		if entry.Service != service || entry.ServiceName != name {
			t.Error("service", entry)
		}
		if strings.Contains(entry.Link, "youtube") && (entry.Service != "youtube" || entry.ServiceName != "YouTube") {
			t.Error("youtube service", entry)
		}
		if strings.Contains(entry.Link, "music.example") && (entry.Service != "other" || entry.ServiceName != "music.example") {
			t.Error("unknown service", entry)
		}
	}
	if strings.Contains(w.Body.String(), "private-note") || strings.Contains(w.Body.String(), "bobby") {
		t.Fatal("the queue leaked notes or senders", w.Body.String())
	}
	// Moving a song is reflected in the next read.
	if err := a.store.MoveQueue(t.Context(), ids[0], queue[3].MediaID, store.QueueFirst); err != nil {
		t.Fatal(err)
	}
	if first := decodeQueue(t, apiRequest(a, "GET", "/api/v1/queue?limit=1", withKey(key))).Items[0]; first.Title != queue[3].Title {
		t.Fatal("moved song not first", first)
	}
	// Defaults, the end of the queue and an empty queue.
	page := decodeQueue(t, apiRequest(a, "GET", "/api/v1/queue", withKey(key)))
	if page.Limit != 50 || page.Offset != 0 || len(page.Items) != 7 || page.Next != nil {
		t.Fatal("defaults", page)
	}
	page = decodeQueue(t, apiRequest(a, "GET", "/api/v1/queue?offset=7", withKey(key)))
	if page.Items == nil || len(page.Items) != 0 || page.Next != nil || !strings.Contains(apiRequest(a, "GET", "/api/v1/queue?offset=7", withKey(key)).Body.String(), `"items":[]`) {
		t.Fatal("past the end", page)
	}
	carol := login(t, a, "carol")
	page = decodeQueue(t, apiRequest(a, "GET", "/api/v1/queue", withKey(createKey(t, carol, "Mine", "read"))))
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatal("another member's key read alice's queue", page)
	}
	// HEAD is allowed under the same scope; writing is not a route.
	if w := apiRequest(a, "HEAD", "/api/v1/queue", withKey(key)); w.Code != 200 {
		t.Fatal("HEAD", w.Code)
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if w := apiRequest(a, method, "/api/v1/queue", withKey(key)); w.Code != 405 {
			t.Error(method, w.Code)
		}
	}
	for _, path := range []string{"/api/v1/queues", "/api/v1/", "/api/v2/queue", "/api/v1/queue/1", "/api/"} {
		if w := apiRequest(a, "GET", path, withKey(key)); w.Code != 404 {
			t.Error(path, w.Code)
		}
	}
}

// Keys authenticate only the API, and sessions never authenticate the API.
func TestAPIKeysAndSessionsStaySeparate(t *testing.T) {
	t.Parallel()
	a, _ := queueFixture(t, 2)
	alice := login(t, a, "alice")
	key := createKey(t, alice, "Overlook", "read")
	// A signed-in browser with no key is refused, so a page cannot read the
	// API with the visitor's cookies.
	w := alice.request("GET", "/api/v1/queue", nil)
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") != `Bearer realm="songstead"` {
		t.Fatal("session cookie authenticated the API", w.Code, w.Header())
	}
	var body apiError
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error == "" || w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal("refusal body", w.Body.String())
	}
	// A key does not sign anyone in to the pages.
	for _, path := range []string{"/queue", "/account", "/inbox", "/account/export", "/look-back"} {
		w := apiRequest(a, "GET", path, withKey(key))
		if w.Code != 303 || w.Header().Get("Location") != "/login" {
			t.Error(path, "accepted an API key", w.Code)
		}
	}
	// A key in the query string is ignored and never echoed.
	w = apiRequest(a, "GET", "/api/v1/queue?access_token="+key, nil)
	if w.Code != 401 || strings.Contains(w.Body.String(), key) {
		t.Fatal("query key", w.Code, w.Body.String())
	}
}

func TestAPIRefusesBadKeys(t *testing.T) {
	t.Parallel()
	a, ids := queueFixture(t, 1)
	alice := login(t, a, "alice")
	key := createKey(t, alice, "Overlook", "read")
	tampered := key[:len(key)-1] + "a"
	if strings.HasSuffix(key, "a") {
		tampered = key[:len(key)-1] + "b"
	}
	cases := map[string]http.Header{
		"wrong secret":      withKey(tampered),
		"unknown prefix":    withKey(apikeys.Generate().Full),
		"other scheme":      withKey("imv" + key[3:]),
		"truncated":         withKey(key[:len(key)-2]),
		"too long":          withKey(key + strings.Repeat("a", 600)),
		"uppercase":         withKey(strings.ToUpper(key)),
		"two headers":       {"Authorization": {"Bearer " + key, "Bearer " + key}},
		"no scheme":         {"Authorization": {key}},
		"two tokens":        {"Authorization": {"Bearer " + key + " " + key}},
		"nul byte":          withKey(key + "\x00"),
		"x-api-key ignored": {"X-Api-Key": {key}},
		"basic":             {"Authorization": {"Basic YWxpY2U6cGFzcw=="}},
	}
	for name, header := range cases {
		w := apiRequest(a, "GET", "/api/v1/queue", header)
		if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), key) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if got := apiRequest(a, "GET", "/api/v1/queue", withKey(tampered)).Header().Get("WWW-Authenticate"); got != `Bearer realm="songstead", error="invalid_token"` {
		t.Error("challenge", got)
	}
	// The scheme name is case-insensitive.
	if w := apiRequest(a, "GET", "/api/v1/queue", http.Header{"Authorization": {"bearer " + key}}); w.Code != 200 {
		t.Error("lowercase scheme", w.Code)
	}
	// A key stored with a scope this release does not know fails closed.
	odd := apikeys.Generate()
	if _, err := a.store.DB().Exec(`INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,?,1)`, ids[0], "odd", odd.Prefix, odd.Hash, "read admin"); err != nil {
		t.Fatal(err)
	}
	if w := apiRequest(a, "GET", "/api/v1/queue", withKey(odd.Full)); w.Code != 401 {
		t.Error("unreadable scopes", w.Code)
	}
	// Revoking a key stops it at once.
	keys, err := a.store.APIKeys(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Label == "Overlook" {
			if w := alice.request("POST", "/account/api-keys/"+strconv.FormatInt(k.ID, 10)+"/revoke", nil); w.Code != 303 || w.Header().Get("Location") != "/account?saved=api-key#api-keys" {
				t.Fatal("revoke", w.Code)
			}
		}
	}
	if w := apiRequest(a, "GET", "/api/v1/queue", withKey(key)); w.Code != 401 {
		t.Fatal("revoked key still works", w.Code)
	}
	// A suspended member's keys stop working, and work again if restored.
	second := createKey(t, alice, "Second", "read")
	if _, err := a.store.DB().Exec(`UPDATE users SET suspended=1 WHERE id=?`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if w := apiRequest(a, "GET", "/api/v1/queue", withKey(second)); w.Code != 401 {
		t.Fatal("suspended member's key works", w.Code)
	}
	if _, err := a.store.DB().Exec(`UPDATE users SET suspended=0 WHERE id=?`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if w := apiRequest(a, "GET", "/api/v1/queue", withKey(second)); w.Code != 200 {
		t.Fatal("restored member's key", w.Code)
	}
}

func TestQueueAPIRefusesBadPaging(t *testing.T) {
	t.Parallel()
	a, _ := queueFixture(t, 1)
	key := createKey(t, login(t, a, "alice"), "Overlook", "read")
	for _, query := range []string{
		"limit=0", "limit=101", "limit=-1", "limit=1e2", "limit=+5", "limit=05", "limit=", "limit=ten",
		"offset=-1", "offset=100001", "offset=99999999999999999999", "offset=1.5",
		"limit=5&limit=5", "page=2", "LIMIT=5", "limit=5;offset=1", "%zz", "limit=%00",
	} {
		w := apiRequest(a, "GET", "/api/v1/queue?"+query, withKey(key))
		var body apiError
		if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error == "" {
			t.Errorf("%s: %d %s", query, w.Code, w.Body.String())
		}
	}
	for _, query := range []string{"limit=1", "limit=100", "offset=0", "offset=100000", "limit=7&offset=3"} {
		if w := apiRequest(a, "GET", "/api/v1/queue?"+query, withKey(key)); w.Code != 200 {
			t.Errorf("%s: %d", query, w.Code)
		}
	}
}

// Any page is exactly that slice of the whole queue.
func TestQueueAPIPagesAreSlicesOfTheQueue(t *testing.T) {
	t.Parallel()
	a, ids := queueFixture(t, 23)
	key := createKey(t, login(t, a, "alice"), "Overlook", "read")
	queue, err := a.store.Queue(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewPCG(7, 11))
	for range 200 {
		limit, offset := 1+random.IntN(100), random.IntN(30)
		page := decodeQueue(t, apiRequest(a, "GET", fmt.Sprintf("/api/v1/queue?limit=%d&offset=%d", limit, offset), withKey(key)))
		end := min(len(queue), offset+limit)
		want := 0
		if offset < len(queue) {
			want = end - offset
		}
		if len(page.Items) != want || (page.Next != nil) != (offset+limit < len(queue)) {
			t.Fatalf("limit %d offset %d: %d items, next %v", limit, offset, len(page.Items), page.Next)
		}
		for i, item := range page.Items {
			if item.Position != offset+i+1 || item.Title != queue[offset+i].Title {
				t.Fatalf("limit %d offset %d item %d = %+v", limit, offset, i, item)
			}
		}
	}
}

func TestAPIKeysPage(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	w := alice.request("GET", "/account", nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `id="api-keys"`) || !strings.Contains(body, "You have no API keys.") || !strings.Contains(body, `href="#api-keys"`) {
		t.Fatal("keys section", body)
	}
	// Nothing is ticked by default, and the form lists every declared scope.
	section := body[strings.Index(body, `id="api-keys"`):strings.Index(body, `id="your-data"`)]
	if strings.Contains(section, "checked") || !strings.Contains(section, `name="scope_read" value="1"`) || !strings.Contains(body, `for="api-key-label"`) {
		t.Fatal("scope form", body)
	}
	// Refusals keep the typed name and store nothing, even with the right
	// password.
	for name, values := range map[string]url.Values{
		"no scopes":    {"label": {"Kitchen"}},
		"no name":      {"label": {"  "}, "scope_read": {"1"}},
		"forged scope": {"label": {"Kitchen"}, "scope_read": {"1"}, "scope_write": {"1"}},
		"odd value":    {"label": {"Kitchen"}, "scope_read": {"yes"}},
		"case":         {"label": {"Kitchen"}, "scope_READ": {"1"}},
		"long name":    {"label": {strings.Repeat("k", 65)}, "scope_read": {"1"}},
		"two lines":    {"label": {"Kitchen\nscreen"}, "scope_read": {"1"}},
	} {
		values.Set("current_password", "a-long-test-password")
		w := alice.request("POST", "/account/api-keys", values)
		if w.Code != 422 || newKeyField.MatchString(w.Body.String()) {
			t.Errorf("%s: %d", name, w.Code)
		}
		if name == "no scopes" && (!strings.Contains(w.Body.String(), `value="Kitchen"`) || !strings.Contains(w.Body.String(), "Choose what the key may do")) {
			t.Error("typed name lost")
		}
	}
	if keys, _ := a.store.APIKeys(t.Context(), ids[0]); len(keys) != 0 {
		t.Fatal("a refused form stored a key", keys)
	}
	// CSRF protects the form.
	bare := httptest.NewRequest("POST", "/account/api-keys", strings.NewReader("label=x&scope_read=1&current_password=a-long-test-password"))
	bare.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range alice.cookies {
		bare.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, bare)
	if rec.Code != 403 {
		t.Fatal("missing CSRF", rec.Code)
	}
	// The secret is shown once; the list shows the prefix and permissions only.
	key := createKey(t, alice, "Kitchen <screen>", "read")
	prefix, _ := apikeys.Split(key)
	body = alice.request("GET", "/account", nil).Body.String()
	if strings.Contains(body, key) || !strings.Contains(body, "sgs_"+prefix+"_") || !strings.Contains(body, "Kitchen &lt;screen&gt;") || !strings.Contains(body, "Read") {
		t.Fatal("key list", body)
	}
	var stored string
	if err := a.store.DB().QueryRow(`SELECT key_hash FROM api_keys WHERE prefix=?`, prefix).Scan(&stored); err != nil || stored == key || !apikeys.Verify(key, stored) || strings.Contains(body, stored) {
		t.Fatal("stored hash", err)
	}
	// The limit is enforced.
	for i := 1; i < apikeys.MaxPerMember; i++ {
		createKey(t, alice, "Key "+strconv.Itoa(i), "read")
	}
	w = alice.request("POST", "/account/api-keys", url.Values{"label": {"One too many"}, "scope_read": {"1"}, "current_password": {"a-long-test-password"}})
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Revoke one") {
		t.Fatal("limit", w.Code)
	}
	// One member cannot revoke another's key.
	keys, err := a.store.APIKeys(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	bobby := login(t, a, "bobby")
	for _, path := range []string{"/account/api-keys/" + strconv.FormatInt(keys[0].ID, 10) + "/revoke", "/account/api-keys/0/revoke", "/account/api-keys/x/revoke", "/account/api-keys/-1/revoke"} {
		if w := bobby.request("POST", path, nil); w.Code != 404 {
			t.Error(path, w.Code)
		}
	}
	if after, _ := a.store.APIKeys(t.Context(), ids[0]); len(after) != apikeys.MaxPerMember {
		t.Fatal("another member revoked a key")
	}
	if w := alice.request("GET", "/account?saved=api-key", nil); !strings.Contains(w.Body.String(), "Key revoked.") {
		t.Fatal("revoke notice")
	}
	// Signed-out visitors cannot reach the forms.
	for _, path := range []string{"/account/api-keys", "/account/api-keys/1/revoke"} {
		rec := httptest.NewRecorder()
		a.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
		if rec.Code != 303 && rec.Code != 403 {
			t.Error(path, rec.Code)
		}
	}
}

// Refusals use the API's JSON error shape, not the router's plain text.
func TestAPIRefusalBodiesAreJSON(t *testing.T) {
	t.Parallel()
	a, _ := fixture(t)
	w := apiRequest(a, "GET", "/api/v1/queue", nil)
	data, _ := io.ReadAll(w.Result().Body)
	var body apiError
	if err := json.Unmarshal(data, &body); err != nil || !strings.Contains(body.Error, "API key") {
		t.Fatal(w.Code, string(data))
	}
}

// Creating a key needs the current password, as changing the password does,
// and wrong guesses count against the same limit as signing in.
func TestCreatingAKeyNeedsTheCurrentPassword(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	section := alice.request("GET", "/account", nil).Body.String()
	section = section[strings.Index(section, `id="api-keys"`):strings.Index(section, `id="your-data"`)]
	if !strings.Contains(section, `<label for="api-key-password">Current password<input id="api-key-password" type="password" name="current_password" autocomplete="current-password" maxlength="72" required>`) {
		t.Fatal("password field", section)
	}
	for name, password := range map[string][]string{
		"missing":        nil,
		"empty":          {""},
		"wrong":          {"not-the-password"},
		"case":           {"A-LONG-TEST-PASSWORD"},
		"trailing space": {"a-long-test-password "},
		"prefix":         {"a-long-test-passwor"},
	} {
		values := url.Values{"label": {"Kitchen"}, "scope_read": {"1"}}
		if password != nil {
			values["current_password"] = password
		}
		w := alice.request("POST", "/account/api-keys", values)
		body := w.Body.String()
		if w.Code != 422 || newKeyField.MatchString(body) || !strings.Contains(body, "current password didn&#39;t match") || !strings.Contains(body, `value="Kitchen"`) {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	// A repeated field is refused before the password is looked at.
	if w := alice.request("POST", "/account/api-keys", url.Values{"label": {"Kitchen"}, "scope_read": {"1"}, "current_password": {"wrong-one", "a-long-test-password"}}); w.Code != 400 || newKeyField.MatchString(w.Body.String()) {
		t.Error("repeated password", w.Code)
	}
	if keys, _ := a.store.APIKeys(t.Context(), ids[0]); len(keys) != 0 {
		t.Fatal("a wrong password stored a key", keys)
	}
	// The right password works once the rest of the form is right.
	if w := alice.request("POST", "/account/api-keys", url.Values{"label": {"Kitchen"}, "scope_read": {"1"}, "current_password": {"a-long-test-password"}}); w.Code != 200 || !newKeyField.MatchString(w.Body.String()) {
		t.Fatal("right password refused", w.Code)
	}
	// Guessing is limited like signing in: after the limit even the right
	// password is refused, and no key is made.
	for range 30 {
		alice.request("POST", "/account/api-keys", url.Values{"label": {"Guess"}, "scope_read": {"1"}, "current_password": {"guess"}})
	}
	w := alice.request("POST", "/account/api-keys", url.Values{"label": {"Late"}, "scope_read": {"1"}, "current_password": {"a-long-test-password"}})
	if w.Code != 429 || newKeyField.MatchString(w.Body.String()) {
		t.Fatal("guesses not limited", w.Code)
	}
	if keys, _ := a.store.APIKeys(t.Context(), ids[0]); len(keys) != 1 {
		t.Fatal("keys after guessing", len(keys))
	}
}
