// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/airencracken/comfylib/apiscope"
	"github.com/airencracken/songstead/internal/apikeys"
)

func newKey(t *testing.T, s *Store, user int64, label string) (apikeys.Generated, int64, error) {
	t.Helper()
	gen := apikeys.Generate()
	id, err := s.CreateAPIKey(t.Context(), user, label, gen.Prefix, gen.Hash, apikeys.Scopes.MustGrant(apikeys.ScopeRead))
	return gen, id, err
}

func TestAPIKeysStoreOnlyWhatTheOwnerChose(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	gen, id, err := newKey(t, s, u[0], "  Kitchen screen  ")
	if err != nil {
		t.Fatal(err)
	}
	key, owner, err := s.APIKeyByPrefix(t.Context(), gen.Prefix)
	if err != nil || key.ID != id || owner.ID != u[0] || key.Hash != gen.Hash || key.Label != "Kitchen screen" || key.Scopes != "read" {
		t.Fatal(key, owner, err)
	}
	grant, err := key.Grant()
	if err != nil || !grant.Equal(apikeys.Scopes.MustGrant("read")) {
		t.Fatal(grant, err)
	}
	listed, err := s.APIKeys(t.Context(), u[0])
	if err != nil || len(listed) != 1 || listed[0].Hash != "" || listed[0].Prefix != gen.Prefix {
		t.Fatal("listing", listed, err)
	}
	if others, _ := s.APIKeys(t.Context(), u[1]); len(others) != 0 {
		t.Fatal("another member sees the key", others)
	}
	// Revoking is owner-only.
	if err := s.RevokeAPIKey(t.Context(), u[1], id); !errors.Is(err, ErrMissing) {
		t.Fatal("another member revoked", err)
	}
	if err := s.RevokeAPIKey(t.Context(), u[0], id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.APIKeyByPrefix(t.Context(), gen.Prefix); !errors.Is(err, ErrMissing) {
		t.Fatal("revoked key found", err)
	}
	if err := s.RevokeAPIKey(t.Context(), u[0], id); !errors.Is(err, ErrMissing) {
		t.Fatal("second revoke", err)
	}
}

func TestCreateAPIKeyRefusesBadInput(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	gen := apikeys.Generate()
	read := apikeys.Scopes.MustGrant("read")
	foreign := apiscope.MustDeclare(apiscope.Scope{Name: "read", Label: "Read", Description: "Elsewhere."}).MustGrant("read")
	cases := map[string]func() (int64, error){
		"no grant": func() (int64, error) {
			return s.CreateAPIKey(t.Context(), u[0], "x", gen.Prefix, gen.Hash, apiscope.Grant{})
		},
		"empty grant": func() (int64, error) {
			return s.CreateAPIKey(t.Context(), u[0], "x", gen.Prefix, gen.Hash, apikeys.Scopes.None())
		},
		"foreign grant": func() (int64, error) { return s.CreateAPIKey(t.Context(), u[0], "x", gen.Prefix, gen.Hash, foreign) },
		"no label":      func() (int64, error) { return s.CreateAPIKey(t.Context(), u[0], " ", gen.Prefix, gen.Hash, read) },
		"long label": func() (int64, error) {
			return s.CreateAPIKey(t.Context(), u[0], strings.Repeat("é", 65), gen.Prefix, gen.Hash, read)
		},
		"newline":      func() (int64, error) { return s.CreateAPIKey(t.Context(), u[0], "a\nb", gen.Prefix, gen.Hash, read) },
		"short prefix": func() (int64, error) { return s.CreateAPIKey(t.Context(), u[0], "x", "abc", gen.Hash, read) },
		"short hash":   func() (int64, error) { return s.CreateAPIKey(t.Context(), u[0], "x", gen.Prefix, "abc", read) },
		"no user":      func() (int64, error) { return s.CreateAPIKey(t.Context(), 0, "x", gen.Prefix, gen.Hash, read) },
	}
	for name, create := range cases {
		if _, err := create(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.CreateAPIKey(t.Context(), 999, "x", gen.Prefix, gen.Hash, read); !errors.Is(err, ErrMissing) {
		t.Error("unknown member", err)
	}
	if _, err := s.db.Exec(`UPDATE users SET suspended=1 WHERE id=?`, u[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAPIKey(t.Context(), u[2], "x", gen.Prefix, gen.Hash, read); !errors.Is(err, ErrMissing) {
		t.Error("suspended member", err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM api_keys`).Scan(&count); err != nil || count != 0 {
		t.Fatal("refused keys stored", count, err)
	}
	// The table refuses rows the code would never write.
	for _, row := range []string{
		`INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(1,'x','abcdefghijkl','` + gen.Hash + `','',1)`,
		`INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(1,'x','abcdefghijkl','` + gen.Hash + `',' read',1)`,
		`INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(1,'','abcdefghijkl','` + gen.Hash + `','read',1)`,
		`INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(999,'x','abcdefghijkl','` + gen.Hash + `','read',1)`,
	} {
		if _, err := s.db.Exec(row); err == nil {
			t.Error("schema accepted", row)
		}
	}
}

// A stored list naming a scope this release does not know is unreadable, so
// the key is treated as invalid rather than as holding fewer scopes.
func TestUnreadableStoredScopesFailClosed(t *testing.T) {
	t.Parallel()
	for _, scopes := range []string{"admin", "read admin", "Read", "read  read", "read\tx"} {
		if _, err := (APIKey{Scopes: scopes}).Grant(); err == nil {
			t.Errorf("%q parsed", scopes)
		}
	}
	if grant, err := (APIKey{Scopes: "read read"}).Grant(); err != nil || grant.String() != "read" {
		t.Error("duplicates", grant, err)
	}
}

// Concurrent creation cannot pass the per-member limit, and every stored key
// keeps exactly its own hash.
func TestConcurrentKeyCreationKeepsTheLimit(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := map[string]string{}
	refused := 0
	for range apikeys.MaxPerMember + 15 {
		wg.Go(func() {
			gen, _, err := newKey(t, s, u[0], "racer")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made[gen.Prefix] = gen.Hash
			case errors.Is(err, ErrTooManyKeys):
				refused++
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(made) != apikeys.MaxPerMember || refused != 15 {
		t.Fatal(len(made), refused)
	}
	for prefix, hash := range made {
		key, _, err := s.APIKeyByPrefix(t.Context(), prefix)
		if err != nil || key.Hash != hash {
			t.Fatal(prefix, err)
		}
	}
	// The limit is per member.
	if _, _, err := newKey(t, s, u[1], "other"); err != nil {
		t.Fatal(err)
	}
}

func TestAPIKeysFollowTheirOwner(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	gen, _, err := newKey(t, s, u[0], "Kitchen")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE users SET suspended=1 WHERE id=?`, u[0]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.APIKeyByPrefix(t.Context(), gen.Prefix); !errors.Is(err, ErrMissing) {
		t.Fatal("suspended owner's key found", err)
	}
	if _, err := s.db.Exec(`DELETE FROM users WHERE id=?`, u[0]); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM api_keys`).Scan(&count); err != nil || count != 0 {
		t.Fatal("keys outlived their owner", count, err)
	}
}

func TestCreateAPIKeyRefusesInactiveAccounts(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	for i, change := range []string{"suspended=1", "join_nonce='" + strings.Repeat("a", 32) + "'"} {
		if _, err := s.db.Exec("UPDATE users SET "+change+" WHERE id=?", u[i]); err != nil {
			t.Fatal(err)
		}
		if _, _, err := newKey(t, s, u[i], "Kitchen"); !errors.Is(err, ErrMissing) {
			t.Errorf("%s: %v", change, err)
		}
	}
}

func TestCredentialStampFollowsThePassword(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	stamp := func(user int64) string {
		t.Helper()
		v, err := s.CredentialStamp(t.Context(), user)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	var stored, name string
	if err := s.db.QueryRow(`SELECT password_hash,username FROM users WHERE id=?`, u[0]).Scan(&stored, &name); err != nil {
		t.Fatal(err)
	}
	first := stamp(u[0])
	if first == "" || first == stored || first != stamp(u[0]) || first == stamp(u[1]) || stamp(999) != "" {
		t.Fatal("stamp", first)
	}
	// Setting the same password again still revokes the keys, so it counts.
	for range 2 {
		before := stamp(u[0])
		if err := s.SetPassword(t.Context(), name, "a-new-test-password"); err != nil {
			t.Fatal(err)
		}
		if stamp(u[0]) == before {
			t.Fatal("a reset kept the stamp")
		}
	}
}

func TestEndAPIKeyNeedsTheWholeKey(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	gen, _, err := newKey(t, s, u[0], "Kitchen")
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := newKey(t, s, u[0], "Office")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{gen.Prefix, other.Hash}, {other.Prefix, gen.Hash}, {gen.Prefix, ""}, {"", gen.Hash}} {
		if err := s.EndAPIKey(t.Context(), bad[0], bad[1]); err != nil {
			t.Fatal(err)
		}
	}
	if keys, _ := s.APIKeys(t.Context(), u[0]); len(keys) != 2 {
		t.Fatal("half a key ended one", keys)
	}
	for range 2 { // ending an ended key succeeds too
		if err := s.EndAPIKey(t.Context(), gen.Prefix, gen.Hash); err != nil {
			t.Fatal(err)
		}
	}
	if keys, _ := s.APIKeys(t.Context(), u[0]); len(keys) != 1 || keys[0].Prefix != other.Prefix {
		t.Fatal("keys left", keys)
	}
}

func TestServiceNamesTheMusicService(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string][2]string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":           {"youtube", "YouTube"},
		"https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC": {"spotify", "Spotify"},
		"https://Music.Example/x":                               {"other", "music.example"},
		"not a link":                                            {"", ""},
		"javascript:alert(1)":                                   {"", ""},
	} {
		key, name := Service(raw)
		if key != want[0] || name != want[1] {
			t.Errorf("%s: %q %q", raw, key, name)
		}
	}
}
