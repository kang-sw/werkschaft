package wsdashboard

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const topicTailMaxNames = 256

var topicEntryID = regexp.MustCompile(`^e[1-9][0-9]{0,9}$`)

// handleTopicHydration dispatches before range and legacy handling so mixed
// modes are rejected even when their parameters are empty.
func (d *Daemon) handleTopicHydration(w http.ResponseWriter, r *http.Request, replyID string) bool {
	q := r.URL.Query()
	tails, tail := q["tail"]
	entries, entry := q["entry"]
	if !tail && !entry {
		return false
	}
	bad := func() bool { http.Error(w, "invalid topic hydration", http.StatusBadRequest); return true }
	names := q["name"]
	if tail && entry || len(names) == 0 || q.Has("target") || q.Has("before") || q.Has("after") || q.Has("limit") ||
		q.Has("stubs") || q.Has("fold") || q.Has("through") {
		return bad()
	}
	for _, name := range names {
		if name == "" {
			return bad()
		}
	}
	limit := wswhiteboard.DisplayTail
	if tail {
		if len(tails) != 1 || len(names) > topicTailMaxNames {
			return bad()
		}
		// An empty tail selects the documented default.
		if tails[0] != "" {
			n, err := strconv.Atoi(tails[0])
			if err != nil {
				return bad()
			}
			limit = wswhiteboard.ClampDisplayLimit(n)
		}
	} else if len(names) != 1 || len(entries) != 1 || !topicEntryID.MatchString(entries[0]) {
		return bad()
	}
	var session Session
	ok := d.index != nil && ValidReplyID(replyID)
	if ok {
		session, ok = d.index.Session(replyID)
	}
	if !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return true
	}
	lang, _ := requestLang(r)
	theme := requestTheme(r)
	var raw []byte
	if tail {
		src, has := d.source.(TopicTailSource)
		var fragments []wswhiteboard.TopicFragment
		ok = has
		if ok {
			fragments, ok = src.ReadTopicTail(session.Registration, lang, names, limit)
		}
		type fragment struct {
			Name string `json:"name"`
			HTML string `json:"html"`
		}
		out := struct {
			Topics []fragment `json:"topics"`
		}{Topics: []fragment{}}
		for _, f := range fragments {
			out.Topics = append(out.Topics, fragment{Name: f.Name, HTML: string(wswhiteboard.ThemeFrames(f.HTML, theme))})
		}
		raw, _ = json.Marshal(out)
	} else {
		src, has := d.source.(TopicEntrySource)
		var out TopicEntry
		ok = has
		if ok {
			out, ok = src.ReadTopicEntry(session.Registration, lang, names[0], entries[0])
		}
		out.BodyHTML = wswhiteboard.ThemeFrames(out.BodyHTML, theme)
		raw, _ = json.Marshal(out)
	}
	if !ok {
		http.Error(w, "unknown topic or entry", http.StatusNotFound)
		return true
	}
	serveRevalidatedJSON(w, r, raw)
	return true
}
