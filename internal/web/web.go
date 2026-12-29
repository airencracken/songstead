// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/airencracken/comfylib/admin"
	"github.com/airencracken/comfylib/analytics"
	"github.com/airencracken/comfylib/apiscope"
	"github.com/airencracken/comfylib/autobackup"
	"github.com/airencracken/comfylib/brandimage"
	"github.com/airencracken/comfylib/connect"
	"github.com/airencracken/comfylib/displaytime"
	"github.com/airencracken/comfylib/join"
	"github.com/airencracken/comfylib/navigation"
	"github.com/airencracken/comfylib/password"
	"github.com/airencracken/comfylib/problem"
	"github.com/airencracken/comfylib/ratelimit"
	"github.com/airencracken/comfylib/suite"
	"github.com/airencracken/comfylib/twofactor"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/comfylib/clientip"
	"github.com/airencracken/comfylib/memberprofile"
	"github.com/airencracken/comfylib/reference"
	"github.com/airencracken/comfylib/token"
	"github.com/airencracken/comfylib/ui"
	"github.com/airencracken/songstead/internal/annotations"
	"github.com/airencracken/songstead/internal/apikeys"
	"github.com/airencracken/songstead/internal/media"
	"github.com/airencracken/songstead/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

type Config struct {
	Backups *autobackup.Runner

	WitmootURL, BaseURL, Version string
	SecureCookies                bool
	TrustedProxies               []netip.Prefix
	// PlainHTTP is SONGSTEAD_HOME_HTTP: whether Overlook may connect without
	// HTTPS on the home network.
	PlainHTTP connect.PlainHTTP
}

// DefaultPalette is the site palette until an owner picks another.
const DefaultPalette = ui.Sage

type App struct {
	factor       *twofactor.HTTP
	store        *store.Store
	config       Config
	templates    *displaytime.Templates
	handler      http.Handler
	previewFetch func(context.Context, string) (media.Metadata, error)
	logins       *ratelimit.Window
	previews     *ratelimit.Window
	now          func() time.Time
	api          *apiscope.Router
	monitor      *analytics.Monitor
	problems     problem.Writer
	joinRequests *join.Requests
	joinSecure   *join.Pages
	joinPlain    *join.Pages
	connect      *connect.Provider
}
type requestState struct {
	User          *store.User
	CSRF, Session string
	Settings      store.Settings
}
type stateKey struct{}
type recommendationCard struct {
	store.Recommendation
	ShowMusic bool
}
type bundle struct {
	Heading string
	Items   []recommendationCard
}
type page struct {
	// JoinBadge sits beside an owner's Admin link; JoinQueue, JoinRecords
	// and JoinLimits are the owners' pieces of requests to join, and
	// JoinContent is comfylib's request form or waiting page.
	JoinBadge, JoinQueue, JoinLimits, JoinContent template.HTML
	JoinRecords                                   map[int64]template.HTML
	JoinLimitsError                               string

	APIKeys      []store.APIKey
	APIScopes    []apiscope.Scope
	APIKeySecret string
	APIKeyDraft  string
	KeysKept     int
	KeysRevoked  int
	LoginNext    string

	LookBack       store.LookBack
	Month          lookBackMonth
	LookBackPrompt *lookBackMonth

	Playlist       store.Playlist
	Playlists      []store.Playlist
	PlaylistLast   int
	AlternateLinks []store.AlternateLink

	Queue                         []store.QueueItem
	LastQueuePosition             int
	FactorEnabled                 bool
	FactorContent                 template.HTML
	TimezoneControl               displaytime.Preference
	TimezoneInput                 *string
	TimezoneError, TimezoneNotice string
	Overview                      admin.View
	Backups                       autobackup.Status
	HomeBackup                    autobackup.Status // set on the shelf for owners only

	Query, SearchKind string

	Biography                                                                           memberprofile.Profile
	BiographyDraft                                                                      *memberprofile.Profile
	ProfileMember                                                                       store.MemberProfile
	AvailableGenres, AvailableTags                                                      []string
	Profile                                                                             store.Profile
	SocialImage                                                                         string
	Layout, Genre, Tags, Tag, Discovery, FeedbackNotice, AnnotationNotice, LabelsNotice string
	DiscoveryPreferences                                                                store.DiscoveryPreferences
	DiscoveryDraft                                                                      *store.DiscoveryPreferences
	Settings                                                                            store.Settings
	SettingsDraft                                                                       *store.Settings
	Invitations                                                                         []store.Invitation
	InvitationNow                                                                       int64
	InvitationLabel, InvitationUses, InvitationDays                                     string
	SecretURL, Notice, Secret, Version                                                  string
	Audience                                                                            string
	Recent                                                                              bool
	Liked                                                                               bool
	ReturnTo, ReturnLabel                                                               string
	LikeNotice                                                                          string
	CommentDraft                                                                        string
	Bundles                                                                             []bundle
	Perspective, Kind, MusicTitle, Artist, AnnotationMode, Handoff, Members             string
	Person, GroupID                                                                     int64
	Groups                                                                              []store.Group
	Recordings                                                                          []store.Recording
	Discussions                                                                         []string
	Reveal                                                                              bool
	View, Title, Error, Problem, CSRF, URL, Note, Username, Status                      string
	User                                                                                *store.User
	Users                                                                               []store.User
	Items                                                                               []store.Recommendation
	Item                                                                                store.Recommendation
	Comments                                                                            []store.Comment
	RecentComments                                                                      []store.RecentComment
	CommentsBefore, CommentsNext                                                        int64
	Recipient                                                                           int64
	Offset, Previous, Next                                                              int
	HasPrevious, HasNext                                                                bool
	History                                                                             bool
}

