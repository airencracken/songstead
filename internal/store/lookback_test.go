// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// November 2026 in UTC.
var (
	lookStart = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix()
	lookEnd   = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()
)

func dated(t *testing.T, s *Store, id, at int64) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE recommendations SET created_at=? WHERE id=?", at, id); err != nil {
		t.Fatal(err)
	}
}

func lookIDs(items []Recommendation) []int64 {
	var ids []int64
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	slices.Sort(ids)
	return ids
}

func sorted(ids ...int64) []int64 {
	slices.Sort(ids)
	return ids
}

func TestLookBackAudiencesAndBoundaries(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	viewer, friend, other := u[0], u[1], u[2]
	band, err := s.SaveGroup(ctx, friend, 0, "Band", []int64{viewer})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.SaveGroup(ctx, friend, 0, "Closed", []int64{other})
	if err != nil {
		t.Fatal(err)
	}
	add := func(id int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		dated(t, s, id, lookStart+86400)
		return id
	}
	everyone := add(s.ShareMusic(ctx, friend, "https://example.org/everyone", "", "", "", ""))
	direct := add(s.Recommend(ctx, friend, viewer, "https://example.org/direct", ""))
	inBand := add(s.RecommendMusic(ctx, friend, 0, band, "https://example.org/band", "", "", "", ""))
	add(s.Recommend(ctx, friend, other, "https://example.org/to-someone-else", ""))
	add(s.RecommendMusic(ctx, friend, 0, closed, "https://example.org/closed", "", "", "", ""))
	add(s.ShareMusic(ctx, viewer, "https://example.org/mine", "", "", "", ""))
	add(s.SaveLabeledMusic(ctx, viewer, "https://example.org/personal", "", "", "", "", Labels{}))
	first := add(s.ShareMusic(ctx, other, "https://example.org/first-instant", "", "", "", ""))
	dated(t, s, first, lookStart)
	last := add(s.ShareMusic(ctx, other, "https://example.org/last-instant", "", "", "", ""))
	dated(t, s, last, lookEnd-1)
	before := add(s.ShareMusic(ctx, other, "https://example.org/before", "", "", "", ""))
	dated(t, s, before, lookStart-1)
	after := add(s.ShareMusic(ctx, other, "https://example.org/after", "", "", "", ""))
	dated(t, s, after, lookEnd)

	read := func(audience LookBackAudience) LookBack {
		t.Helper()
		lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd, Audience: audience})
		if err != nil {
			t.Fatal(err)
		}
		return lb
	}
	all := read(LookBackAudience{})
	if got, want := lookIDs(all.All), sorted(everyone, direct, inBand, first, last); !slices.Equal(got, want) {
		t.Fatal("month", got, want)
	}
	if all.Total != 5 || all.Friends != 2 {
		t.Fatal("summary", all.Total, all.Friends)
	}
	for audience, want := range map[LookBackAudience][]int64{
		{Kind: "everyone"}:             sorted(everyone, first, last),
		{Kind: "direct"}:               {direct},
		{Kind: "group", Group: band}:   {inBand},
		{Kind: "group", Group: closed}: nil,
	} {
		if got := lookIDs(read(audience).All); !slices.Equal(got, want) {
			t.Fatal(audience, got, want)
		}
	}
	// The previous and next months see the boundary posts.
	prev, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Unix(), End: lookStart})
	if err != nil || !slices.Equal(lookIDs(prev.All), []int64{before}) {
		t.Fatal("October", lookIDs(prev.All), err)
	}
	if found, err := s.HasLookBack(ctx, viewer, lookEnd, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Unix()); err != nil || !found {
		t.Fatal("December", found, err)
	}
	if found, err := s.HasLookBack(ctx, viewer, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix(), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Unix()); err != nil || found {
		t.Fatal("an empty month has a look back", found, err)
	}
	if first, err := s.FirstLookBack(ctx, viewer); err != nil || first != lookStart-1 {
		t.Fatal("first", first, err)
	}
	// Leaving a group takes its music out of every look back.
	if _, err := s.SaveGroup(ctx, friend, band, "Band", nil); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(lookIDs(read(LookBackAudience{}).All), inBand) {
		t.Fatal("a former member still sees group music")
	}
	// A suspended viewer sees nothing.
	if _, err := s.db.Exec("UPDATE users SET suspended=1 WHERE id=?", viewer); err != nil {
		t.Fatal(err)
	}
	if lb := read(LookBackAudience{}); lb.Total != 0 || len(lb.All) != 0 {
		t.Fatal("a suspended member read a look back")
	}
}

