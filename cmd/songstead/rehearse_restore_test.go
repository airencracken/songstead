// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/songstead/internal/store"
)

func TestRestoreRehearsalMigratesOnlyTheDisposableCopy(t *testing.T) {
	ctx := t.Context()
	source := filepath.Join(privateDir(t), "songstead.db")
	s, err := store.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateOwner(ctx, "alice", "a-long-test-password"); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Backup(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Build the same previous schema a release backup would contain.
	prior, err := sql.Open("sqlite", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prior.Exec("DROP INDEX users_join_pending; DROP TABLE join_ticket_key; ALTER TABLE users DROP COLUMN join_approved_by; ALTER TABLE users DROP COLUMN join_approved_at; ALTER TABLE users DROP COLUMN join_via; ALTER TABLE users DROP COLUMN join_message; ALTER TABLE users DROP COLUMN join_requested_at; ALTER TABLE users DROP COLUMN join_nonce; DROP TABLE playlist_items; DROP TABLE playlists; DROP TABLE alternate_links; PRAGMA user_version=14"); err != nil {
		t.Fatal(err)
	}
	if err := prior.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	scratch := privateDir(t)
	args := []string{"rehearse-restore", "--input", snapshot, "--scratch-dir", scratch}
	if err := run(ctx, args, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(snapshot); err != nil || !bytes.Equal(saved, after) {
		t.Fatal("rehearsal changed its input snapshot", err)
	}
	if err := run(ctx, append(args, "--max-bytes", "20"), nil, io.Discard); err == nil {
		t.Fatal("rehearsal ignored its cap")
	}
	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"rehearse-restore", "--input", bad, "--scratch-dir", scratch}, nil, io.Discard); err == nil {
		t.Fatal("rehearsal accepted damaged backup")
	}
	if files, err := os.ReadDir(scratch); err != nil || len(files) != 0 {
		t.Fatal("temporary restore data left behind", files, err)
	}
}
