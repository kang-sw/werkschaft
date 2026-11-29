// Frontend dump route: a single in-memory slot that echoes a browser-built
// diagnostics zip back as an attachment. The desktop webview refuses blob:
// downloads and only saves a dashboard-origin URL, so the dump (built entirely
// client-side, even with a half-broken daemon frame) is POSTed here and then
// navigated to as an ordinary download. Memory only: no disk I/O, one slot,
// short lifetime, bounded size.

package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const (
	frontendDumpRoute        = "/api/frontend-dump"
	frontendDumpMaxBytes     = 48 << 20
	frontendDumpTTL          = 5 * time.Minute
	frontendDumpDefaultStamp = "20060102-150405"
)

var frontendDumpNameRE = regexp.MustCompile(`^werkschaft-frontend-dump-[0-9]{8}-[0-9]{6}\.zip$`)

// frontendDumpSlot holds the most recent dump. The zero value is ready.
type frontendDumpSlot struct {
	mu   sync.Mutex
	id   string
	name string
	data []byte
	at   time.Time
	now  func() time.Time
}

func (s *frontendDumpSlot) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *frontendDumpSlot) put(name string, data []byte) string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	s.mu.Lock()
	s.id, s.name, s.data, s.at = id, name, data, s.clock()
	s.mu.Unlock()
	return id
}

func (s *frontendDumpSlot) get(id string) (string, []byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return "", nil, false
	}
	if s.clock().Sub(s.at) > frontendDumpTTL {
		s.id, s.name, s.data = "", "", nil
		return "", nil, false
	}
	if id == "" || id != s.id {
		return "", nil, false
	}
	return s.name, s.data, true
}

// handleFrontendDump serves /api/frontend-dump. POST stores the zip body and
// answers {id,name,bytes}; GET ?id= returns it as an attachment.
func (d *Daemon) handleFrontendDump(w http.ResponseWriter, r *http.Request) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPost:
		if !own || crossSiteFetch(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, frontendDumpMaxBytes))
		if err != nil {
			http.Error(w, "dump too large or unreadable", http.StatusRequestEntityTooLarge)
			return
		}
		if len(body) < 4 || body[0] != 'P' || body[1] != 'K' {
			http.Error(w, "not a zip", http.StatusBadRequest)
			return
		}
		name := r.URL.Query().Get("name")
		if !frontendDumpNameRE.MatchString(name) {
			name = "werkschaft-frontend-dump-" + d.frontendDump.clock().Format(frontendDumpDefaultStamp) + ".zip"
		}
		id := d.frontendDump.put(name, body)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": name, "bytes": len(body)})
	case http.MethodGet, http.MethodHead:
		if crossSiteFetch(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		name, data, ok := d.frontendDump.get(r.URL.Query().Get("id"))
		if !ok {
			http.Error(w, "no dump", http.StatusNotFound)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "application/zip")
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
		h.Set("Content-Length", strconv.Itoa(len(data)))
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
