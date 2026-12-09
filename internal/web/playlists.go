// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/airencracken/songstead/internal/store"
)

func (a *App) playlists(w http.ResponseWriter, r *http.Request) {
	all, err := a.store.Playlists(r.Context(), state(r).User.ID, false)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, page{View: "playlists", Title: "Playlists", Playlists: all})
}

func (a *App) newPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := a.store.NewPlaylist(r.Context(), state(r).User.ID, r.PostForm.Get("title"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, playlistURL(id), http.StatusSeeOther)
}

func playlistURL(id int64) string {
	return fmt.Sprintf("/playlists/%d", id)
}

func (a *App) viewPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	viewer := state(r).User.ID
	list, err := a.store.Playlist(r.Context(), viewer, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p := page{View: "playlist", Title: list.Title, Playlist: list, PlaylistLast: len(list.Items) - 1}
	if viewer == list.OwnerID {
		p.Users, err = a.store.Users(r.Context(), viewer)
		if err == nil {
			p.Groups, err = a.store.Groups(r.Context(), viewer)
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	a.render(w, r, http.StatusOK, p)
}

func playlistAudience(value string) (recipient, group int64, err error) {
	if value == "personal" {
		return 0, 0, nil
	}
	kind, raw, _ := strings.Cut(value, ":")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 {
		return 0, 0, store.ErrInvalid
	}
	switch kind {
	case "person":
		return id, 0, nil
	case "group":
		return 0, id, nil
	default:
		return 0, 0, store.ErrInvalid
	}
}

func (a *App) savePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err == nil {
		person, group, parseErr := playlistAudience(r.PostForm.Get("audience"))
		err = parseErr
		if err == nil {
			err = a.store.SavePlaylist(r.Context(), state(r).User.ID, id, r.PostForm.Get("title"), person, group)
		}
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, playlistURL(id), http.StatusSeeOther)
}

func (a *App) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err == nil {
		err = a.store.DeletePlaylist(r.Context(), state(r).User.ID, id)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/playlists", http.StatusSeeOther)
}

func (a *App) addPlaylistItem(w http.ResponseWriter, r *http.Request) {
	rec, err := recommendationID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id, err := strconv.ParseInt(r.PostForm.Get("playlist"), 10, 64)
	if err != nil || id < 1 {
		a.fail(w, r, store.ErrInvalid)
		return
	}
	if err := a.store.AddPlaylistItem(r.Context(), state(r).User.ID, id, rec); err != nil {
		a.fail(w, r, err)
		return
	}
	redirectDetail(w, r, rec, "playlist", "playlist-picker")
}

func (a *App) movePlaylistItem(w http.ResponseWriter, r *http.Request) {
	id, rec, err := playlistItemID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	target, err := parseOptionalID(r.PostForm.Get("target"))
	if err != nil {
		a.fail(w, r, store.ErrInvalid)
		return
	}
	if err := a.store.MovePlaylistItem(r.Context(), state(r).User.ID, id, rec, target, r.PostForm.Get("direction")); err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("%s#track-%d", playlistURL(id), rec), http.StatusSeeOther)
}

func playlistItemID(r *http.Request) (int64, int64, error) {
	id, err := recommendationID(r)
	if err != nil {
		return 0, 0, err
	}
	rec, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil || rec < 1 {
		return 0, 0, store.ErrMissing
	}
	return id, rec, nil
}

func (a *App) removePlaylistItem(w http.ResponseWriter, r *http.Request) {
	id, rec, err := playlistItemID(r)
	if err == nil {
		err = a.store.RemovePlaylistItem(r.Context(), state(r).User.ID, id, rec)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, playlistURL(id)+"#playlist-tracks", http.StatusSeeOther)
}

func (a *App) queuePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err == nil {
		err = a.store.QueuePlaylist(r.Context(), state(r).User.ID, id)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/queue", http.StatusSeeOther)
}

func (a *App) newAlternateLink(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err == nil {
		err = a.store.AddAlternateLink(r.Context(), state(r).User.ID, id, r.PostForm.Get("url"))
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirectDetail(w, r, id, "alternate", "alternate-links")
}

func (a *App) deleteAlternateLink(w http.ResponseWriter, r *http.Request) {
	id, link, err := playlistItemID(r)
	if err == nil {
		err = a.store.RemoveAlternateLink(r.Context(), state(r).User.ID, id, link)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirectDetail(w, r, id, "alternate", "alternate-links")
}
