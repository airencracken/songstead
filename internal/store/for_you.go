// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"time"
)

const (
	// ForYouSongAge is how long music somebody sent is listed for Overlook's
	// Today page. After that it waits only on the shelf.
	ForYouSongAge = 14 * 24 * time.Hour
	// ForYouCommentAge is the same for comments, and shorter: Songstead keeps
	// no note of which comments a member has read.
	ForYouCommentAge = 7 * 24 * time.Hour
)

// ForYou is something another member sent or wrote to the viewer.
type ForYou struct {
	// Kind is "song" for music sent to the viewer or their group, "comment"
	// for one on music the viewer shared, and "answer" for one on music sent
	// to the viewer alone.
	Kind                 string
	ID, RecommendationID int64
	From, Text           string
	Title, Artist        string
	// Group names the group the music was sent to, or is empty.
	Group     string
	CreatedAt int64
}

// forYouQuery lists what waits for a viewer. A song waits while the viewer's
// own listening status is unheard or older than the song's arrival, and a
// comment until the viewer comments after it. Commenting on a song also
// settles it. Comments follow the viewer's spoiler preference, so a hidden
// one stays hidden here.
const forYouQuery = `
SELECT 'song' AS kind,r.id AS id,r.id,u.username,r.note,coalesce(r.title_override,m.title),coalesce(r.artist_override,m.artist),coalesce(g.name,''),r.created_at AS at
FROM recommendations r JOIN recommendation_destinations d ON d.recommendation_id=r.id
JOIN media m ON m.id=r.media_id JOIN users u ON u.id=r.sender_id
LEFT JOIN groups g ON g.id=r.group_id
LEFT JOIN music_states ms ON ms.media_id=r.media_id AND ms.user_id=?
WHERE r.visibility='private' AND r.sender_id<>? AND r.created_at>=? AND ` + visible + `
 AND (ms.user_id IS NULL OR ms.listening='unheard' OR ms.updated_at<r.created_at)
 AND NOT EXISTS(SELECT 1 FROM comments mine WHERE mine.recommendation_id=r.id AND mine.author_id=?)
UNION ALL
SELECT CASE WHEN r.sender_id=v.id THEN 'comment' ELSE 'answer' END,c.id,r.id,u.username,c.body,coalesce(r.title_override,m.title),coalesce(r.artist_override,m.artist),'',c.created_at
FROM comments c JOIN recommendations r ON r.id=c.recommendation_id
JOIN recommendation_destinations d ON d.recommendation_id=r.id
JOIN media m ON m.id=r.media_id JOIN users u ON u.id=c.author_id
JOIN users v ON v.id=?
WHERE c.author_id<>v.id AND c.created_at>=? AND ` + visible + `
 AND (r.sender_id=v.id OR (r.visibility='private' AND r.group_id IS NULL AND d.user_id=v.id))
 AND ` + commentVisible + `
 AND NOT EXISTS(SELECT 1 FROM comments mine WHERE mine.recommendation_id=r.id AND mine.author_id=v.id AND mine.id>c.id)
ORDER BY at DESC,kind,id DESC LIMIT ?`

// ForYou lists up to limit things other members sent or wrote to the viewer
// that the viewer has not dealt with, newest first, and whether there are
// more. It changes nothing.
func (s *Store) ForYou(ctx context.Context, viewer int64, limit int, now time.Time) ([]ForYou, bool, error) {
	if viewer < 1 || limit < 1 || limit > 100 {
		return nil, false, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, forYouQuery,
		viewer, viewer, now.Add(-ForYouSongAge).Unix(), viewer, viewer, viewer, viewer,
		viewer, now.Add(-ForYouCommentAge).Unix(), viewer, viewer, viewer, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	var list []ForYou
	for rows.Next() {
		var item ForYou
		if err := rows.Scan(&item.Kind, &item.ID, &item.RecommendationID, &item.From, &item.Text, &item.Title, &item.Artist, &item.Group, &item.CreatedAt); err != nil {
			return nil, false, err
		}
		list = append(list, item)
	}
	more := len(list) > limit
	return list[:min(limit, len(list))], more, rows.Err()
}
