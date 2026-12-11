// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

const maxPlaylistItems = 500

type Playlist struct {
	ID, OwnerID, RecipientID, GroupID int64
	Title, Owner                      string
	Items                             []PlaylistItem
}

type PlaylistItem struct {
	QueueItem
	position int64
}

const playlistColumns = `SELECT p.id,p.owner_id,coalesce(p.recipient_id,0),coalesce(p.group_id,0),p.title,owner.username
 FROM playlists p JOIN users owner ON owner.id=p.owner_id CROSS JOIN users viewer `

const playlistAccess = `viewer.id=? AND viewer.suspended=0 AND viewer.join_nonce IS NULL AND owner.suspended=0 AND owner.join_nonce IS NULL
 AND (p.owner_id=viewer.id OR p.recipient_id=viewer.id OR EXISTS(
  SELECT 1 FROM group_members viewer_group JOIN group_members owner_group ON owner_group.group_id=viewer_group.group_id
  WHERE viewer_group.group_id=p.group_id AND viewer_group.user_id=viewer.id AND owner_group.user_id=p.owner_id))`

func scanPlaylist(row scanner) (Playlist, error) {
	var p Playlist
	err := row.Scan(&p.ID, &p.OwnerID, &p.RecipientID, &p.GroupID, &p.Title, &p.Owner)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMissing
	}
	return p, err
}

func (s *Store) Playlists(ctx context.Context, viewer int64, ownedOnly bool) ([]Playlist, error) {
	return readPlaylists(ctx, s.db, viewer, ownedOnly)
}

func readPlaylists(ctx context.Context, db queueQuerier, viewer int64, ownedOnly bool) ([]Playlist, error) {
	rows, err := db.QueryContext(ctx, playlistColumns+" WHERE "+playlistAccess+
		" AND (NOT ? OR p.owner_id=viewer.id) ORDER BY p.owner_id<>viewer.id,p.title COLLATE NOCASE,p.id", viewer, ownedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var playlists []Playlist
	for rows.Next() {
		p, err := scanPlaylist(rows)
		if err != nil {
			return nil, err
		}
		playlists = append(playlists, p)
	}
	return playlists, rows.Err()
}

func (s *Store) Playlist(ctx context.Context, viewer, id int64) (Playlist, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Playlist{}, err
	}
	defer tx.Rollback()
	p, err := readPlaylist(ctx, tx, viewer, id, false)
	if err != nil {
		return Playlist{}, err
	}
	return p, tx.Commit()
}

func readPlaylist(ctx context.Context, tx *sql.Tx, viewer, id int64, ownedOnly bool) (Playlist, error) {
	p, err := scanPlaylist(tx.QueryRowContext(ctx, playlistColumns+" WHERE "+playlistAccess+
		" AND p.id=? AND (NOT ? OR p.owner_id=viewer.id)", viewer, id, ownedOnly))
	if err != nil {
		return Playlist{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT m.id,r.id,coalesce(r.title_override,m.title),
 coalesce(r.artist_override,m.artist),coalesce(nullif(r.source_url,''),m.original_url),i.position
 FROM playlist_items i JOIN recommendations r ON r.id=i.recommendation_id
 JOIN recommendation_destinations d ON d.recommendation_id=r.id JOIN media m ON m.id=r.media_id
 WHERE i.playlist_id=? AND `+visible+` ORDER BY i.position,r.id`, id, viewer, viewer, viewer)
	if err != nil {
		return Playlist{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item PlaylistItem
		if err := rows.Scan(&item.MediaID, &item.RecommendationID, &item.Title, &item.Artist, &item.URL, &item.position); err != nil {
			return Playlist{}, err
		}
		p.Items = append(p.Items, item)
	}
	return p, rows.Err()
}

func (s *Store) NewPlaylist(ctx context.Context, owner int64, title string) (int64, error) {
	title = strings.TrimSpace(title)
	if !validText(title, 1, 120) {
		return 0, ErrInvalid
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO playlists(owner_id,title)
 SELECT id,? FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL`, title, owner)
	if err := mutationResult(result, err); err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) SavePlaylist(ctx context.Context, owner, id int64, title string, recipient, group int64) error {
	title = strings.TrimSpace(title)
	if !validText(title, 1, 120) || recipient < 0 || group < 0 || recipient == owner || (recipient != 0 && group != 0) {
		return ErrInvalid
	}
	result, err := s.db.ExecContext(ctx, `UPDATE playlists SET title=?,recipient_id=nullif(?,0),group_id=nullif(?,0)
 WHERE id=? AND owner_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL)
 AND (?=0 OR EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL))
 AND (?=0 OR EXISTS(SELECT 1 FROM group_members WHERE group_id=? AND user_id=?))`,
		title, recipient, group, id, owner, owner, recipient, recipient, group, group, owner)
	return mutationResult(result, err)
}

func (s *Store) DeletePlaylist(ctx context.Context, owner, id int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM playlists WHERE id=? AND owner_id=?
 AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL)`, id, owner, owner)
	return mutationResult(result, err)
}

func (s *Store) AddPlaylistItem(ctx context.Context, owner, id, recommendation int64) error {
	result, err := s.db.ExecContext(ctx, `INSERT INTO playlist_items(playlist_id,recommendation_id,position)
 SELECT p.id,r.id,coalesce((SELECT max(position)+1 FROM playlist_items WHERE playlist_id=p.id),0)
 FROM playlists p JOIN recommendations r ON r.id=? JOIN recommendation_destinations d ON d.recommendation_id=r.id
 WHERE p.id=? AND p.owner_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL) AND `+visible+`
 AND ((SELECT count(*) FROM playlist_items WHERE playlist_id=p.id)<? OR EXISTS(
 SELECT 1 FROM playlist_items WHERE playlist_id=p.id AND recommendation_id=r.id))
 LIMIT 1 ON CONFLICT(playlist_id,recommendation_id) DO UPDATE SET position=playlist_items.position`,
		recommendation, id, owner, owner, owner, owner, owner, maxPlaylistItems)
	return mutationResult(result, err)
}

func (s *Store) RemovePlaylistItem(ctx context.Context, owner, id, recommendation int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM playlist_items WHERE playlist_id=? AND recommendation_id=?
 AND EXISTS(SELECT 1 FROM playlists p JOIN users u ON u.id=p.owner_id WHERE p.id=playlist_id AND u.id=? AND u.suspended=0 AND u.join_nonce IS NULL)`,
		id, recommendation, owner)
	return mutationResult(result, err)
}

