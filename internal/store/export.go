// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"

	"github.com/airencracken/comfylib/memberprofile"
)

type ExportRecording struct {
	MediaID int64
	Recording
}
type ExportDiscussion struct {
	MediaID int64
	URL     string
}
type ExportPlaylist struct {
	Title             string  `json:"title"`
	RecipientID       int64   `json:"recipient_id,omitempty"`
	GroupID           int64   `json:"group_id,omitempty"`
	RecommendationIDs []int64 `json:"recommendation_ids"`
}

type ExportAlternateLink struct {
	RecommendationID int64  `json:"recommendation_id"`
	URL              string `json:"url"`
}

type Archive struct {
	Playlists            []ExportPlaylist      `json:"playlists,omitempty"`
	AlternateLinks       []ExportAlternateLink `json:"alternate_links,omitempty"`
	Biography            memberprofile.Profile `json:"profile_details"`
	Profile              Profile               `json:"profile"`
	DiscoveryPreferences DiscoveryPreferences  `json:"discovery_preferences"`
	AnnotationMode       string                `json:"annotation_mode"`
	Recordings           []ExportRecording     `json:"recordings"`
	Groups               []Group               `json:"groups"`
	Discussions          []ExportDiscussion    `json:"discussions"`
	Format               string                `json:"format"`
	Version              int                   `json:"version"`
	User                 User                  `json:"user"`
	Recommendations      []Recommendation      `json:"recommendations"`
	Comments             []ExportComment       `json:"comments"`
}
type ExportComment struct {
	RecommendationID int64
	Comment
}

