// SPDX-License-Identifier: AGPL-3.0-or-later
package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// createAPIKey mints a key holding only the scopes the member ticked. A key
// with no scopes is refused: nothing is allowed by default. A key acts as its
// owner, so like a password change it needs the current password, and wrong
// guesses count against the sign-in limit. The secret is shown once, on this
// response, and never stored.
func (a *App) createAPIKey(w http.ResponseWriter, r *http.Request) {
	label := strings.TrimSpace(r.PostForm.Get("label"))
	var names []string
	for name, values := range r.PostForm {
		scope, ok := strings.CutPrefix(name, "scope_")
		if !ok {
			continue
		}
		if _, declared := apikeys.Scopes.Lookup(scope); !declared || values[0] != "1" {
			a.showAccount(w, r, http.StatusUnprocessableEntity, page{Error: "Choose permissions from the list.", APIKeyDraft: label})
			return
		}
		names = append(names, scope)
	}
	problem := ""
	switch {
	case label == "":
		problem = "Name the key so you can recognise it later."
	case len(names) == 0:
		problem = "Choose what the key may do. A key can do nothing until you choose."
	}
	grant, err := apikeys.Scopes.Grant(names...)
	if problem == "" && err != nil {
		problem = "Choose permissions from the list."
	}
	if problem != "" {
		a.showAccount(w, r, http.StatusUnprocessableEntity, page{Error: problem, APIKeyDraft: label})
		return
	}
	if a.limited(w, r) {
		return
	}
	u, hash, err := a.store.Credentials(r.Context(), state(r).User.Username)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if u.ID != state(r).User.ID || bcrypt.CompareHashAndPassword([]byte(hash), []byte(r.PostForm.Get("current_password"))) != nil {
		a.showAccount(w, r, http.StatusUnprocessableEntity, page{Error: "Your current password didn't match. Enter it to create a key.", APIKeyDraft: label})
		return
	}
	key := apikeys.Generate()
	_, err = a.store.CreateAPIKey(r.Context(), state(r).User.ID, label, key.Prefix, key.Hash, grant)
	switch {
	case errors.Is(err, store.ErrTooManyKeys):
		a.showAccount(w, r, http.StatusUnprocessableEntity, page{Error: "You already have " + strconv.Itoa(apikeys.MaxPerMember) + " keys. Revoke one you no longer use first.", APIKeyDraft: label})
		return
	case errors.Is(err, store.ErrInvalid):
		a.showAccount(w, r, http.StatusUnprocessableEntity, page{Error: "Use a key name of up to 64 characters on one line.", APIKeyDraft: label})
		return
	case err != nil:
		a.fail(w, r, err)
		return
	}
	a.showAccount(w, r, http.StatusOK, page{APIKeySecret: key.Full, Notice: "Key created. Copy it now: Songstead shows it only once."})
}

func (a *App) revokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		a.problem(w, r, http.StatusNotFound, "")
		return
	}
	if err := a.store.RevokeAPIKey(r.Context(), state(r).User.ID, id); err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/account?saved=api-key#api-keys", http.StatusSeeOther)
}
