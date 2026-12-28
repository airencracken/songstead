// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
)

func ValidateSnapshot(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	// Restore older schemas unchanged; the server applies forward migrations
	// on its next start.
	if version < 3 || version > currentSchema {
		return errors.New("snapshot schema does not match this binary")
	}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("snapshot integrity check failed")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("snapshot has broken foreign keys")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Exercise the actual domain joins so a forged version on an unrelated
	// database cannot be accepted as a Songstead backup.
	rows.Close()
	rows, err = db.QueryContext(ctx, legacySelectRecommendation+" LIMIT 0", 0, 0)
	if err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, query := range []string{
		"SELECT canonical_key,kind FROM media LIMIT 0",
		"SELECT annotation_mode FROM users LIMIT 0",
		"SELECT media_id,user_id,listening,updated_at FROM music_states LIMIT 0",
		"SELECT comment_id,recording_id,ordinal,seconds,start_byte,end_byte FROM annotation_offsets LIMIT 0",
		"SELECT user_id,recording_id,seconds FROM listening_positions LIMIT 0",
		"SELECT media_id,user_id,url FROM discussions LIMIT 0",
		"SELECT id,owner_id,name FROM groups LIMIT 0",
		"SELECT group_id,user_id FROM group_members LIMIT 0",
		"SELECT id,canonical_key,url,title,duration FROM recordings LIMIT 0",
		"SELECT media_id,recording_id FROM media_recordings LIMIT 0",
		"SELECT token_hash,user_id,expires_at FROM sessions LIMIT 0",
		"SELECT id,recommendation_id,author_id,body,created_at FROM comments LIMIT 0",
		"SELECT media_id,attempts,next_attempt FROM metadata_jobs LIMIT 0",
		"SELECT id,username,password_hash,created_at FROM users LIMIT 0",
	} {
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	if version >= 4 {
		var invalid int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role IS NULL OR role NOT IN ('member','owner')").Scan(&invalid); err != nil {
			return err
		}
		if invalid != 0 {
			return errors.New("snapshot has invalid account roles")
		}
	}
	if version >= 5 {
		for _, query := range []string{
			"SELECT suspended,can_invite,invited_by FROM users LIMIT 0",
			"SELECT id,token_hash,prefix,creator_id,label,created_at,expires_at,max_uses,uses,revoked FROM invitations LIMIT 0",
			"SELECT user_id,token_hash,password_hash,expires_at FROM password_resets LIMIT 0",
			"SELECT name,content FROM branding_assets LIMIT 0",
		} {
			rows, err := db.QueryContext(ctx, query)
			if err != nil {
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
		settings, err := readSettings(ctx, db, DefaultSettings("", ""))
		if err != nil {
			return err
		}
		if err := ValidateSettings(settings); err != nil {
			return errors.New("snapshot has invalid settings")
		}
		var invalid int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE suspended NOT IN (0,1) OR can_invite NOT IN (0,1)").Scan(&invalid); err != nil {
			return err
		}
		if invalid != 0 {
			return errors.New("snapshot has invalid account permissions")
		}
	}
	if version >= 6 {
		for _, query := range []string{"SELECT media_id,content FROM media_artwork LIMIT 0", "SELECT recommendation_id,genre,genre_key,tags,tag_keys FROM recommendation_labels LIMIT 0", "SELECT user_id,excluded_genres,preferred_genres,excluded_tags,preferred_tags FROM discovery_preferences LIMIT 0"} {
			rows, err := db.QueryContext(ctx, query)
			if err != nil {
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
	}
	if version >= 8 {
		rows, err := db.QueryContext(ctx, "SELECT user_id,name,bio,links FROM member_profiles LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if version >= 7 {
		rows, err := db.QueryContext(ctx, "SELECT user_id,still,animation,animate FROM user_profiles LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if version >= 9 {
		var invalid int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM music_states WHERE liked IS NULL OR liked NOT IN (0,1)").Scan(&invalid); err != nil {
			return err
		}
		if invalid != 0 {
			return errors.New("snapshot has invalid song likes")
		}
	}
	if version >= 17 {
		rows, err := db.QueryContext(ctx, "SELECT id,user_id,label,prefix,key_hash,scopes,created_at FROM api_keys LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if version >= 19 {
		rows, err := db.QueryContext(ctx, "SELECT terms FROM api_keys LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if version >= 18 {
		if err := validateJoinSnapshot(ctx, db); err != nil {
			return err
		}
	}
	if version >= 15 {
		if err := validatePlaylistSnapshot(ctx, db); err != nil {
			return err
		}
	}
	if version >= 14 {
		var invalid int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM music_queue_order WHERE position<0 OR position IS NULL").Scan(&invalid); err != nil {
			return err
		}
		if invalid != 0 {
			return errors.New("snapshot has invalid listening queue ranks")
		}
	}
	if version >= 10 {
		rows, err := db.QueryContext(ctx, "SELECT title_override,artist_override,kind_override FROM recommendations LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if version >= 11 {
		rows, err := db.QueryContext(ctx, "SELECT rowid,text FROM music_search LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		var triggers int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('search_recommendations_insert','search_recommendations_update','search_recommendations_delete','search_recommendation_labels_insert','search_recommendation_labels_update','search_recommendation_labels_delete','search_media_update')").Scan(&triggers); err != nil {
			return err
		}
		if triggers != 7 {
			return errors.New("snapshot search index is incomplete")
		}
	}
	return nil
}

// validatePlaylistSnapshot also rejects databases claiming the migration
// version without the corresponding tables.
func validatePlaylistSnapshot(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT p.owner_id,p.title,p.recipient_id,p.group_id,i.position,a.url
 FROM playlists p CROSS JOIN playlist_items i CROSS JOIN alternate_links a LIMIT 0`)
	if err != nil {
		return err
	}
	return rows.Close()
}

// validateJoinSnapshot rejects databases claiming schema 18 without the
// columns for requests to join and the ticket key, or with a pending account
// that holds a role or has no request time.
func validateJoinSnapshot(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT join_nonce,join_requested_at,join_message,join_via,join_approved_at,join_approved_by FROM users LIMIT 0")
	if err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var keys, invalid int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM join_ticket_key WHERE id=1 AND length(secret)=32").Scan(&keys); err != nil {
		return err
	}
	if keys != 1 {
		return errors.New("snapshot has no key for requests to join")
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE join_nonce IS NOT NULL AND (role<>'member' OR join_requested_at IS NULL OR join_approved_at IS NOT NULL)").Scan(&invalid); err != nil {
		return err
	}
	if invalid != 0 {
		return errors.New("snapshot has invalid requests to join")
	}
	return nil
}