func TestLookBackKeepsPrivateStatePrivate(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	viewer, friend, other := u[0], u[1], u[2]
	shared, err := s.ShareMusic(ctx, other, "https://example.org/shared", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	liked, err := s.ShareMusic(ctx, other, "https://example.org/liked", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{shared, liked} {
		dated(t, s, id, lookStart+3600)
	}
	// The friend's private state and note must not reach the viewer.
	if err := s.React(ctx, friend, shared, Reaction{Listening: "saved", Note: "friend's secret note"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLiked(ctx, friend, shared, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLiked(ctx, viewer, liked, true); err != nil {
		t.Fatal(err)
	}
	lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lookIDs(lb.Kept), []int64{liked}) {
		t.Fatal("kept follows someone else's state", lookIDs(lb.Kept))
	}
	for _, item := range append(append(lb.All, lb.Kept...), lb.NewArtists...) {
		if item.PersonalNote != "" || (item.ID == shared && (item.Liked || item.Listening != "unheard")) {
			t.Fatal("another member's private state leaked", item)
		}
	}
	// The friend's own look back reflects only the friend.
	mine, err := s.LookBack(ctx, LookBackQuery{Viewer: friend, Start: lookStart, End: lookEnd})
	if err != nil || !slices.Equal(lookIDs(mine.Kept), []int64{shared}) {
		t.Fatal("friend's kept", lookIDs(mine.Kept), err)
	}
}

func TestLookBackTalkedFollowsSpoilerRules(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	viewer, friend, other := u[0], u[1], u[2]
	quiet, err := s.ShareMusic(ctx, friend, "https://example.org/quiet", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	busy, err := s.ShareMusic(ctx, friend, "https://youtu.be/dQw4w9WgXcQ", "", "track", "Busy", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{quiet, busy} {
		dated(t, s, id, lookStart+60)
	}
	tracks, err := s.Recordings(ctx, friend, busy)
	if err != nil || len(tracks) != 1 {
		t.Fatal(tracks, err)
	}
	if err := s.AddComment(ctx, other, quiet, "Nice"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddComment(ctx, other, busy, "Great"); err != nil {
		t.Fatal(err)
	}
	if err := s.Annotate(ctx, other, busy, tracks[0].ID, "drop at 1:00"); err != nil {
		t.Fatal(err)
	}
	if err := s.Annotate(ctx, other, busy, tracks[0].ID, "solo at 2:00"); err != nil {
		t.Fatal(err)
	}
	talked := func() ([]int64, []int) {
		lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		var counts []int
		for _, item := range lb.Talked {
			ids, counts = append(ids, item.ID), append(counts, item.Comments)
		}
		return ids, counts
	}
	if ids, counts := talked(); !slices.Equal(ids, []int64{busy, quiet}) || !slices.Equal(counts, []int{3, 1}) {
		t.Fatal("immediate", ids, counts)
	}
	if err := s.SetAnnotationMode(ctx, viewer, "hidden"); err != nil {
		t.Fatal(err)
	}
	// Hidden timestamped comments neither count nor reorder. Ties go newest first.
	dated(t, s, quiet, lookStart+120)
	if ids, counts := talked(); !slices.Equal(ids, []int64{quiet, busy}) || !slices.Equal(counts, []int{1, 1}) {
		t.Fatal("hidden", ids, counts)
	}
}

func TestLookBackNewArtists(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	viewer, friend, other := u[0], u[1], u[2]
	share := func(from int64, raw, artist string, at int64) int64 {
		t.Helper()
		id, err := s.ShareMusic(ctx, from, raw, "", "", "", artist)
		if err != nil {
			t.Fatal(err)
		}
		dated(t, s, id, at)
		return id
	}
	share(friend, "https://example.org/old", "Old Friends", lookStart-86400)
	share(viewer, "https://example.org/mine-old", "My Band", lookStart-86400)
	// A private post to someone else must not decide what is new to the viewer.
	hidden, err := s.RecommendMusic(ctx, friend, other, 0, "https://example.org/hidden", "", "", "", "Secret Band")
	if err != nil {
		t.Fatal(err)
	}
	dated(t, s, hidden, lookStart-86400)
	share(friend, "https://example.org/again", "OLD FRIENDS", lookStart+10)
	share(friend, "https://example.org/mine-again", "my band", lookStart+20)
	secret := share(friend, "https://example.org/secret", "Secret Band", lookStart+30)
	fresh := share(other, "https://example.org/fresh", "Fresh Face", lookStart+40)
	share(friend, "https://example.org/fresh-two", "fresh face", lookStart+50)
	share(friend, "https://example.org/no-artist", "", lookStart+60)
	lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd})
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, item := range lb.NewArtists {
		got = append(got, item.ID)
	}
	if !slices.Equal(got, []int64{secret, fresh}) {
		t.Fatal("new artists", got, []int64{secret, fresh})
	}
}

func TestLookBackPagination(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	for i := range 61 {
		id, err := s.ShareMusic(ctx, u[1], fmt.Sprintf("https://example.org/%d", i), "", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		dated(t, s, id, lookStart+int64(i))
	}
	first, err := s.LookBack(ctx, LookBackQuery{Viewer: u[0], Start: lookStart, End: lookEnd})
	if err != nil || len(first.All) != 50 || !first.HasMore || first.Total != 61 {
		t.Fatal(len(first.All), first.HasMore, first.Total, err)
	}
	second, err := s.LookBack(ctx, LookBackQuery{Viewer: u[0], Start: lookStart, End: lookEnd, Offset: 50})
	if err != nil || len(second.All) != 11 || second.HasMore {
		t.Fatal(len(second.All), second.HasMore, err)
	}
	seen := map[int64]bool{}
	for _, item := range append(first.All, second.All...) {
		if seen[item.ID] {
			t.Fatal("a recommendation appeared on two pages", item.ID)
		}
		seen[item.ID] = true
	}
	if first.All[0].CreatedAt < first.All[49].CreatedAt {
		t.Fatal("pages are not newest first")
	}
	// Exactly one page has nothing after it.
	if _, err := s.db.Exec("DELETE FROM recommendations WHERE id IN (SELECT id FROM recommendations ORDER BY id LIMIT 11)"); err != nil {
		t.Fatal(err)
	}
	full, err := s.LookBack(ctx, LookBackQuery{Viewer: u[0], Start: lookStart, End: lookEnd})
	if err != nil || len(full.All) != 50 || full.HasMore {
		t.Fatal("a single full page", len(full.All), full.HasMore, err)
	}
}

func TestLookBackRejectsBadQueries(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	for _, q := range []LookBackQuery{
		{Viewer: 0, Start: lookStart, End: lookEnd},
		{Viewer: u[0], Start: lookEnd, End: lookStart},
		{Viewer: u[0], Start: lookStart, End: lookStart},
		{Viewer: u[0], Start: -1, End: lookEnd},
		{Viewer: u[0], Start: lookStart, End: lookStart + 33*86400},
		{Viewer: u[0], Start: lookStart, End: lookEnd, Offset: -1},
		{Viewer: u[0], Start: lookStart, End: lookEnd, Offset: 100001},
		{Viewer: u[0], Start: lookStart, End: lookEnd, Audience: LookBackAudience{Kind: "group"}},
		{Viewer: u[0], Start: lookStart, End: lookEnd, Audience: LookBackAudience{Kind: "group", Group: -2}},
		{Viewer: u[0], Start: lookStart, End: lookEnd, Audience: LookBackAudience{Kind: "everyone' OR 1=1 --"}},
	} {
		if lb, err := s.LookBack(ctx, q); !errors.Is(err, ErrInvalid) || lb.Total != 0 {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if _, err := s.HasLookBack(ctx, u[0], lookEnd, lookStart); !errors.Is(err, ErrInvalid) {
		t.Error("reversed prompt month accepted", err)
	}
	if _, err := s.FirstLookBack(ctx, -1); !errors.Is(err, ErrInvalid) {
		t.Error("invalid viewer accepted", err)
	}
}

// A failure part way through returns no sections rather than a partial page.
func TestLookBackFailsWhole(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	id, err := s.ShareMusic(ctx, u[1], "https://example.org/x", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dated(t, s, id, lookStart)
	if _, err := s.db.Exec("ALTER TABLE media_artwork RENAME TO hidden_artwork"); err != nil {
		t.Fatal(err)
	}
	lb, err := s.LookBack(ctx, LookBackQuery{Viewer: u[0], Start: lookStart, End: lookEnd})
	if err == nil || lb.Total != 0 || lb.Friends != 0 || lb.All != nil {
		t.Fatal("a failed look back returned part of a page", lb, err)
	}
}

// Property: for random instances, the audiences partition the month, every
// page item falls inside the month, and paging covers the total exactly.
func TestLookBackPartitionProperty(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 2026))
	for round := range 4 {
		s, u := fixture(t)
		ctx := context.Background()
		g1, err := s.SaveGroup(ctx, u[1], 0, "One", []int64{u[0], u[2]})
		if err != nil {
			t.Fatal(err)
		}
		g2, err := s.SaveGroup(ctx, u[2], 0, "Two", []int64{u[1]})
		if err != nil {
			t.Fatal(err)
		}
		for i := range 40 + rng.IntN(60) {
			from := u[rng.IntN(3)]
			raw := fmt.Sprintf("https://example.org/%d/%d", round, i)
			var id int64
			switch rng.IntN(4) {
			case 0:
				id, err = s.ShareMusic(ctx, from, raw, "", "", "", "")
			case 1:
				to := u[rng.IntN(3)]
				if to == from {
					to = u[(slices.Index(u, from)+1)%3]
				}
				id, err = s.Recommend(ctx, from, to, raw, "")
			case 2:
				id, err = s.RecommendMusic(ctx, u[1], 0, g1, raw, "", "", "", "")
			default:
				id, err = s.RecommendMusic(ctx, u[2], 0, g2, raw, "", "", "", "")
			}
			if err != nil {
				t.Fatal(err)
			}
			dated(t, s, id, lookStart-5*86400+rng.Int64N(40*86400))
		}
		for _, viewer := range u {
			whole, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd})
			if err != nil {
				t.Fatal(err)
			}
			parts := 0
			for _, audience := range []LookBackAudience{{Kind: "everyone"}, {Kind: "direct"}, {Kind: "group", Group: g1}, {Kind: "group", Group: g2}} {
				lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd, Audience: audience})
				if err != nil {
					t.Fatal(err)
				}
				parts += lb.Total
			}
			if parts != whole.Total {
				t.Fatalf("round %d viewer %d: audiences sum to %d, total %d", round, viewer, parts, whole.Total)
			}
			paged := 0
			for offset := 0; ; offset += 50 {
				lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: lookStart, End: lookEnd, Offset: offset})
				if err != nil {
					t.Fatal(err)
				}
				for _, item := range lb.All {
					if item.CreatedAt < lookStart || item.CreatedAt >= lookEnd || item.SenderID == viewer {
						t.Fatal("an item outside the month or from the viewer", item)
					}
					if _, err := s.Recommendation(ctx, viewer, item.ID); err != nil {
						t.Fatal("an item the viewer cannot open", item.ID, err)
					}
				}
				paged += len(lb.All)
				if !lb.HasMore {
					break
				}
			}
			if paged != whole.Total {
				t.Fatalf("pages hold %d of %d", paged, whole.Total)
			}
		}
	}
}
