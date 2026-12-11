// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/airencracken/comfylib/clientip"
	"github.com/airencracken/comfylib/displaytime"
	"github.com/airencracken/comfylib/join"
	"github.com/airencracken/songstead/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// Requests to join live at /join: in the requests mode, /join without an
// invitation is comfylib's request form, and /join/waiting, /join/withdraw
// and /join/leave are the waiting page a pending account sees instead of
// the app. An invitation link (/join?invite=...) keeps making an account at
// once, in every mode but closed.
const (
	joinPrefix = "/join"
	// joinTaken follows the wording /join already uses for a taken name.
	joinTaken        = "That username is taken."
	joinUsernameHint = "3 to 24 letters, numbers, underscores or dashes."
	joinGone         = "That request is no longer waiting."
)

// sentence is an error whose text the request form shows as it is.
type sentence string

func (s sentence) Error() string { return string(s) }

// errUsernameRule is Songstead's username rule, worded as on /join.
const errUsernameRule = sentence("Choose a username of 3 to 24 letters, numbers, underscores or dashes.")

// joinViaLabels names how a request came in on the owners' queue.
var joinViaLabels = map[string]string{"form": "Request form"}

func (a *App) setupJoin(ctx context.Context) error {
	secret, err := a.store.JoinTicketKey(ctx)
	if err != nil {
		return err
	}
	requests, err := join.New(join.Config{
		Store: a.store.Joins(),
		Mode: func(ctx context.Context) (join.Mode, error) {
			settings, err := a.store.Settings(ctx, store.DefaultSettings(a.config.BaseURL, a.config.WitmootURL))
			return settings.SignupMode(), err
		},
		Hash: func(secret string) (string, error) {
			hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
			return string(hash), err
		},
		Username: func(name string) error {
			if store.ValidateUsername(name) != nil {
				return errUsernameRule
			}
			return nil
		},
		Secret: secret,
		Limits: func(ctx context.Context) (join.Limits, error) {
			settings, err := a.store.Settings(ctx, store.DefaultSettings(a.config.BaseURL, a.config.WitmootURL))
			return settings.JoinLimits(), err
		},
		Taken: joinTaken,
		Now:   func() time.Time { return a.now() },
	})
	if err != nil {
		return err
	}
	// The waiting ticket follows Songstead's own cookie rule, decided per
	// request (SONGSTEAD_SECURE_COOKIES, or HTTPS forwarded by a trusted
	// proxy): one set of pages sets Secure __Host- cookies, the other plain
	// ones, and joinPagesFor picks between them.
	pages := func(secure bool) (*join.Pages, error) {
		return requests.Pages(join.PagesConfig{
			Prefix: joinPrefix, SignIn: "/login", Cookie: "songstead", Secure: secure,
			RateKey: func(r *http.Request) string {
				return clientip.NetworkKey((clientip.Resolver{Trusted: a.config.TrustedProxies}).Client(r))
			},
			UsernameHint: joinUsernameHint,
			Layout:       a.joinLayout,
		})
	}
	secure, err := pages(true)
	if err != nil {
		return err
	}
	plain, err := pages(false)
	if err != nil {
		return err
	}
	a.joinRequests, a.joinSecure, a.joinPlain = requests, secure, plain
	return nil
}

// joinPagesFor returns the request pages whose cookies match how this
// request reached Songstead, by the same rule as Songstead's own cookies.
func (a *App) joinPagesFor(r *http.Request) *join.Pages {
	if a.secure(r) {
		return a.joinSecure
	}
	return a.joinPlain
}

// joinLayout shows comfylib's request form and waiting page inside
// Songstead's own page. Their forms carry comfylib's own CSRF token and
// submit without htmx, so error pages always show.
func (a *App) joinLayout(w http.ResponseWriter, r *http.Request, status int, title string, content template.HTML) {
	a.render(w, r, status, page{View: "join-request", Title: title, JoinContent: content})
}

// isJoinPages reports whether comfylib's pages answer the request: the
// waiting page and its forms always, and /join itself in the requests mode
// when no invitation is presented. For a POST the form must already be
// parsed. comfylib checks its own CSRF token on every form it serves.
func isJoinPages(r *http.Request, mode join.Mode) bool {
	if strings.HasPrefix(r.URL.Path, joinPrefix+"/") {
		return true
	}
	if r.URL.Path != joinPrefix || !mode.AcceptsRequests() {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return !r.URL.Query().Has("invite")
	case http.MethodPost:
		return r.PostForm.Get("invite") == ""
	}
	return false
}

