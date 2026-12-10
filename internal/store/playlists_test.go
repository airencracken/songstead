// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
)

func TestPlaylistReorderAndEnqueueAreAtomic(t *testing.T) {
	t.Parallel()
	s, users := fixture(t)
	ctx := t.Context()
	playlist, err := s.NewPlaylist(ctx, users[0], "Queue test")
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"one", "two", "three"} {
		rec, err := s.ShareMusic(ctx, users[0], "https://music.example/"+slug, "", "track", slug, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddPlaylistItem(ctx, users[0], playlist, rec); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.Playlist(ctx, users[0], playlist)
	if err != nil || len(before.Items) != 3 {
		t.Fatal(before, err)
	}
	second := before.Items[1].RecommendationID
	first := before.Items[0].RecommendationID
	if _, err := s.db.Exec(fmt.Sprintf(`CREATE TRIGGER stop_move BEFORE UPDATE OF position ON playlist_items
	WHEN OLD.recommendation_id=%d BEGIN SELECT RAISE(ABORT,'fixture'); END`, first)); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePlaylistItem(ctx, users[0], playlist, second, first, "before"); err == nil {
		t.Fatal("failed reorder reported success")
	}
	after, err := s.Playlist(ctx, users[0], playlist)
	if err != nil || !slices.Equal(before.Items, after.Items) {
		t.Fatal("failed reorder changed playlist", after, err)
	}
	if _, err := s.db.Exec(fmt.Sprintf(`CREATE TRIGGER stop_queue BEFORE INSERT ON music_queue_order
	WHEN NEW.media_id=%d BEGIN SELECT RAISE(ABORT,'fixture'); END`, before.Items[2].MediaID)); err != nil {
		t.Fatal(err)
	}
	if err := s.QueuePlaylist(ctx, users[0], playlist); err == nil {
		t.Fatal("failed queue reported success")
	}
	queue, err := s.Queue(ctx, users[0])
	if err != nil || len(queue) != 0 {
		t.Fatal("failed queue changed listening status", queue, err)
	}
	if _, err := s.db.Exec("INSERT INTO playlists(owner_id,title,recipient_id,group_id) VALUES(?, '', ?, 1)", users[0], users[1]); err == nil {
		t.Fatal("schema accepts conflicting audiences or empty titles")
	}
	if _, err := s.db.Exec("UPDATE playlist_items SET position=-1 WHERE playlist_id=?", playlist); err == nil {
		t.Fatal("schema accepts negative positions")
	}
	if _, err := s.db.Exec("INSERT INTO playlist_items VALUES(?,?,?)", playlist, first, 99); err == nil {
		t.Fatal("schema accepts duplicate recommendations")
	}
}

func TestPlaylistMovesPreserveOtherTracks(t *testing.T) {
	t.Parallel()
	s, users := fixture(t)
	ctx := t.Context()
	list, err := s.NewPlaylist(ctx, users[0], "Shuffle")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range 5 {
		id, err := s.ShareMusic(ctx, users[0], "https://music.example/"+strconv.Itoa(i), "", "track", strconv.Itoa(i), "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		if err := s.AddPlaylistItem(ctx, users[0], list, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, track := range ids {
		for _, target := range ids {
			for _, direction := range []string{"before", "after"} {
				if track == target {
					continue
				}
				before, err := s.Playlist(ctx, users[0], list)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.MovePlaylistItem(ctx, users[0], list, track, target, direction); err != nil {
					t.Fatal(err)
				}
				after, err := s.Playlist(ctx, users[0], list)
				if err != nil {
					t.Fatal(err)
				}
				order := func(items []PlaylistItem) []int64 {
					var result []int64
					for _, item := range items {
						result = append(result, item.RecommendationID)
					}
					return result
				}
				a, b := order(before.Items), order(after.Items)
				x, y := slices.Index(b, track), slices.Index(b, target)
				if x < 0 || y < 0 || direction == "before" && x != y-1 || direction == "after" && x != y+1 {
					t.Fatal("moved track is in wrong position", direction, a, b)
				}
				orig := slices.DeleteFunc(a, func(id int64) bool { return id == track })
				rest := slices.DeleteFunc(b, func(id int64) bool { return id == track })
				if !slices.Equal(orig, rest) {
					t.Fatal("unrelated tracks moved", orig, rest)
				}
			}
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range cap(errs) {
		wg.Go(func() {
			errs <- s.AddPlaylistItem(ctx, users[0], list, ids[0])
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.Playlist(ctx, users[0], list)
	if err != nil || len(p.Items) != len(ids) {
		t.Fatal("concurrent add introduced a duplicate", p, err)
	}
}

func TestPlaylistArchiveExportsOnlyOwnedListsAndLinks(t *testing.T) {
	t.Parallel()
	s, users := fixture(t)
	ctx := t.Context()
	list, err := s.NewPlaylist(ctx, users[0], "Private recordings")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.Recommend(ctx, users[0], users[1], "https://music.example/track", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddPlaylistItem(ctx, users[0], list, rec); err != nil {
		t.Fatal(err)
	}
	const alternate = "https://music.example/alternate"
	if err := s.AddAlternateLink(ctx, users[0], rec, alternate); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePlaylist(ctx, users[0], list, "Private recordings", users[1], 0); err != nil {
		t.Fatal(err)
	}
	owner, err := s.Export(ctx, User{ID: users[0]})
	if err != nil || len(owner.Playlists) != 1 || !slices.Equal(owner.Playlists[0].RecommendationIDs, []int64{rec}) ||
		len(owner.AlternateLinks) != 1 || owner.AlternateLinks[0].URL != alternate {
		t.Fatal("owned playlist or alternate links missing from account backup", err)
	}
	recipient, err := s.Export(ctx, User{ID: users[1]})
	if err != nil || len(recipient.Playlists) != 0 || len(recipient.AlternateLinks) != 0 {
		t.Fatal("account archive exported someone else's playlist or link list", err)
	}
}
