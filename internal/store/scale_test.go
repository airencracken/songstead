// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scale data shape: about 20,000 recommendations, 20,000 comments and 20,000
// private music states across 50 members, with mixed audiences.
const (
	scaleMembers         = 50
	scaleGroups          = 10
	scaleMedia           = 8000
	scaleRecommendations = 20000
	scaleComments        = 20000
	scaleStatesPerMember = 400
)

// seedScale fills a store with deterministic data. It writes rows directly in
// one transaction so the test measures reads rather than bcrypt and fixtures.
// divisor shrinks every volume except the member count, for quicker tests.
// It returns the member IDs; members[0] is the viewer used for timings.
func seedScale(t testing.TB, s *Store, now time.Time, divisor int) []int64 {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(20261209, 50))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	members := make([]int64, scaleMembers)
	for i := range members {
		members[i] = int64(i + 1)
		exec(`INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?,?,?)`, members[i], fmt.Sprintf("member%02d", i), "unused", now.Unix())
	}
	groupMembers := map[int64][]int64{}
	for g := 1; g <= scaleGroups; g++ {
		owner := members[rng.IntN(scaleMembers)]
		exec(`INSERT INTO groups(id,owner_id,name) VALUES(?,?,?)`, g, owner, fmt.Sprintf("Group %d", g))
		set := map[int64]bool{owner: true}
		for len(set) < 8 {
			set[members[rng.IntN(scaleMembers)]] = true
		}
		// The viewer belongs to three groups.
		if g <= 3 {
			set[members[0]] = true
		}
		for u := range set {
			exec(`INSERT INTO group_members(group_id,user_id) VALUES(?,?)`, g, u)
			groupMembers[int64(g)] = append(groupMembers[int64(g)], u)
		}
	}
	words := []string{"morning", "garden", "river", "echo", "velvet", "static", "harbor", "lantern", "meadow", "neon", "orbit", "paper", "quiet", "rust", "summer", "tide"}
	mediaCount, recommendationCount, commentCount, statesPerMember := scaleMedia/divisor, scaleRecommendations/divisor, scaleComments/divisor, scaleStatesPerMember/divisor
	for m := 1; m <= mediaCount; m++ {
		title := words[rng.IntN(len(words))] + " " + words[rng.IntN(len(words))] + fmt.Sprintf(" %d", m)
		artist := fmt.Sprintf("Artist %d", rng.IntN(1500))
		exec(`INSERT INTO media(id,original_url,provider,title,artist,canonical_key,kind) VALUES(?,?,?,?,?,?,?)`,
			m, fmt.Sprintf("https://music.example/%d", m), "unknown", title, artist, fmt.Sprintf("scale:%d", m), "track")
	}
	genres := []string{"Folk", "Jazz", "Ambient", "Rock", "Soul", "Electronic"}
	span := int64(400 * 24 * 3600)
	for r := 1; r <= recommendationCount; r++ {
		sender := members[rng.IntN(scaleMembers)]
		created := now.Unix() - span + int64(r)*span/int64(recommendationCount)
		mid := 1 + rng.IntN(mediaCount)
		recipient := sender
		visibility := "private"
		var group any
		switch roll := rng.IntN(10); {
		case roll < 4:
			visibility = "members"
		case roll < 8:
			for recipient == sender {
				recipient = members[rng.IntN(scaleMembers)]
			}
		default:
			g := int64(1 + rng.IntN(scaleGroups))
			group = g
			sender = groupMembers[g][rng.IntN(len(groupMembers[g]))]
			recipient = sender
		}
		exec(`INSERT INTO recommendations(id,media_id,sender_id,note,created_at,group_id,source_url,visibility) VALUES(?,?,?,?,?,?,?,?)`,
			r, mid, sender, "A note about "+words[rng.IntN(len(words))], created, group, fmt.Sprintf("https://music.example/%d", mid), visibility)
		exec(`INSERT INTO recommendation_destinations(recommendation_id,user_id) VALUES(?,?)`, r, recipient)
		if rng.IntN(2) == 0 {
			genre := genres[rng.IntN(len(genres))]
			tag := words[rng.IntN(len(words))]
			exec(`INSERT INTO recommendation_labels VALUES(?,?,?,?,?)`, r, genre, strings.ToLower(genre), `["`+tag+`"]`, `["`+tag+`"]`)
		}
	}
	for c := 1; c <= commentCount; c++ {
		rec := 1 + rng.IntN(recommendationCount)
		var created int64
		if err := tx.QueryRowContext(ctx, `SELECT created_at FROM recommendations WHERE id=?`, rec).Scan(&created); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO comments(id,recommendation_id,author_id,body,created_at) VALUES(?,?,?,?,?)`,
			c, rec, members[rng.IntN(scaleMembers)], "Lovely "+words[rng.IntN(len(words))]+" moment", created+int64(rng.IntN(86400)))
	}
	states := []string{"saved", "revisit", "listened", "listened", "unheard", "dismissed", "explored"}
	for _, u := range members {
		picked := map[int]bool{}
		position := 0
		for len(picked) < statesPerMember {
			mid := 1 + rng.IntN(mediaCount)
			if picked[mid] {
				continue
			}
			picked[mid] = true
			listening := states[rng.IntN(len(states))]
			exec(`INSERT INTO music_states(media_id,user_id,listening,updated_at,liked) VALUES(?,?,?,?,?)`, mid, u, listening, now.Unix()-int64(rng.IntN(int(span))), rng.IntN(3) == 0)
			if (listening == "saved" || listening == "revisit") && rng.IntN(2) == 0 {
				exec(`INSERT INTO music_queue_order(media_id,user_id,position) VALUES(?,?,?)`, mid, u, position)
				position++
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	return members
}

type scaleTiming struct {
	name   string
	median time.Duration
	rows   int
}

func measure(t *testing.T, name string, runs int, fn func() (int, error)) scaleTiming {
	t.Helper()
	var times []time.Duration
	rows := 0
	for range runs {
		start := time.Now()
		n, err := fn()
		times = append(times, time.Since(start))
		if err != nil {
			t.Fatal(name, err)
		}
		rows = n
	}
	slices.Sort(times)
	return scaleTiming{name: name, median: times[len(times)/2], rows: rows}
}

// TestScaleReadPaths times the read paths members use most against a
// realistic instance. It is slow, so it runs only on demand:
//
//	SONGSTEAD_SCALE=1 go test ./internal/store -run TestScaleReadPaths -v
//
// Set SONGSTEAD_SCALE_KEEP to a directory to keep the database for EXPLAIN
// QUERY PLAN inspection with the sqlite3 shell.
func TestScaleReadPaths(t *testing.T) {
	if os.Getenv("SONGSTEAD_SCALE") == "" {
		t.Skip("set SONGSTEAD_SCALE=1 to run the scale test")
	}
	dir := t.TempDir()
	if keep := os.Getenv("SONGSTEAD_SCALE_KEEP"); keep != "" {
		dir = keep
	}
	s, err := Open(filepath.Join(dir, "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Now()
	start := time.Now()
	members := seedScale(t, s, now, 1)
	t.Logf("seeded in %s", time.Since(start).Round(time.Millisecond))
	ctx := context.Background()
	viewer := members[0]
	count := func(list []Recommendation, err error) (int, error) { return len(list), err }
	budget := 250 * time.Millisecond
	if raw := os.Getenv("SONGSTEAD_SCALE_BUDGET"); raw != "" {
		if budget, err = time.ParseDuration(raw); err != nil {
			t.Fatal(err)
		}
	}
	timings := []scaleTiming{
		measure(t, "recent (music view, preferences)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{Recent: true, GroupByMusic: true, UsePreferences: true}, 51, 0))
		}),
		measure(t, "recent (music view, everything)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{Recent: true, GroupByMusic: true}, 51, 0))
		}),
		measure(t, "recent (recommendations view, preferences)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{Recent: true, UsePreferences: true}, 51, 0))
		}),
		measure(t, "recent (recommendations view)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{Recent: true}, 51, 0))
		}),
		measure(t, "recent page 20", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{Recent: true}, 51, 1000))
		}),
		measure(t, "shelf (music view)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{GroupByMusic: true}, 51, 0))
		}),
		measure(t, "history (music view)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, true, Filter{GroupByMusic: true}, 51, 0))
		}),
		measure(t, "liked songs", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, false, Filter{Liked: true, GroupByMusic: true}, 51, 0))
		}),
		measure(t, "member's posts (person filter)", 9, func() (int, error) {
			return count(s.Browse(ctx, viewer, true, Filter{Person: members[7]}, 51, 0))
		}),
		measure(t, "listening queue", 9, func() (int, error) {
			q, err := s.Queue(ctx, viewer)
			return len(q), err
		}),
		measure(t, "search common word", 9, func() (int, error) { return count(s.SearchMusic(ctx, viewer, "morning", 0, 30)) }),
		measure(t, "search rare word", 9, func() (int, error) { return count(s.SearchMusic(ctx, viewer, "Artist 1499", 0, 30)) }),
		measure(t, "search absent word", 9, func() (int, error) { return count(s.SearchMusic(ctx, viewer, "absent phrase", 0, 30)) }),
		measure(t, "search two letters", 9, func() (int, error) { return count(s.SearchMusic(ctx, viewer, "zq", 0, 30)) }),
		measure(t, "search comments", 9, func() (int, error) {
			c, err := s.SearchComments(ctx, viewer, "absent phrase", 0, 30)
			return len(c), err
		}),
		measure(t, "recent comments", 9, func() (int, error) {
			c, err := s.RecentComments(ctx, viewer, 0, 30)
			return len(c), err
		}),
		measure(t, "label choices (recent)", 9, func() (int, error) {
			g, tags, err := s.LabelChoices(ctx, viewer, true)
			return len(g) + len(tags), err
		}),
		measure(t, "recommendation detail with comments", 9, func() (int, error) {
			var id int64
			if err := s.db.QueryRowContext(ctx, `SELECT recommendation_id FROM comments c JOIN recommendations r ON r.id=c.recommendation_id WHERE r.visibility='members' GROUP BY recommendation_id ORDER BY count(*) DESC LIMIT 1`).Scan(&id); err != nil {
				return 0, err
			}
			if _, err := s.Recommendation(ctx, viewer, id); err != nil {
				return 0, err
			}
			c, err := s.Comments(ctx, viewer, id)
			return len(c), err
		}),
		measure(t, "member profile", 9, func() (int, error) {
			_, err := s.MemberProfile(ctx, members[7])
			return 1, err
		}),
	}
	timings = append(timings, scaleQueueMoves(t, s, members[len(members)-1], now)...)
	timings = append(timings, scaleExtra(t, s, viewer, now)...)
	for _, view := range []struct {
		name    string
		history bool
		filter  Filter
	}{
		{"recent (music view, preferences)", false, Filter{Recent: true, GroupByMusic: true, UsePreferences: true}},
		{"recent (recommendations view)", false, Filter{Recent: true}},
		{"shelf (music view)", false, Filter{GroupByMusic: true}},
		{"history (music view)", true, Filter{GroupByMusic: true}},
		{"liked songs", false, Filter{Liked: true, GroupByMusic: true}},
		{"member's posts", true, Filter{Person: members[7]}},
	} {
		query, args, err := s.browseQuery(ctx, viewer, view.history, view.filter, 51, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("plan: %s\n%s", view.name, queryPlan(t, s, query, args...))
	}
	t.Logf("plan: listening queue\n%s", queryPlan(t, s, queueQuery, queueArgs(viewer)...))
	failed := false
	for _, timing := range timings {
		t.Logf("%-40s %10s  rows=%d", timing.name, timing.median.Round(10*time.Microsecond), timing.rows)
		if timing.median > budget {
			failed = true
		}
	}
	if failed {
		t.Errorf("a read path exceeded its %s budget", budget)
	}
}

// scaleQueueMoves gives one member a very long queue (every song shared with
// everyone) and times single moves, which must not rewrite the whole queue.
func scaleQueueMoves(t *testing.T, s *Store, member int64, now time.Time) []scaleTiming {
	t.Helper()
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO music_states(media_id,user_id,listening,updated_at)
 SELECT DISTINCT media_id,?,'saved',? FROM recommendations WHERE visibility='members'
 ON CONFLICT(media_id,user_id) DO UPDATE SET listening='saved'`, member, now.Unix()); err != nil {
		t.Fatal(err)
	}
	queue, err := s.Queue(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	if len(queue) < 1000 {
		t.Fatalf("long queue has %d songs", len(queue))
	}
	i := 0
	return []scaleTiming{
		measure(t, fmt.Sprintf("queue move to top (%d songs)", len(queue)), 9, func() (int, error) {
			i++
			return len(queue), s.MoveQueue(ctx, member, queue[len(queue)-i].MediaID, QueueFirst)
		}),
		measure(t, "long queue read", 9, func() (int, error) {
			current, err := s.Queue(ctx, member)
			return len(current), err
		}),
		measure(t, "queue move down one (includes a queue read)", 9, func() (int, error) {
			current, err := s.Queue(ctx, member)
			if err != nil {
				return 0, err
			}
			return len(current), s.MoveQueue(ctx, member, current[len(current)/2].MediaID, QueueDown)
		}),
	}
}

