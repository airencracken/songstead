// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"errors"
	"testing"
)

func keyCountOf(t *testing.T, s *Store, user int64) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM api_keys WHERE user_id=?`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A reset through a recovery link revokes every API key of that member, and
// only that member, together with their sessions.
func TestPasswordResetRevokesAPIKeys(t *testing.T) {
	t.Parallel()
	s, u, owner := adminFixture(t)
	ctx := t.Context()
	for range 3 {
		if _, _, err := newKey(t, s, u[0], "alice key"); err != nil {
			t.Fatal(err)
		}
	}
	survivor, _, err := newKey(t, s, u[1], "bobby key")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.CreatePasswordReset(ctx, owner, u[0])
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := s.ResetPassword(ctx, raw, "a-new-test-password")
	if err != nil || revoked != 3 {
		t.Fatal(revoked, err)
	}
	if keyCountOf(t, s, u[0]) != 0 {
		t.Fatal("a reset left API keys working")
	}
	if _, _, err := s.APIKeyByPrefix(ctx, survivor.Prefix); err != nil {
		t.Fatal("another member's key was revoked", err)
	}
	// A reset with no keys reports none.
	raw, err = s.CreatePasswordReset(ctx, owner, u[0])
	if err != nil {
		t.Fatal(err)
	}
	if revoked, err := s.ResetPassword(ctx, raw, "a-third-test-password"); err != nil || revoked != 0 {
		t.Fatal(revoked, err)
	}
}

// The terminal set-password command is a recovery too.
func TestSetPasswordRevokesAPIKeys(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	if _, _, err := newKey(t, s, u[0], "alice key"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := newKey(t, s, u[1], "bobby key"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPassword(t.Context(), "alice", "a-local-new-password"); err != nil {
		t.Fatal(err)
	}
	if keyCountOf(t, s, u[0]) != 0 || keyCountOf(t, s, u[1]) != 1 {
		t.Fatal("set-password revoked the wrong keys")
	}
	if err := s.SetPassword(t.Context(), "nobody", "a-local-new-password"); err == nil {
		t.Fatal("unknown member accepted")
	}
}

// A voluntary change by a member who proved the old password keeps their
// keys and reports how many still work.
func TestPasswordChangeKeepsAPIKeys(t *testing.T) {
	t.Parallel()
	s, u := fixture(t)
	for range 2 {
		if _, _, err := newKey(t, s, u[0], "alice key"); err != nil {
			t.Fatal(err)
		}
	}
	_, hash, err := s.Credentials(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	kept, err := s.ChangePassword(t.Context(), u[0], hash, "a-changed-password")
	if err != nil || kept != 2 || keyCountOf(t, s, u[0]) != 2 {
		t.Fatal(kept, err)
	}
	if kept, err := s.ChangePassword(t.Context(), u[0], hash, "a-stale-password"); !errors.Is(err, ErrInvalid) || kept != 0 {
		t.Fatal("stale change", kept, err)
	}
}

// A failure after the keys were deleted rolls everything back: the password,
// the keys, the sessions and the reset link are all as they were.
func TestFailedResetKeepsKeysAndPassword(t *testing.T) {
	t.Parallel()
	s, u, owner := adminFixture(t)
	ctx := t.Context()
	if _, _, err := newKey(t, s, u[0], "alice key"); err != nil {
		t.Fatal(err)
	}
	_, oldHash, err := s.Credentials(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.NewSession(ctx, u[0], oldHash)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.CreatePasswordReset(ctx, owner, u[0])
	if err != nil {
		t.Fatal(err)
	}
	// Sessions are ended after the keys are deleted, so this fails partway.
	if _, err := s.db.Exec("CREATE TRIGGER fail_sessions BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT,'cannot end sessions'); END"); err != nil {
		t.Fatal(err)
	}
	check := func(stage string) {
		t.Helper()
		if keyCountOf(t, s, u[0]) != 1 {
			t.Fatal(stage, "lost the keys")
		}
		if _, hash, err := s.Credentials(ctx, "alice"); err != nil || hash != oldHash {
			t.Fatal(stage, "changed the password", err)
		}
		if _, err := s.Session(ctx, session); err != nil {
			t.Fatal(stage, "ended the session", err)
		}
	}
	if revoked, err := s.ResetPassword(ctx, raw, "a-new-test-password"); err == nil || revoked != 0 {
		t.Fatal("failed reset accepted", revoked)
	}
	check("a failed reset")
	if err := s.CheckPasswordReset(ctx, raw); err != nil {
		t.Fatal("a failed reset used up the link", err)
	}
	if err := s.SetPassword(ctx, "alice", "a-local-new-password"); err == nil {
		t.Fatal("failed set-password accepted")
	}
	check("a failed set-password")
	if _, err := s.db.Exec("DROP TRIGGER fail_sessions"); err != nil {
		t.Fatal(err)
	}
	if revoked, err := s.ResetPassword(ctx, raw, "a-new-test-password"); err != nil || revoked != 1 || keyCountOf(t, s, u[0]) != 0 {
		t.Fatal("reset after the failure", revoked, err)
	}
}
