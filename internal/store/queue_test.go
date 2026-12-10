// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"fmt"
	"slices"
	"testing"
)

func TestListeningQueueMoveIsAtomic(t *testing.T) {
	t.Parallel()
	s, users := fixture(t)
	for _, address := range []string{"https://example.org/a", "https://example.org/b"} {
		id, err := s.Recommend(t.Context(), users[1], users[0], address, "Song")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.React(t.Context(), users[0], id, Reaction{Listening: "revisit"}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.Queue(t.Context(), users[0])
	if err != nil || len(before) != 2 {
		t.Fatal(before, err)
	}
	if _, err := s.db.Exec(fmt.Sprintf(`CREATE TRIGGER reject_rank BEFORE INSERT ON music_queue_order
		WHEN NEW.media_id=%d BEGIN SELECT RAISE(ABORT,'fixture'); END`, before[0].MediaID)); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveQueue(t.Context(), users[0], before[1].MediaID, -1); err == nil {
		t.Fatal("the partial reorder succeeded")
	}
	after, err := s.Queue(t.Context(), users[0])
	if err != nil || !slices.Equal(before, after) {
		t.Fatal("a failed reorder changed the queue", after, err)
	}
	if _, err := s.db.Exec("INSERT INTO music_queue_order VALUES(?,?,?)", before[1].MediaID, users[0], -1); err == nil {
		t.Fatal("negative queue rank was accepted")
	}
}
