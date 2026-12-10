// SPDX-License-Identifier: AGPL-3.0-or-later

// Package apikeys mints Songstead API keys and declares what they may do.
//
// A key looks like sgs_<12 base36 prefix>_<32 base36 secret>. Only the
// prefix and a SHA-256 digest of the whole key are stored; the prefix finds
// the row and the digest is compared in constant time.
package apikeys

import (
	"github.com/airencracken/comfylib/apiscope"
	tokens "github.com/airencracken/comfylib/token"
)

// Scheme is the first part of every key.
const Scheme = "sgs"

// Generated is a new key: the full secret, shown once, its prefix and hash.
type Generated = tokens.Prefixed

// Generate mints a new key.
func Generate() Generated { return tokens.NewPrefixed(Scheme) }

// Split returns the lookup prefix of a key shaped like one Songstead issued.
func Split(full string) (prefix string, ok bool) { return tokens.SplitPrefixed(Scheme, full) }

// Verify compares a presented key with a stored digest in constant time.
func Verify(presented, storedHash string) bool { return tokens.VerifyPrefixed(presented, storedHash) }

// ScopeRead lets a key read its owner's listening queue.
const ScopeRead = "read"

// Scopes is everything a Songstead key can be allowed to do. A key holds only
// the scopes its owner chose; nothing is granted by default.
var Scopes = apiscope.MustDeclare(
	apiscope.Scope{Name: ScopeRead, Label: "Read",
		Description: "See your listening queue: titles, artists, services, links, listening status and order. Cannot change anything."},
)

// Bearer reads keys from Authorization: Bearer only. Songstead has no older
// header to keep accepting.
var Bearer = apiscope.Bearer{Shape: apiscope.Prefixed(Scheme)}

// MaxPerMember bounds how many keys one member can hold.
const MaxPerMember = 10
