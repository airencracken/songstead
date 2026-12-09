// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

type QueueItem struct {
	MediaID, RecommendationID int64
	Title, Artist, URL        string
}

type queueQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readQueue(ctx context.Context, db queueQuerier, viewer int64) ([]QueueItem, error) {
	rows, err := db.QueryContext(ctx, `
WITH available AS (
 SELECT r.media_id, max(r.id) AS recommendation_id
 FROM recommendations r JOIN recommendation_destinations d ON d.recommendation_id=r.id
 JOIN music_states ms ON ms.media_id=r.media_id AND ms.user_id=?
 WHERE ms.listening IN ('saved','revisit') AND `+visible+`
 AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0)
 GROUP BY r.media_id
)
SELECT m.id,r.id,coalesce(r.title_override,m.title),coalesce(r.artist_override,m.artist),
 coalesce(nullif(r.source_url,''),m.original_url)
FROM available q JOIN recommendations r ON r.id=q.recommendation_id JOIN media m ON m.id=q.media_id
JOIN music_states ms ON ms.media_id=m.id AND ms.user_id=?
LEFT JOIN music_queue_order rank ON rank.media_id=m.id AND rank.user_id=ms.user_id
ORDER BY rank.position IS NULL,rank.position,ms.updated_at DESC,r.id DESC`, viewer, viewer, viewer, viewer, viewer, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var queue []QueueItem
	for rows.Next() {
		var item QueueItem
		if err := rows.Scan(&item.MediaID, &item.RecommendationID, &item.Title, &item.Artist, &item.URL); err != nil {
			return nil, err
		}
		queue = append(queue, item)
	}
	return queue, rows.Err()
}

// Queue lists one visible recommendation per song saved for listening.
func (s *Store) Queue(ctx context.Context, viewer int64) ([]QueueItem, error) {
	return readQueue(ctx, s.db, viewer)
}

// FinishQueueItem leaves the listener's notes, ratings and likes in place.
func (s *Store) FinishQueueItem(ctx context.Context, viewer, mediaID int64) error {
	if viewer < 1 || mediaID < 1 {
		return ErrInvalid
	}
	result, err := s.db.ExecContext(ctx, `UPDATE music_states SET listening='listened',updated_at=?
 WHERE user_id=? AND media_id=? AND listening IN ('saved','revisit')
 AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0)
 AND EXISTS(SELECT 1 FROM recommendations r JOIN recommendation_destinations d ON d.recommendation_id=r.id
  WHERE r.media_id=music_states.media_id AND `+visible+`)`,
		time.Now().Unix(), viewer, mediaID, viewer, viewer, viewer, viewer)
	return mutationResult(result, err)
}

type QueueMove int

const (
	QueueUp    QueueMove = -1
	QueueDown  QueueMove = 1
	QueueFirst QueueMove = 0
)

// MoveQueue moves one song in the viewer's current private queue.
func (s *Store) MoveQueue(ctx context.Context, viewer, mediaID int64, move QueueMove) error {
	if mediaID < 1 || (move != QueueUp && move != QueueDown && move != QueueFirst) {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	queue, err := readQueue(ctx, tx, viewer)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(queue, func(item QueueItem) bool { return item.MediaID == mediaID })
	if index < 0 {
		return ErrMissing
	}
	next := index + int(move)
	if move == QueueFirst {
		next = 0
	}
	if next == index || next < 0 || next >= len(queue) {
		return nil
	}
	if move == QueueFirst {
		item := queue[index]
		copy(queue[1:index+1], queue[:index])
		queue[0] = item
	} else {
		queue[index], queue[next] = queue[next], queue[index]
	}
	if err := saveQueueOrder(ctx, tx, viewer, queue); err != nil {
		return err
	}
	return tx.Commit()
}

func saveQueueOrder(ctx context.Context, tx *sql.Tx, viewer int64, queue []QueueItem) error {
	for position, item := range queue {
		if _, err := tx.ExecContext(ctx, `INSERT INTO music_queue_order(position,user_id,media_id) VALUES(?,?,?)
			ON CONFLICT(media_id,user_id) DO UPDATE SET position=excluded.position`,
			position, viewer, item.MediaID); err != nil {
			return err
		}
	}
	return nil
}
