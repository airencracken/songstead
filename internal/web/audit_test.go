// SPDX-License-Identifier: AGPL-3.0-or-later
package web

import (
	"net/url"
	"strconv"
	"testing"
)

// An unknown or malformed group member is a bad request, never a server error.
func TestGroupFormRefusesUnknownMembers(t *testing.T) {
	t.Parallel()
	a, ids := fixture(t)
	b := login(t, a, "alice")
	for _, values := range []url.Values{
		{"name": {"Pals"}, "members": {"999999"}},
		{"name": {"Pals"}, "member_999999": {"1"}},
		{"name": {"Pals"}, "members": {strconv.FormatInt(ids[1], 10) + ",999999"}},
	} {
		if w := b.request("POST", "/groups", values); w.Code != 422 {
			t.Fatalf("%v gave %d", values, w.Code)
		}
	}
	groups, err := a.store.Groups(t.Context(), ids[0])
	if err != nil || len(groups) != 0 {
		t.Fatal("a refused group was saved", groups, err)
	}
	if w := b.request("POST", "/groups", url.Values{"name": {"Pals"}, "members": {strconv.FormatInt(ids[1], 10)}}); w.Code != 303 {
		t.Fatal("a valid group was refused", w.Code)
	}
}
