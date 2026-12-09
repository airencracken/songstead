// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"net/url"
	"strings"

	"github.com/airencracken/songstead/internal/media"
)

const maxAlternateLinks = 12

type AlternateLink struct {
	ID           int64
	URL, Service string
}

var alternateServiceNames = map[string]string{
	"youtube":    "YouTube",
	"spotify":    "Spotify",
	"bandcamp":   "Bandcamp",
	"soundcloud": "SoundCloud",
	"apple":      "Apple Music",
	"pandora":    "Pandora",
}

func (s *Store) AlternateLinks(ctx context.Context, viewer, id int64) ([]AlternateLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT a.id,a.url FROM alternate_links a
 JOIN recommendations r ON r.id=a.recommendation_id JOIN recommendation_destinations d ON d.recommendation_id=r.id
 WHERE r.id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0) AND `+visible+` ORDER BY a.id`,
		id, viewer, viewer, viewer, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var links []AlternateLink
	for rows.Next() {
		var link AlternateLink
		if err := rows.Scan(&link.ID, &link.URL); err != nil {
			return nil, err
		}
		parsed, err := media.Parse(link.URL)
		if err != nil {
			continue
		}
		link.Service = alternateServiceNames[parsed.Provider]
		if link.Service == "" {
			u, _ := url.Parse(link.URL)
			link.Service = strings.ToLower(u.Hostname())
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

func (s *Store) AddAlternateLink(ctx context.Context, owner, id int64, raw string) error {
	raw = strings.TrimSpace(raw)
	if _, err := media.Parse(raw); err != nil {
		return ErrInvalid
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO alternate_links(recommendation_id,url)
 SELECT r.id,? FROM recommendations r JOIN media m ON m.id=r.media_id
 JOIN recommendation_destinations d ON d.recommendation_id=r.id
 WHERE r.id=? AND r.sender_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0) AND `+visible+`
 AND ?<>coalesce(nullif(r.source_url,''),m.original_url)
 AND ((SELECT count(*) FROM alternate_links WHERE recommendation_id=r.id)<? OR EXISTS(
 SELECT 1 FROM alternate_links WHERE recommendation_id=r.id AND url=?))
 LIMIT 1 ON CONFLICT(recommendation_id,url) DO UPDATE SET url=excluded.url`,
		raw, id, owner, owner, owner, owner, owner, raw, maxAlternateLinks, raw)
	return mutationResult(result, err)
}

func (s *Store) RemoveAlternateLink(ctx context.Context, owner, id, link int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM alternate_links WHERE id=? AND recommendation_id=?
 AND EXISTS(SELECT 1 FROM recommendations r JOIN recommendation_destinations d ON d.recommendation_id=r.id
 WHERE r.id=? AND r.sender_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0) AND `+visible+`)`,
		link, id, id, owner, owner, owner, owner, owner)
	return mutationResult(result, err)
}
