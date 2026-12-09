// SPDX-License-Identifier: AGPL-3.0-or-later
package media

import (
	"net/url"
	"regexp"
	"strings"
)

var spotifyIdentity = regexp.MustCompile(`^[A-Za-z0-9]{22}$`)

// Identity merges only known provider identities or exact normalized web URLs.
// Cross-provider recordings remain distinct until a person identifies them.
func Identity(raw string) (string, string, error) {
	link, err := Parse(raw)
	if err != nil {
		return "", "", err
	}
	if link.VideoID != "" {
		return "youtube:" + link.VideoID, "track", nil
	}
	if link.PlaylistID != "" {
		kind := "link"
		if link.Type == "album" {
			kind = "album"
		}
		return "youtube:playlist:" + link.PlaylistID, kind, nil
	}
	u, _ := url.Parse(link.Original)
	u.Fragment = ""
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if link.Provider != "unknown" {
		stripSharing(u)
	}
	kind := "link"
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if link.Provider == "Spotify" || link.Provider == "spotify" {
		for i, p := range parts {
			if (p == "track" || p == "album" || p == "artist") && i+2 == len(parts) && (i == 0 || i == 1 && strings.HasPrefix(parts[0], "intl-")) && spotifyIdentity.MatchString(parts[i+1]) {
				return "spotify:" + p + ":" + parts[i+1], p, nil
			}
		}
	}
	if link.Type == "song" || link.Type == "video" {
		kind = "track"
	}
	if link.Type == "album" {
		kind = "album"
	}
	return u.String(), kind, nil
}

// sharingParameters are added by the share buttons of the music services
// Songstead recognises. They identify the person or campaign that shared a
// link, not the music, so two shares of one SoundCloud track or Spotify
// playlist would otherwise become separate songs with separate likes,
// listening states and conversations.
var sharingParameters = map[string]bool{
	"si": true, "nd": true, "context": true, // Spotify, YouTube and SoundCloud share sheets
	"fbclid": true, "gclid": true, "igshid": true, "igsh": true, // social and ad referrers
	"from": true, "search_item_id": true, "search_item_type": true, "search_match_part": true,
	"search_page_id": true, "search_page_no": true, "search_rank": true, "search_sig": true, // Bandcamp
	"ls": true, "uo": true, "app": true, "at": true, "ct": true, // Apple Music
}

// stripSharing removes sharing and tracking parameters from a recognised
// service's link, keeps every other parameter in a stable order, and folds
// SoundCloud's mobile and www hosts into one. Parameters that select music,
// such as Apple Music's i=, are kept.
func stripSharing(u *url.URL) {
	if u.Host == "m.soundcloud.com" || u.Host == "www.soundcloud.com" {
		u.Host = "soundcloud.com"
	}
	if u.RawQuery == "" {
		return
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return
	}
	for name := range query {
		if sharingParameters[name] || strings.HasPrefix(name, "utm_") {
			delete(query, name)
		}
	}
	u.RawQuery = query.Encode()
	u.ForceQuery = false
}
