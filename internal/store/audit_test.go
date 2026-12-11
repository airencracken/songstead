// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Regression tests for the December 2026 audit. The scale test measures the
// same paths with realistic volumes (see scale_test.go).

func TestGroupsRejectUnknownAndSuspendedMembers(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	if _, err := s.SaveGroup(ctx, u[0], 0, "Pals", []int64{u[1], 999999}); !errors.Is(err, ErrInvalid) {
		t.Fatal("an unknown member was not refused:", err)
	}
	if _, err := s.db.Exec("UPDATE users SET suspended=1 WHERE id=?", u[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGroup(ctx, u[0], 0, "Pals", []int64{u[1], u[2]}); !errors.Is(err, ErrInvalid) {
		t.Fatal("a suspended member was not refused:", err)
	}
	var groups int
	if err := s.db.QueryRow("SELECT count(*) FROM groups").Scan(&groups); err != nil || groups != 0 {
		t.Fatal("a refused group was partly saved", groups, err)
	}
	id, err := s.SaveGroup(ctx, u[0], 0, "Pals", []int64{u[1]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGroup(ctx, u[0], id, "Renamed", []int64{u[1], -4}); !errors.Is(err, ErrInvalid) {
		t.Fatal("a negative member was not refused:", err)
	}
	members, err := s.GroupMembers(ctx, u[0], id)
	if err != nil || !slices.Equal(members, []int64{u[0], u[1]}) {
		t.Fatal("a refused update changed the group", members, err)
	}
	var name string
	if err := s.db.QueryRow("SELECT name FROM groups WHERE id=?", id).Scan(&name); err != nil || name != "Pals" {
		t.Fatal("a refused update renamed the group", name, err)
	}
}

func TestSharingParametersKeepOneSong(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	first, err := s.ShareMusic(ctx, u[0], "https://soundcloud.com/artist/track?si=abc123&utm_source=clipboard&utm_medium=text", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ShareMusic(ctx, u[1], "https://m.soundcloud.com/artist/track?si=zzz999", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Recommendation(ctx, u[2], first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Recommendation(ctx, u[2], second)
	if err != nil {
		t.Fatal(err)
	}
	if a.MediaID != b.MediaID {
		t.Fatal("two shares of one track became different songs", a.MediaID, b.MediaID)
	}
	if b.URL != "https://m.soundcloud.com/artist/track?si=zzz999" {
		t.Fatal("the submitted link was not kept for the post", b.URL)
	}
	// A parameter that selects music keeps songs apart.
	album, err := s.ShareMusic(ctx, u[0], "https://music.apple.com/us/album/name/123?i=1&ls=1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	track, err := s.ShareMusic(ctx, u[0], "https://music.apple.com/us/album/name/123?i=2&ls=1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.Recommendation(ctx, u[0], album)
	d, _ := s.Recommendation(ctx, u[0], track)
	if c.MediaID == d.MediaID {
		t.Fatal("different Apple Music tracks merged")
	}
}

func TestMigrationRekeysSharedLinksWithoutMerging(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	alice, err := s.CreateUser(ctx, "alice", "a-long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	// Rows as schema 15 stored them. Rows 1 and 2 are two shares of one track
	// with their sharing parameters in the key: only the first can take the new
	// key. Row 4 already owns the new key of row 5, which has no other place to
	// go, and row 5's recording must stay with it rather than move alone.
	for i, row := range []struct {
		raw, provider string
		recording     bool
	}{
		{"https://soundcloud.com/a/b?si=one", "soundcloud", true},
		{"https://soundcloud.com/a/b?si=two", "soundcloud", true},
		{"https://example.org/song?si=keep", "unknown", true},
		{"https://soundcloud.com/c/d", "soundcloud", false},
		{"https://soundcloud.com/c/d?si=x", "soundcloud", true},
	} {
		if _, err := s.db.Exec("INSERT INTO media(id,original_url,provider,title,canonical_key,kind) VALUES(?,?,?,?,?,'track')", i+1, row.raw, row.provider, "Song", row.raw); err != nil {
			t.Fatal(err)
		}
		if row.recording {
			if _, err := s.db.Exec("INSERT INTO recordings(canonical_key,url,title) VALUES(?,?,'Song')", row.raw, row.raw); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.db.Exec("INSERT INTO recommendations(id,media_id,sender_id,created_at,visibility) VALUES(?,?,?,1,'members')", i+1, i+1, alice); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("INSERT INTO recommendation_destinations VALUES(?,?)", i+1, alice); err != nil {
			t.Fatal(err)
		}
	}
	undoJoinRequests(t, s.db)
	if _, err := s.db.Exec("DROP INDEX recommendations_media; DROP INDEX music_states_listening; DROP INDEX group_members_user; DROP INDEX recommendations_group; DROP INDEX comments_author; DROP INDEX recommendations_created; PRAGMA user_version=15"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	keys := map[int64]string{}
	rows, err := s.db.Query("SELECT id,canonical_key FROM media ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			t.Fatal(err)
		}
		keys[id] = key
	}
	_ = rows.Close()
	if keys[1] != "https://soundcloud.com/a/b" || keys[2] != "https://soundcloud.com/a/b?si=two" || keys[3] != "https://example.org/song?si=keep" || keys[4] != "https://soundcloud.com/c/d" || keys[5] != "https://soundcloud.com/c/d?si=x" {
		t.Fatal("unexpected keys after migration", keys)
	}
	var recordings []string
	rows, err = s.db.Query("SELECT canonical_key FROM recordings ORDER BY canonical_key")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		recordings = append(recordings, key)
	}
	_ = rows.Close()
	if !slices.Equal(recordings, []string{"https://example.org/song?si=keep", "https://soundcloud.com/a/b", "https://soundcloud.com/a/b?si=two", "https://soundcloud.com/c/d?si=x"}) {
		t.Fatal("recordings were not re-keyed with their music", recordings)
	}
	for _, index := range []string{"recommendations_media", "music_states_listening", "group_members_user", "recommendations_group", "comments_author", "recommendations_created"} {
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='index' AND name=?", index).Scan(&n); err != nil || n != 1 {
			t.Fatal("schema 16 index missing", index, err)
		}
	}
	// A new share of the track reaches the re-keyed song.
	id, err := s.ShareMusic(ctx, alice, "https://soundcloud.com/a/b?si=three", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Recommendation(ctx, alice, id)
	if err != nil || item.MediaID != 1 {
		t.Fatal("a new share did not reach the existing song", item.MediaID, err)
	}
}

func TestCommentTimestampsAttachToTheirComments(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	id, err := s.ShareMusic(ctx, u[0], "https://youtu.be/dQw4w9WgXcQ", "", "track", "Song", "")
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := s.Recordings(ctx, u[0], id)
	if err != nil || len(tracks) != 1 {
		t.Fatal(tracks, err)
	}
	bodies := []string{"intro at 0:05 and bridge at 1:10", "no timestamp here", "outro at 3:00"}
	for _, body := range bodies {
		if err := s.Annotate(ctx, u[1], id, tracks[0].ID, body); err != nil {
			t.Fatal(err)
		}
	}
	// Another recommendation's timestamps must not attach here.
	other, err := s.ShareMusic(ctx, u[0], "https://youtu.be/aaaaaaaaaaa", "", "track", "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	otherTracks, err := s.Recordings(ctx, u[0], other)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Annotate(ctx, u[1], other, otherTracks[0].ID, "elsewhere at 0:30"); err != nil {
		t.Fatal(err)
	}
	comments, err := s.Comments(ctx, u[2], id)
	if err != nil || len(comments) != 3 {
		t.Fatal(comments, err)
	}
	var seconds [][]int
	for _, c := range comments {
		var list []int
		for _, o := range c.Offsets {
			if o.RecordingID != tracks[0].ID {
				t.Fatal("offset from another recording", o)
			}
			list = append(list, o.Seconds)
		}
		seconds = append(seconds, list)
	}
	if fmt.Sprint(seconds) != "[[5 70] [] [180]]" {
		t.Fatal("timestamps attached to the wrong comments", seconds)
	}
	if comments[1].RecordingID != 0 || comments[0].RecordingID != tracks[0].ID {
		t.Fatal("recording IDs follow offsets", comments)
	}
}

func TestQueueMovesWriteOnlyShiftedSongs(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	for i := range 5 {
		id, err := s.Recommend(ctx, u[1], u[0], fmt.Sprintf("https://example.org/%d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.React(ctx, u[0], id, Reaction{Listening: "saved"}); err != nil {
			t.Fatal(err)
		}
	}
	queue, err := s.Queue(ctx, u[0])
	if err != nil || len(queue) != 5 {
		t.Fatal(queue, err)
	}
	// The first move ranks every song.
	if err := s.MoveQueue(ctx, u[0], queue[4].MediaID, QueueFirst); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TABLE writes(media_id INTEGER);
CREATE TRIGGER count_rank_updates AFTER UPDATE ON music_queue_order BEGIN INSERT INTO writes VALUES(NEW.media_id); END;
CREATE TRIGGER count_rank_inserts AFTER INSERT ON music_queue_order BEGIN INSERT INTO writes VALUES(NEW.media_id); END;`); err != nil {
		t.Fatal(err)
	}
	ranked, err := s.Queue(ctx, u[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveQueue(ctx, u[0], ranked[2].MediaID, QueueDown); err != nil {
		t.Fatal(err)
	}
	var written []int64
	rows, err := s.db.Query("SELECT media_id FROM writes ORDER BY media_id")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		written = append(written, id)
	}
	_ = rows.Close()
	want := []int64{ranked[2].MediaID, ranked[3].MediaID}
	slices.Sort(want)
	if !slices.Equal(written, want) {
		t.Fatal("a one-step move rewrote other songs", written, want)
	}
	after, err := s.Queue(ctx, u[0])
	if err != nil {
		t.Fatal(err)
	}
	order := func(q []QueueItem) []int64 {
		var ids []int64
		for _, item := range q {
			ids = append(ids, item.MediaID)
		}
		return ids
	}
	expected := order(ranked)
	expected[2], expected[3] = expected[3], expected[2]
	if !slices.Equal(order(after), expected) {
		t.Fatal("the move produced the wrong order", order(after), expected)
	}
}

// Each source of the shelf and history must still reach the viewer now that
// those views read indexed candidates.
func TestShelfAndHistoryKeepEverySource(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	ctx := context.Background()
	viewer, friend, other := u[0], u[1], u[2]
	group, err := s.SaveGroup(ctx, friend, 0, "Band", []int64{viewer})
	if err != nil {
		t.Fatal(err)
	}
	direct, err := s.Recommend(ctx, friend, viewer, "https://example.org/direct", "")
	if err != nil {
		t.Fatal(err)
	}
	inGroup, err := s.RecommendMusic(ctx, friend, 0, group, "https://example.org/group", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sent, err := s.Recommend(ctx, viewer, friend, "https://example.org/sent", "")
	if err != nil {
		t.Fatal(err)
	}
	// Sending normally records your own listening state too; data from early
	// releases may lack it, so history must not depend on it.
	if _, err := s.db.Exec("DELETE FROM music_states WHERE user_id=? AND media_id=(SELECT media_id FROM recommendations WHERE id=?)", viewer, sent); err != nil {
		t.Fatal(err)
	}
	saved, err := s.ShareMusic(ctx, friend, "https://example.org/saved", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.React(ctx, viewer, saved, Reaction{Listening: "saved"}); err != nil {
		t.Fatal(err)
	}
	talked, err := s.ShareMusic(ctx, friend, "https://example.org/talked", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddComment(ctx, viewer, talked, "Nice"); err != nil {
		t.Fatal(err)
	}
	untouched, err := s.ShareMusic(ctx, friend, "https://example.org/untouched", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := s.Recommend(ctx, friend, other, "https://example.org/hidden", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := func(history bool) []int64 {
		var views [2][]int64
		// The recommendations view and the music view (one row per song here)
		// must agree; the music view ranks songs in a separate subquery.
		for i, grouped := range []bool{false, true} {
			list, err := s.Browse(ctx, viewer, history, Filter{GroupByMusic: grouped}, 100, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range list {
				views[i] = append(views[i], item.ID)
			}
			slices.Sort(views[i])
		}
		if !slices.Equal(views[0], views[1]) {
			t.Fatal("music view differs", views)
		}
		return views[0]
	}
	shelf := []int64{direct, inGroup}
	slices.Sort(shelf)
	if got := ids(false); !slices.Equal(got, shelf) {
		t.Fatal("shelf", got, shelf)
	}
	history := []int64{direct, inGroup, sent, saved, talked}
	slices.Sort(history)
	if got := ids(true); !slices.Equal(got, history) {
		t.Fatal("history", got, history)
	}
	for _, id := range []int64{untouched, hidden} {
		if slices.Contains(ids(true), id) {
			t.Fatal("history included", id)
		}
	}
	// Leaving the group removes its music from both views.
	if _, err := s.SaveGroup(ctx, friend, group, "Band", nil); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(ids(false), inGroup) || slices.Contains(ids(true), inGroup) {
		t.Fatal("group music stayed after leaving")
	}
}

// The read paths measured by the scale test must keep using their indexes.
func TestReadPathsUseIndexes(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "songstead.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	// A tenth of the scale data gives SQLite realistic statistics quickly.
	u := seedScale(t, s, time.Now(), 10)
	plan := func(query string, args ...any) string {
		t.Helper()
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			out = append(out, detail)
		}
		return strings.Join(out, "\n")
	}
	queue := plan(queueQuery, queueArgs(u[0])...)
	if !strings.Contains(queue, "music_states_listening") || !strings.Contains(queue, "recommendations_media") {
		t.Fatal("the queue no longer starts from the member's saved songs:\n" + queue)
	}
	for name, view := range map[string]struct {
		history bool
		filter  Filter
	}{
		"shelf":   {false, Filter{GroupByMusic: true}},
		"history": {true, Filter{GroupByMusic: true}},
		"liked":   {false, Filter{Liked: true, GroupByMusic: true}},
		"recent":  {false, Filter{Recent: true, GroupByMusic: true, UsePreferences: true}},
	} {
		query, args, err := s.browseQuery(ctx, u[0], view.history, view.filter, 51, 0)
		if err != nil {
			t.Fatal(err)
		}
		got := plan(query, args...)
		for _, line := range strings.Split(got, "\n") {
			// Recent reads its partial index in order; JSON label lists are
			// small virtual tables. Anything else scanned is a regression.
			scan := strings.HasPrefix(line, "SCAN ") && !strings.Contains(line, "VIRTUAL TABLE") && !strings.Contains(line, "USING INDEX recommendations_recent")
			if scan || strings.Contains(line, "AUTOMATIC") {
				t.Fatalf("%s scans a table or builds a temporary index (%s):\n%s", name, line, got)
			}
		}
	}
}
