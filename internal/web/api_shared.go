// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// SharedItem is one song in GET /api/v1/shared. Comfyware apps that serve this
// route share its shape, and it carries IDs, not addresses.
type SharedItem struct {
	// Kind is "song".
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	Page int64  `json:"page_id"`
	From string `json:"from"`
	// Text is the sender's note.
	Text   string    `json:"text"`
	About  string    `json:"about"`
	Artist string    `json:"artist,omitempty"`
	Group  string    `json:"group,omitempty"`
	At     time.Time `json:"at"`
}

// SharedItems is the body of GET /api/v1/shared.
type SharedItems struct {
	Items []SharedItem `json:"items"`
	More  bool         `json:"more"`
}

const (
	sharedMax  = 20
	sharedText = 600
	// sharedSpan leaves room for a week in which the clocks change.
	sharedSpan = 8 * 24 * time.Hour
)

// sharedWindow reads which stretch of time to look at. The caller names both ends,
// so what a week is stays its business.
func sharedWindow(raw string) (from, until time.Time, limit int, ok bool) {
	values, err := url.ParseQuery(raw)
	if err != nil || len(values["from"]) != 1 || len(values["until"]) != 1 || len(values["limit"]) > 1 {
		return from, until, 0, false
	}
	from, fromErr := time.Parse(time.RFC3339, values.Get("from"))
	until, untilErr := time.Parse(time.RFC3339, values.Get("until"))
	limit = sharedMax
	if values.Has("limit") {
		limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || limit < 1 || limit > sharedMax || strconv.Itoa(limit) != values.Get("limit") {
			return from, until, 0, false
		}
	}
	values.Del("from")
	values.Del("until")
	values.Del("limit")
	ok = errors.Join(fromErr, untilErr) == nil && len(values) == 0 && from.Year() >= 2000 && until.Year() < 10000 &&
		until.After(from) && until.Sub(from) <= sharedSpan
	return from, until, limit, ok
}

// apiShared lists the music the key's owner could see being shared in a
// stretch of time, for Overlook's Sunday paper. It leaves out comments and
// anything about listening, and changes nothing.
func (a *App) apiShared(w http.ResponseWriter, r *http.Request) {
	from, until, limit, ok := sharedWindow(r.URL.RawQuery)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "Give from and until as times such as 2026-12-20T08:00:00Z, at most 8 days apart, and optionally a limit from 1 to 20.")
		return
	}
	if !approvedTerms(w, r) {
		return
	}
	songs, err := a.store.SharedBetween(r.Context(), state(r).User.ID, from, until, limit+1)
	if err != nil {
		slog.ErrorContext(r.Context(), "api shared", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "The list could not be read. Try again shortly.")
		return
	}
	page := SharedItems{Items: []SharedItem{}, More: len(songs) > limit}
	for _, s := range songs[:min(limit, len(songs))] {
		page.Items = append(page.Items, SharedItem{Kind: "song", ID: s.ID, Page: s.ID, From: s.Sender, Text: excerpt(s.Note, sharedText),
			About: excerpt(s.Title, 200), Artist: excerpt(s.Artist, 200), Group: s.Group, At: time.Unix(s.CreatedAt, 0).UTC()})
	}
	writeAPIJSON(w, http.StatusOK, page)
}
