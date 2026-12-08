// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/airencracken/songstead/internal/store"
)

func (a *App) queue(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(values["q"]) > 1 {
		a.fail(w, r, store.ErrInvalid)
		return
	}
	query, err := store.SearchQuery(values.Get("q"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	queue, err := a.store.Queue(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p := page{View: "queue", Title: "Listening queue", Query: query, LastQueuePosition: len(queue) - 1, ReturnTo: "/queue"}
	if query != "" {
		p.ReturnTo += "?" + url.Values{"q": {query}}.Encode()
		queue = filterQueue(queue, query)
	}
	p.Queue = queue
	a.render(w, r, http.StatusOK, p)
}

func filterQueue(queue []store.QueueItem, query string) []store.QueueItem {
	terms := strings.Fields(strings.ToLower(query))
	return slices.DeleteFunc(queue, func(item store.QueueItem) bool {
		text := strings.ToLower(item.Title + " " + item.Artist + " " + item.URL)
		return slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(text, term) })
	})
}

func (a *App) moveQueue(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	move, ok := map[string]store.QueueMove{"up": store.QueueUp, "down": store.QueueDown, "first": store.QueueFirst}[r.PostFormValue("direction")]
	if err != nil || mediaID < 1 || !ok || len(r.PostForm["direction"]) != 1 {
		a.fail(w, r, store.ErrInvalid)
		return
	}
	if err := a.store.MoveQueue(r.Context(), state(r).User.ID, mediaID, move); err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/queue#song-%d", mediaID), http.StatusSeeOther)
}

func (a *App) markQueueListened(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || mediaID < 1 {
		a.fail(w, r, store.ErrInvalid)
		return
	}
	query, err := store.SearchQuery(r.PostForm.Get("q"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.store.FinishQueueItem(r.Context(), state(r).User.ID, mediaID); err != nil {
		a.fail(w, r, err)
		return
	}
	back := url.URL{Path: "/queue", Fragment: "queue-tracks"}
	if query != "" {
		back.RawQuery = url.Values{"q": {query}}.Encode()
	}
	http.Redirect(w, r, back.String(), http.StatusSeeOther)
}

func (a *App) exportQueue(w http.ResponseWriter, r *http.Request) {
	queue, err := a.store.Queue(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="songstead-queue.txt"`)
	for _, item := range queue {
		if !strings.ContainsAny(item.URL, "\r\n") {
			fmt.Fprintln(w, item.URL)
		}
	}
}
