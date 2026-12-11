// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// LookBackAudience narrows a look back to one kind of audience.
type LookBackAudience struct {
	// Kind is "" (every audience), "everyone", "direct" or "group".
	Kind  string
	Group int64
}

// LookBackQuery is one member's month. Start and End are Unix seconds for the
// first instant of the month and of the next month in the member's display
// time zone, so the caller decides where the month boundaries fall.
type LookBackQuery struct {
	Viewer, Start, End int64
	Audience           LookBackAudience
	Offset             int
}

// LookBack summarises recommendations friends made in a month that the
// viewer can see. Only the viewer's own listening state and likes shape
// Kept; nobody else's private state is read.
type LookBack struct {
	Total, Friends int
	Talked         []LookBackItem
	Kept           []Recommendation
	NewArtists     []Recommendation
	All            []Recommendation
	HasMore        bool
}

// LookBackItem is a recommendation with the number of comments the viewer
// may read on it, after their spoiler preference.
type LookBackItem struct {
	Recommendation
	Comments int
}

const (
	lookBackHighlights = 6
	lookBackPage       = 50
	maxLookBackSpan    = 32 * 24 * 3600
)

// lookBackFrom lists the month's recommendations from other members that the
// viewer can see. It takes the viewer three times for visible, then the
// viewer, start and end, then the audience arguments.
const lookBackFrom = ` FROM recommendations r JOIN recommendation_destinations d ON d.recommendation_id=r.id
 JOIN media m ON m.id=r.media_id`

func lookBackWhere(q LookBackQuery) (string, []any, error) {
	where := visible + ` AND r.sender_id<>? AND r.created_at>=? AND r.created_at<?
 AND EXISTS(SELECT 1 FROM users active WHERE active.id=? AND active.suspended=0 AND active.join_nonce IS NULL)`
	args := []any{q.Viewer, q.Viewer, q.Viewer, q.Viewer, q.Start, q.End, q.Viewer}
	switch q.Audience.Kind {
	case "":
	case "everyone":
		where += ` AND r.visibility='members'`
	case "direct":
		where += ` AND r.visibility='private' AND r.group_id IS NULL AND d.user_id=?`
		args = append(args, q.Viewer)
	case "group":
		if q.Audience.Group < 1 {
			return "", nil, ErrInvalid
		}
		where += ` AND r.group_id=?`
		args = append(args, q.Audience.Group)
	default:
		return "", nil, ErrInvalid
	}
	return where, args, nil
}

// LookBack reads one month in a single read transaction so every section
// agrees about which recommendations exist and who can see them. On any
// error it returns no sections at all.
func (s *Store) LookBack(ctx context.Context, q LookBackQuery) (LookBack, error) {
	out, err := s.lookBack(ctx, q)
	if err != nil {
		return LookBack{}, err
	}
	return out, nil
}

