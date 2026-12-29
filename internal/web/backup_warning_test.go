// SPDX-License-Identifier: AGPL-3.0-or-later

package web

import (
	"testing"

	"github.com/airencracken/comfylib/autobackup"
	"github.com/airencracken/comfylib/autobackup/autobackuptest"
)

// Owners learn that backups have stopped from the page they open first.
// Members never do.
func TestOwnersAreWarnedWhenBackupsStop(t *testing.T) {
	t.Parallel()
	a, _, owner := ownerBrowser(t)
	member := login(t, a, "alice")
	autobackuptest.CheckWarning(t, autobackuptest.App{
		Name: "songstead", Front: []string{"/"}, Settings: []string{"/admin/settings", "/admin/metrics"},
		Use: func(r *autobackup.Runner) { a.config.Backups = r },
		Get: func(isOwner bool, path string) string {
			b := member
			if isOwner {
				b = owner
			}
			return b.request("GET", path, nil).Body.String()
		},
	})
}
