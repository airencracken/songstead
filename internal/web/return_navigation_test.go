package web

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestRecommendationReturnsToFilteredRecent(t *testing.T) {
	t.Parallel()
	app, _ := fixture(t)
	member := login(t, app, "alice")
	share := member.request("POST", "/recommendations/new", url.Values{
		"audience": {"members"}, "kind": {"album"},
		"url": {"https://music.example/afternoon"}, "title": {"Afternoon music"},
	})
	if share.Code != http.StatusSeeOther {
		t.Fatalf("sharing returned %d", share.Code)
	}
	recommendation := share.Header().Get("Location")
	const recent = "/recent?kind=album"
	id := strings.TrimPrefix(recommendation, "/recommendations/")
	anchor := "#recommendation-" + id
	back := recent + anchor
	list := member.request("GET", recent, nil)
	titleLink := regexp.MustCompile(`href="(` + regexp.QuoteMeta(recommendation) + `(?:\?[^"]*)?)" hx-boost="false">Afternoon music</a>`)
	match := titleLink.FindStringSubmatch(list.Body.String())
	if list.Code != http.StatusOK || len(match) != 2 || !strings.Contains(list.Body.String(), `id="`+strings.TrimPrefix(anchor, "#")+`"`) {
		t.Fatalf("recommendation unavailable in filtered Recent (status %d)", list.Code)
	}
	detail := member.request("GET", html.UnescapeString(match[1]), nil)
	if detail.Code != http.StatusOK {
		t.Fatalf("detail returned %d", detail.Code)
	}
	if !strings.Contains(detail.Body.String(), `href="`+back+`"`) {
		t.Fatal("detail opened from filtered Recent does not link back to the same view")
	}
	reaction := member.request("POST", recommendation+"/reaction", url.Values{
		"listening": {"saved"}, "rating": {"0"}, "return_to": {back},
	})
	path := reaction.Header().Get("Location")
	if reaction.Code != http.StatusSeeOther || !strings.Contains(path, "return_to="+url.QueryEscape(back)) {
		t.Fatalf("saving listening feedback lost the origin: %d %s", reaction.Code, path)
	}
	w := member.request("GET", path, nil)
	if !strings.Contains(w.Body.String(), `href="`+back+`"`) {
		t.Fatal("the detail page lost its originating list after a save")
	}
}

func TestBrowseReturnUsesLocalViewRoutes(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		"//example.org/recent", "https://example.org/recent",
		"/account", "/recommendations/1", "/recent%2fcomments", "/invalid%00",
	} {
		if path, label := browseReturn(input); path != "" || label != "" {
			t.Errorf("%q returned %q (%q)", input, path, label)
		}
	}
	for _, input := range []string{"/recent", "/history?offset=50", "/search?q=old+records", "/recent/comments?before=45"} {
		if path, label := browseReturn(input + "#position"); path != input || label == "" {
			t.Errorf("%q returned %q (%q)", input, path, label)
		}
	}
}

func TestListeningQueueDetailReturnsToItsSong(t *testing.T) {
	t.Parallel()
	a, users := fixture(t)
	c := login(t, a, "alice")
	id, err := a.store.ShareMusic(t.Context(), users[0], "https://music.example/test", "Queue return fixture", "track", "", "")
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/recommendations/%d", id)
	if w := c.request(http.MethodPost, base+"/reaction", url.Values{"listening": {"saved"}, "rating": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatal("saving recommendation", w.Code)
	}
	list := c.request(http.MethodGet, "/queue", nil)
	link := regexp.MustCompile(`href="(` + regexp.QuoteMeta(base) + `\?return_to=[^"]+)"`).FindStringSubmatch(list.Body.String())
	if list.Code != http.StatusOK || len(link) != 2 {
		t.Fatal("queue recommendation does not include return context")
	}
	target, err := url.Parse(html.UnescapeString(link[1]))
	if err != nil {
		t.Fatal(err)
	}
	back, err := url.Parse(target.Query().Get("return_to"))
	if err != nil || back.Path != "/queue" || !strings.HasPrefix(back.Fragment, "song-") || !strings.Contains(list.Body.String(), `id="`+back.Fragment+`"`) {
		t.Fatalf("queue lost its song anchor: %v %v", back, err)
	}
	w := c.request(http.MethodGet, target.RequestURI(), nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="`+back.String()+`" hx-boost="false">Back to your listening queue`) {
		t.Fatal("queue detail did not link back", w.Code)
	}
}
