// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/airencracken/songstead/internal/store"
)

func decodeSearch(t *testing.T, w *httptest.ResponseRecorder) SearchItems {
	t.Helper()
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	decoder := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	decoder.DisallowUnknownFields()
	var page SearchItems
	if err := decoder.Decode(&page); err != nil || page.Items == nil {
		t.Fatal(err, w.Body)
	}
	return page
}

// otherConnection opens the app's database beside it, to set up what the app
// itself would not write.
func otherConnection(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSearchAPIContract(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, ids := fixtureAt(t, path)
	db := otherConnection(t, path)
	key := createKey(t, login(t, a, "alice"), "Overlook", "read")
	ask := func(query string) *httptest.ResponseRecorder {
		return apiRequest(a, "GET", "/api/v1/search?"+query, withKey(key))
	}
	if w := ask("q=lake"); w.Body.String() != "{\"items\":[],\"more\":false}\n" {
		t.Fatal("empty", w.Code, w.Body)
	}
	song, err := a.store.RecommendMusic(t.Context(), ids[1], ids[0], 0, "https://music.example/a",
		strings.Repeat("before ", 30)+"by the lake\n\nin June "+strings.Repeat("after ", 60), "track", "Porchlight song", "Demo artist")
	if err != nil {
		t.Fatal(err)
	}
	shared, err := a.store.ShareMusic(t.Context(), ids[0], "https://music.example/b", "", "track", "Swan LAKE", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddComment(t.Context(), ids[2], shared, "<script>lake</script> \u202enice"); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"UPDATE recommendations SET created_at=1000*id", "UPDATE comments SET created_at=1500"} {
		if _, err := db.Exec(change); err != nil {
			t.Fatal(err)
		}
	}
	w := ask("q=+Lake+")
	page := decodeSearch(t, w)
	if len(page.Items) != 3 || page.More || strings.Contains(w.Body.String(), "<script>") || strings.Contains(w.Body.String(), "\u202e") {
		t.Fatal(w.Body)
	}
	if got := page.Items[0]; got.Kind != "song" || got.ID != shared || got.Page != shared || got.From != "alice" || got.About != "Swan LAKE" || got.Text != "" || !got.At.Equal(time.Unix(1000*shared, 0)) {
		t.Errorf("%+v", got)
	}
	if got := page.Items[1]; got.Kind != "comment" || got.ID < 1 || got.Page != shared || got.About != "Swan LAKE" || got.Text != "<script>lake</script> nice" || got.At.Location() != time.UTC {
		t.Errorf("%+v", got)
	}
	if got := page.Items[2]; got.Kind != "song" || got.ID != song || got.From != "bobby" || got.About != "Porchlight song – Demo artist" ||
		!strings.Contains(got.Text, "by the lake in June") || !strings.HasPrefix(got.Text, "…") || !strings.HasSuffix(got.Text, "…") || utf8.RuneCountInString(got.Text) > forYouText {
		t.Errorf("%+v", got)
	}
	if page = decodeSearch(t, ask("limit=2&q=lake")); len(page.Items) != 2 || !page.More {
		t.Fatalf("limit %+v", page)
	}
	if page = decodeSearch(t, ask("limit=3&q=lake")); len(page.Items) != 3 || page.More {
		t.Fatalf("exact limit %+v", page)
	}
	for _, query := range []string{"", "q=", "q=+", "q=a&q=b", "q=a&limit=0", "q=a&limit=21", "q=a&limit=02", "q=a&limit=1&limit=1", "q=%zz", "limit=2",
		"q=a&kind=comments", "q=a&user=2", "q=a&before=1", "q=a%00b", "q=%ff", "q=" + strings.Repeat("x", 201)} {
		if w := ask(query); w.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", query, w.Code)
		}
	}
	for _, query := range []string{"%", "_", "' OR 1=1 --", `" OR "a`, "lake*", `\`, "NEAR(a b)"} {
		if page := decodeSearch(t, ask("q="+url.QueryEscape(query))); len(page.Items) != 0 {
			t.Errorf("%q is not literal: %+v", query, page)
		}
	}
	if w := apiRequest(a, "GET", "/api/v1/search?q=lake", nil); w.Code != http.StatusUnauthorized {
		t.Fatal("no key", w.Code)
	}
	if w := apiRequest(a, "POST", "/api/v1/search?q=lake", withKey(key)); w.Code != http.StatusMethodNotAllowed {
		t.Fatal("POST", w.Code)
	}
}

// Each member's key finds what that member's own Search page finds: nothing
// sent to others, no hidden spoilers, and never a rating or a note to self.
func TestSearchAPIPrivacy(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	private, err := a.store.RecommendMusic(t.Context(), ids[1], ids[0], 0, "https://music.example/private", "needle for alice", "track", "Private", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.React(t.Context(), ids[0], private, store.Reaction{Listening: "unheard", Rating: 1, Note: "needle to self"}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddComment(t.Context(), ids[0], private, "needle answer"); err != nil {
		t.Fatal(err)
	}
	shared, err := a.store.ShareMusic(t.Context(), ids[0], "https://music.example/shared", "", "track", "Everyone's", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddComment(t.Context(), ids[0], shared, "needle SPOILER at 1:00"); err != nil {
		t.Fatal(err)
	}
	if err := a.store.SetAnnotationMode(t.Context(), ids[2], "hidden"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"alice": 3, "bobby": 3, "carol": 0} {
		member := login(t, a, name)
		w := apiRequest(a, "GET", "/api/v1/search?q=needle", withKey(createKey(t, member, "Overlook", "read")))
		page := decodeSearch(t, w)
		if len(page.Items) != want {
			t.Errorf("%s finds %s", name, w.Body)
		}
		for _, private := range []string{"to self", "personal", "rating", "listening", "liked", "unheard", "status"} {
			if strings.Contains(w.Body.String(), private) {
				t.Errorf("%s's results carry %q", name, private)
			}
		}
		own := member.request("GET", "/search?q=needle", nil).Body.String() + member.request("GET", "/search?kind=comments&q=needle", nil).Body.String()
		for _, item := range page.Items {
			if !strings.Contains(own, fmt.Sprintf("/recommendations/%d", item.Page)) {
				t.Errorf("%s's own Search page does not find %+v", name, item)
			}
		}
	}
}

func TestSearchAPIDoesNotWidenOlderKeys(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, ids := fixtureAt(t, path)
	if _, err := a.store.Recommend(t.Context(), ids[1], ids[0], "https://music.example/a", "a private note"); err != nil {
		t.Fatal(err)
	}
	key := createKey(t, login(t, a, "alice"), "Older", "read")
	if _, err := otherConnection(t, path).Exec("UPDATE api_keys SET terms=1"); err != nil {
		t.Fatal(err)
	}
	w := apiRequest(a, "GET", "/api/v1/search?q=private", withKey(key))
	var refusal struct{ Error, Message string }
	if err := json.Unmarshal(w.Body.Bytes(), &refusal); err != nil || w.Code != http.StatusForbidden || refusal.Error != "approval_needed" || refusal.Message == "" ||
		strings.Contains(w.Body.String(), "private note") {
		t.Fatal(w.Code, w.Body, err)
	}
}

// No log line has the words of a search, even when the search fails.
func TestSearchAPILeavesNoTrace(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, _ := fixtureAt(t, path)
	member := login(t, a, "alice")
	key := createKey(t, member, "Overlook", "read")
	for _, query := range []string{"q=zanzibar", "q=zanzibar&limit=99", "q=zanzibar%00", "q=zanzibar&q=zanzibar"} {
		apiRequest(a, "GET", "/api/v1/search?"+query, withKey(key))
		member.request("GET", "/search?"+query, nil)
	}
	if _, err := otherConnection(t, path).Exec("ALTER TABLE annotation_offsets RENAME TO gone"); err != nil {
		t.Fatal(err)
	}
	if w := apiRequest(a, "GET", "/api/v1/search?q=zanzibar", withKey(key)); w.Code != http.StatusInternalServerError {
		t.Fatal("broken database", w.Code, w.Body)
	}
	if !strings.Contains(log.String(), "api search") {
		t.Fatal("the failure was not logged")
	}
	if strings.Contains(strings.ToLower(log.String()), "zanzibar") {
		t.Error("the log has the search:", log.String())
	}
}

func FuzzPassage(f *testing.F) {
	f.Add(strings.Repeat("x ", 300)+"Needle"+strings.Repeat(" y", 300), "needle")
	f.Add("\x00\u202e<script>\xff"+strings.Repeat("İ", 600)+"é", "É")
	f.Fuzz(func(t *testing.T, text, query string) {
		got := passage(text, query, forYouText)
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > forYouText || strings.ContainsAny(got, "\x00\n\r\t\u202e") {
			t.Fatalf("passage(%q, %q) = %q", text, query, got)
		}
		line := strings.ToLower(excerpt(text, len(text)+1))
		if q := strings.ToLower(query); len([]rune(q)) < 100 && !strings.HasPrefix(q, " ") && strings.Contains(line, q) && !strings.Contains(strings.ToLower(got), strings.TrimSpace(q)) {
			t.Fatalf("passage(%q, %q) = %q lost the match", text, query, got)
		}
	})
}