func New(s *store.Store, cfg Config) (*App, error) {
	suiteFuncs, suiteErr := suite.TemplateFuncs("SONGSTEAD_")
	if suiteErr != nil {
		return nil, suiteErr
	}
	for _, base := range []string{cfg.WitmootURL, cfg.BaseURL} {
		if base != "" {
			if _, err := reference.Handoff(base, reference.Draft{Source: "https://source.invalid"}); err != nil {
				return nil, err
			}
		}
	}
	tmpl, err := template.New("pages").Funcs(suiteFuncs).Funcs(template.FuncMap{"timezonePreference": displaytime.RenderPreference,
		"imageLimit": func() string { return ui.Size(brandimage.MaxBytes) },
		"paletteAttrs": func(setting string) template.HTMLAttr {
			return ui.PaletteAttrs(ui.SiteDefault(setting, DefaultPalette))
		},
		"themePicker": func() template.HTML { return ui.ThemePicker(true) },
		"palettes":    ui.Palettes, "adminSummary": admin.Render, "backupNotice": admin.BackupNotice, "backupDetails": admin.BackupDetails, "linkNumber": func(i int) int { return i + 1 },
		"supportsMetadata":   media.SupportsMetadata,
		"invitationStatus":   invitationStatus,
		"browseURL":          browseURL,
		"recommendationLink": recommendationLink,
		"listAnchor":         navigation.Anchor,
		"lookBackURL":        lookBackURL,
		"apiScopeLabels": func(raw string) string {
			grant, err := apikeys.Scopes.Parse(raw)
			if err != nil {
				return "unreadable permissions"
			}
			return grant.Labels()
		},
		"lookBackPage": func(m lookBackMonth, offset int) template.URL { return lookBackURL(m.Value, m.Audience, offset) },
		"lookBackRow": func(item store.Recommendation, back string, anchor bool) lookBackRow {
			return lookBackRow{Recommendation: item, Back: back, Anchor: anchor}
		},
		"joinLabels": func(values []string) string { return strings.Join(values, ", ") },
		"labelLink": func(kind, value string) string {
			return "/recent?" + url.Values{kind: {value}, "discovery": {"all"}}.Encode()
		},
		"timestamp": annotations.Format,
		"timelineX": func(seconds, duration int) int {
			if duration <= 0 {
				return 20
			}
			return 20 + seconds*960/duration
		},
	}).Funcs(displaytime.New("UTC").Funcs()).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	bound, err := displaytime.NewTemplates(tmpl, nil)
	if err != nil {
		return nil, err
	}
	a := &App{store: s, config: cfg, templates: bound, logins: ratelimit.NewWindow(ratelimit.WindowConfig{Attempts: 20, Interval: 15 * time.Minute, Capacity: 10000}), previews: ratelimit.NewWindow(ratelimit.WindowConfig{Attempts: 6, Interval: time.Minute, Capacity: 10000})}
	a.problems = problem.Writer{Layout: a.problemLayout}
	a.now = time.Now
	if err := a.setupJoin(context.Background()); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", ui.Static(static)))
	mux.Handle("GET /static/comfyware/", http.StripPrefix("/static/comfyware/", ui.Static(ui.Assets())))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Healthy(r.Context()); err != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	client := media.Client()
	a.previewFetch = func(ctx context.Context, raw string) (media.Metadata, error) { return media.Fetch(ctx, client, raw) }
	a.adminRoutes(mux)
	mux.HandleFunc("GET /login", a.loginForm)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.signedIn(a.logout))
	mux.HandleFunc("GET /{$}", a.signedIn(a.shelf))
	mux.HandleFunc("GET /inbox", a.signedIn(a.shelf))
	mux.HandleFunc("GET /shelf", a.signedIn(a.shelf))
	mux.HandleFunc("GET /queue", a.signedIn(a.queue))
	mux.HandleFunc("GET /playlists", a.signedIn(a.playlists))
	mux.HandleFunc("POST /playlists", a.signedIn(a.newPlaylist))
	mux.HandleFunc("GET /playlists/{id}", a.signedIn(a.viewPlaylist))
	mux.HandleFunc("POST /playlists/{id}/settings", a.signedIn(a.savePlaylist))
	mux.HandleFunc("POST /playlists/{id}/delete", a.signedIn(a.deletePlaylist))
	mux.HandleFunc("POST /playlists/{id}/queue", a.signedIn(a.queuePlaylist))
	mux.HandleFunc("POST /playlists/{id}/items/{item}/move", a.signedIn(a.movePlaylistItem))
	mux.HandleFunc("POST /playlists/{id}/items/{item}/remove", a.signedIn(a.removePlaylistItem))
	mux.HandleFunc("POST /recommendations/{id}/playlists", a.signedIn(a.addPlaylistItem))
	mux.HandleFunc("POST /recommendations/{id}/alternate-links", a.signedIn(a.newAlternateLink))
	mux.HandleFunc("POST /recommendations/{id}/alternate-links/{item}/remove", a.signedIn(a.deleteAlternateLink))
	mux.HandleFunc("GET /queue/links.txt", a.signedIn(a.exportQueue))
	mux.HandleFunc("GET /queue/add", a.signedIn(a.addToQueue))
	mux.HandleFunc("POST /queue/{id}", a.signedIn(a.moveQueue))
	mux.HandleFunc("POST /queue/{id}/listened", a.signedIn(a.markQueueListened))
	mux.HandleFunc("GET /search", a.signedIn(a.search))
	mux.HandleFunc("GET /recent", a.signedIn(a.recent))
	mux.HandleFunc("GET /recent/comments", a.signedIn(a.recentComments))
	mux.HandleFunc("GET /look-back", a.signedIn(a.lookBack))
	mux.HandleFunc("GET /history", a.signedIn(a.history))
	mux.HandleFunc("GET /recommendations/new", a.signedIn(a.newRecommendation))
	mux.HandleFunc("POST /recommendations/new", a.signedIn(a.recommend))
	mux.HandleFunc("POST /recommendations/preview", a.signedIn(a.musicPreview))
	mux.HandleFunc("GET /recommendations/{id}/preview", a.signedIn(a.savedPreview))
	mux.HandleFunc("POST /recommendations/{id}/preview", a.signedIn(a.retryPreview))
	mux.HandleFunc("GET /users/{id}/picture", a.signedIn(a.profilePicture))
	mux.HandleFunc("GET /members/{id}", a.signedIn(a.memberProfile))
	mux.HandleFunc("POST /account/timezone", a.signedIn(a.saveTimezone))
	mux.HandleFunc("POST /account/profile", a.signedIn(a.saveMemberProfile))
	mux.HandleFunc("POST /account/picture", a.signedIn(a.saveProfilePicture))
	mux.HandleFunc("POST /account/animation", a.signedIn(a.saveAnimationPreference))
	mux.HandleFunc("GET /recommendations/{id}", a.signedIn(a.detail))
	mux.HandleFunc("GET /recommendations/{id}/edit", a.signedIn(a.editRecommendation))
	mux.HandleFunc("POST /recommendations/{id}/edit", a.signedIn(a.editRecommendation))
	mux.HandleFunc("GET /recommendations/{id}/delete", a.signedIn(a.deleteRecommendation))
	mux.HandleFunc("POST /recommendations/{id}/delete", a.signedIn(a.deleteRecommendation))
	mux.HandleFunc("GET /recommendations/{id}/thumbnail", a.signedIn(a.thumbnail))
	mux.HandleFunc("POST /recommendations/{id}/labels", a.signedIn(a.saveLabels))
	mux.HandleFunc("POST /recommendations/{id}/reaction", a.signedIn(a.react))
	mux.HandleFunc("POST /recommendations/{id}/like", a.signedIn(a.likeSong))
	mux.HandleFunc("POST /recommendations/{id}/comments", a.signedIn(a.comment))
	mux.HandleFunc("GET /groups", a.signedIn(a.groups))
	mux.HandleFunc("POST /groups", a.signedIn(a.saveGroup))
	mux.HandleFunc("POST /recommendations/{id}/recordings", a.signedIn(a.addRecording))
	mux.HandleFunc("POST /recommendations/{id}/position", a.signedIn(a.position))
	mux.HandleFunc("POST /recommendations/{id}/annotations", a.signedIn(a.annotationPreference))
	mux.HandleFunc("POST /recommendations/{id}/discussion", a.signedIn(a.discussion))
	mux.HandleFunc("GET /recommendations/{id}/discussion-return", a.signedIn(a.discussionReturn))
	mux.HandleFunc("POST /recommendations/{id}/share", a.signedIn(a.share))
	mux.HandleFunc("GET /account/export", a.signedIn(a.export))
	mux.HandleFunc("POST /account/api-keys", a.signedIn(a.createAPIKey))
	mux.HandleFunc("POST /account/api-keys/{id}/revoke", a.signedIn(a.revokeAPIKey))
	if a.connect, err = a.newConnect(); err != nil {
		return nil, err
	}
	mux.Handle(connect.Path, a.connect)
	mux.Handle(connect.Path+"/", a.connect)
	a.api = a.apiRoutes()
	mux.Handle(apiPrefix, a.api)
	if err = a.registerTwoFactor(mux); err != nil {
		return nil, err
	}
	if err = a.registerSharedSignIn(mux); err != nil {
		return nil, err
	}
	a.monitor = analytics.NewMonitor(a.store.AnalyticsDB())
	a.handler = http.NewCrossOriginProtection().Handler(a.middleware(analytics.Maintenance(a.store.AnalyticsDB(), a.monitor.Middleware(mux))))
	return a, nil
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.handler.ServeHTTP(w, r) }

