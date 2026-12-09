// SPDX-License-Identifier: AGPL-3.0-or-later
package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/airencracken/comfylib/navigation"
)

var browseAnchor = regexp.MustCompile(`^(recommendation|song|activity|recent-comment|track)-[1-9][0-9]{0,18}$`)

func browseReturn(raw string) (path, label string) {
	back := navigation.Local(raw)
	if back == nil {
		return "", ""
	}
	switch back.Path {
	case "/shelf", "/inbox":
		label = "your shelf"
		back.Path = "/shelf"
	case "/recent":
		label = "Recent"
	case "/recent/comments":
		label = "recent comments"
	case "/history":
		label = "your history"
	case "/queue":
		label = "your listening queue"
	case "/search":
		label = "search"
	case "/look-back":
		label = "your look back"
	default:
		rawID, isPlaylist := strings.CutPrefix(back.Path, "/playlists/")
		id, err := strconv.ParseInt(rawID, 10, 64)
		if !isPlaylist || err != nil || id < 1 || strconv.FormatInt(id, 10) != rawID {
			return "", ""
		}
		label = "the playlist"
	}
	if back.Fragment != "" && !browseAnchor.MatchString(back.Fragment) {
		back.Fragment, back.RawFragment = "", ""
	}
	return back.String(), label
}

func recommendationLink(id int64, back string, fragments ...string) string {
	target := &url.URL{Path: "/recommendations/" + strconv.FormatInt(id, 10)}
	if len(fragments) != 0 {
		target.Fragment = fragments[0]
	}
	if path, _ := browseReturn(back); path != "" {
		return navigation.Link(target.String(), path)
	}
	return target.String()
}

func detailReturn(r *http.Request) (string, string) {
	if back := r.FormValue("detail_return_to"); back != "" {
		return browseReturn(back)
	}
	return browseReturn(r.FormValue("return_to"))
}

func redirectDetail(w http.ResponseWriter, r *http.Request, id int64, notice, fragment string) {
	back, _ := detailReturn(r)
	target, _ := url.Parse(recommendationLink(id, back, fragment))
	if notice != "" {
		query := target.Query()
		query.Set("saved", notice)
		target.RawQuery = query.Encode()
	}
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
}