// queryPlan returns SQLite's EXPLAIN QUERY PLAN output as an indented tree.
func queryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	depth := map[int]int{0: 0}
	var out strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		depth[id] = depth[parent] + 1
		out.WriteString(strings.Repeat("  ", depth[id]) + detail + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// scaleExtra times the monthly look back for last month and its prompt.
func scaleExtra(t *testing.T, s *Store, viewer int64, now time.Time) []scaleTiming {
	t.Helper()
	ctx := context.Background()
	current := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	start, end := current.AddDate(0, -1, 0).Unix(), current.Unix()
	return []scaleTiming{
		measure(t, "look back (last month)", 9, func() (int, error) {
			lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: start, End: end})
			return lb.Total, err
		}),
		measure(t, "look back (last month, page 2)", 9, func() (int, error) {
			lb, err := s.LookBack(ctx, LookBackQuery{Viewer: viewer, Start: start, End: end, Offset: 50})
			return len(lb.All), err
		}),
		measure(t, "look back prompt on Recent", 9, func() (int, error) {
			found, err := s.HasLookBack(ctx, viewer, start, end)
			if found {
				return 1, err
			}
			return 0, err
		}),
		measure(t, "look back earliest month", 9, func() (int, error) {
			_, err := s.FirstLookBack(ctx, viewer)
			return 1, err
		}),
	}
}
