// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/airencracken/songstead/internal/store"
)

func TestFinishQueueItemKeepsNotesAndAdvances(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	carol := login(t, a, "carol")
	ctx := t.Context()
	second, err := a.store.Recommend(ctx, ids[1], ids[0], "https://music.example/second-song", "The next song")
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.store.Recommend(ctx, ids[1], ids[0], "https://music.example/first-song", "Listen first")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{first, second} {
		if err := a.store.React(ctx, ids[0], id, store.Reaction{Listening: "saved", Rating: 1, Note: "Keep this thought"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.store.SetLiked(ctx, ids[0], first, true); err != nil {
		t.Fatal(err)
	}
	queue, err := a.store.Queue(ctx, ids[0])
	if err != nil || len(queue) != 2 {
		t.Fatal(queue, err)
	}
	if queue[0].RecommendationID != first {
		if err := a.store.MoveQueue(ctx, ids[0], queue[1].MediaID, -1); err != nil {
			t.Fatal(err)
		}
	}
	item, err := a.store.Recommendation(ctx, ids[0], first)
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/queue/%d/listened", item.MediaID)
	if w := alice.request("GET", "/queue", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Up next") ||
		!strings.Contains(w.Body.String(), `action="`+path+`"`) {
		t.Fatal("queue didn't offer to finish its first track", w.Code)
	}
	if w := alice.request("GET", path, nil); w.Code != http.StatusMethodNotAllowed && w.Code != http.StatusNotFound {
		t.Fatal("GET changed listening state", w.Code)
	}
	if w := carol.request("POST", path, nil); w.Code != http.StatusNotFound {
		t.Fatal("another account could mark my song listened", w.Code)
	}
	for _, test := range []struct {
		values []string
		status int
	}{
		{[]string{"one", "two"}, http.StatusBadRequest},
		{[]string{"\x00"}, http.StatusUnprocessableEntity},
		{[]string{strings.Repeat("x", 201)}, http.StatusUnprocessableEntity},
	} {
		if w := alice.request("POST", path, url.Values{"q": test.values}); w.Code != test.status {
			t.Fatal("invalid filter accepted", test.values, w.Code)
		}
	}
	validCSRF := alice.csrf
	alice.csrf = "wrong"
	if w := alice.request("POST", path, nil); w.Code != http.StatusForbidden {
		t.Fatal("queue accepted a forged form", w.Code)
	}
	alice.csrf = validCSRF
	if w := alice.request("POST", path, url.Values{"q": {"first-song"}}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != "/queue?q=first-song#queue-tracks" {
		t.Fatal("mark listened lost the active queue search", w.Code, w.Header(), w.Body)
	}
	item, err = a.store.Recommendation(ctx, ids[0], first)
	if err != nil || item.Listening != "listened" || item.PersonalNote != "Keep this thought" || item.Rating != 1 || !item.Liked {
		t.Fatal("finishing the track lost personal listening data", item, err)
	}
	if w := alice.request("GET", "/queue", nil); !strings.Contains(w.Body.String(), "Up next") ||
		strings.Contains(w.Body.String(), "first-song") || !strings.Contains(w.Body.String(), "second-song") {
		t.Fatal("queue did not advance to the next song")
	}
	if w := alice.request("POST", path, nil); w.Code != http.StatusNotFound {
		t.Fatal("a duplicate submit changed a finished track", w.Code)
	}
}

func TestFinishQueueItemConcurrentSubmissions(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	ctx := t.Context()
	id, err := a.store.Recommend(ctx, ids[1], ids[0], "https://example.org/concurrent-track", "Queue fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.React(ctx, ids[0], id, store.Reaction{Listening: "revisit"}); err != nil {
		t.Fatal(err)
	}
	item, err := a.store.Recommendation(ctx, ids[0], id)
	if err != nil {
		t.Fatal(err)
	}
	const attempts = 8
	results := make(chan error, attempts)
	var sends sync.WaitGroup
	for range attempts {
		sends.Go(func() { results <- a.store.FinishQueueItem(ctx, ids[0], item.MediaID) })
	}
	sends.Wait()
	close(results)
	var accepted int
	for err := range results {
		switch err {
		case nil:
			accepted++
		case store.ErrMissing:
		default:
			t.Fatal(err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d concurrent state transitions", accepted)
	}
}

func TestListeningQueueRoutesKeepOrderAndPrivacy(t *testing.T) {
	t.Parallel()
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
	filtered := b.request("GET", "/queue?q=SECOND", nil)
	body := filtered.Body.String()
	if filtered.Code != http.StatusOK || !strings.Contains(body, "https://example.org/second") ||
		strings.Contains(body, "https://example.org/first") || strings.Contains(body, "Move down") ||
		!strings.Contains(body, "q%3DSECOND%23song-") || !strings.Contains(body, "Download full queue") {
		t.Fatalf("incorrect filtered queue: %d %s", filtered.Code, body)
	}
	if response := c.request("GET", "/queue?q=second", nil); strings.Contains(response.Body.String(), "https://example.org/second") {
		t.Fatal("queue search exposed another member's song")
	}
	if response := b.request("GET", "/queue?q=%3Cscript%3E", nil); response.Code != 200 ||
		strings.Contains(response.Body.String(), "<script>") || !strings.Contains(response.Body.String(), "No music in your queue matches") {
		t.Fatal("literal query did not show an escaped empty state")
	}
	for _, bad := range []string{"/queue?q=one&q=two", "/queue?q=%00", "/queue?q=%", "/queue?q=" + strings.Repeat("x", 201)} {
		if response := b.request("GET", bad, nil); response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("malformed queue search returned %d", response.Code)
		}
	}
}

func TestQueueSearchCombinesWordsAndKeepsOrder(t *testing.T) {
	t.Parallel()
	queue := []store.QueueItem{
		{MediaID: 10, Title: "First Flight", Artist: "The Jazz Trio"},
		{MediaID: 20, Title: "First Steps", Artist: "Rock band"},
		{MediaID: 30, Title: "First Notes", URL: "https://music.example/jazz"},
	}
	filtered := filterQueue(queue, "  FIRST jazz ")
	if len(filtered) != 2 || filtered[0].MediaID != 10 || filtered[1].MediaID != 30 {
		t.Fatalf("literal word matching changed the order or membership: %v", filtered)
	}
}

func TestQueueMoveToTopFromSearchPreservesOtherPositions(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	alice := login(t, a, "alice")
	carol := login(t, a, "carol")
	for i := range 4 {
		id, err := a.store.Recommend(t.Context(), ids[1], ids[0], fmt.Sprintf("https://example.org/queue-track-%d", i), "Saved song")
		if err != nil {
			t.Fatal(err)
		}
		if err := a.store.React(t.Context(), ids[0], id, store.Reaction{Listening: "saved"}); err != nil {
			t.Fatal(err)
		}
	}
	queue, err := a.store.Queue(t.Context(), ids[0])
	if err != nil || len(queue) != 4 {
		t.Fatal(queue, err)
	}
	last := queue[3]
	query := strings.TrimPrefix(last.URL, "https://example.org/")
	if w := alice.request("GET", "/queue?q="+query, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Move to top") {
		t.Fatal("filtered queue did not offer to move the match to the top")
	}
	path := fmt.Sprintf("/queue/%d", last.MediaID)
	form := url.Values{"direction": {"first"}}
	if w := carol.request("POST", path, form); w.Code != http.StatusNotFound {
		t.Fatal("another member could reorder the track")
	}
	if w := alice.request("POST", path, form); w.Code != http.StatusSeeOther || w.Header().Get("Location") != fmt.Sprintf("/queue#song-%d", last.MediaID) {
		t.Fatal("did not return to the first track in the full queue", w.Code)
	}
	newOrder, err := a.store.Queue(t.Context(), ids[0])
	if err != nil || len(newOrder) != 4 || newOrder[0] != last {
		t.Fatal(newOrder, err)
	}
	for i, item := range newOrder[1:] {
		if item != queue[i] {
			t.Fatal("moving the last track changed the other tracks' order", newOrder)
		}
	}
}

func TestAddPrivateMusicToQueue(t *testing.T) {
	t.Parallel()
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
