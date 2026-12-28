// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
)

// The week the tests ask about.
const (
	paperWeek  = "from=2026-12-20T08:00:00Z&until=2026-12-27T08:00:00Z"
	paperStart = int64(1797753600)
	paperEnd   = int64(1798358400)
)

func decodeShared(t *testing.T, w *httptest.ResponseRecorder) SharedItems {
	t.Helper()
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	decoder := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	decoder.DisallowUnknownFields()
	var page SharedItems
	if err := decoder.Decode(&page); err != nil || page.Items == nil {
		t.Fatal(err, w.Body)
	}
	return page
}

func TestSharedAPIContract(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, ids := fixtureAt(t, path)
	db := otherConnection(t, path)
	key := createKey(t, login(t, a, "alice"), "Overlook", "read")
	ask := func(query string) *httptest.ResponseRecorder {
		return apiRequest(a, "GET", "/api/v1/shared?"+query, withKey(key))
	}
	if w := ask(paperWeek); w.Body.String() != "{\"items\":[],\"more\":false}\n" {
		t.Fatal("empty", w.Code, w.Body)
	}
	sent, err := a.store.RecommendMusic(t.Context(), ids[1], ids[0], 0, "https://music.example/a", "Play it <b>loud</b>\n\n\u202enow "+strings.Repeat("long ", 80), "track", "Porchlight song", "Demo artist")
	if err != nil {
		t.Fatal(err)
	}
	shared, err := a.store.ShareMusic(t.Context(), ids[0], "https://music.example/b", "", "track", "Swan Lake", "")
	if err != nil {
		t.Fatal(err)
	}
	set := func(id, at int64) {
		t.Helper()
		if _, err := db.Exec("UPDATE recommendations SET created_at=? WHERE id=?", at, id); err != nil {
			t.Fatal(err)
		}
	}
	// The first second of the week is in it and the last is the next week's.
	set(sent, paperStart)
	set(shared, paperEnd-1)
	w := ask(paperWeek)
	page := decodeShared(t, w)
	if len(page.Items) != 2 || page.More || page.Items[0].ID != shared {
		t.Fatalf("%+v", page)
	}
	got := page.Items[1]
	if got.Kind != "song" || got.ID != sent || got.Page != sent || got.From != "bobby" || got.About != "Porchlight song" || got.Artist != "Demo artist" || !got.At.Equal(time.Unix(paperStart, 0)) ||
		!strings.HasPrefix(got.Text, "Play it <b>loud</b> now long") || utf8.RuneCountInString(got.Text) > sharedText {
		t.Errorf("%+v", got)
	}
	if strings.Contains(w.Body.String(), "music.example") {
		t.Error("the reply has an address:", w.Body)
	}
	if page = decodeShared(t, ask(paperWeek+"&limit=1")); len(page.Items) != 1 || !page.More {
		t.Errorf("limit %+v", page)
	}
	if page = decodeShared(t, ask(paperWeek+"&limit=2")); len(page.Items) != 2 || page.More {
		t.Errorf("exact limit %+v", page)
	}
	set(sent, paperStart-1)
	set(shared, paperEnd)
	if page = decodeShared(t, ask(paperWeek)); len(page.Items) != 0 {
		t.Errorf("another week's songs: %+v", page)
	}
	if w := ask("from=2026-12-20"); w.Code != http.StatusBadRequest {
		t.Error("a bad request", w.Code)
	}
	if w := apiRequest(a, "GET", "/api/v1/shared?"+paperWeek, nil); w.Code != http.StatusUnauthorized {
		t.Error("no key", w.Code)
	}
	if w := apiRequest(a, "POST", "/api/v1/shared?"+paperWeek, withKey(key)); w.Code != http.StatusMethodNotAllowed {
		t.Error("POST", w.Code)
	}
}