func (s *Store) lookBack(ctx context.Context, q LookBackQuery) (LookBack, error) {
	var out LookBack
	if q.Viewer < 1 || q.Start < 0 || q.End <= q.Start || q.End-q.Start > maxLookBackSpan || q.Offset < 0 || q.Offset > 100000 {
		return out, ErrInvalid
	}
	where, args, err := lookBackWhere(q)
	if err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `SELECT count(*),count(DISTINCT r.sender_id)`+lookBackFrom+` WHERE `+where, args...).Scan(&out.Total, &out.Friends); err != nil {
		return out, err
	}
	if out.Total == 0 {
		return out, tx.Commit()
	}
	// Most talked about: comments the viewer can read, after spoiler rules,
	// so hidden timestamped comments neither count nor reveal themselves.
	talkedArgs := append([]any{q.Viewer}, args...)
	talked, counts, err := lookBackIDs(ctx, tx, `SELECT r.id,(SELECT count(*) FROM comments c JOIN users v ON v.id=? WHERE c.recommendation_id=r.id AND `+commentVisible+`) AS talk`+
		lookBackFrom+` WHERE `+where+` AND talk>0 ORDER BY talk DESC,r.created_at DESC,r.id DESC LIMIT ?`, append(talkedArgs, lookBackHighlights)...)
	if err != nil {
		return out, err
	}
	// What you kept: one row per song you saved, marked to revisit or liked.
	kept, _, err := lookBackIDs(ctx, tx, `SELECT max(r.id),0`+lookBackFrom+`
 JOIN music_states own ON own.media_id=r.media_id AND own.user_id=?
 WHERE `+where+` AND (own.listening IN ('saved','revisit') OR own.liked=1)
 GROUP BY r.media_id ORDER BY max(r.created_at) DESC,max(r.id) DESC LIMIT ?`, append(append([]any{q.Viewer}, args...), lookBackHighlights*2)...)
	if err != nil {
		return out, err
	}
	// New artists: artists the viewer had never seen in a recommendation they
	// can see, their own included, before this month. Only visible posts count,
	// so a private recommendation to someone else never hides an artist.
	artist := `songstead_fold(coalesce(r.artist_override,m.artist))`
	newArtists, _, err := lookBackIDs(ctx, tx, `SELECT min(r.id),0`+lookBackFrom+`
 WHERE `+where+` AND coalesce(r.artist_override,m.artist)<>''
 AND `+artist+` NOT IN (SELECT `+artist+lookBackFrom+`
  WHERE `+visible+` AND r.created_at<? AND coalesce(r.artist_override,m.artist)<>'')
 GROUP BY `+artist+` ORDER BY min(r.created_at),min(r.id) LIMIT ?`,
		append(append(append([]any{}, args...), q.Viewer, q.Viewer, q.Viewer, q.Start), lookBackHighlights*2)...)
	if err != nil {
		return out, err
	}
	page, _, err := lookBackIDs(ctx, tx, `SELECT r.id,0`+lookBackFrom+` WHERE `+where+`
 ORDER BY r.created_at DESC,r.id DESC LIMIT ? OFFSET ?`, append(append([]any{}, args...), lookBackPage+1, q.Offset)...)
	if err != nil {
		return out, err
	}
	if len(page) > lookBackPage {
		out.HasMore, page = true, page[:lookBackPage]
	}
	ids := append(append(append(append([]int64{}, talked...), kept...), newArtists...), page...)
	byID, err := recommendationsByID(ctx, tx, q.Viewer, ids)
	if err != nil {
		return out, err
	}
	for i, id := range talked {
		if r, ok := byID[id]; ok {
			out.Talked = append(out.Talked, LookBackItem{Recommendation: r, Comments: counts[i]})
		}
	}
	pick := func(list []int64) []Recommendation {
		var items []Recommendation
		for _, id := range list {
			if r, ok := byID[id]; ok {
				items = append(items, r)
			}
		}
		return items
	}
	out.Kept, out.NewArtists, out.All = pick(kept), pick(newArtists), pick(page)
	return out, tx.Commit()
}

// HasLookBack reports whether the month has anything to look back on.
func (s *Store) HasLookBack(ctx context.Context, viewer, start, end int64) (bool, error) {
	where, args, err := lookBackWhere(LookBackQuery{Viewer: viewer, Start: start, End: end})
	if err != nil || viewer < 1 || end <= start {
		return false, ErrInvalid
	}
	var found bool
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+lookBackFrom+` WHERE `+where+`)`, args...).Scan(&found)
	return found, err
}

// FirstLookBack returns when the earliest recommendation from another member
// that the viewer can see was made, or 0 when there is none.
func (s *Store) FirstLookBack(ctx context.Context, viewer int64) (int64, error) {
	if viewer < 1 {
		return 0, ErrInvalid
	}
	var first int64
	err := s.db.QueryRowContext(ctx, `SELECT r.created_at`+lookBackFrom+` WHERE `+visible+` AND r.sender_id<>?
 ORDER BY r.created_at,r.id LIMIT 1`, viewer, viewer, viewer, viewer).Scan(&first)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return first, err
}

func lookBackIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, []int, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	var counts []int
	for rows.Next() {
		var id int64
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		counts = append(counts, count)
	}
	return ids, counts, rows.Err()
}

// recommendationsByID loads display rows for IDs the caller already chose,
// checking visibility again.
func recommendationsByID(ctx context.Context, tx *sql.Tx, viewer int64, ids []int64) (map[int64]Recommendation, error) {
	out := map[int64]Recommendation{}
	unique := map[int64]bool{}
	args := []any{viewer, viewer, viewer, viewer, viewer}
	for _, id := range ids {
		if !unique[id] {
			unique[id] = true
			args = append(args, id)
		}
	}
	if len(unique) == 0 {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, selectRecommendation+" WHERE "+visible+" AND r.id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(unique)), ",")+")", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		r, err := scanRecommendation(rows)
		if err != nil {
			return nil, err
		}
		out[r.ID] = r
	}
	return out, rows.Err()
}
