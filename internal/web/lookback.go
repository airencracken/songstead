// SPDX-License-Identifier: AGPL-3.0-or-later
package web

import (
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/comfylib/displaytime"
	"github.com/airencracken/songstead/internal/store"
)

// lookBackMonth describes the month on screen and its neighbours. Values use
// the YYYY-MM form of the month query parameter.
type lookBackMonth struct {
	Value, Label, Name          string
	Previous, Next              string
	Earliest, Latest            string
	Current                     bool
	Audience, AudienceLabel     string
	Offset, NextOffset, Earlier int
	HasEarlier                  bool
}

// lookBackRow is one recommendation on the look back page. Only the full
// list anchors rows, since a song can also appear among the highlights.
type lookBackRow struct {
	store.Recommendation
	Back   string
	Anchor bool
}

// lookBackURL builds a look back link. The query comes from url.Values, so
// it is safe to mark as a URL; html/template would otherwise escape the = and
// & of a query placed after a literal "?".
func lookBackURL(month, audience string, offset int) template.URL {
	values := url.Values{"month": {month}}
	if audience != "" {
		values.Set("audience", audience)
	}
	if offset > 0 {
		values.Set("offset", strconv.Itoa(offset))
	}
	return template.URL("/look-back?" + values.Encode())
}

var monthValue = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)

// The prompt on Recent appears during the first week of a month.
const lookBackPromptDays = 7

// monthStart returns the first instant of now's month in loc.
func monthStart(now time.Time, loc *time.Location) time.Time {
	now = now.In(loc)
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
}

// nextMonth returns the first instant of the month after start. time.Date
// normalises the month and any daylight saving gap at midnight.
func nextMonth(start time.Time) time.Time {
	return time.Date(start.Year(), start.Month()+1, 1, 0, 0, 0, 0, start.Location())
}

func previousMonth(start time.Time) time.Time {
	return time.Date(start.Year(), start.Month()-1, 1, 0, 0, 0, 0, start.Location())
}

func (a *App) memberLocation(r *http.Request) *time.Location {
	return displaytime.New(preferredTimezone(r)).Location()
}

// parseAudience reads "", "everyone", "direct" or "group-N".
func parseAudience(raw string) (store.LookBackAudience, bool) {
	switch raw {
	case "", "everyone", "direct":
		return store.LookBackAudience{Kind: raw}, true
	}
	rawID, ok := strings.CutPrefix(raw, "group-")
	id, err := strconv.ParseInt(rawID, 10, 64)
	if !ok || err != nil || id < 1 || strconv.FormatInt(id, 10) != rawID {
		return store.LookBackAudience{}, false
	}
	return store.LookBackAudience{Kind: "group", Group: id}, true
}

func (a *App) lookBack(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		a.problem(w, r, 400, problemView)
		return
	}
	for name, list := range values {
		if len(list) != 1 || (name != "month" && name != "audience" && name != "offset") {
			a.problem(w, r, 400, problemView)
			return
		}
	}
	loc := a.memberLocation(r)
	current := monthStart(a.now(), loc)
	start := previousMonth(current)
	if raw := values.Get("month"); raw != "" {
		parsed, err := time.ParseInLocation("2006-01", raw, loc)
		if !monthValue.MatchString(raw) || err != nil || parsed.Year() < 2000 || parsed.After(current) {
			a.problem(w, r, 400, problemView)
			return
		}
		start = time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, loc)
	}
	audience, ok := parseAudience(values.Get("audience"))
	offset := 0
	if raw := values.Get("offset"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > 100000 || strconv.Itoa(offset) != raw {
			ok = false
		}
	}
	if !ok {
		a.problem(w, r, 400, problemView)
		return
	}
	viewer := state(r).User.ID
	end := nextMonth(start)
	lb, err := a.store.LookBack(r.Context(), store.LookBackQuery{Viewer: viewer, Start: start.Unix(), End: end.Unix(), Audience: audience, Offset: offset})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	first, err := a.store.FirstLookBack(r.Context(), viewer)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	groups, err := a.store.Groups(r.Context(), viewer)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	m := lookBackMonth{
		Value: start.Format("2006-01"), Name: start.Format("January"), Label: start.Format("January 2006"),
		Latest: current.Format("2006-01"), Current: start.Equal(current),
		Audience: values.Get("audience"), Offset: offset, NextOffset: offset + 50, Earlier: max(0, offset-50), HasEarlier: offset > 0,
	}
	m.Earliest = m.Value
	if first > 0 {
		earliest := monthStart(time.Unix(first, 0), loc)
		m.Earliest = earliest.Format("2006-01")
		if earliest.Before(start) {
			m.Previous = previousMonth(start).Format("2006-01")
		}
	}
	if start.Before(current) {
		m.Next = nextMonth(start).Format("2006-01")
	}
	switch audience.Kind {
	case "everyone":
		m.AudienceLabel = "shared with everyone"
	case "direct":
		m.AudienceLabel = "sent to you"
	case "group":
		for _, g := range groups {
			if g.ID == audience.Group {
				m.AudienceLabel = "in " + g.Name
			}
		}
		if m.AudienceLabel == "" {
			a.problem(w, r, 404, "")
			return
		}
	}
	title := "Your " + m.Label
	if m.Current {
		title += " so far"
	}
	a.render(w, r, http.StatusOK, page{View: "look-back", Title: title, LookBack: lb, Month: m, Groups: groups, ReturnTo: r.URL.RequestURI()})
}

// lookBackPrompt offers last month's look back on Recent during the first
// week of a month, when there is something to look back on.
func (a *App) lookBackPrompt(r *http.Request) (*lookBackMonth, error) {
	loc := a.memberLocation(r)
	now := a.now().In(loc)
	if now.Day() > lookBackPromptDays {
		return nil, nil
	}
	current := monthStart(now, loc)
	start := previousMonth(current)
	found, err := a.store.HasLookBack(r.Context(), state(r).User.ID, start.Unix(), current.Unix())
	if err != nil || !found {
		return nil, err
	}
	return &lookBackMonth{Value: start.Format("2006-01"), Name: start.Format("January"), Label: start.Format("January 2006")}, nil
}
