// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/airencracken/comfylib/connect"
	"github.com/airencracken/comfylib/token"
	"github.com/airencracken/comfylib/ui"
	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
)

// signInHome is where a sign-in ends when nothing else was asked for.
const signInHome = "/shelf"

// newConnect lets Overlook ask a member for a read-only key. An approval
// follows the same rules as the API keys form, and makes the same kind of key.
func (a *App) newConnect() (*connect.Provider, error) {
	return connect.NewProvider(connect.Config{
		App: "songstead", Scopes: apikeys.Scopes.Scopes(),
		Member: func(r *http.Request) (connect.Member, bool) {
			u := state(r).User
			if u == nil {
				return connect.Member{}, false
			}
			return connect.Member{ID: u.ID, Name: u.Username}, true
		},
		CSRF:      func(r *http.Request) (string, string) { return "csrf", state(r).CSRF },
		CheckCSRF: func(r *http.Request) bool { return token.Equal(r.PostForm.Get("csrf"), state(r).CSRF) },
		Prompt:    a.connectPrompt,
		Confirm:   a.confirmConnect,
		Mint:      a.mintConnectKey,
		End: func(ctx context.Context, key string) error {
			prefix, ok := apikeys.Split(key)
			if !ok {
				return nil
			}
			return a.store.EndAPIKey(ctx, prefix, token.Hash(key))
		},
		SignIn: "/login", Cookie: "songstead", Secure: a.secure,
		Page: connect.Page{
			Stylesheets: []string{"/static/app.css", "/static/comfyware/components.css", "/static/comfyware/palettes.css"},
			Palette: func(r *http.Request) ui.Palette {
				return ui.SiteDefault(state(r).Settings.Palette, DefaultPalette)
			},
		},
		Log: slog.Default(),
	})
}

// serveConnect hands a request to the provider. A sign-in form sent by htmx
// follows its redirect here in the background, so htmx is told to load the
// approval page as a page of its own, under its own Content-Security-Policy.
func (a *App) serveConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == connect.Path && r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", r.URL.RequestURI())
		return
	}
	a.connect.ServeHTTP(w, r)
}

func (a *App) connectPrompt(r *http.Request, m connect.Member) (connect.Prompt, error) {
	keys, err := a.store.APIKeys(r.Context(), m.ID)
	if err != nil {
		return connect.Prompt{}, err
	}
	prompt := connect.Prompt{Password: true}
	if len(keys) >= apikeys.MaxPerMember {
		prompt.Blocked = problemTooManyKeys
		prompt.LinkURL, prompt.LinkLabel = "/account#api-keys", "See your API keys"
	}
	return prompt, nil
}

func (a *App) confirmConnect(r *http.Request, _ connect.Member, password string) error {
	if !a.allowAttempt(r) {
		return connect.Problem(problemAttempts)
	}
	ok, err := a.currentPassword(r, password)
	if err == nil && !ok {
		return connect.Problem("Your current password didn't match.")
	}
	return err
}

func (a *App) mintConnectKey(ctx context.Context, member int64, label string) (string, string, error) {
	const gone = connect.Problem("This account can no longer sign in to Songstead.")
	profile, err := a.store.MemberProfile(ctx, member)
	if errors.Is(err, store.ErrMissing) {
		return "", "", gone
	}
	if err != nil {
		return "", "", err
	}
	key := apikeys.Generate()
	_, err = a.store.CreateAPIKey(ctx, member, label, key.Prefix, key.Hash, apikeys.Scopes.MustGrant(apikeys.ScopeRead))
	switch {
	case errors.Is(err, store.ErrMissing):
		return "", "", gone
	case errors.Is(err, store.ErrTooManyKeys):
		return "", "", connect.Problem(problemTooManyKeys)
	case err != nil:
		return "", "", err
	}
	return profile.Username, key.Full, nil
}

// afterSignIn is where a finished sign-in goes: the API keys when the form
// asked for them, back to an approval page the member was on the way to, or
// the shelf.
func (a *App) afterSignIn(r *http.Request) string {
	if loginNext(r) == "api-keys" {
		return "/account#api-keys"
	}
	return a.connect.AfterSignIn(r, signInHome)
}

// afterSecondFactor sends a sign-in finished by comfylib's second step where
// afterSignIn says; comfylib itself knows only signInHome.
func (a *App) afterSecondFactor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&homeWriter{ResponseWriter: w, target: a.afterSignIn(r)}, r)
	})
}

type homeWriter struct {
	http.ResponseWriter
	target string
}

func (w *homeWriter) WriteHeader(status int) {
	if status == http.StatusSeeOther && w.Header().Get("Location") == signInHome {
		w.Header().Set("Location", w.target)
	}
	w.ResponseWriter.WriteHeader(status)
}