// MovePlaylistItem places a track before or after another visible track.
// Button actions use the previous or next visible track in the same transaction.
func (s *Store) MovePlaylistItem(ctx context.Context, owner, id, recommendation, target int64, direction string) error {
	switch direction {
	case "up", "down":
		if target != 0 {
			return ErrInvalid
		}
	case "before", "after":
		if target < 1 || target == recommendation {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := readPlaylist(ctx, tx, owner, id, true)
	if err != nil {
		return err
	}
	from := slices.IndexFunc(p.Items, func(i PlaylistItem) bool { return i.RecommendationID == recommendation })
	if from < 0 {
		return ErrMissing
	}

	to := from
	switch direction {
	case "up":
		to--
	case "down":
		to++
	default:
		to = slices.IndexFunc(p.Items, func(i PlaylistItem) bool { return i.RecommendationID == target })
		if to < 0 {
			return ErrMissing
		}
		if direction == "before" && from < to {
			to--
		}
		if direction == "after" && from > to {
			to++
		}
	}
	if to == from || to < 0 || to >= len(p.Items) {
		return nil
	}

	// Keep the positions of tracks the owner can no longer see. Membership
	// changes can make them visible again.
	positions := make([]int64, len(p.Items))
	for i, item := range p.Items {
		positions[i] = item.position
	}
	item := p.Items[from]
	p.Items = slices.Delete(p.Items, from, from+1)
	p.Items = slices.Insert(p.Items, to, item)
	for i, item := range p.Items {
		if _, err := tx.ExecContext(ctx, "UPDATE playlist_items SET position=? WHERE playlist_id=? AND recommendation_id=?",
			positions[i], id, item.RecommendationID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) QueuePlaylist(ctx context.Context, viewer, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := readPlaylist(ctx, tx, viewer, id, false)
	if err != nil {
		return err
	}
	queue, err := readQueue(ctx, tx, viewer)
	if err != nil {
		return err
	}
	seen := make(map[int64]bool, len(queue))
	for _, item := range queue {
		seen[item.MediaID] = true
	}
	existing := len(queue)
	for _, item := range p.Items {
		if !seen[item.MediaID] {
			queue = append(queue, queueEntry{QueueItem: item.QueueItem})
			seen[item.MediaID] = true
		}
	}
	if len(queue) == existing {
		return nil
	}
	for _, item := range queue[existing:] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO music_states(media_id,user_id,listening,updated_at) VALUES(?,?,'saved',?)
 ON CONFLICT(media_id,user_id) DO UPDATE SET listening='saved',updated_at=excluded.updated_at`,
			item.MediaID, viewer, time.Now().Unix()); err != nil {
			return err
		}
	}
	if err := saveQueueOrder(ctx, tx, viewer, queue); err != nil {
		return err
	}
	return tx.Commit()
}
