// SPDX-License-Identifier: AGPL-3.0-or-later
package media

import (
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"
)

func TestSharingParametersDoNotChangeIdentity(t *testing.T) {
	for _, tc := range []struct{ a, b string }{
		{"https://soundcloud.com/artist/track?si=abc&utm_source=clipboard&utm_medium=text&utm_campaign=social_sharing", "https://soundcloud.com/artist/track"},
		{"https://m.soundcloud.com/artist/track", "https://www.soundcloud.com/artist/track?si=1"},
		{"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M?si=abc", "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M"},
		{"https://artist.bandcamp.com/album/name?from=embed&search_item_id=1&search_rank=2", "https://artist.bandcamp.com/album/name"},
		{"https://music.apple.com/us/album/name/123?i=456&ls=1&uo=4&app=music", "https://music.apple.com/us/album/name/123?i=456"},
		{"https://www.youtube.com/@artist?si=x", "https://www.youtube.com/@artist"},
		{"https://artist.bandcamp.com/track/a?b=2&a=1", "https://artist.bandcamp.com/track/a?a=1&b=2"},
	} {
		a, _, err := Identity(tc.a)
		b, _, err2 := Identity(tc.b)
		if err != nil || err2 != nil || a != b {
			t.Errorf("%s and %s differ: %q %q %v %v", tc.a, tc.b, a, b, err, err2)
		}
	}
	for _, tc := range []struct{ a, b string }{
		{"https://music.apple.com/us/album/name/123?i=1", "https://music.apple.com/us/album/name/123?i=2"},
		{"https://soundcloud.com/artist/one?si=x", "https://soundcloud.com/artist/two?si=x"},
		// Unrecognised sites keep their whole query: Songstead cannot know what it selects.
		{"https://music.example/song?si=1", "https://music.example/song?si=2"},
		{"https://music.example/song?utm_source=a", "https://music.example/song"},
		{"https://soundcloud.com.example/artist/track?si=1", "https://soundcloud.com.example/artist/track"},
	} {
		a, _, _ := Identity(tc.a)
		b, _, _ := Identity(tc.b)
		if a == b {
			t.Errorf("%s and %s merged as %q", tc.a, tc.b, a)
		}
	}
}

// Property: adding any mix of sharing parameters, in any order, to a
// recognised link never changes its identity, and the identity never keeps one.
func TestSharingParametersProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	names := make([]string, 0, len(sharingParameters)+2)
	for name := range sharingParameters {
		names = append(names, name)
	}
	names = append(names, "utm_source", "utm_whatever")
	bases := []string{"https://soundcloud.com/a/b", "https://open.spotify.com/show/xyz", "https://x.bandcamp.com/track/t?keep=1", "https://music.apple.com/us/album/a/1?i=9", "https://pandora.com/artist/a"}
	for range 500 {
		base := bases[rng.IntN(len(bases))]
		want, _, err := Identity(base)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(base)
		q := u.Query()
		for range 1 + rng.IntN(5) {
			value := make([]byte, rng.IntN(12))
			for i := range value {
				value[i] = "abcXYZ019-_.~%20+&="[rng.IntN(19)]
			}
			q.Add(names[rng.IntN(len(names))], string(value))
		}
		u.RawQuery = q.Encode()
		got, _, err := Identity(u.String())
		if err != nil {
			t.Fatal(u, err)
		}
		if got != want {
			t.Fatalf("%s gave %q, want %q", u, got, want)
		}
		parsed, _ := url.Parse(got)
		for name := range parsed.Query() {
			if sharingParameters[name] || strings.HasPrefix(name, "utm_") {
				t.Fatalf("identity %q kept %s", got, name)
			}
		}
	}
}

func TestSharingAdversarialQueries(t *testing.T) {
	for _, raw := range []string{
		"https://soundcloud.com/a/b?%zz=1",
		"https://soundcloud.com/a/b?si",
		"https://soundcloud.com/a/b?=&&&si=1",
		"https://soundcloud.com/a/b?" + strings.Repeat("si=1&", 600),
		"https://soundcloud.com/a/b?;si=1",
	} {
		key, _, err := Identity(raw)
		if err != nil || !strings.HasPrefix(key, "https://soundcloud.com/a/b") {
			t.Errorf("%.60s: %q %v", raw, key, err)
		}
	}
}
