// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/airencracken/comfylib/apiscope"
	"github.com/airencracken/comfylib/token"
	"github.com/airencracken/songstead/internal/apikeys"
)

// ErrTooManyKeys reports that a member already holds apikeys.MaxPerMember keys.
var ErrTooManyKeys = errors.New("too many API keys")

// APIKey describes a stored key. Hash is set only by APIKeyByPrefix, for
// verification; listings never carry it.
type APIKey struct {
	ID, UserID, CreatedAt int64
	Label, Prefix, Hash   string
	Scopes                string
	// Terms is which wording of the permissions the owner approved; see
	// apikeys.Terms.
	Terms int
}

// QueueOnly reports a key made before keys could read more than the queue.
func (k APIKey) QueueOnly() bool { return k.Terms < apikeys.Terms }

// Grant reads the key's stored scopes. A list this release cannot read is an
// error, and callers treat the key as invalid.
func (k APIKey) Grant() (apiscope.Grant, error) { return apikeys.Scopes.Parse(k.Scopes) }

// CreateAPIKey stores a new key for an active member. The grant must come from
// apikeys.Scopes and hold at least one scope: nothing is allowed by default.
// The per-member limit is checked in the same transaction as the insert.
func (s *Store) CreateAPIKey(ctx context.Context, user int64, label, prefix, hash string, grant apiscope.Grant) (int64, error) {
	label = strings.TrimSpace(label)
	if user < 1 || !validText(label, 1, 64) || strings.ContainsAny(label, "\r\n\t") || len(prefix) != 12 || len(hash) != 64 {
		return 0, ErrInvalid
	}
	// Parsing the grant's own text refuses the zero grant and an empty one;
	// Equal refuses a grant from any other scope set.
	if parsed, err := apikeys.Scopes.Parse(grant.String()); err != nil || !parsed.Equal(grant) {
		return 0, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var active bool
	var held int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND suspended=0 AND join_nonce IS NULL),(SELECT count(*) FROM api_keys WHERE user_id=?)`, user, user).Scan(&active, &held); err != nil {
		return 0, err
	}
	if !active {
		return 0, ErrMissing
	}
	if held >= apikeys.MaxPerMember {
		return 0, ErrTooManyKeys
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO api_keys(user_id,label,prefix,key_hash,scopes,created_at,terms) VALUES(?,?,?,?,?,?,?)`,
		user, label, prefix, hash, grant.String(), time.Now().Unix(), apikeys.Terms)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// APIKeys lists a member's keys, newest first, without their digests.
func (s *Store) APIKeys(ctx context.Context, user int64) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,label,prefix,scopes,created_at,terms FROM api_keys WHERE user_id=? ORDER BY id DESC`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []APIKey
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(&k.ID, &k.UserID, &k.Label, &k.Prefix, &k.Scopes, &k.CreatedAt, &k.Terms); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// RevokeAPIKey deletes one of the member's own keys.
func (s *Store) RevokeAPIKey(ctx context.Context, user, id int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id=? AND user_id=?`, id, user)
	return mutationResult(result, err)
}

// CredentialStamp returns a value that changes with the member's password, and
// so whenever a reset revokes their keys. It is a digest, never the stored hash,
// and is empty when there is no such member.
func (s *Store) CredentialStamp(ctx context.Context, user int64) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id=?`, user).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return token.Hash(hash), nil
}

// EndAPIKey deletes the key with this prefix and this digest of the whole key,
// so knowing only the prefix ends nothing. It works for a suspended owner's key
// too, and a key that doesn't exist is not an error.
func (s *Store) EndAPIKey(ctx context.Context, prefix, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE prefix=? AND key_hash=?`, prefix, hash)
	return err
}

// APIKeyByPrefix finds a key and its owner for authentication. A suspended
// owner's keys are not found.
func (s *Store) APIKeyByPrefix(ctx context.Context, prefix string) (APIKey, User, error) {
	var k APIKey
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT k.id,k.user_id,k.label,k.prefix,k.key_hash,k.scopes,k.created_at,k.terms,u.id,u.username,u.role,u.can_invite,u.suspended
 FROM api_keys k JOIN users u ON u.id=k.user_id WHERE k.prefix=? AND u.suspended=0 AND u.join_nonce IS NULL`, prefix).
		Scan(&k.ID, &k.UserID, &k.Label, &k.Prefix, &k.Hash, &k.Scopes, &k.CreatedAt, &k.Terms, &u.ID, &u.Username, &u.Role, &u.CanInvite, &u.Suspended)
	if errors.Is(err, sql.ErrNoRows) {
		return APIKey{}, User{}, ErrMissing
	}
	return k, u, err
}
