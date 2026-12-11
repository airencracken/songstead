// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/airencracken/comfylib/join"
	"github.com/airencracken/comfylib/password"
	"golang.org/x/crypto/bcrypt"
)

// Requests to join keep a pending account on the users table: a row is
// pending exactly while join_nonce IS NOT NULL. A pending account can do
// nothing. Every query that treats a user as an active member (sessions,
// sign-in, API keys, member lists, groups, profiles, invitations, counts and
// the last owner check) adds join_nonce IS NULL beside suspended=0 AND join_nonce IS NULL.

// ErrCredentials reports a username and password that do not match an
// active account.
var ErrCredentials = errors.New("username and password did not match")

// JoinModes are the sign-up modes Songstead offers, most open first.
var JoinModes = []join.Mode{join.ModeOpen, join.ModeRequests, join.ModeInviteOnly, join.ModeClosed}

// SignupMode maps the stored "Who can join?" setting to a sign-up mode. The
// stored value "invite" is invitation only.
func (v Settings) SignupMode() join.Mode {
	switch v.JoinMode {
	case "open":
		return join.ModeOpen
	case "requests":
		return join.ModeRequests
	case "closed":
		return join.ModeClosed
	}
	return join.ModeInviteOnly
}

// JoinLimits returns the owner's limits for requests to join. Zero values
// mean the defaults.
func (v Settings) JoinLimits() join.Limits {
	l := join.DefaultLimits()
	if v.JoinWaiting != 0 {
		l.Waiting = v.JoinWaiting
	}
	if v.JoinPerHour != 0 {
		l.PerHour = v.JoinPerHour
	}
	return l
}

// validJoinLimits accepts unset limits or limits within their bounds.
func validJoinLimits(v Settings) bool {
	return (v.JoinWaiting == 0 || (v.JoinWaiting >= join.MinWaiting && v.JoinWaiting <= join.MaxWaiting)) &&
		(v.JoinPerHour == 0 || (v.JoinPerHour >= join.MinPerHour && v.JoinPerHour <= join.MaxPerHour))
}

// SaveJoinLimits stores the owner's limits for requests to join and leaves
// every other setting as it is, in one transaction.
func (s *Store) SaveJoinLimits(ctx context.Context, actor int64, limits join.Limits) error {
	if !limits.Valid() {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := requireOwner(ctx, tx, actor); err != nil {
		return err
	}
	settings, err := readSettings(ctx, tx, DefaultSettings("", ""))
	if err != nil {
		return err
	}
	settings.JoinWaiting, settings.JoinPerHour = limits.Waiting, limits.PerHour
	if err := writeSettings(ctx, tx, settings); err != nil {
		return err
	}
	return tx.Commit()
}

// makeJoinTicketKey stores the random key that signs waiting tickets.
func makeJoinTicketKey(tx *sql.Tx) error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	_, err := tx.Exec("INSERT INTO join_ticket_key(id,secret) VALUES(1,?)", key)
	return err
}

// JoinTicketKey returns the key that signs waiting tickets.
func (s *Store) JoinTicketKey(ctx context.Context) ([]byte, error) {
	var key []byte
	err := s.db.QueryRowContext(ctx, "SELECT secret FROM join_ticket_key WHERE id=1").Scan(&key)
	if err == nil && len(key) < 32 {
		err = errors.New("join ticket key is too short")
	}
	return key, err
}

var dummyHash = sync.OnceValue(func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte("a-dummy-password-never-used"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return hash
})

// Authenticate is the sign-in check. It returns the account and its verified
// password hash for an active member. For a pending account whose password
// is right it returns join.ErrPending with only the account's id, so sign-in
// can show the waiting page instead of starting a session. Anything else is
// ErrCredentials, after the same bcrypt work.
func (s *Store) Authenticate(ctx context.Context, name, secret string) (User, string, error) {
	var u User
	var hash string
	var pending bool
	err := s.db.QueryRowContext(ctx, "SELECT id,username,role,can_invite,suspended,password_hash,join_nonce IS NOT NULL FROM users WHERE username=?", name).
		Scan(&u.ID, &u.Username, &u.Role, &u.CanInvite, &u.Suspended, &hash, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(dummyHash(), []byte(secret))
		return User{}, "", ErrCredentials
	}
	if err != nil {
		return User{}, "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(secret)) != nil || !password.Fits(secret) {
		return User{}, "", ErrCredentials
	}
	if pending {
		return User{ID: u.ID}, "", join.ErrPending
	}
	if u.Suspended {
		return User{}, "", ErrCredentials
	}
	return u, hash, nil
}

// Joins returns the users table as comfylib's join.Store.
func (s *Store) Joins() join.Store { return joins{db: s.db} }

