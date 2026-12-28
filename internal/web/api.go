// SPDX-License-Identifier: AGPL-3.0-or-later
package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/airencracken/comfylib/apiscope"
	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/store"
)

// apiPrefix is the only place API keys are accepted. Session cookies never
// authenticate it, and keys never authenticate anything else.
const apiPrefix = "/api/"

const (
	apiDefaultLimit = 50
	apiMaxLimit     = 100
	apiMaxOffset    = 100000
)

// apiRoutes registers every API route on the scoped router. Each route names
// the scope it needs; a route without one cannot be registered.
func (a *App) apiRoutes() *apiscope.Router {
	api := &apiscope.Router{
		Set:    apikeys.Scopes,
		Prefix: "/api/v1/",
		Realm:  "songstead",
		Bearer: apikeys.Bearer,
		Refuse: func(w http.ResponseWriter, _ *http.Request, refusal apiscope.Refusal) {
			writeAPIError(w, refusal.Status, refusal.Message)
		},
	}
	api.HandleFunc("GET /api/v1/queue", apikeys.ScopeRead, a.apiQueue)
	api.HandleFunc("GET /api/v1/for-you", apikeys.ScopeRead, a.apiForYou)
	api.HandleFunc("GET /api/v1/search", apikeys.ScopeRead, a.apiSearch)
	api.HandleFunc("GET /api/v1/shared", apikeys.ScopeRead, a.apiShared)
	return api
}

// keyTerms holds the terms of the key a request presented.
type keyTerms struct{}

// authenticateKey returns the owner, grant and approved terms of a presented key. Anything
// wrong with the key, its owner or its stored scopes reports false, and the
// router then refuses the request.
func (a *App) authenticateKey(r *http.Request) (store.User, apiscope.Grant, int, bool) {
	presented, err := apikeys.Bearer.Token(r)
	if err != nil {
		return store.User{}, apiscope.Grant{}, 0, false
	}
	prefix, ok := apikeys.Split(presented)
	if !ok {
		return store.User{}, apiscope.Grant{}, 0, false
	}
	key, user, err := a.store.APIKeyByPrefix(r.Context(), prefix)
	if err != nil {
		if !errors.Is(err, store.ErrMissing) {
			slog.ErrorContext(r.Context(), "api key lookup", "error", err)
		}
		return store.User{}, apiscope.Grant{}, 0, false
	}
	if !apikeys.Verify(presented, key.Hash) {
		return store.User{}, apiscope.Grant{}, 0, false
	}
	grant, err := key.Grant()
	if err != nil {
		// A stored list naming a scope this release does not know fails closed.
		slog.ErrorContext(r.Context(), "unreadable api key scopes", "key", key.ID, "error", err)
		return store.User{}, apiscope.Grant{}, 0, false
	}
	return user, grant, key.Terms, true
}

// serveAPI authenticates a key, when one is presented and valid, and hands the
// request to the scoped router. No CSRF check applies: a bearer key is not
// sent by browsers on their own, and cookies are ignored here.
func (a *App) serveAPI(w http.ResponseWriter, r *http.Request, next http.Handler) {
	st := requestState{}
	ctx := r.Context()
	if user, grant, terms, ok := a.authenticateKey(r); ok {
		if tz, err := a.store.Timezone(ctx, user.ID); err == nil {
			user.Timezone = tz
		}
		st.User = &user
		ctx = context.WithValue(apiscope.WithGrant(ctx, grant), keyTerms{}, terms)
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
	}
	next.ServeHTTP(w, r.WithContext(contextWithState(ctx, st)))
}

type apiError struct {
	Error string `json:"error"`
}

func writeAPIJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeAPIJSON(w, status, apiError{Error: message})
}

// QueueEntry is one song in GET /api/v1/queue.
type QueueEntry struct {
	Position    int    `json:"position"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Service     string `json:"service"`
	ServiceName string `json:"service_name"`
	Link        string `json:"link"`
	Status      string `json:"status"`
}

// QueuePage is the body of GET /api/v1/queue.
type QueuePage struct {
	Items  []QueueEntry `json:"items"`
	Total  int          `json:"total"`
	Offset int          `json:"offset"`
	Limit  int          `json:"limit"`
	Next   *string      `json:"next"`
}

// apiPaging reads limit and offset. Anything else in the query is refused,
// so a typo is reported rather than silently ignored.
func apiPaging(raw string) (limit, offset int, problem string) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return 0, 0, "The query string could not be read."
	}
	limit = apiDefaultLimit
	for name, list := range values {
		if len(list) != 1 {
			return 0, 0, "Send " + name + " once."
		}
		n, err := strconv.Atoi(list[0])
		if err != nil || strconv.Itoa(n) != list[0] {
			n = -1
		}
		switch name {
		case "limit":
			if n < 1 || n > apiMaxLimit {
				return 0, 0, "limit must be a whole number from 1 to 100."
			}
			limit = n
		case "offset":
			if n < 0 || n > apiMaxOffset {
				return 0, 0, "offset must be a whole number from 0 to 100000."
			}
			offset = n
		default:
			return 0, 0, "Unknown parameter " + strconv.Quote(name) + ". Use limit and offset."
		}
	}
	return limit, offset, ""
}

// apiQueue lists the key owner's listening queue in queue order, a page at a
// time. It reads the same private queue the owner sees on /queue.
func (a *App) apiQueue(w http.ResponseWriter, r *http.Request) {
	limit, offset, problem := apiPaging(r.URL.RawQuery)
	if problem != "" {
		writeAPIError(w, http.StatusBadRequest, problem)
		return
	}
	queue, err := a.store.Queue(r.Context(), state(r).User.ID)
	if err != nil {
		slog.ErrorContext(r.Context(), "api queue", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "The queue could not be read. Try again shortly.")
		return
	}
	page := QueuePage{Items: []QueueEntry{}, Total: len(queue), Offset: offset, Limit: limit}
	end := min(len(queue), offset+limit)
	for i := offset; i < end; i++ {
		item := queue[i]
		service, name := store.Service(item.URL)
		page.Items = append(page.Items, QueueEntry{
			Position: i + 1, Title: item.Title, Artist: item.Artist,
			Service: service, ServiceName: name, Link: item.URL, Status: item.Status,
		})
	}
	if end < len(queue) {
		next := "/api/v1/queue?" + url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(end)}}.Encode()
		page.Next = &next
	}
	writeAPIJSON(w, http.StatusOK, page)
}

func isAPIPath(path string) bool {
	return path == strings.TrimSuffix(apiPrefix, "/") || strings.HasPrefix(path, apiPrefix)
}
