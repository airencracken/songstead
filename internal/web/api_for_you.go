// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/airencracken/comfylib/plaintext"
	"github.com/airencracken/songstead/internal/apikeys"
)

const (
	forYouDefault = 10
	forYouMax     = 20
	forYouText    = 280
)

// ForYouItem is one thing in GET /api/v1/for-you. It has the same shape in
// every Comfyware app that serves this route, and carries IDs, not addresses:
// the caller knows where Songstead is.
type ForYouItem struct {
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

// ForYouPage is the body of GET /api/v1/for-you.
type ForYouPage struct {
	Items []ForYouItem `json:"items"`
	More  bool         `json:"more"`
}

// excerpt is text as one line of at most limit characters, ending in an
// ellipsis when anything was left out.
func excerpt(text string, limit int) string {
	line := plaintext.Line(text, len(text))
	if utf8.RuneCountInString(line) <= limit {
		return line
	}
	return plaintext.Line(line, limit-1) + "…"
}

func forYouLimit(raw string) (int, bool) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return 0, false
	}
	if len(values) == 0 {
		return forYouDefault, true
	}
	if len(values) != 1 || len(values["limit"]) != 1 {
		return 0, false
	}
	limit, err := strconv.Atoi(values.Get("limit"))
	return limit, err == nil && limit >= 1 && limit <= forYouMax && strconv.Itoa(limit) == values.Get("limit")
}

// approvedTerms refuses a key whose owner approved only the listening queue.
func approvedTerms(w http.ResponseWriter, r *http.Request) bool {
	if terms, _ := r.Context().Value(keyTerms{}).(int); terms >= apikeys.Terms {
		return true
	}
	writeAPIJSON(w, http.StatusForbidden, map[string]string{
		"error":   "approval_needed",
		"message": "This key was made when keys could read only the listening queue. Connect again, or create a new key, to allow this.",
	})
	return false
}

// apiForYou lists what other members sent or wrote to the key's owner, for
// Overlook's Today page. Reading it changes nothing.
func (a *App) apiForYou(w http.ResponseWriter, r *http.Request) {
	limit, ok := forYouLimit(r.URL.RawQuery)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "limit must be a whole number from 1 to 20, sent once with nothing else.")
		return
	}
	if !approvedTerms(w, r) {
		return
	}
	list, more, err := a.store.ForYou(r.Context(), state(r).User.ID, limit, time.Now())
	if err != nil {
		slog.ErrorContext(r.Context(), "api for you", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "The list could not be read. Try again shortly.")
		return
	}
	page := ForYouPage{Items: []ForYouItem{}, More: more}
	for _, item := range list {
		page.Items = append(page.Items, ForYouItem{Kind: item.Kind, ID: item.ID, Page: item.RecommendationID, From: item.From,
			Text: excerpt(item.Text, forYouText), About: songName(item.Title, item.Artist), Group: item.Group, At: time.Unix(item.CreatedAt, 0).UTC()})
	}
	writeAPIJSON(w, http.StatusOK, page)
}