// newPasswordProblem explains, in a plain sentence, why a newly chosen
// password can't be saved, or returns "".
func newPasswordProblem(secret, confirmation string) string {
	if secret != confirmation {
		return "The two passwords don't match."
	}
	if err := password.Validate(secret); err != nil {
		return err.Error()
	}
	return ""
}

// Flush writes request counts still held in memory. Call it on shutdown.
func (a *App) Flush(ctx context.Context) error { return a.monitor.Flush(ctx) }

// security records a failed sign-in, refused attempt or rejected link. The
// counters hold daily totals only; a storage failure never blocks the request.
func (a *App) security(r *http.Request, record func(context.Context, analytics.Executor, time.Time) error) {
	if err := record(r.Context(), a.store.AnalyticsDB(), time.Now()); err != nil {
		slog.WarnContext(r.Context(), "record security count", "error", err)
	}
}
func contextWithState(ctx context.Context, st requestState) context.Context {
	return context.WithValue(ctx, stateKey{}, st)
}
func state(r *http.Request) requestState { return r.Context().Value(stateKey{}).(requestState) }
func (a *App) secure(r *http.Request) bool {
	return a.config.SecureCookies || (clientip.Resolver{Trusted: a.config.TrustedProxies}).ForwardedHTTPS(r)
}
func (a *App) cookieName(r *http.Request, name string) string {
	if a.secure(r) {
		return "__Host-songstead_" + name
	}
	return "songstead_" + name
}
func (a *App) cookie(w http.ResponseWriter, r *http.Request, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(r, name), Value: value, Path: "/", HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode, MaxAge: age})
}
func secretShape(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (a *App) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Forms need their origin: no-referrer hides it, and over plain HTTP the
		// cross-origin check then has nothing to go by. Other sites still learn nothing.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob:; frame-src https://www.youtube-nocookie.com; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		// Under /connect/, another app's server calls with no session.
		if strings.HasPrefix(r.URL.Path, "/static/") || r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, connect.Path+"/") {
			next.ServeHTTP(w, r)
			return
		}
		if isAPIPath(r.URL.Path) {
			a.serveAPI(w, r, next)
			return
		}
		settings, err := a.store.Settings(r.Context(), store.DefaultSettings(a.config.BaseURL, a.config.WitmootURL))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		st := requestState{Settings: settings}
		if c, err := r.Cookie(a.cookieName(r, "session")); err == nil && secretShape(c.Value) {
			u, err := a.store.Session(r.Context(), c.Value)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				a.fail(w, r, err)
				return
			}
			if err == nil {
				u.Timezone, err = a.store.Timezone(r.Context(), u.ID)
				if err != nil {
					a.fail(w, r, err)
					return
				}
				st.User = &u
				st.Session = c.Value
			}
		}
		current := ""
		if c, err := r.Cookie(a.cookieName(r, "csrf")); err == nil && secretShape(c.Value) {
			current = c.Value
		}
		if st.Session != "" {
			st.CSRF = token.SessionCSRF(st.Session, "songstead-csrf-v1")
		} else {
			st.CSRF = current
		}
		if st.CSRF == "" {
			st.CSRF, _ = token.New()
		}
		if current != st.CSRF {
			a.cookie(w, r, "csrf", st.CSRF, 86400)
		}
		r = r.WithContext(contextWithState(r.Context(), st))
		if a.connect.Handles(r) {
			// The approval page reads and checks its own form.
			next.ServeHTTP(w, r)
			return
		}
		mode := settings.SignupMode()
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && isJoinPages(r, mode) {
			a.joinPagesFor(r).ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" && r.Method != "TRACE" {
			limit := int64(16384)
			multipart := (r.URL.Path == "/admin/settings/images" || r.URL.Path == "/account/picture") && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
			if multipart {
				limit = 5 << 20
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			parseErr := r.ParseForm()
			if multipart {
				parseErr = r.ParseMultipartForm(5 << 20)
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
					for _, files := range r.MultipartForm.File {
						if len(files) != 1 {
							a.problem(w, r, 400, problemForm)
							return
						}
					}
				}
			}
			if err := parseErr; err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					a.problem(w, r, 413, "")
				} else {
					a.problem(w, r, 400, problemForm)
				}
				return
			}
			for name, values := range r.PostForm {
				if r.URL.Path == "/account/profile" && (name == "profile_link_label" || name == "profile_link_url") && len(values) <= memberprofile.MaxLinks {
					continue
				}
				if len(values) != 1 {
					a.problem(w, r, 400, problemForm)
					return
				}
			}
			if isJoinPages(r, mode) {
				// comfylib's request form and waiting page check their own
				// CSRF token: they have no member session to derive one from.
				a.joinPagesFor(r).ServeHTTP(w, r)
				return
			}
			provided := r.PostForm.Get("csrf")
			if header := r.Header.Get("X-CSRF-Token"); header != "" {
				provided = header
			}
			if provided == "" || !token.Equal(provided, st.CSRF) {
				a.problems.Expired(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) signedIn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if state(r).User == nil {
			a.redirectSignedOut(w, r)
			return
		}
		next(w, r)
	}
}

