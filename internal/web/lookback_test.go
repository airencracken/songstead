// SPDX-License-Identifier: AGPL-3.0-or-later
package web

import (
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func lookBackFixture(t *testing.T, now time.Time) (*App, []int64) {
	t.Helper()
	a, ids := fixture(t)
	a.now = func() time.Time { return now }
	return a, ids
}

func share(t *testing.T, a *App, from int64, raw, title string, at time.Time) int64 {
	t.Helper()
	id, err := a.store.ShareMusic(t.Context(), from, raw, "", "", title, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.DB().Exec("UPDATE recommendations SET created_at=? WHERE id=?", at.Unix(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLookBackRouteContract(t *testing.T) {
	t.Parallel()
	a, ids := lookBackFixture(t, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	share(t, a, ids[1], "https://example.org/november", "November song", time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC))
	// Signed-out visitors are sent to sign in.
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/look-back", nil))
	if w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatal("signed out", w.Code, w.Header().Get("Location"))
	}
	alice := login(t, a, "alice")
	w = alice.request("GET", "/look-back", nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "<h1>November 2026</h1>") || !strings.Contains(body, "November song") {
		t.Fatal("default month", w.Code, body)
	}
	if w.Header().Get("Content-Type") != "text/html; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("headers", w.Header())
	}
	// Page schema: one month heading, a bounded month picker, unique IDs.
	input := regexp.MustCompile(`<input id="look-back-month"[^>]*>`).FindString(body)
	for _, attr := range []string{`type="month"`, `name="month"`, `value="2026-11"`, `min="2026-11"`, `max="2026-12"`, `required`} {
		if !strings.Contains(input, attr) {
			t.Errorf("month picker lacks %s: %s", attr, input)
		}
	}
	if strings.Count(body, "<h1>") != 1 || !strings.Contains(body, `for="look-back-month"`) {
		t.Error("page needs one heading and a labelled picker")
	}
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bid="([^"]+)"`).FindAllStringSubmatch(body, -1) {
		if seen[m[1]] {
			t.Errorf("duplicate id %q", m[1])
		}
		seen[m[1]] = true
	}
	if !strings.Contains(body, `rel="next"`) || strings.Contains(body, `rel="prev"`) {
		t.Error("November should link forward to December only")
	}
	// The current month is allowed and says so.
	if w := alice.request("GET", "/look-back?month=2026-12", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "December 2026 so far") {
		t.Fatal("current month", w.Code)
	}
	// Every month, audience and page link on the page must work as rendered.
	if _, err := a.store.SaveGroup(t.Context(), ids[1], 0, "Band", []int64{ids[0]}); err != nil {
		t.Fatal(err)
	}
	for i := range 55 {
		share(t, a, ids[1], "https://example.org/many/"+strconv.Itoa(i), "Many", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	}
	pages := alice.request("GET", "/look-back?month=2026-12", nil).Body.String() + alice.request("GET", "/look-back?month=2026-12&offset=50", nil).Body.String()
	links := regexp.MustCompile(`href="(/look-back[^"]*)"`).FindAllStringSubmatch(body+pages, -1)
	if len(links) < 8 {
		t.Fatal("too few look back links", len(links))
	}
	for _, link := range links {
		target := strings.ReplaceAll(link[1], "&amp;", "&")
		if w := alice.request("GET", target, nil); w.Code != 200 {
			t.Errorf("rendered link %s gave %d", target, w.Code)
		}
	}
	if !strings.Contains(pages, "offset=50") || !strings.Contains(pages, "audience=group-") {
		t.Error("page and group links missing")
	}
	if w := alice.request("POST", "/look-back", nil); w.Code != 405 {
		t.Fatal("POST", w.Code)
	}
	// Links from the page return to it.
	if !strings.Contains(body, "return_to=%2Flook-back") {
		t.Error("recommendation links do not return to the look back")
	}
	detail := regexp.MustCompile(`href="(/recommendations/\d+\?return_to=[^"]+)"`).FindStringSubmatch(body)
	if detail == nil {
		t.Fatal("no detail link")
	}
	if w := alice.request("GET", strings.ReplaceAll(detail[1], "&amp;", "&"), nil); w.Code != 200 || !strings.Contains(w.Body.String(), "your look back") {
		t.Fatal("detail page lacks the way back", w.Code)
	}
}

func TestLookBackRefusesBadParameters(t *testing.T) {
	t.Parallel()
	a, ids := lookBackFixture(t, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	other, err := a.store.SaveGroup(t.Context(), ids[1], 0, "Elsewhere", []int64{ids[2]})
	if err != nil {
		t.Fatal(err)
	}
	alice := login(t, a, "alice")
	for _, query := range []string{
		"month=2026-13", "month=2026-1", "month=26-11", "month=1999-12", "month=2027-01", "month=2026-11-01",
		"month=2026-11&month=2026-10", "month=%zz", "unknown=1", "audience=friends", "audience=group-abc",
		"audience=group-0", "audience=group-01", "audience=group--1", "offset=-1", "offset=01", "offset=x",
		"offset=100001", "month=" + strings.Repeat("9", 400),
	} {
		if w := alice.request("GET", "/look-back?"+query, nil); w.Code != 400 {
			t.Errorf("%s gave %d", query, w.Code)
		}
	}
	// A group the member is not in is not found, whether or not it exists.
	for _, group := range []int64{other, 999999} {
		if w := alice.request("GET", "/look-back?audience=group-"+strconv.FormatInt(group, 10), nil); w.Code != 404 {
			t.Errorf("group %d gave %d", group, w.Code)
		}
	}
	if w := alice.request("GET", "/look-back?month=2001-02&offset=50", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Nothing from friends in February") {
		t.Fatal("an early empty month", w.Code)
	}
}

// Months follow the member's display time zone.
func TestLookBackUsesTheMemberTimeZone(t *testing.T) {
	t.Parallel()
	a, ids := lookBackFixture(t, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	// 23:30 on November 30 in Los Angeles is 07:30 on December 1 in UTC.
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skip("no time zone data")
	}
	share(t, a, ids[2], "https://example.org/late", "Late night song", time.Date(2026, 11, 30, 23, 30, 0, 0, la))
	if err := a.store.SetTimezone(t.Context(), ids[0], "America/Los_Angeles"); err != nil {
		t.Fatal(err)
	}
	alice := login(t, a, "alice")
	bobby := login(t, a, "bobby")
	if body := alice.request("GET", "/look-back?month=2026-11", nil).Body.String(); !strings.Contains(body, "Late night song") {
		t.Error("Los Angeles November misses its last evening")
	}
	if body := alice.request("GET", "/look-back?month=2026-12", nil).Body.String(); strings.Contains(body, "Late night song") {
		t.Error("Los Angeles December includes November")
	}
	if body := bobby.request("GET", "/look-back?month=2026-12", nil).Body.String(); !strings.Contains(body, "Late night song") {
		t.Error("UTC December misses the song")
	}
	if body := bobby.request("GET", "/look-back?month=2026-11", nil).Body.String(); strings.Contains(body, "Late night song") {
		t.Error("UTC November includes December")
	}
	// At 20:00 on December 31 in Los Angeles it is already January in UTC;
	// the default month is still November there.
	a.now = func() time.Time { return time.Date(2027, 1, 1, 4, 0, 0, 0, time.UTC) }
	if body := alice.request("GET", "/look-back", nil).Body.String(); !strings.Contains(body, "<h1>November 2026</h1>") {
		t.Error("default month ignores the time zone")
	}
	if body := bobby.request("GET", "/look-back", nil).Body.String(); !strings.Contains(body, "<h1>December 2026</h1>") {
		t.Error("UTC default month")
	}
}

func TestRecentOffersTheLookBackEarlyInTheMonth(t *testing.T) {
	t.Parallel()
	a, ids := lookBackFixture(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	alice := login(t, a, "alice")
	prompt := `href="/look-back?month=2026-11"`
	if body := alice.request("GET", "/recent", nil).Body.String(); strings.Contains(body, prompt) {
		t.Fatal("prompt without anything to look back on")
	}
	// The member's own posts are not a look back.
	share(t, a, ids[0], "https://example.org/mine", "Mine", time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC))
	if body := alice.request("GET", "/recent", nil).Body.String(); strings.Contains(body, prompt) {
		t.Fatal("prompt for the member's own music")
	}
	share(t, a, ids[1], "https://example.org/theirs", "Theirs", time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC))
	body := alice.request("GET", "/recent", nil).Body.String()
	if !strings.Contains(body, prompt) || !strings.Contains(body, "Look back at November") {
		t.Fatal("no prompt in the first week")
	}
	if !strings.Contains(body, `href="/look-back"`) {
		t.Fatal("Recent lacks its look back link")
	}
	a.now = func() time.Time { return time.Date(2026, 12, 8, 0, 0, 1, 0, time.UTC) }
	if body := alice.request("GET", "/recent", nil).Body.String(); strings.Contains(body, prompt) {
		t.Fatal("prompt after the first week")
	}
	// Only Recent carries the prompt.
	a.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	if body := alice.request("GET", "/shelf", nil).Body.String(); strings.Contains(body, prompt) {
		t.Fatal("prompt on the shelf")
	}
	if body := alice.request("GET", "/recent", nil).Body.String(); !strings.Contains(body, prompt) {
		t.Fatal("no prompt on the first day")
	}
}

func TestLookBackPageShowsOnlyTheViewersPrivateState(t *testing.T) {
	t.Parallel()
	a, ids := lookBackFixture(t, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	id := share(t, a, ids[2], "https://example.org/song", "Shared song", time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC))
	bobby := login(t, a, "bobby")
	path := "/recommendations/" + strconv.FormatInt(id, 10)
	if w := bobby.request("POST", path+"/reaction", url.Values{"listening": {"revisit"}, "rating": {"1"}, "personal_note": {"bobby-private-note"}}); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if w := bobby.request("POST", path+"/like", url.Values{"liked": {"1"}}); w.Code != 303 {
		t.Fatal(w.Code)
	}
	alice := login(t, a, "alice")
	body := alice.request("GET", "/look-back", nil).Body.String()
	for _, leak := range []string{"bobby-private-note", "What you kept", "Yours:", "revisit"} {
		if strings.Contains(body, leak) {
			t.Errorf("alice's look back shows %q", leak)
		}
	}
	mine := bobby.request("GET", "/look-back", nil).Body.String()
	if !strings.Contains(mine, "What you kept") || !strings.Contains(mine, "Yours: revisit, liked") || strings.Contains(mine, "bobby-private-note") {
		t.Error("bobby's own look back", mine)
	}
}
