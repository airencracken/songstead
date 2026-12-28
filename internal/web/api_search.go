// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/songstead/internal/store"
)

// SearchItem is one match in GET /api/v1/search. It has the same shape in
// every Comfyware app that serves this route, and carries IDs, not addresses.
type SearchItem struct {
	// Kind is "song" or "comment".
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	// Page is the recommendation the item is, or is on.
	Page  int64     `json:"page_id"`
	From  string    `json:"from"`
	Text  string    `json:"text"`
	About string    `json:"about"`
	Group string    `json:"group,omitempty"`
	At    time.Time `json:"at"`
}

// SearchItems is the body of GET /api/v1/search.
type SearchItems struct {
	Items []SearchItem `json:"items"`
	More  bool         `json:"more"`
}

// passage is the part of text around the first match of query, as one line of
// at most limit characters, with an ellipsis wherever something was left out.
func passage(text, query string, limit int) string {
	const before = 60
	line := excerpt(text, len(text)+1)
	runes := []rune(line)
	if len(runes) <= limit {
		return line
	}
	// Lowering a letter can change its bytes but never how many letters there are.
	head, _, found := strings.Cut(strings.ToLower(line), strings.ToLower(query))
	start := len([]rune(head)) - before
	if !found || start <= 0 {
		return excerpt(line, limit)
	}
	return "…" + excerpt(string(runes[start:]), limit-1)
}

func songName(title, artist string) string {
	about := excerpt(title, 200)
	if artist != "" {
		about += " – " + excerpt(artist, 90)
	}
	return about
}

func apiSearchParameters(raw string) (query string, limit int, ok bool) {
	values, err := url.ParseQuery(raw)
	if err != nil || len(values["q"]) != 1 {
		return "", 0, false
	}
	query, err = store.SearchQuery(values.Get("q"))
	values.Del("q")
	limit, ok = forYouLimit(values.Encode())
	return query, limit, ok && err == nil && query != ""
}

// apiSearch finds the music and comments the key's owner would find on the
// Search page, newest first. What was asked is never logged.
func (a *App) apiSearch(w http.ResponseWriter, r *http.Request) {
	query, limit, ok := apiSearchParameters(r.URL.RawQuery)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "q must be 1 to 200 characters, sent once, with nothing else but a limit from 1 to 20.")
		return
	}
	if !approvedTerms(w, r) {
		return
	}
	viewer := state(r).User.ID
	songs, err := a.store.SearchMusic(r.Context(), viewer, query, 0, limit+1)
	comments, commentErr := a.store.SearchComments(r.Context(), viewer, query, 0, limit+1)
	if err = errors.Join(err, commentErr); err != nil {
		slog.ErrorContext(r.Context(), "api search", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "Songstead could not search. Try again shortly.")
		return
	}
	page := SearchItems{Items: []SearchItem{}}
	for _, s := range songs {
		page.Items = append(page.Items, SearchItem{Kind: "song", ID: s.ID, Page: s.ID, From: s.Sender, Text: passage(s.Note, query, forYouText),
			About: songName(s.Title, s.Artist), Group: s.Group, At: time.Unix(s.CreatedAt, 0).UTC()})
	}
	for _, c := range comments {
		page.Items = append(page.Items, SearchItem{Kind: "comment", ID: c.ID, Page: c.RecommendationID, From: c.Author, Text: passage(c.Body, query, forYouText),
			About: songName(c.Title, c.Artist), At: time.Unix(c.CreatedAt, 0).UTC()})
	}
	slices.SortStableFunc(page.Items, func(a, b SearchItem) int { return b.At.Compare(a.At) })
	if page.More = len(page.Items) > limit; page.More {
		page.Items = page.Items[:limit]
	}
	writeAPIJSON(w, http.StatusOK, page)
}