func (a *App) render(w http.ResponseWriter, r *http.Request, status int, p page) {
	if err := a.renderPage(w, r, status, p); err != nil {
		a.fail(w, r, err)
	}
}

// renderPage writes p inside the layout, or returns the template error
// without writing anything.
func (a *App) renderPage(w http.ResponseWriter, r *http.Request, status int, p page) error {
	p.FactorEnabled = a.factor.Enabled()
	if state(r).User != nil && state(r).User.Role == "owner" && (p.View == "settings" || p.View == "metrics") {
		p.Overview = admin.WithOperations(p.Overview, a.config.Version, a.config.Backups.Status(), "SONGSTEAD_")
	}

	if p.View == "list" && r.URL.Path == "/" && state(r).User != nil && state(r).User.Role == "owner" {
		p.HomeBackup = a.config.Backups.Status()
	}
	if p.View == "settings" {
		p.Backups = a.config.Backups.Status()
	}
	st := state(r)
	p.User, p.CSRF = st.User, st.CSRF
	p.Overview.Timezone = preferredTimezone(r)
	p.TimezoneControl = timezoneControl(r, p.TimezoneInput, p.TimezoneError, p.TimezoneNotice)
	p.Settings = st.Settings
	if p.SettingsDraft != nil {
		p.Settings = *p.SettingsDraft
	}
	p.JoinBadge = a.joinBadge(r)
	if p.View == "settings" && st.User != nil && st.User.Role == "owner" {
		p.JoinLimits = a.joinLimitsForm(r, st.Settings, p.JoinLimitsError)
	}
	p.Version = a.config.Version
	base := p.Settings.BaseURL
	if base == "" {
		scheme := "http"
		if a.secure(r) || r.TLS != nil {
			scheme = "https"
		}
		origin, err := url.Parse(scheme + "://" + r.Host)
		if err == nil && origin.Hostname() != "" && origin.User == nil && origin.Path == "" && origin.RawQuery == "" && origin.Fragment == "" {
			base = origin.String()
		}
	}
	if base != "" {
		p.SocialImage = strings.TrimRight(base, "/") + "/static/jukebox.png"
	}
	var buf bytes.Buffer
	if err := a.templates.ExecuteTemplate(&buf, preferredTimezone(r), "layout", p); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(buf.Bytes())
	}
	return nil
}
func (a *App) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrForbidden):
		a.problem(w, r, 403, "")
	case errors.Is(err, store.ErrMissing):
		a.problem(w, r, 404, "")
	case errors.Is(err, store.ErrInvalid):
		a.problem(w, r, 422, "")
	default:
		a.problems.Write(w, r, 500, "", err)
	}
}

