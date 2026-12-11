// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"testing"
)

func TestMemberProfileMigrationPreservesAccounts(t *testing.T) {
	t.Parallel()
	s, users := fixture(t)
	id := users[0]
	ctx := t.Context()
	var path, beforeName, beforeHash string
	if err := s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT username,password_hash FROM users WHERE id=?", id).Scan(&beforeName, &beforeHash); err != nil {
		t.Fatal(err)
	}
	undoJoinRequests(t, s.db)
	if _, err := s.db.Exec("DROP TRIGGER IF EXISTS search_recommendations_insert; DROP TRIGGER IF EXISTS search_recommendations_update; DROP TRIGGER IF EXISTS search_recommendations_delete; DROP TRIGGER IF EXISTS search_recommendation_labels_insert; DROP TRIGGER IF EXISTS search_recommendation_labels_update; DROP TRIGGER IF EXISTS search_recommendation_labels_delete; DROP TRIGGER IF EXISTS search_media_update; DROP TABLE IF EXISTS music_search; ALTER TABLE recommendations DROP COLUMN title_override; ALTER TABLE recommendations DROP COLUMN artist_override; ALTER TABLE recommendations DROP COLUMN kind_override; DROP INDEX music_states_liked; ALTER TABLE music_states DROP COLUMN liked; DROP TABLE member_profiles; PRAGMA user_version=7"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { upgraded.Close() })
	var name, hash string
	if err := upgraded.db.QueryRow("SELECT username,password_hash FROM users WHERE id=?", id).Scan(&name, &hash); err != nil || name != beforeName || hash != beforeHash {
		t.Fatal("upgrade changed account identity", name, err)
	}
	p, err := upgraded.MemberProfile(ctx, id)
	if err != nil || p.Username != "alice" || p.Biography.Name != "" || p.Biography.Bio != "" || len(p.Biography.Links) != 0 {
		t.Fatal("upgrade populated optional profile fields", p, err)
	}
	var profiles int
	if err = upgraded.db.QueryRow("SELECT count(*) FROM member_profiles").Scan(&profiles); err != nil || profiles != 0 {
		t.Fatal("upgrade created unwanted biographies", profiles, err)
	}
}
