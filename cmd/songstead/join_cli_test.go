// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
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

// list-users shows waiting requests in their own labelled section, after
// the accounts and never among them, with messages quoted so a stranger's
// text cannot drive the terminal.
func TestListUsersShowsRequestsApart(t *testing.T) {
	t.Parallel()
	data := privateDir(t)
	if err := run(t.Context(), []string{"create-owner", "--data-dir", data, "--username", "olive", "--password-stdin"}, strings.NewReader("a-long-owner-password\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"list-users", "--data-dir", data}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Requests to join") {
		t.Fatal("an empty queue printed a section", out.String())
	}
	s, err := store.Open(filepath.Join(data, "songstead.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Joins().Create(t.Context(), join.NewAccount{Username: "petra", PasswordHash: "unusable", Message: "Sam's cousin\n\x1b[31mred", Via: "form", Requested: time.Now().UTC().Truncate(time.Second), Nonce: join.NewNonce()}, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Joins().Create(t.Context(), join.NewAccount{Username: "gone", PasswordHash: "unusable", Via: "form", Requested: time.Now().Add(-join.Lifetime - time.Hour).UTC().Truncate(time.Second), Nonce: join.NewNonce()}, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"list-users", "--data-dir", data}, nil, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	accounts, requests, found := strings.Cut(text, "Requests to join, waiting for an owner")
	if !found || !strings.Contains(accounts, "olive") || strings.Contains(accounts, "petra") {
		t.Fatal("requests are not apart from the accounts", text)
	}
	if !strings.Contains(requests, "petra") || !strings.Contains(requests, ": 1\n") || strings.Contains(requests, "gone") {
		t.Fatal("waiting requests section", text)
	}
	if strings.Contains(text, "\x1b") || !strings.Contains(requests, `"Sam's cousin\n\x1b[31mred"`) {
		t.Fatal("a message reached the terminal unquoted", text)
	}
}
