// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/airencracken/comfylib/plaintext"
	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
)

func decodeForYou(t *testing.T, w *httptest.ResponseRecorder) ForYouPage {
	t.Helper()
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	decoder := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	decoder.DisallowUnknownFields()
	var page ForYouPage
	if err := decoder.Decode(&page); err != nil || page.Items == nil {
		t.Fatal(err, w.Body)
	}
	return page
}

func TestForYouAPIContract(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	key := createKey(t, login(t, a, "alice"), "Overlook", "read")
	ask := func(query string) *httptest.ResponseRecorder {
		return apiRequest(a, "GET", "/api/v1/for-you"+query, withKey(key))
	}
	if w := ask(""); w.Body.String() != "{\"items\":[],\"more\":false}\n" {
		t.Fatal("empty", w.Code, w.Body)
	}
	song, err := a.store.RecommendMusic(t.Context(), ids[1], ids[0], 0, "https://music.example/a", "Play it\n\nloud "+strings.Repeat("x ", 400), "track", "Porchlight song", "Demo artist")
	if err != nil {
		t.Fatal(err)
	}
	page := decodeForYou(t, ask(""))
	if len(page.Items) != 1 || page.More {
		t.Fatalf("%+v", page)
	}
	got := page.Items[0]
	if got.Kind != "song" || got.ID != song || got.Page != song || got.From != "bobby" || got.About != "Porchlight song – Demo artist" || got.Group != "" ||
		!strings.HasPrefix(got.Text, "Play it loud x") || !strings.HasSuffix(got.Text, "…") || utf8.RuneCountInString(got.Text) > forYouText ||
		time.Since(got.At) > time.Minute || got.At.Location() != time.UTC {
		t.Fatalf("%+v", got)
	}
	shared, err := a.store.ShareMusic(t.Context(), ids[0], "https://music.example/b", "", "track", "Mine", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddComment(t.Context(), ids[2], shared, "<script>alert(1)</script> \u202enice"); err != nil {
		t.Fatal(err)
	}
	w := ask("?limit=20")
	page = decodeForYou(t, w)
	if len(page.Items) != 2 || strings.Contains(w.Body.String(), "<script>") || strings.Contains(w.Body.String(), "\u202e") {
		t.Fatal(w.Body)
	}
	for _, item := range page.Items {
		if item.Kind == "comment" && (item.Page != shared || item.About != "Mine" || item.Text != "<script>alert(1)</script> nice") {
			t.Fatalf("%+v", item)
		}
	}
	if page = decodeForYou(t, ask("?limit=1")); len(page.Items) != 1 || !page.More {
		t.Fatalf("limit %+v", page)
	}
	for _, query := range []string{"limit=0", "limit=21", "limit=02", "limit=1&limit=1", "limit=%zz", "limit=1&user=2", "user=2", "offset=1"} {
		if w := ask("?" + query); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", query, w.Code)
		}
	}
	if w := apiRequest(a, "GET", "/api/v1/for-you", nil); w.Code != http.StatusUnauthorized {
		t.Fatal("no key", w.Code)
	}
	if w := apiRequest(a, "POST", "/api/v1/for-you", withKey(key)); w.Code != http.StatusMethodNotAllowed {
		t.Fatal("POST", w.Code)
	}
}

// What members keep to themselves stays there: nobody's key shows another
// member's gifts, and no reply mentions ratings, likes or notes to self.
func TestForYouAPIPrivacy(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	song, err := a.store.Recommend(t.Context(), ids[1], ids[0], "https://music.example/secret", "SECRET for alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.React(t.Context(), ids[0], song, store.Reaction{Listening: "unheard", Rating: -1, Note: "SECRET personal note"}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddComment(t.Context(), ids[0], song, "SECRET answer"); err != nil {
		t.Fatal(err)
	}
	carol := seedKey(t, a, ids[2], apikeys.Scopes.All())
	if w := apiRequest(a, "GET", "/api/v1/for-you", withKey(carol)); w.Body.String() != "{\"items\":[],\"more\":false}\n" {
		t.Fatal("carol sees", w.Body)
	}
	bobby := apiRequest(a, "GET", "/api/v1/for-you", withKey(seedKey(t, a, ids[1], apikeys.Scopes.All())))
	if page := decodeForYou(t, bobby); len(page.Items) != 1 || page.Items[0].Text != "SECRET answer" {
		t.Fatal("bobby sees", bobby.Body)
	}
	for _, private := range []string{"personal", "rating", "listening", "liked", "unheard", "status"} {
		if strings.Contains(bobby.Body.String(), private) {
			t.Error("the list carries", private)
		}
	}
}

// A key approved for the queue reads only the queue.
func TestForYouAPIDoesNotWidenOlderKeys(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, ids := fixtureAt(t, path)
	if _, err := a.store.Recommend(t.Context(), ids[1], ids[0], "https://music.example/a", "a private note"); err != nil {
		t.Fatal(err)
	}
	alice := login(t, a, "alice")
	key := createKey(t, alice, "Older", "read")
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("UPDATE api_keys SET terms=1"); err != nil {
		t.Fatal(err)
	}
	w := apiRequest(a, "GET", "/api/v1/for-you", withKey(key))
	var refusal struct{ Error, Message string }
	if err := json.Unmarshal(w.Body.Bytes(), &refusal); err != nil || w.Code != http.StatusForbidden || refusal.Error != "approval_needed" || refusal.Message == "" ||
		strings.Contains(w.Body.String(), "private note") || w.Header().Get("WWW-Authenticate") != "" {
		t.Fatal(w.Code, w.Body, err)
	}
	if w := apiRequest(a, "GET", "/api/v1/queue", withKey(key)); w.Code != 200 {
		t.Fatal("an older key lost the queue", w.Code)
	}
	if page := alice.request("GET", "/account", nil).Body.String(); !strings.Contains(page, "Read (queue only)") {
		t.Fatal("the key list overstates an older key")
	}
	key = createKey(t, alice, "Newer", "read")
	if page := decodeForYou(t, apiRequest(a, "GET", "/api/v1/for-you", withKey(key))); len(page.Items) != 1 {
		t.Fatalf("after approving again: %+v", page)
	}
	read, _ := apikeys.Scopes.Lookup(apikeys.ScopeRead)
	for _, words := range []string{"queue", "groups sent you", "their notes", "comments", "Search the music, notes and comments you can see"} {
		if !strings.Contains(read.Description, words) {
			t.Errorf("the approval does not mention %q", words)
		}
	}
}

func FuzzExcerpt(f *testing.F) {
	f.Add("a note", 10)
	f.Add("\x00\u202e<script>\xff"+strings.Repeat("x", 600), 280)
	f.Fuzz(func(t *testing.T, text string, limit int) {
		limit = 2 + (limit&0x3ff)%400
		got := excerpt(text, limit)
		if whole := plaintext.Line(text, len(text)); (got != whole) != strings.HasSuffix(got, "…") && !strings.Contains(text, "…") {
			t.Fatalf("excerpt(%q, %d) = %q does not say it was cut", text, limit, got)
		}
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > limit || strings.ContainsAny(got, "\x00\n\r\t\u202e") {
			t.Fatalf("excerpt(%q, %d) = %q", text, limit, got)
		}
	})
}
