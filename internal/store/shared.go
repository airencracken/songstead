// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"time"
)

// SharedBetween lists the music shared from from up to until that viewer can
// see, newest first: what they sent, what was sent to them or a group of
// theirs, and what was shared with everyone.
func (s *Store) SharedBetween(ctx context.Context, viewer int64, from, until time.Time, limit int) ([]Recommendation, error) {
	if viewer < 1 || limit < 1 || limit > 100 || !until.After(from) {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, selectRecommendation+` WHERE `+visible+`
 AND EXISTS(SELECT 1 FROM users v WHERE v.id=? AND v.suspended=0 AND v.join_nonce IS NULL)
 AND r.created_at>=? AND r.created_at<? ORDER BY r.created_at DESC,r.id DESC LIMIT ?`,
		viewer, viewer, viewer, viewer, viewer, viewer, from.Unix(), until.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Recommendation{}
	for rows.Next() {
		item, err := scanRecommendation(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}
