// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/comfylib/token"
	"github.com/airencracken/songstead/internal/apikeys"
)

func forYou(t *testing.T, s *Store, viewer int64) []ForYou {
	t.Helper()
	list, _, err := s.ForYou(t.Context(), viewer, 100, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func kinds(list []ForYou) []string {
	out := []string{}
	for _, item := range list {
		out = append(out, fmt.Sprintf("%s %d", item.Kind, item.ID))
	}
	slices.Sort(out)
	return out
}

func wantForYou(t *testing.T, s *Store, viewer int64, when string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := kinds(forYou(t, s, viewer)); !slices.Equal(got, append([]string{}, want...)) {
		t.Fatalf("%s: %v, want %v", when, got, want)
	}
}

func lastComment(t *testing.T, s *Store) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow("SELECT max(id) FROM comments").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func sendMusic(t *testing.T, s *Store, from, to, group int64, link, note string) int64 {
	t.Helper()
	id, err := s.RecommendMusic(t.Context(), from, to, group, link, note, "track", "Porchlight song", "Demo artist")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestForYouSongsLeaveWithTheListeningStatus(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	sharedCommentMusic(t, s, u[2]) // shared with everyone, so sent to nobody
	song := sendMusic(t, s, u[1], u[0], 0, "https://music.example/one", "Play it loud")
	mine := fmt.Sprintf("song %d", song)
	for range 3 {
		wantForYou(t, s, u[0], "asking", mine)
	}
	var states int
	if err := s.db.QueryRow("SELECT count(*) FROM music_states WHERE user_id=?", u[0]).Scan(&states); err != nil || states != 0 {
		t.Fatal("asking wrote a listening status", states, err)
	}
	item := forYou(t, s, u[0])[0]
	if item.From != "bobby" || item.Text != "Play it loud" || item.Title != "Porchlight song" || item.Artist != "Demo artist" || item.RecommendationID != song || item.Group != "" {
		t.Fatalf("%+v", item)
	}
	if err := s.React(t.Context(), u[1], song, Reaction{Listening: "unheard"}); err != nil {
		t.Fatal(err)
	}
	wantForYou(t, s, u[1], "the sender")
	wantForYou(t, s, u[2], "somebody else")
	if err := s.SetLiked(t.Context(), u[0], song, true); err != nil {
		t.Fatal(err)
	}
	wantForYou(t, s, u[0], "a like is not listening", mine)
	for _, status := range []string{"saved", "listened", "dismissed", "explored", "revisit"} {
		if err := s.React(t.Context(), u[0], song, Reaction{Listening: status}); err != nil {
			t.Fatal(err)
		}
		wantForYou(t, s, u[0], status)
	}
	// Sent again later, it carries new words, so it waits again.
	again := sendMusic(t, s, u[2], u[0], 0, "https://music.example/one", "You need this")
	if _, err := s.db.Exec("UPDATE recommendations SET created_at=created_at+5 WHERE id=?", again); err != nil {
		t.Fatal(err)
	}
	wantForYou(t, s, u[0], "sent again", fmt.Sprintf("song %d", again))
}

func TestForYouGroupsAnswersAndAge(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	group, err := s.SaveGroup(t.Context(), u[1], 0, "Kitchen band", []int64{u[0]})
	if err != nil {
		t.Fatal(err)
	}
	gift := sendMusic(t, s, u[1], 0, group, "https://music.example/group", "For all of us")
	list := forYou(t, s, u[0])
	if len(list) != 1 || list[0].Group != "Kitchen band" || list[0].ID != gift {
		t.Fatalf("group %+v", list)
	}
	wantForYou(t, s, u[2], "outside the group")
	if err := s.AddComment(t.Context(), u[0], gift, "Lovely"); err != nil {
		t.Fatal(err)
	}
	wantForYou(t, s, u[0], "after commenting on it")
	wantForYou(t, s, u[1], "the sender of a group song", fmt.Sprintf("comment %d", lastComment(t, s)))

	private := sendMusic(t, s, u[1], u[0], 0, "https://music.example/private", "")
	now := time.Now()
	for want, age := range []time.Duration{ForYouSongAge + time.Minute, ForYouSongAge - time.Minute} {
		if _, err := s.db.Exec("UPDATE recommendations SET created_at=? WHERE id=?", now.Add(-age).Unix(), private); err != nil {
			t.Fatal(err)
		}
		if got := forYou(t, s, u[0]); len(got) != want {
			t.Fatalf("a song sent %s ago: %+v", age, got)
		}
	}
}

func TestForYouCommentsLeaveWithAnAnswer(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := t.Context()
	shared := sharedCommentMusic(t, s, u[0])
	other := sharedCommentMusic(t, s, u[2])
	add := func(author, id int64, body string) string {
		t.Helper()
		if err := s.AddComment(ctx, author, id, body); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("comment %d", lastComment(t, s))
	}
	first := add(u[1], shared, "This one stayed with me")
	add(u[1], other, "Not on Alice's song")
	second := add(u[2], shared, "And me")
	for range 2 {
		wantForYou(t, s, u[0], "asking", first, second)
	}
	add(u[0], other, "On another song")
	wantForYou(t, s, u[0], "an answer elsewhere", first, second)
	add(u[0], shared, "Thank you both")
	wantForYou(t, s, u[0], "after an answer")
	third := add(u[1], shared, "Any time")
	wantForYou(t, s, u[0], "a newer comment", third)
	for want, age := range []time.Duration{ForYouCommentAge + time.Minute, ForYouCommentAge - time.Minute} {
		if _, err := s.db.Exec("UPDATE comments SET created_at=?", time.Now().Add(-age).Unix()); err != nil {
			t.Fatal(err)
		}
		if got := forYou(t, s, u[0]); len(got) != want {
			t.Fatalf("a comment written %s ago: %+v", age, got)
		}
	}
	add(u[0], shared, "Good night")
	// In a private send, the sender's reply is written to the recipient.
	gift := sendMusic(t, s, u[1], u[0], 0, "https://music.example/gift", "")
	add(u[0], gift, "Where is this from?")
	add(u[1], gift, "A tape in the attic")
	wantForYou(t, s, u[0], "the sender's answer", fmt.Sprintf("answer %d", lastComment(t, s)))
	wantForYou(t, s, u[2], "a private conversation", "comment 2", "comment 4") // both on the song this member shared
}

// A comment the spoiler preference hides is not given away here.
func TestForYouKeepsSpoilersHidden(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	shared := sharedCommentMusic(t, s, u[0])
	if err := s.AddComment(t.Context(), u[1], shared, "The key change at 2:43"); err != nil {
		t.Fatal(err)
	}
	comment := fmt.Sprintf("comment %d", lastComment(t, s))
	for mode, want := range map[string][]string{"immediate": {comment}, "spoiler-free": nil, "hidden": nil} {
		if err := s.SetAnnotationMode(t.Context(), u[0], mode); err != nil {
			t.Fatal(err)
		}
		wantForYou(t, s, u[0], mode, want...)
	}
}

// Whatever members send, everybody sees only what somebody else sent or
// wrote where they can see it, newest first and never more than asked.
func TestForYouProperty(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	random := rand.New(rand.NewPCG(7, 8))
	group, err := s.SaveGroup(t.Context(), u[0], 0, "Two of us", []int64{u[1]})
	if err != nil {
		t.Fatal(err)
	}
	var songs []int64
	for step := range 150 {
		from, to := u[random.IntN(3)], u[random.IntN(3)]
		link := fmt.Sprintf("https://music.example/%d", random.IntN(12))
		switch action := random.IntN(6); {
		case action == 0 && from != u[2]:
			songs = append(songs, sendMusic(t, s, from, 0, group, link, fmt.Sprint("note ", step)))
		case action == 1 && from != to:
			songs = append(songs, sendMusic(t, s, from, to, 0, link, fmt.Sprint("note ", step)))
		case action == 2:
			songs = append(songs, sharedCommentMusic(t, s, from))
		case action == 3 && len(songs) > 0:
			err := s.React(t.Context(), from, songs[random.IntN(len(songs))], Reaction{Listening: "listened"})
			if err != nil && !errors.Is(err, ErrMissing) {
				t.Fatal(err)
			}
		case len(songs) > 0:
			err := s.AddComment(t.Context(), from, songs[random.IntN(len(songs))], fmt.Sprint("comment ", step))
			if err != nil && !errors.Is(err, ErrMissing) {
				t.Fatal(err)
			}
		}
		for i, viewer := range u {
			list := forYou(t, s, viewer)
			for n, item := range list {
				if _, err := s.Recommendation(t.Context(), viewer, item.RecommendationID); err != nil {
					t.Fatalf("step %d: %+v is not visible: %v", step, item, err)
				}
				if item.From == []string{"alice", "bobby", "carol"}[i] || (n > 0 && item.CreatedAt > list[n-1].CreatedAt) {
					t.Fatalf("step %d: %+v", step, list)
				}
			}
			for _, limit := range []int{1, 3, max(1, len(list))} {
				short, more, err := s.ForYou(t.Context(), viewer, limit, time.Now())
				if err != nil || !slices.Equal(short, list[:min(limit, len(list))]) || more != (len(list) > limit) {
					t.Fatalf("limit %d of %d: %d, %v, %v", limit, len(list), len(short), more, err)
				}
			}
		}
	}
	for _, bad := range [][2]int64{{0, 5}, {u[0], 0}, {u[0], 101}, {-1, 5}} {
		if _, _, err := s.ForYou(t.Context(), bad[0], int(bad[1]), time.Now()); !errors.Is(err, ErrInvalid) {
			t.Error(bad, err)
		}
	}
}

// Keys made before this release keep what their owners approved.
func TestKeyTermsMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.CreateUser(t.Context(), "alice", "a-long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	old := apikeys.Generate()
	if _, err := s.CreateAPIKey(t.Context(), user, "Before", old.Prefix, old.Hash, apikeys.Scopes.All()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("ALTER TABLE api_keys DROP COLUMN terms; PRAGMA user_version=18"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	key, _, err := s.APIKeyByPrefix(t.Context(), old.Prefix)
	if err != nil || key.Terms != 1 || !key.QueueOnly() || token.Hash(old.Full) != key.Hash {
		t.Fatalf("%+v %v", key, err)
	}
	next := apikeys.Generate()
	if _, err := s.CreateAPIKey(t.Context(), user, "After", next.Prefix, next.Hash, apikeys.Scopes.All()); err != nil {
		t.Fatal(err)
	}
	keys, err := s.APIKeys(t.Context(), user)
	if err != nil || len(keys) != 2 || keys[0].QueueOnly() || !keys[1].QueueOnly() {
		t.Fatalf("%+v %v", keys, err)
	}
	if _, err := s.db.Exec("UPDATE api_keys SET terms=0"); err == nil || !strings.Contains(err.Error(), "CHECK") {
		t.Fatal("the table accepted terms 0", err)
	}
}
