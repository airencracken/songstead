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
