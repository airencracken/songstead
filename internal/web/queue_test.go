// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/airencracken/songstead/internal/store"
)

func TestListeningQueueRoutesKeepOrderAndPrivacy(t *testing.T) {
	a, ids := fixture(t)
	b := login(t, a, "alice")
	c := login(t, a, "carol")
	var media []int64
	for _, raw := range []string{"https://example.org/first", "https://example.org/second"} {
		id, err := a.store.Recommend(t.Context(), ids[1], ids[0], raw, "Private recommendation")
		if err != nil {
			t.Fatal(err)
		}
		if err := a.store.React(t.Context(), ids[0], id, store.Reaction{Listening: "saved"}); err != nil {
			t.Fatal(err)
		}
		rec, err := a.store.Recommendation(t.Context(), ids[0], id)
		if err != nil {
			t.Fatal(err)
		}
		media = append(media, rec.MediaID)
	}
	if got := b.request("GET", "/queue", nil); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Download links") {
		t.Fatal("queue route failed", got.Code)
	}
	path := fmt.Sprintf("/queue/%d", media[0])
	if got := b.request("POST", path, url.Values{"direction": {"up"}}); got.Code != http.StatusSeeOther {
		t.Fatal("could not move a song", got.Code, got.Body.String())
	}
	got := b.request("GET", "/queue/links.txt", nil)
	if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" ||
		got.Body.String() != "https://example.org/first\nhttps://example.org/second\n" {
		t.Fatal("private export lost queue order", got.Code, got.Body.String())
	}
	if got := c.request("GET", "/queue/links.txt", nil); got.Code != http.StatusOK || got.Body.Len() != 0 {
		t.Fatal("other reader could export someone else's queue")
	}
	if got := c.request("POST", path, url.Values{"direction": {"up"}}); got.Code != http.StatusNotFound {
		t.Fatal("other reader could move someone else's song", got.Code)
	}
	if got := b.request("POST", path, url.Values{"direction": {"sideways"}}); got.Code != http.StatusUnprocessableEntity {
		t.Fatal("invalid move was accepted", got.Code)
	}
}

func TestAddPrivateMusicToQueue(t *testing.T) {
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	bob := login(t, a, "bobby")
	const address = "https://example.org/shared-track"
	shared, err := a.store.ShareLabeledMusic(t.Context(), ids[1], address, "Public card", "link", "", "", store.Labels{})
	if err != nil {
		t.Fatal(err)
	}
	form := alice.request("GET", "/queue/add", nil)
	if form.Code != 200 || !strings.Contains(form.Body.String(), `name="audience" value="personal"`) {
		t.Fatal("could not open the private add-to-queue form")
	}
	saved := alice.request("POST", "/recommendations/new", url.Values{
		"audience": {"personal"}, "url": {address}, "title": {"A private working title"},
		"artist": {"Private artist"}, "genre": {"Unshared genre"}, "note": {"Private listening note"}, "kind": {"album"},
	})
	if saved.Code != 303 || saved.Header().Get("Location") != "/queue" {
		t.Fatalf("could not save a personal track: %d %s", saved.Code, saved.Body)
	}
	queue, err := a.store.Queue(t.Context(), ids[0])
	if err != nil || len(queue) != 1 || queue[0].Title != "A private working title" {
		t.Fatal("saved music did not appear in the private queue", queue, err)
	}
	personal := fmt.Sprintf("/recommendations/%d", queue[0].RecommendationID)
	if w := bob.request("GET", personal, nil); w.Code != http.StatusNotFound {
		t.Fatal("another user could open the personal entry", w.Code)
	}
	for _, path := range []string{"/recent", fmt.Sprintf("/recommendations/%d", shared), "/queue"} {
		body := bob.request("GET", path, nil).Body.String()
		for _, private := range []string{"A private working title", "Private artist", "Unshared genre", "Private listening note"} {
			if strings.Contains(body, private) {
				t.Fatalf("private metadata leaked to %s", path)
			}
		}
	}
	if w := alice.request("POST", "/recommendations/new", url.Values{"audience": {"personal", "members"}, "url": {address}}); w.Code != 400 {
		t.Fatal("ambiguous audience accepted", w.Code)
	}
}
