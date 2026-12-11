// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"testing"
)

// undoJoinRequests turns a current database back into schema 17 for the
// tests that rehearse upgrades from older releases: it removes what
// migration 18 adds, so the migration can run again.
func undoJoinRequests(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`DROP INDEX users_join_pending; DROP TABLE join_ticket_key;
ALTER TABLE users DROP COLUMN join_approved_by; ALTER TABLE users DROP COLUMN join_approved_at;
ALTER TABLE users DROP COLUMN join_via; ALTER TABLE users DROP COLUMN join_message;
ALTER TABLE users DROP COLUMN join_requested_at; ALTER TABLE users DROP COLUMN join_nonce;
PRAGMA user_version=17`); err != nil {
		t.Fatal(err)
	}
}