// redirectSignedOut sends somebody without a member session to the waiting
// page when they carry a live waiting ticket, and to sign-in otherwise.
func (a *App) redirectSignedOut(w http.ResponseWriter, r *http.Request) {
	if a.joinPagesFor(r).RedirectPending(w, r) {
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// joinBadge is the count of waiting requests shown beside the owners' Admin
// link. It never fails a page: an error shows no badge and is logged.
func (a *App) joinBadge(r *http.Request) template.HTML {
	u := state(r).User
	if u == nil || u.Role != "owner" {
		return ""
	}
	n, err := a.joinRequests.Count(r.Context())
	if err != nil {
		slog.WarnContext(r.Context(), "count requests to join", "error", err)
		return ""
	}
	return join.Badge(n)
}

// ExpireJoinRequests deletes requests nobody answered within 30 days.
func (a *App) ExpireJoinRequests(ctx context.Context) (int, error) {
	return a.joinRequests.Expire(ctx)
}

// joinQueue renders the owners' queue for the accounts page.
func (a *App) joinQueue(r *http.Request, notice string) (template.HTML, error) {
	ctx := r.Context()
	if _, err := a.joinRequests.Expire(ctx); err != nil {
		return "", err
	}
	list, err := a.joinRequests.List(ctx)
	if err != nil {
		return "", err
	}
	if len(list) == 0 && state(r).Settings.SignupMode() != join.ModeRequests {
		// Nothing waits and nobody can ask: no queue to show.
		return "", nil
	}
	paused, err := a.joinRequests.Paused(ctx)
	if err != nil {
		return "", err
	}
	return join.Queue{Requests: list, Action: "/admin/requests", CSRFField: "csrf", CSRF: state(r).CSRF, Labels: joinViaLabels,
		Now: a.now(), Times: displaytime.New(preferredTimezone(r)), Notice: notice, Paused: paused}.HTML(), nil
}

// decideJoin applies an owner's Approve or Decline from the queue. The
// owner check and the app's CSRF check have already passed.
func (a *App) decideJoin(w http.ResponseWriter, r *http.Request) {
	d, err := join.ParseDecision(r.PostForm)
	var request join.Request
	if err == nil {
		request, err = a.joinRequests.Lookup(r.Context(), d.Key.ID)
	}
	if err == nil {
		err = a.joinRequests.Decide(r.Context(), d, state(r).User.ID)
	}
	switch {
	case errors.Is(err, join.ErrNotFound), errors.Is(err, join.ErrDecision):
		a.showAccountsWith(w, r, http.StatusUnprocessableEntity, "", joinGone)
	case err != nil:
		a.fail(w, r, err)
	default:
		a.showAccountsWith(w, r, http.StatusOK, decisionNotice(d.Action, request.Username), "")
	}
}

func decisionNotice(action join.Action, username string) string {
	if action == join.Approve {
		return "Approved " + username + ". They can sign in now."
	}
	return "Declined " + username + ". The request was deleted."
}

// saveJoinLimits stores the owner's limits for requests to join.
func (a *App) saveJoinLimits(w http.ResponseWriter, r *http.Request) {
	limits, err := join.ParseLimitsForm(r.PostForm)
	if err == nil {
		err = a.store.SaveJoinLimits(r.Context(), state(r).User.ID, limits)
	}
	if errors.Is(err, join.ErrLimits) || errors.Is(err, store.ErrInvalid) {
		a.render(w, r, http.StatusUnprocessableEntity, page{View: "settings", Title: "Instance settings", JoinLimitsError: join.ErrLimits.Error()})
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/settings?limits=1#join-limits", http.StatusSeeOther)
}

// joinLimitsForm renders the owner's limits form on the settings page,
// with the stored limits.
func (a *App) joinLimitsForm(r *http.Request, settings store.Settings, problem string) template.HTML {
	notice := ""
	if r.Method == http.MethodGet && r.URL.Query().Get("limits") == "1" {
		notice = "Limits saved. They apply to the next request."
	}
	return join.LimitsForm{Action: "/admin/requests/limits", CSRFField: "csrf", CSRF: state(r).CSRF,
		Limits: settings.JoinLimits(), Error: problem, Notice: notice}.HTML()
}
