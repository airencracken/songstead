// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/quick"
	"time"

	"github.com/airencracken/comfylib/join"
	"github.com/airencracken/comfylib/join/jointest"
	"github.com/airencracken/comfylib/token"
	"github.com/airencracken/songstead/internal/apikeys"
	"golang.org/x/crypto/bcrypt"
)

func openJoinStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "songstead.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func cheapHash(secret string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	return string(hash), err
}

// pendingAccount makes a request to join directly through the Store.
func pendingAccount(t *testing.T, s *Store, name string, at time.Time) join.Request {
	t.Helper()
	hash, err := cheapHash(jointest.Password)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Joins().Create(t.Context(), join.NewAccount{Username: name, PasswordHash: hash, Message: "Hello from " + name, Via: "form", Requested: at.UTC().Truncate(time.Second), Nonce: join.NewNonce()}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestJoinStoreContract(t *testing.T) {
	t.Parallel()
	storeOf := func(js join.Store) *Store { return &Store{db: js.(joins).db} }
	jointest.CheckStore(t, jointest.StoreSetup{
		Open: func(t *testing.T) (join.Store, int64) {
			s := openJoinStore(t)
			id, err := s.CreateUser(t.Context(), jointest.Existing, jointest.ExistingPassword)
			if err != nil {
				t.Fatal(err)
			}
			return s.Joins(), id
		},
		Hash: cheapHash,
		Authenticate: func(t *testing.T, js join.Store, name, secret string) (int64, error) {
			u, _, err := storeOf(js).Authenticate(context.Background(), name, secret)
			return u.ID, err
		},
		Privileged: func(t *testing.T, js join.Store, id int64) bool {
			var role string
			if err := storeOf(js).db.QueryRow("SELECT role FROM users WHERE id=?", id).Scan(&role); err != nil {
				t.Fatal(err)
			}
			return role != "member"
		},
	})
}

func TestJoinMigrationFreshAndUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "songstead.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.JoinTicketKey(ctx)
	if err != nil || len(key) != 32 {
		t.Fatal("fresh install has no ticket key", len(key), err)
	}
	owner, err := s.CreateOwner(ctx, "olive", "a-long-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	member, err := s.CreateUser(ctx, "milo", "a-long-member-password")
	if err != nil {
		t.Fatal(err)
	}
	// Back to schema 17, as a 0.23 database is, then upgrade.
	undoJoinRequests(t, s.db)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal("a schema 17 backup is refused", err)
	}
	if _, err := OpenCurrent(path); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatal("an account command migrated the old schema", err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != currentSchema {
		t.Fatal("schema", version, err)
	}
	upgraded, err := s.JoinTicketKey(ctx)
	if err != nil || len(upgraded) != 32 || string(upgraded) == string(key) {
		t.Fatal("the upgrade made no fresh ticket key", err)
	}
	for _, id := range []int64{owner, member} {
		r, err := s.Joins().Lookup(ctx, id)
		if err != nil || r.State != join.Member || r.JoinedByRequest() || r.Nonce != "" {
			t.Fatal("an existing account is not an ordinary member after the upgrade", r, err)
		}
	}
	accounts, err := s.Accounts(ctx)
	if err != nil || len(accounts) != 2 {
		t.Fatal("accounts after the upgrade", accounts, err)
	}
	if u, _, err := s.Authenticate(ctx, "milo", "a-long-member-password"); err != nil || u.ID != member {
		t.Fatal("an existing member cannot sign in after the upgrade", err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal("the upgraded database is refused", err)
	}
	// The index the queue reads exists and is partial.
	var sqlText string
	if err := s.db.QueryRow("SELECT sql FROM sqlite_master WHERE name='users_join_pending'").Scan(&sqlText); err != nil || !strings.Contains(sqlText, "WHERE join_nonce IS NOT NULL") {
		t.Fatal("pending index", sqlText, err)
	}
	// The columns refuse malformed values.
	for _, bad := range []string{
		"UPDATE users SET join_nonce='short' WHERE id=?",
		"UPDATE users SET join_nonce='" + strings.Repeat("G", 32) + "' WHERE id=?",
		"UPDATE users SET join_message='" + strings.Repeat("x", 501) + "' WHERE id=?",
	} {
		if _, err := s.db.Exec(bad, member); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestJoinMigrationFailureIsAtomic(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "songstead.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(t.Context(), "milo", "a-long-member-password"); err != nil {
		t.Fatal(err)
	}
	// Leave a conflicting table behind so migration 18 fails half way.
	undoJoinRequests(t, s.db)
	if _, err := s.db.Exec("CREATE TABLE join_ticket_key(x)"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("a conflicting migration was accepted")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var version, columns int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 17 {
		t.Fatal("a failed migration changed the schema version", version, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('users') WHERE name LIKE 'join_%'").Scan(&columns); err != nil || columns != 0 {
		t.Fatal("a failed migration left columns behind", columns, err)
	}
}

func TestJoinSnapshotValidation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for name, forge := range map[string]string{
		"no key":               "DELETE FROM join_ticket_key",
		"pending owner":        "UPDATE users SET role='owner' WHERE join_nonce IS NOT NULL",
		"no request":           "UPDATE users SET join_requested_at=NULL WHERE join_nonce IS NOT NULL",
		"approved yet pending": "UPDATE users SET join_approved_at=1 WHERE join_nonce IS NOT NULL",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "songstead.db")
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			pendingAccount(t, s, "pending", time.Now())
			if err := ValidateSnapshot(ctx, path); err != nil {
				t.Fatal("a database with a request is refused", err)
			}
			if _, err := s.db.Exec(forge); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if err := ValidateSnapshot(ctx, path); err == nil {
				t.Fatal("a forged snapshot was accepted")
			}
		})
	}
}

// A pending account is not a member anywhere: every query that treats a
// user as active leaves it out.
func TestPendingAccountsAreNotMembers(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openJoinStore(t)
	owner, err := s.CreateOwner(ctx, "olive", "a-long-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	member, err := s.CreateUser(ctx, "milo", "a-long-member-password")
	if err != nil {
		t.Fatal(err)
	}
	p := pendingAccount(t, s, "petra", time.Now())

	if _, _, err := s.Authenticate(ctx, "petra", jointest.Password); !errors.Is(err, join.ErrPending) {
		t.Fatal("a pending account's password must give ErrPending", err)
	}
	if _, _, err := s.Authenticate(ctx, "petra", "a wrong password 1"); !errors.Is(err, ErrCredentials) {
		t.Fatal("a pending account with a wrong password must look like any failure", err)
	}
	if _, _, err := s.Credentials(ctx, "petra"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("Credentials found a pending account", err)
	}
	var hash string
	if err := s.db.QueryRow("SELECT password_hash FROM users WHERE id=?", p.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NewSession(ctx, p.ID, hash); err == nil {
		t.Fatal("a pending account got a session")
	}
	// A session row planted for it is refused.
	secret, digest := token.New()
	if _, err := s.db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,?)", digest, p.ID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, secret); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("a planted session works for a pending account", err)
	}
	// So is an API key row.
	if _, err := s.db.Exec("INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,?,1)", p.ID, "planted", "sgk_aaaaaaaa", strings.Repeat("a", 64), "read"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.APIKeyByPrefix(ctx, "sgk_aaaaaaaa"); err == nil {
		t.Fatal("a planted API key works for a pending account")
	}
	users, err := s.Users(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.ID == p.ID {
			t.Fatal("a pending account is offered as a recipient")
		}
	}
	accounts, err := s.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range accounts {
		if u.ID == p.ID {
			t.Fatal("a pending account is listed with the members")
		}
	}
	if _, err := s.Recommend(ctx, member, p.ID, "https://example.org/song", "for you"); !errors.Is(err, ErrInvalid) {
		t.Fatal("music was sent to a pending account", err)
	}
	if _, err := s.SaveGroup(ctx, member, 0, "Friends", []int64{p.ID}); err == nil {
		t.Fatal("a pending account joined a group")
	}
	if _, err := s.MemberProfile(ctx, p.ID); err == nil {
		t.Fatal("a pending account has a member profile")
	}
	if err := s.ChangeAccount(ctx, owner, p.ID, "role", "owner"); !errors.Is(err, ErrMissing) {
		t.Fatal("an owner promoted a pending account", err)
	}
	if err := s.ChangeAccount(ctx, owner, p.ID, "can_invite", "1"); !errors.Is(err, ErrMissing) {
		t.Fatal("a pending account was allowed to invite", err)
	}
	if err := s.SetRole(ctx, "petra", "owner"); err == nil {
		t.Fatal("set-role promoted a pending account")
	}
	if err := s.SetPassword(ctx, "petra", "a-new-long-password"); err == nil {
		t.Fatal("set-password changed a pending account")
	}
	if _, err := s.CreatePasswordReset(ctx, owner, p.ID); err == nil {
		t.Fatal("an owner made a recovery link for a pending account")
	}
	if _, err := s.CreateInvitation(ctx, p.ID, "", 1, 1); !errors.Is(err, ErrForbidden) {
		t.Fatal("a pending account made an invitation", err)
	}
	if err := s.SetTimezone(ctx, p.ID, "Europe/London"); err == nil {
		t.Fatal("a pending account saved a time zone")
	}
	grant, err := apikeys.Scopes.Parse("read")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAPIKey(ctx, p.ID, "label", "sgk_bbbbbbbb", strings.Repeat("b", 64), grant); err == nil {
		t.Fatal("a pending account made an API key")
	}
	// The member count leaves it out: two members, not three.
	if got := membersMetric(t, s); got != 2 {
		t.Fatal("member count", got)
	}
	// Forged into an owner, it still counts for nothing: it cannot act as
	// an owner, and it is not the active owner that protects the last one.
	if _, err := s.db.Exec("UPDATE users SET role='owner' WHERE id=?", p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(ctx, p.ID, nil); !errors.Is(err, ErrForbidden) {
		t.Fatal("a pending account acted as an owner", err)
	}
	if err := s.ChangeAccount(ctx, owner, owner, "role", "member"); !errors.Is(err, ErrInvalid) {
		t.Fatal("a pending owner counted as the remaining owner", err)
	}
}

func membersMetric(t *testing.T, s *Store) int64 {
	t.Helper()
	metrics, err := s.Metrics(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range metrics {
		if m.Label == "Members" {
			return m.Value
		}
	}
	t.Fatal("no Members metric")
	return 0
}

func TestJoinSettingsModesAndLimits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openJoinStore(t)
	owner, err := s.CreateOwner(ctx, "olive", "a-long-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	for stored, want := range map[string]join.Mode{"open": join.ModeOpen, "requests": join.ModeRequests, "invite": join.ModeInviteOnly, "closed": join.ModeClosed, "": join.ModeInviteOnly, "invite-only": join.ModeInviteOnly} {
		if got := (Settings{JoinMode: stored}).SignupMode(); got != want {
			t.Errorf("stored %q = %q, want %q", stored, got, want)
		}
	}
	defaults := DefaultSettings("", "")
	if defaults.SignupMode() != join.ModeInviteOnly || defaults.JoinLimits() != join.DefaultLimits() {
		t.Fatal("requests must be off and limits default on a new or upgraded instance", defaults.SignupMode(), defaults.JoinLimits())
	}
	v := defaults
	v.JoinMode = "requests"
	if err := s.SaveSettings(ctx, owner, &v); err != nil {
		t.Fatal("the requests mode is refused", err)
	}
	v.JoinMode = "invite-only"
	if err := s.SaveSettings(ctx, owner, &v); !errors.Is(err, ErrInvalid) {
		t.Fatal("an unknown stored mode was accepted", err)
	}
	for _, bad := range []join.Limits{{Waiting: 0, PerHour: 5}, {Waiting: 1001, PerHour: 5}, {Waiting: 50, PerHour: 0}, {Waiting: 50, PerHour: 61}} {
		if err := s.SaveJoinLimits(ctx, owner, bad); !errors.Is(err, ErrInvalid) {
			t.Fatal("limits outside their bounds were stored", bad, err)
		}
	}
	member, err := s.CreateUser(ctx, "milo", "a-long-member-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJoinLimits(ctx, member, join.Limits{Waiting: 3, PerHour: 2}); !errors.Is(err, ErrForbidden) {
		t.Fatal("a member changed the limits", err)
	}
	for _, good := range []join.Limits{{Waiting: 1, PerHour: 1}, {Waiting: 1000, PerHour: 60}, {Waiting: 3, PerHour: 2}} {
		if err := s.SaveJoinLimits(ctx, owner, good); err != nil {
			t.Fatal(good, err)
		}
		got, err := s.Settings(ctx, defaults)
		if err != nil || got.JoinLimits() != good || got.JoinMode != "requests" {
			t.Fatal("limits round trip", got.JoinLimits(), got.JoinMode, err)
		}
	}
	// Saving the other settings keeps the limits.
	v.JoinMode, v.Name = "requests", "Renamed"
	if err := s.SaveSettings(ctx, owner, &v); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Settings(ctx, defaults); got.JoinLimits() != (join.Limits{Waiting: 3, PerHour: 2}) || got.Name != "Renamed" {
		t.Fatal("saving settings reset the limits", got.JoinLimits())
	}
	// Forged limits outside the bounds make the stored settings invalid.
	if err := ValidateSettings(Settings{Name: "x", WelcomeTitle: "x", JoinMode: "requests", DiscussionMode: "songstead", JoinWaiting: 5000}); !errors.Is(err, ErrInvalid) {
		t.Fatal("forged limits validated", err)
	}
}

// Settings and limits saved at the same moment both stick.
func TestJoinLimitsAndSettingsSaveAtomically(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openJoinStore(t)
	owner, err := s.CreateOwner(ctx, "olive", "a-long-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	for round := range 10 {
		v := DefaultSettings("", "")
		v.Name = fmt.Sprintf("Round %d", round)
		limits := join.Limits{Waiting: 10 + round, PerHour: 1 + round}
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		wg.Go(func() { errs <- s.SaveSettings(ctx, owner, &v) })
		wg.Go(func() { errs <- s.SaveJoinLimits(ctx, owner, limits) })
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.Settings(ctx, DefaultSettings("", ""))
		if err != nil || got.Name != v.Name || got.JoinLimits() != limits {
			t.Fatalf("round %d: name %q limits %v, want %q %v (%v)", round, got.Name, got.JoinLimits(), v.Name, limits, err)
		}
	}
}

// Whatever a requester writes, the store keeps the cleaned message and
// username exactly, and the account stays pending and unprivileged.
func TestJoinRequestRoundTripProperty(t *testing.T) {
	t.Parallel()
	s := openJoinStore(t)
	at := time.Now().UTC().Truncate(time.Second)
	n := 0
	check := func(raw string) bool {
		message, err := join.Clean(raw)
		if err != nil {
			return true
		}
		n++
		name := fmt.Sprintf("prop%d", n)
		r, err := s.Joins().Create(t.Context(), join.NewAccount{Username: name, PasswordHash: "x", Message: message, Via: "form", Requested: at, Nonce: join.NewNonce()}, 1000)
		if err != nil {
			t.Log(err)
			return false
		}
		got, err := s.Joins().Lookup(t.Context(), r.ID)
		var role string
		_ = s.db.QueryRow("SELECT role FROM users WHERE id=?", r.ID).Scan(&role)
		return err == nil && got == r && got.State == join.Pending && role == "member" && got.Requested.Equal(at)
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatal(err)
	}
}

// Expire, the cap and the queue agree on when a request expires: at
// Requested plus Lifetime it is gone from all three.
func TestJoinExpiryBoundary(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openJoinStore(t)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := pendingAccount(t, s, "petra", at)
	since := at.Add(time.Second).Add(-join.Lifetime)
	if n, err := s.Joins().Count(ctx, since); err != nil || n != 1 {
		t.Fatal("a live request is not counted", n, err)
	}
	if n, err := s.Joins().Expire(ctx, at.Add(-time.Second)); err != nil || n != 0 {
		t.Fatal("Expire deleted a live request", n, err)
	}
	if n, err := s.Joins().Count(ctx, at); err != nil || n != 0 {
		t.Fatal("an expired request is counted", n, err)
	}
	if ok, err := s.Joins().Approve(ctx, r.Key(), 1, at, at); err != nil || ok {
		t.Fatal("an expired request was approved", ok, err)
	}
	if n, err := s.Joins().Expire(ctx, at); err != nil || n != 1 {
		t.Fatal("Expire left an expired request", n, err)
	}
	if _, err := s.Joins().Lookup(ctx, r.ID); !errors.Is(err, join.ErrNotFound) {
		t.Fatal("an expired request is still there", err)
	}
}
