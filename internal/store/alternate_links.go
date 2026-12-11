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

// Service names the music service of a link: a short key ("youtube",
// "spotify", ... or "other") and a name to show ("YouTube", or the host name
// of a service Songstead does not recognise). Invalid links give "" and "".
func Service(raw string) (key, name string) {
	parsed, err := media.Parse(raw)
	if err != nil {
		return "", ""
	}
	return serviceOf(parsed, raw)
}

func serviceOf(parsed media.Link, raw string) (string, string) {
	if name, ok := alternateServiceNames[parsed.Provider]; ok {
		return parsed.Provider, name
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "other", ""
	}
	return "other", strings.ToLower(u.Hostname())
}

func (s *Store) AlternateLinks(ctx context.Context, viewer, id int64) ([]AlternateLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT a.id,a.url FROM alternate_links a
 JOIN recommendations r ON r.id=a.recommendation_id JOIN recommendation_destinations d ON d.recommendation_id=r.id
 WHERE r.id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL) AND `+visible+` ORDER BY a.id`,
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
		_, link.Service = serviceOf(parsed, link.URL)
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
 WHERE r.id=? AND r.sender_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL) AND `+visible+`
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
 WHERE r.id=? AND r.sender_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL) AND `+visible+`)`,
		link, id, id, owner, owner, owner, owner, owner)
	return mutationResult(result, err)
}
