// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/airencracken/comfylib/join"
	"github.com/airencracken/songstead/internal/store"
	"github.com/airencracken/songstead/internal/web"
)

// The server deletes unanswered requests to join at start, keeps live ones,
// and stops when it shuts down.
func TestExpireJoinRequestsRunsAtStartAndStops(t *testing.T) {
	t.Parallel()
	s, err := store.Open(filepath.Join(t.TempDir(), "songstead.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	a, err := web.New(s, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	make1 := func(name string, at time.Time) join.Request {
		r, err := s.Joins().Create(t.Context(), join.NewAccount{Username: name, PasswordHash: "unusable", Via: "form", Requested: at.UTC().Truncate(time.Second), Nonce: join.NewNonce()}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	old := make1("oldrequest", time.Now().Add(-join.Lifetime-time.Hour))
	live := make1("liverequest", time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { expireJoinRequests(ctx, a, time.Hour); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := s.Joins().Lookup(t.Context(), old.ID); errors.Is(err, join.ErrNotFound) {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("the expired request was not deleted at start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := s.Joins().Lookup(t.Context(), live.ID); err != nil {
		t.Fatal("a live request was deleted", err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("expiry did not stop with the server")
	}
}