// Export takes a consistent snapshot of accessible recommendations, the user's
// reactions and personal notes, and comments they authored. Credentials and
// other people's private reactions never enter the archive types.
func (s *Store) Export(ctx context.Context, user User) (Archive, error) {
	archive := Archive{Format: "songstead-account", Version: 6, User: user, Recommendations: []Recommendation{}, Comments: []ExportComment{}}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return archive, err
	}
	defer tx.Rollback()
	member, err := readMemberProfile(ctx, tx, user.ID)
	if err != nil {
		return archive, err
	}
	archive.Biography = member.Biography
	archive.Profile, err = readProfile(ctx, tx, user.ID)
	if err != nil {
		return archive, err
	}
	archive.DiscoveryPreferences, err = readDiscoveryPreferences(ctx, tx, user.ID)
	if err != nil {
		return archive, err
	}
	rows, err := tx.QueryContext(ctx, selectRecommendation+" WHERE "+visible+" ORDER BY r.id", user.ID, user.ID, user.ID, user.ID, user.ID)
	if err != nil {
		return archive, err
	}
	for rows.Next() {
		item, err := scanRecommendation(rows)
		if err != nil {
			rows.Close()
			return archive, err
		}
		archive.Recommendations = append(archive.Recommendations, item)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return archive, err
	}
	if closeErr != nil {
		return archive, closeErr
	}
	rows, err = tx.QueryContext(ctx, `SELECT c.recommendation_id,c.id,c.author_id,c.created_at,u.username,c.body
 FROM comments c JOIN users u ON u.id=c.author_id WHERE c.author_id=? ORDER BY c.id`, user.ID)
	if err != nil {
		return archive, err
	}
	for rows.Next() {
		var c ExportComment
		if err := rows.Scan(&c.RecommendationID, &c.ID, &c.AuthorID, &c.CreatedAt, &c.Author, &c.Body); err != nil {
			rows.Close()
			return archive, err
		}
		archive.Comments = append(archive.Comments, c)
	}
	err = rows.Err()
	closeErr = rows.Close()
	if err != nil {
		return archive, err
	}
	if closeErr != nil {
		return archive, closeErr
	}
	if err = tx.QueryRowContext(ctx, "SELECT annotation_mode FROM users WHERE id=?", user.ID).Scan(&archive.AnnotationMode); err != nil {
		return archive, err
	}
	for i := range archive.Comments {
		rows, err := tx.QueryContext(ctx, "SELECT recording_id,seconds,start_byte,end_byte FROM annotation_offsets WHERE comment_id=? ORDER BY ordinal", archive.Comments[i].ID)
		if err != nil {
			return archive, err
		}
		for rows.Next() {
			var o Offset
			if err = rows.Scan(&o.RecordingID, &o.Seconds, &o.Start, &o.End); err != nil {
				rows.Close()
				return archive, err
			}
			archive.Comments[i].Offsets = append(archive.Comments[i].Offsets, o)
			archive.Comments[i].RecordingID = o.RecordingID
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return archive, err
		}
	}
	seen := map[int64]bool{}
	for _, rec := range archive.Recommendations {
		if seen[rec.MediaID] {
			continue
		}
		seen[rec.MediaID] = true
		rows, err := tx.QueryContext(ctx, `SELECT mr.media_id,t.id,t.url,t.title,t.duration,coalesce(p.seconds,-1) FROM media_recordings mr JOIN recordings t ON t.id=mr.recording_id LEFT JOIN listening_positions p ON p.recording_id=t.id AND p.user_id=? WHERE mr.media_id=? ORDER BY t.id`, user.ID, rec.MediaID)
		if err != nil {
			return archive, err
		}
		for rows.Next() {
			var record ExportRecording
			if err = rows.Scan(&record.MediaID, &record.ID, &record.URL, &record.Title, &record.Duration, &record.Position); err != nil {
				rows.Close()
				return archive, err
			}
			archive.Recordings = append(archive.Recordings, record)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return archive, err
		}
	}
	rows, err = tx.QueryContext(ctx, "SELECT g.id,g.owner_id,g.name FROM groups g JOIN group_members m ON m.group_id=g.id WHERE m.user_id=? ORDER BY g.id", user.ID)
	if err != nil {
		return archive, err
	}
	for rows.Next() {
		var group Group
		if err = rows.Scan(&group.ID, &group.OwnerID, &group.Name); err != nil {
			rows.Close()
			return archive, err
		}
		archive.Groups = append(archive.Groups, group)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return archive, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT media_id,url FROM discussions WHERE user_id=? ORDER BY media_id,url", user.ID)
	if err != nil {
		return archive, err
	}
	for rows.Next() {
		var link ExportDiscussion
		if err = rows.Scan(&link.MediaID, &link.URL); err != nil {
			rows.Close()
			return archive, err
		}
		archive.Discussions = append(archive.Discussions, link)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return archive, err
	}
	archive.Playlists, err = exportPlaylists(ctx, tx, user.ID)
	if err != nil {
		return archive, err
	}
	archive.AlternateLinks, err = exportAlternateLinks(ctx, tx, user.ID)
	if err != nil {
		return archive, err
	}
	return archive, tx.Commit()
}

func exportPlaylists(ctx context.Context, tx *sql.Tx, user int64) ([]ExportPlaylist, error) {
	lists, err := readPlaylists(ctx, tx, user, true)
	if err != nil {
		return nil, err
	}
	var out []ExportPlaylist
	for _, list := range lists {
		playlist, err := readPlaylist(ctx, tx, user, list.ID, true)
		if err != nil {
			return nil, err
		}
		item := ExportPlaylist{
			Title: playlist.Title, RecipientID: playlist.RecipientID, GroupID: playlist.GroupID,
			RecommendationIDs: make([]int64, 0, len(playlist.Items)),
		}
		for _, track := range playlist.Items {
			item.RecommendationIDs = append(item.RecommendationIDs, track.RecommendationID)
		}
		out = append(out, item)
	}
	return out, nil
}

func exportAlternateLinks(ctx context.Context, tx *sql.Tx, user int64) ([]ExportAlternateLink, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT r.id,a.url FROM alternate_links a
 JOIN recommendations r ON r.id=a.recommendation_id JOIN recommendation_destinations d ON d.recommendation_id=r.id
 WHERE r.sender_id=? AND `+visible+` ORDER BY r.id,a.id`, user, user, user, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExportAlternateLink
	for rows.Next() {
		var link ExportAlternateLink
		if err := rows.Scan(&link.RecommendationID, &link.URL); err != nil {
			return nil, err
		}
		out = append(out, link)
	}
	return out, rows.Err()
}