func (a *App) loginForm(w http.ResponseWriter, r *http.Request) {
	p := page{View: "login", Title: "Welcome back"}
	query := r.URL.Query()
	if n, ok := keyCount(query.Get("keys")); ok {
		p.KeysKept, p.LoginNext = n, "api-keys"
	}
	if n, ok := keyCount(query.Get("revoked")); ok {
		p.KeysRevoked = n
	}
	a.render(w, r, 200, p)
}

// passwordChangedURL is where a member signs in again after a password change
// or reset. kind is "keys" for keys that still work or "revoked" for keys a
// reset removed; the login page explains either.
func passwordChangedURL(kind string, keys int) string {
	if keys < 1 {
		return "/login?reset=1"
	}
	return "/login?reset=1&" + kind + "=" + strconv.Itoa(keys)
}

// keyCount reads a key count from the login address. Only counts a member
// could hold are shown, so the address cannot be used to print other text.
func keyCount(raw string) (int, bool) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > apikeys.MaxPerMember || strconv.Itoa(n) != raw {
		return 0, false
	}
	return n, true
}
func (a *App) allowLogin(r *http.Request) bool {
	key := clientip.NetworkKey((clientip.Resolver{Trusted: a.config.TrustedProxies}).Client(r))
	ok, _ := a.logins.Allow(key)
	return ok
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if !a.allowAttempt(r) {
		w.Header().Set("Retry-After", "900")
		a.problem(w, r, 429, problemSignIns)
		return
	}
	name, secret := strings.TrimSpace(r.PostForm.Get("username")), r.PostForm.Get("password")
	u, hash, err := a.store.Authenticate(r.Context(), name, secret)
	// A pending account proved its password: it sees the waiting page on a
	// ticket and never gets a member session.
	if errors.Is(err, join.ErrPending) && a.joinPagesFor(r).SignedIn(w, r, u.ID) == nil {
		return
	}
	if err != nil && !errors.Is(err, store.ErrCredentials) && !errors.Is(err, join.ErrPending) {
		a.fail(w, r, err)
		return
	}
	if err != nil {
		a.security(r, analytics.RecordFailedSignIn)
		a.render(w, r, 422, page{View: "login", Title: "Welcome back", Username: name, LoginNext: loginNext(r), Error: "That username and password did not match."})
		return
	}
	if a.finishFirstFactor(w, r, u.ID, hash) {
		return
	}
	session, err := a.store.NewSession(r.Context(), u.ID, hash)
	if errors.Is(err, store.ErrMissing) {
		a.render(w, r, 422, page{View: "login", Title: "Welcome back", Username: name, Error: "Your sign-in details changed. Please try again."})
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.cookie(w, r, "session", session, 7*86400)
	a.cookie(w, r, "csrf", token.SessionCSRF(session, "songstead-csrf-v1"), 86400)
	http.Redirect(w, r, a.afterSignIn(r), http.StatusSeeOther)
}

// loginNext is the one place a sign-in form may ask to continue to: the API
// keys section, after a password change left keys working.
func loginNext(r *http.Request) string {
	if r.PostForm.Get("next") == "api-keys" {
		return "api-keys"
	}
	return ""
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.store.Logout(r.Context(), state(r).Session); err != nil {
		a.fail(w, r, err)
		return
	}
	a.cookie(w, r, "session", "", -1)
	a.cookie(w, r, "csrf", "", -1)
	http.Redirect(w, r, "/login", 303)
}
func (a *App) shelf(w http.ResponseWriter, r *http.Request)   { a.list(w, r, false, false) }
func (a *App) history(w http.ResponseWriter, r *http.Request) { a.list(w, r, true, false) }
func (a *App) recent(w http.ResponseWriter, r *http.Request)  { a.list(w, r, false, true) }
func (a *App) list(w http.ResponseWriter, r *http.Request, history, recent bool) {
	layout := r.URL.Query().Get("layout")
	if layout == "" {
		layout = "chips"
	}
	if layout != "chips" && layout != "tiles" {
		a.problem(w, r, 400, problemView)
		return
	}
	discovery := r.URL.Query().Get("discovery")
	if discovery == "" {
		discovery = "preferences"
	}
	if discovery != "preferences" && discovery != "all" {
		a.problem(w, r, 400, problemView)
		return
	}
	genre, tag := r.URL.Query().Get("genre"), r.URL.Query().Get("tag")
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		var err error
		offset, err = strconv.Atoi(v)
		if err != nil || offset < 0 || offset > 1000000 {
			a.problem(w, r, 400, problemView)
			return
		}
	}
	status := r.URL.Query().Get("status")
	liked := r.URL.Query().Get("liked")
	if len(r.URL.Query()["liked"]) > 1 || liked != "" && liked != "0" && liked != "1" {
		a.problem(w, r, 400, problemView)
		return
	}
	person, _ := strconv.ParseInt(r.URL.Query().Get("person"), 10, 64)
	group, _ := strconv.ParseInt(r.URL.Query().Get("group"), 10, 64)
	for _, key := range []string{"person", "group"} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 0 {
				a.problem(w, r, 400, problemView)
				return
			}
		}
	}
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != "track" && kind != "album" && kind != "artist" && kind != "link" {
		a.problem(w, r, 400, problemView)
		return
	}
	perspective := r.URL.Query().Get("view")
	if perspective == "" {
		perspective = "music"
	}
	if perspective != "music" && perspective != "person" && perspective != "group" && perspective != "recommendations" {
		a.problem(w, r, 400, problemView)
		return
	}
	items, err := a.store.Browse(r.Context(), state(r).User.ID, history, store.Filter{Recent: recent, Liked: liked == "1", Status: status, Person: person, Group: group, Kind: kind, Genre: genre, Tag: tag, UsePreferences: recent && discovery == "preferences", GroupByMusic: perspective == "music"}, 51, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	title := "Your shelf"
	if history {
		title = "Your history"
	}
	if recent {
		title = "Recent"
	}
	p := page{View: "list", Title: title, Items: items, History: history, Recent: recent, Status: status, Offset: offset, HasNext: len(items) > 50, HasPrevious: offset > 0, Next: offset + 50, Previous: max(0, offset-50)}
	if p.HasNext && perspective != "music" {
		p.Items = items[:50]
	}
	p.Person, p.GroupID, p.Kind, p.Perspective = person, group, kind, perspective
	p.Layout, p.Genre, p.Tag, p.Discovery = layout, genre, tag, discovery
	p.Liked, p.ReturnTo = liked == "1", r.URL.RequestURI()
	if r.URL.Path == "/inbox" {
		p.ReturnTo = strings.Replace(p.ReturnTo, "/inbox", "/shelf", 1)
	}
	if r.URL.Path == "/" {
		p.ReturnTo = "/shelf" + strings.TrimPrefix(p.ReturnTo, "/")
	}
	if p.Liked && !recent {
		p.Title = "Your liked songs"
	}
	if recent {
		if p.LookBackPrompt, err = a.lookBackPrompt(r); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	p.AvailableGenres, p.AvailableTags, err = a.store.LabelChoices(r.Context(), state(r).User.ID, recent)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.Users, err = a.store.Users(r.Context(), 0)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.Groups, err = a.store.Groups(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	seen := map[string]int{}
	for _, item := range p.Items {
		key := strconv.FormatInt(item.MediaID, 10)
		heading := item.Title
		if perspective == "person" {
			key = "person:" + strconv.FormatInt(item.SenderID, 10)
			heading = item.Sender
		}
		if perspective == "group" {
			key = "group:" + strconv.FormatInt(item.GroupID, 10)
			heading = item.Group
			if heading == "" {
				heading = "Between friends"
				if item.Visibility == "members" {
					heading = "Shared here"
				}
			}
		}
		if perspective == "recommendations" {
			key = strconv.FormatInt(item.ID, 10)
		}
		if i, ok := seen[key]; ok {
			p.Bundles[i].Items = append(p.Bundles[i].Items, recommendationCard{Recommendation: item})
		} else {
			seen[key] = len(p.Bundles)
			p.Bundles = append(p.Bundles, bundle{Heading: heading, Items: []recommendationCard{{Recommendation: item}}})
		}
	}
	for i := range p.Bundles {
		seenMusic := map[int64]bool{}
		for j := range p.Bundles[i].Items {
			mid := p.Bundles[i].Items[j].MediaID
			p.Bundles[i].Items[j].ShowMusic = !seenMusic[mid]
			seenMusic[mid] = true
		}
	}
	if perspective == "music" {
		p.HasNext = len(p.Bundles) > 50
		if p.HasNext {
			p.Bundles = p.Bundles[:50]
		}
	}
	a.render(w, r, 200, p)
}
func (a *App) newRecommendation(w http.ResponseWriter, r *http.Request) {
	a.compose(w, r, 200, page{Audience: "members"})
}
func (a *App) addToQueue(w http.ResponseWriter, r *http.Request) {
	a.compose(w, r, 200, page{Audience: "personal"})
}
func (a *App) compose(w http.ResponseWriter, r *http.Request, status int, p page) {
	users, err := a.store.Users(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.Groups, err = a.store.Groups(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.Users = users
	p.View = "compose"
	p.Title = "Share some music"
	if p.Audience == "personal" {
		p.Title = "Add to your listening queue"
	}
	a.render(w, r, status, p)
}
func (a *App) recommend(w http.ResponseWriter, r *http.Request) {
	p := page{Audience: r.PostForm.Get("audience"), Kind: r.PostForm.Get("kind"), MusicTitle: r.PostForm.Get("title"), Artist: r.PostForm.Get("artist"), URL: r.PostForm.Get("url"), Note: r.PostForm.Get("note"), Genre: r.PostForm.Get("genre"), Tags: r.PostForm.Get("tags")}
	_, explicit := r.PostForm["audience"]
	if explicit && (len(r.PostForm["audience"]) != 1 || r.PostForm.Has("recipient") || r.PostForm.Has("group")) {
		p.Audience = ""
		p.Error = "Choose one audience for this recommendation."
		a.compose(w, r, 422, p)
		return
	}
	if !explicit {
		// Older forms and clients retain private delivery; omission never shares.
		group, err := parseOptionalID(r.PostForm.Get("group"))
		if err != nil {
			p.Error = "Choose a group from this instance."
			a.compose(w, r, 422, p)
			return
		}
		p.Audience = "person:" + r.PostForm.Get("recipient")
		if group > 0 {
			p.Audience = "group:" + strconv.FormatInt(group, 10)
		}
	}
	scope, rawID, _ := strings.Cut(p.Audience, ":")
	if p.Audience != "members" && p.Audience != "personal" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 || scope != "person" && scope != "group" {
			p.Error = "Choose who can see this recommendation."
			a.compose(w, r, 422, p)
			return
		}
		if scope == "group" {
			p.GroupID = id
		} else {
			p.Recipient = id
		}
	}
	if p.Recipient > 0 {
		users, err := a.store.Users(r.Context(), state(r).User.ID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		found := false
		for _, u := range users {
			found = found || u.ID == p.Recipient
		}
		if !found {
			p.Error = "Choose a friend from this instance."
			a.compose(w, r, 422, p)
			return
		}
	}
	var id int64
	var err error
	tags, err := store.ParseLabels(p.Tags, 40)
	if err != nil {
		p.Error = "Use up to 20 comma-separated tags, each at most 40 characters."
		a.compose(w, r, 422, p)
		return
	}
	labels := store.Labels{Genre: p.Genre, Tags: tags}
	switch p.Audience {
	case "personal":
		id, err = a.store.SaveLabeledMusic(r.Context(), state(r).User.ID, p.URL, p.Note, p.Kind, p.MusicTitle, p.Artist, labels)
	case "members":
		id, err = a.store.ShareLabeledMusic(r.Context(), state(r).User.ID, p.URL, p.Note, p.Kind, p.MusicTitle, p.Artist, labels)
	default:
		id, err = a.store.RecommendLabeledMusic(r.Context(), state(r).User.ID, p.Recipient, p.GroupID, p.URL, p.Note, p.Kind, p.MusicTitle, p.Artist, labels)
	}
	if err != nil {
		// Validate before storage; unknown database failures stay server errors.
		if errors.Is(err, store.ErrInvalid) {
			p.Error = "Keep your note under 2,000 characters, the title and artist under 160, the genre under 80, and up to 20 tags under 40 each, all on one line."
		} else {
			if _, parseErr := media.Parse(p.URL); parseErr != nil {
				p.Error = parseErr.Error()
			} else {
				a.fail(w, r, err)
				return
			}
		}
		a.compose(w, r, 422, p)
		return
	}
	if p.Audience == "personal" {
		http.Redirect(w, r, "/queue", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/recommendations/"+strconv.FormatInt(id, 10), 303)
}

func recommendationID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, store.ErrMissing
	}
	return id, nil
}
func (a *App) detail(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.showDetail(w, r, id, 200, "")
}
func (a *App) showDetail(w http.ResponseWriter, r *http.Request, id int64, status int, message string) {
	item, err := a.store.Recommendation(r.Context(), state(r).User.ID, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	comments, err := a.store.Comments(r.Context(), state(r).User.ID, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	tracks, err := a.store.Recordings(r.Context(), state(r).User.ID, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	mode, err := a.store.AnnotationMode(r.Context(), state(r).User.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	reveal := r.URL.Query().Get("reveal") == "1"
	comments = store.VisibleComments(comments, tracks, mode, reveal)
	links, err := a.store.Discussions(r.Context(), state(r).User.ID, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p := page{View: "detail", Title: item.Title, Item: item, Comments: comments, Recordings: tracks, AnnotationMode: mode, Reveal: reveal, Discussions: links, Error: message, Handoff: state(r).Settings.WitmootURL, CommentDraft: r.PostForm.Get("body"), Genre: item.Genre, Tags: strings.Join(item.Tags, ", ")}
	p.AlternateLinks, err = a.store.AlternateLinks(r.Context(), state(r).User.ID, id)
	if err == nil {
		p.Playlists, err = a.store.Playlists(r.Context(), state(r).User.ID, true)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.ReturnTo, p.ReturnLabel = detailReturn(r)
	if !state(r).Settings.WitmootDiscussions() {
		p.Handoff = ""
	}
	if status == 200 && r.Method == http.MethodGet {
		switch r.URL.Query().Get("saved") {
		case "playlist":
			p.Notice = "Added to your playlist."
		case "alternate":
			p.Notice = "Listening links updated."
		case "post":
			p.Notice = "Post saved."
		case "feedback":
			p.FeedbackNotice = "Listening feedback saved."
		case "annotations":
			p.AnnotationNotice = "Spoiler preference saved for your account."
		case "labels":
			p.LabelsNotice = "Genre and tags saved."
		case "like":
			p.LikeNotice = "Song removed from your likes."
			if item.Liked {
				p.LikeNotice = "Song liked. Private to you."
			}
		}
	}
	if status == 422 && strings.HasSuffix(r.URL.Path, "/reaction") {
		p.Item.Listening = r.PostForm.Get("listening")
		p.Item.PersonalNote = r.PostForm.Get("personal_note")
		if rating, err := strconv.Atoi(r.PostForm.Get("rating")); err == nil && rating >= -1 && rating <= 1 {
			p.Item.Rating = rating
		}
	}
	if status == 422 && strings.HasSuffix(r.URL.Path, "/labels") {
		p.Genre, p.Tags = r.PostForm.Get("genre"), r.PostForm.Get("tags")
	}
	a.render(w, r, status, p)
}
func (a *App) react(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	rating, err := strconv.Atoi(r.PostForm.Get("rating"))
	if err != nil {
		a.showDetail(w, r, id, 422, "Choose a valid rating.")
		return
	}
	err = a.store.React(r.Context(), state(r).User.ID, id, store.Reaction{Listening: r.PostForm.Get("listening"), Rating: rating, Note: r.PostForm.Get("personal_note")})
	if errors.Is(err, store.ErrInvalid) {
		a.showDetail(w, r, id, 422, "Choose a listening status and rating; notes can contain up to 2,000 characters.")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirectDetail(w, r, id, "feedback", "listening-notes")
}
func (a *App) comment(w http.ResponseWriter, r *http.Request) {
	id, err := recommendationID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.store.Recommendation(r.Context(), state(r).User.ID, id); err != nil {
		a.fail(w, r, err)
		return
	}
	if !state(r).Settings.LocalComments() {
		a.showDetail(w, r, id, http.StatusForbidden, "New comments go to Witmoot, which needs its own account. Ask your host for an invitation.")
		return
	}
	track, parseErr := parseOptionalID(r.PostForm.Get("recording"))
	if parseErr != nil {
		a.showDetail(w, r, id, 422, "Choose a recording.")
		return
	}
	err = a.store.Annotate(r.Context(), state(r).User.ID, id, track, r.PostForm.Get("body"))
	if errors.Is(err, store.ErrInvalid) {
		a.showDetail(w, r, id, 422, "Write a comment of 1-2,000 characters. For timestamps on an album, choose a track first.")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirectDetail(w, r, id, "", "")
}
func (a *App) export(w http.ResponseWriter, r *http.Request) {
	archive, err := a.store.Export(r.Context(), *state(r).User)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	data, err := json.MarshalIndent(archive, "", "  ")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="songstead-export.json"`)
	_, _ = w.Write(data)
}
