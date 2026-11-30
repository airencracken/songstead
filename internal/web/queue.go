// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/airencracken/songstead/internal/store"
)

func (a *App) queue(w http.ResponseWriter, r *http.Request) {
	queue, err := a.store.Queue(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, page{View: "queue", Title: "Listening queue", Queue: queue, LastQueuePosition: len(queue) - 1})
}

func (a *App) moveQueue(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	delta, ok := map[string]int{"up": -1, "down": 1}[r.PostFormValue("direction")]
	if err != nil || mediaID < 1 || !ok || len(r.PostForm["direction"]) != 1 {
		a.fail(w, r, store.ErrInvalid)
		return
	}
	if err := a.store.MoveQueue(r.Context(), state(r).User.ID, mediaID, delta); err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/queue#song-%d", mediaID), http.StatusSeeOther)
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