// Each member reads what they could see being shared, never what was sent to
// somebody else, and nothing about anyone's listening. Asking changes nothing.
func TestSharedAPIPrivacy(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, ids := fixtureAt(t, path)
	db := otherConnection(t, path)
	private, err := a.store.RecommendMusic(t.Context(), ids[1], ids[0], 0, "https://music.example/private", "just for alice", "track", "Private", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.React(t.Context(), ids[0], private, store.Reaction{Listening: "unheard", Rating: 1, Note: "note to self"}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddComment(t.Context(), ids[0], private, "a comment"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.ShareMusic(t.Context(), ids[0], "https://music.example/all", "for all", "track", "Everyone's", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE recommendations SET created_at=?", paperStart+5); err != nil {
		t.Fatal(err)
	}
	var before, after string
	const state = "SELECT coalesce(group_concat(recommendation_id||listening||rating||note),'')||(SELECT count(*) FROM music_states) FROM reactions"
	if err := db.QueryRow(state).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"alice": 2, "bobby": 2, "carol": 1} {
		w := apiRequest(a, "GET", "/api/v1/shared?"+paperWeek, withKey(createKey(t, login(t, a, name), "Overlook", "read")))
		if page := decodeShared(t, w); len(page.Items) != want {
			t.Errorf("%s reads %s", name, w.Body)
		}
		for _, hidden := range []string{"to self", "a comment", "rating", "listening", "liked", "unheard", "status"} {
			if strings.Contains(w.Body.String(), hidden) {
				t.Errorf("%s's list carries %q", name, hidden)
			}
		}
	}
	if err := db.QueryRow(state).Scan(&after); err != nil || before != after {
		t.Error("asking changed", before, "to", after, err)
	}
	if _, err := db.Exec("UPDATE users SET suspended=1 WHERE id=?", ids[2]); err != nil {
		t.Fatal(err)
	}
	if list, err := a.store.SharedBetween(t.Context(), ids[2], time.Unix(paperStart, 0), time.Unix(paperEnd, 0), 5); err != nil || len(list) != 0 {
		t.Error("a suspended member reads", list, err)
	}
}

func TestSharedAPINeedsTheNewApproval(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	a, _ := fixtureAt(t, path)
	key := createKey(t, login(t, a, "alice"), "Older", "read")
	if _, err := otherConnection(t, path).Exec("UPDATE api_keys SET terms=1"); err != nil {
		t.Fatal(err)
	}
	if w := apiRequest(a, "GET", "/api/v1/shared?"+paperWeek, withKey(key)); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"error":"approval_needed"`) {
		t.Fatal(w.Code, w.Body)
	}
	if read, _ := apikeys.Scopes.Lookup("read"); !strings.Contains(read.Description, "list the music people shared where you can see it, with their notes, week by week") {
		t.Error("the approval does not mention the list:", read.Description)
	}
}

// The caller says when, exactly and within a week or so; anything else is
// refused rather than guessed at.
func TestSharedWindow(t *testing.T) {
	t.Parallel()
	const ends = "from=2026-12-20T08:00:00Z&until=2026-12-27T08:00:00Z"
	for query, limit := range map[string]int{ends: 20, ends + "&limit=1": 1, "limit=20&" + ends: 20,
		"from=2026-10-25T00:00:00%2B01:00&until=2026-11-01T00:00:00Z": 20, "from=2026-12-20T00:00:00Z&until=2026-12-28T00:00:00Z": 20} {
		if from, until, got, ok := sharedWindow(query); !ok || got != limit || !until.After(from) {
			t.Errorf("%s: %v %v %d %t", query, from, until, got, ok)
		}
	}
	for _, query := range []string{"", "from=2026-12-20T08:00:00Z", "until=2026-12-20T08:00:00Z", ends + "&from=2026-12-20T08:00:00Z", ends + "&until=2026-12-27T08:00:00Z",
		ends + "&limit=0", ends + "&limit=21", ends + "&limit=02", ends + "&limit=", ends + "&limit=1&limit=1", ends + "&user=2", ends + "&page=2", ends + "&%zz",
		"from=2026-12-20&until=2026-12-27", "from=1&until=2", "from=2026-12-27T08:00:00Z&until=2026-12-20T08:00:00Z", "from=2026-12-20T08:00:00Z&until=2026-12-20T08:00:00Z",
		"from=2026-12-20T00:00:00Z&until=2026-12-28T00:00:01Z", "from=1999-12-28T00:00:00Z&until=1999-12-31T00:00:00Z", "from=0001-01-01T00:00:00Z&until=9999-01-01T00:00:00Z"} {
		if _, _, _, ok := sharedWindow(query); ok {
			t.Errorf("%q was accepted", query)
		}
	}
}

func FuzzSharedWindow(f *testing.F) {
	f.Add("from=2026-12-20T08:00:00Z&until=2026-12-27T08:00:00Z&limit=3")
	f.Add("from=0000-01-01T00:00:00Z&until=9999-12-31T23:59:59-23:59")
	f.Fuzz(func(t *testing.T, query string) {
		from, until, limit, ok := sharedWindow(query)
		if ok && (!until.After(from) || until.Sub(from) > sharedSpan || limit < 1 || limit > sharedMax || from.Year() < 2000) {
			t.Fatal(query, from, until, limit)
		}
	})
}