type joins struct{ db *sql.DB }

var _ join.Store = joins{}

func unix(t time.Time) int64 { return t.UTC().Unix() }

func fromUnix(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(v.Int64, 0).UTC()
}

// Create makes a pending member in one transaction: the cap first, so a
// paused form reveals nothing about usernames, then the username.
func (j joins) Create(ctx context.Context, a join.NewAccount, limit int) (join.Request, error) {
	if !a.Identity.IsZero() {
		return join.Request{}, errors.New("songstead does not create accounts from provider sign-in")
	}
	if a.PasswordHash == "" || !join.ValidNonce(a.Nonce) {
		return join.Request{}, ErrInvalid
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return join.Request{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var waiting int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE join_nonce IS NOT NULL AND join_requested_at>?", unix(a.Requested.Add(-join.Lifetime))).Scan(&waiting); err != nil {
		return join.Request{}, err
	}
	if waiting >= limit {
		return join.Request{}, join.ErrPaused
	}
	var taken bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE username=?)", a.Username).Scan(&taken); err != nil {
		return join.Request{}, err
	}
	if taken {
		return join.Request{}, join.ErrTaken
	}
	at := unix(a.Requested)
	result, err := tx.ExecContext(ctx, "INSERT INTO users(username,password_hash,created_at,role,join_nonce,join_requested_at,join_message,join_via) VALUES(?,?,?,'member',?,?,?,?)",
		a.Username, a.PasswordHash, at, a.Nonce, at, a.Message, a.Via)
	if err != nil {
		return join.Request{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return join.Request{}, err
	}
	if err := tx.Commit(); err != nil {
		return join.Request{}, err
	}
	return join.Request{ID: id, Username: a.Username, Message: a.Message, Via: a.Via, Requested: time.Unix(at, 0).UTC(), Nonce: a.Nonce, State: join.Pending}, nil
}

const joinColumns = "id,username,coalesce(join_nonce,''),join_requested_at,join_message,join_via,join_approved_at,coalesce(join_approved_by,0)"

type joinScanner interface{ Scan(...any) error }

func scanJoin(row joinScanner) (join.Request, error) {
	var r join.Request
	var requested, approved sql.NullInt64
	if err := row.Scan(&r.ID, &r.Username, &r.Nonce, &requested, &r.Message, &r.Via, &approved, &r.Approver); err != nil {
		return join.Request{}, err
	}
	switch {
	case r.Nonce != "":
		r.State = join.Pending
		r.Requested = fromUnix(requested)
		r.Approver = 0
	case approved.Valid:
		r.State = join.Member
		r.Requested, r.Approved = fromUnix(requested), fromUnix(approved)
	default:
		r = join.Request{ID: r.ID, Username: r.Username, State: join.Member}
	}
	return r, nil
}

func (j joins) Lookup(ctx context.Context, id int64) (join.Request, error) {
	r, err := scanJoin(j.db.QueryRowContext(ctx, "SELECT "+joinColumns+" FROM users WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return join.Request{}, join.ErrNotFound
	}
	return r, err
}

func (j joins) List(ctx context.Context, since time.Time) ([]join.Request, error) {
	rows, err := j.db.QueryContext(ctx, "SELECT "+joinColumns+" FROM users WHERE join_nonce IS NOT NULL AND join_requested_at>? ORDER BY join_requested_at,id", unix(since))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []join.Request{}
	for rows.Next() {
		r, err := scanJoin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (j joins) Count(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := j.db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE join_nonce IS NOT NULL AND join_requested_at>?", unix(since)).Scan(&n)
	return n, err
}

// Approve makes the pending account an ordinary member. It never touches
// the role, and keeps the request time, message and via as the record.
func (j joins) Approve(ctx context.Context, key join.Key, approver int64, at, since time.Time) (bool, error) {
	return changed(j.db.ExecContext(ctx, "UPDATE users SET join_nonce=NULL,join_approved_by=?,join_approved_at=? WHERE id=? AND join_nonce=? AND join_requested_at>?",
		approver, unix(at), key.ID, key.Nonce, unix(since)))
}

// Remove deletes the pending account with the key, never a member.
func (j joins) Remove(ctx context.Context, key join.Key) (bool, error) {
	return changed(j.db.ExecContext(ctx, "DELETE FROM users WHERE id=? AND join_nonce=?", key.ID, key.Nonce))
}

func (j joins) Expire(ctx context.Context, before time.Time) (int, error) {
	result, err := j.db.ExecContext(ctx, "DELETE FROM users WHERE join_nonce IS NOT NULL AND join_requested_at<=?", unix(before))
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

func changed(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
