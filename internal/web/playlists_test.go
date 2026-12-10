// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/airencracken/songstead/internal/store"
)

func TestPlaylistsKeepRecommendationAudiences(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	bobby := login(t, a, "bobby")
	carol := login(t, a, "carol")
	ctx := t.Context()

	created := alice.request("POST", "/playlists", url.Values{"title": {"Morning <mix>"}})
	path := created.Header().Get("Location")
	if created.Code != 303 || !strings.HasPrefix(path, "/playlists/") {
		t.Fatal(created.Code, path)
	}
	if res := bobby.request("GET", path, nil); res.Code != 404 {
		t.Fatal("new playlist was shared", res.Code)
	}
	if res := bobby.request("GET", "/playlists", nil); strings.Contains(res.Body.String(), "Morning") {
		t.Fatal("new playlist appeared in someone else's index")
	}
	if res := alice.request("GET", path, nil); res.Code != 200 || !strings.Contains(res.Body.String(), "Morning &lt;mix&gt;") {
		t.Fatal("playlist title failed to render safely", res.Code)
	}
	private, err := a.store.Recommend(ctx, ids[0], ids[2], "https://music.example/private-track", "Only Carol can see this")
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.store.ShareMusic(ctx, ids[0], "https://music.example/first", "", "track", "First", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.store.ShareMusic(ctx, ids[0], "https://music.example/second", "", "track", "Second", "")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(path, "/playlists/")
	for _, rec := range []int64{first, private, second, first} {
		endpoint := fmt.Sprintf("/recommendations/%d/playlists", rec)
		if res := alice.request("POST", endpoint, url.Values{"playlist": {id}}); res.Code != 303 {
			t.Fatal(endpoint, res.Code, res.Body.String())
		}
	}
	if res := bobby.request("POST", fmt.Sprintf("/recommendations/%d/playlists", first), url.Values{"playlist": {id}}); res.Code != 404 {
		t.Fatal("could edit another person's list", res.Code)
	}
	move := fmt.Sprintf("%s/items/%d/move", path, second)
	if res := alice.request("POST", move, url.Values{"target": {strconv.FormatInt(first, 10)}, "direction": {"before"}}); res.Code != 303 {
		t.Fatal(res.Code, res.Body.String())
	}
	playlistID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	assertPlaylistOrder(t, a, ids[0], playlistID, []int64{second, first, private})

	settings := url.Values{"title": {"Morning <mix>"}, "audience": {fmt.Sprintf("person:%d", ids[1])}}
	if res := alice.request("POST", path+"/settings", settings); res.Code != 303 {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := carol.request("GET", path, nil); res.Code != 404 {
		t.Fatal("recipient ACL leaked playlist", res.Code)
	}
	if res := bobby.request("GET", path, nil); res.Code != 200 || strings.Contains(res.Body.String(), "private-track") ||
		strings.Contains(res.Body.String(), "Playlist settings") || !strings.Contains(res.Body.String(), "Add playlist to queue") {
		t.Fatal("recipient page exposed restricted content or lacked queue action", res.Code)
	}
	assertPlaylistOrder(t, a, ids[1], playlistID, []int64{second, first})
	if res := bobby.request("POST", move, url.Values{"direction": {"down"}}); res.Code != 404 {
		t.Fatal("listener changed playlist order", res.Code)
	}
	if res := carol.request("POST", path+"/queue", nil); res.Code != 404 {
		t.Fatal("unshared playlist could be queued", res.Code)
	}

	existing, err := a.store.ShareMusic(ctx, ids[1], "https://music.example/existing", "", "track", "Already queued", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.React(ctx, ids[1], existing, store.Reaction{Listening: "revisit", Rating: 1, Note: "Keep my queue note"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if res := bobby.request("POST", path+"/queue", nil); res.Code != 303 || res.Header().Get("Location") != "/queue" {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	queue, err := a.store.Queue(ctx, ids[1])
	if err != nil || !slices.Equal(trackIDs(queue), []int64{existing, second, first}) {
		t.Fatalf("queue order or visibility changed: %v %v", queue, err)
	}
	item, err := a.store.Recommendation(ctx, ids[1], existing)
	if err != nil || item.PersonalNote != "Keep my queue note" || item.Listening != "revisit" || item.Rating != 1 {
		t.Fatal("queue changed existing reaction", item, err)
	}
	assertPlaylistOrder(t, a, ids[0], playlistID, []int64{second, first, private})

	group, err := a.store.SaveGroup(ctx, ids[0], 0, "Listening room", []int64{ids[1], ids[2]})
	if err != nil {
		t.Fatal(err)
	}
	settings.Set("audience", fmt.Sprintf("group:%d", group))
	if res := alice.request("POST", path+"/settings", settings); res.Code != 303 {
		t.Fatal(res.Code)
	}
	assertPlaylistOrder(t, a, ids[2], playlistID, []int64{second, first, private})
	if _, err := a.store.SaveGroup(ctx, ids[0], group, "Listening room", []int64{ids[2]}); err != nil {
		t.Fatal(err)
	}
	if res := bobby.request("GET", path, nil); res.Code != 404 {
		t.Fatal("former group member kept access", res.Code)
	}
	if res := carol.request("POST", path+"/delete", nil); res.Code != 404 {
		t.Fatal("shared playlist could be deleted by listener", res.Code)
	}
	if res := alice.request("POST", fmt.Sprintf("%s/items/%d/remove", path, private), nil); res.Code != 303 {
		t.Fatal("owner could not remove track", res.Code)
	}
	if res := alice.request("POST", path+"/delete", nil); res.Code != 303 {
		t.Fatal("owner could not delete playlist", res.Code)
	}
	if res := alice.request("GET", path, nil); res.Code != 404 {
		t.Fatal("deleted playlist still exists", res.Code)
	}
}

func TestListeningLinksFollowRecommendationAccess(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	bobby := login(t, a, "bobby")
	carol := login(t, a, "carol")
	rec, err := a.store.Recommend(t.Context(), ids[0], ids[1], "https://music.example/primary", "")
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/recommendations/%d", rec)
	mutate := path + "/alternate-links"
	const alternative = "https://music.apple.com/us/album/the-song"
	for _, raw := range []string{"javascript:alert(1)", "https://user:secret@music.example/test", "https://music.example/new\nline", "file:///tmp/audio"} {
		if res := alice.request("POST", mutate, url.Values{"url": {raw}}); res.Code != 422 {
			t.Fatal("accepted bad URL", raw, res.Code)
		}
	}
	if res := bobby.request("POST", mutate, url.Values{"url": {alternative}}); res.Code != 404 {
		t.Fatal("recipient added alternate link", res.Code)
	}
	for range 2 {
		if res := alice.request("POST", mutate, url.Values{"url": {alternative}}); res.Code != 303 {
			t.Fatal("author could not add alternate link", res.Code)
		}
	}
	if res := bobby.request("GET", path, nil); res.Code != 200 ||
		strings.Count(res.Body.String(), alternative) != 1 || !strings.Contains(res.Body.String(), "Open on Apple Music") ||
		!strings.Contains(res.Body.String(), "https://music.example/primary") {
		t.Fatal("alternate links missing, duplicated, or replaced the primary", res.Code)
	}
	if res := carol.request("GET", path, nil); res.Code != 404 || strings.Contains(res.Body.String(), alternative) {
		t.Fatal("alternate link exposed to another user", res.Code)
	}
	links, err := a.store.AlternateLinks(t.Context(), ids[0], rec)
	if err != nil || len(links) != 1 {
		t.Fatal(links, err)
	}
	remove := fmt.Sprintf("%s/%d/remove", mutate, links[0].ID)
	if res := bobby.request("POST", remove, nil); res.Code != 404 {
		t.Fatal("listener deleted alternate link", res.Code)
	}
	if res := alice.request("GET", remove, nil); res.Code != http.StatusMethodNotAllowed {
		t.Fatal("alternate link mutation accepted GET", res.Code)
	}
	csrf := alice.csrf
	alice.csrf = "forged"
	if res := alice.request("POST", remove, nil); res.Code != http.StatusForbidden {
		t.Fatal("alternate link mutation accepted forged CSRF", res.Code)
	}
	alice.csrf = csrf
	if res := alice.request("POST", remove, nil); res.Code != 303 {
		t.Fatal("author failed to remove alternate link", res.Code)
	}
	if res := bobby.request("GET", path, nil); strings.Contains(res.Body.String(), alternative) {
		t.Fatal("removed alternate link still visible")
	}
}

func assertPlaylistOrder(t *testing.T, a *App, user, id int64, expected []int64) {
	t.Helper()
	p, err := a.store.Playlist(t.Context(), user, id)
	var got []int64
	for _, item := range p.Items {
		got = append(got, item.RecommendationID)
	}
	if err != nil || !slices.Equal(got, expected) {
		t.Fatalf("playlist %d tracks %v, want %v: %v", id, got, expected, err)
	}
}

func trackIDs(queue []store.QueueItem) []int64 {
	result := make([]int64, 0, len(queue))
	for _, item := range queue {
		result = append(result, item.RecommendationID)
	}
	return result
}
