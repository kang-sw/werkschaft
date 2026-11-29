// Frontend dump route: a single in-memory slot that echoes a browser-built
// diagnostics zip back as an attachment. The desktop webview refuses blob:
// downloads and only saves a dashboard-origin URL, so the dump (built entirely
// client-side, even with a half-broken daemon frame) is POSTed here and then
// navigated to as an ordinary download. Memory only: no disk I/O, one slot,
// short lifetime, bounded size, one upload at a time.

package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"mime"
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
	frontendDumpGrace        = 30 * time.Second
	frontendDumpDefaultStamp = "20060102-150405"
)

var (
	frontendDumpNameRE = regexp.MustCompile(`^werkschaft-frontend-dump-[0-9]{8}-[0-9]{6}\.zip$`)
	frontendDumpMagic  = []byte("PK\x03\x04")
)

// frontendDumpSlot holds the most recent dump. The zero value is ready; ttl
// and grace default to frontendDumpTTL / frontendDumpGrace and may be set
// before first use (tests inject short ones).
type frontendDumpSlot struct {
	mu    sync.Mutex
	id    string
	name  string
	data  []byte
	at    time.Time
	timer *time.Timer
	now   func() time.Time
	ttl   time.Duration
	grace time.Duration

	upload sync.Mutex // held for the whole of one POST body read
}

func (s *frontendDumpSlot) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *frontendDumpSlot) ttlOrDefault() time.Duration {
	if s.ttl > 0 {
		return s.ttl
	}
	return frontendDumpTTL
}

func (s *frontendDumpSlot) graceOrDefault() time.Duration {
	if s.grace > 0 {
		return s.grace
	}
	return frontendDumpGrace
}

// arm (re)starts the release timer for the slot currently holding id. The
// callback clears the slot only while that id is still stored, so a stale
// timer never wipes a newer dump. Caller holds s.mu.
func (s *frontendDumpSlot) arm(id string, d time.Duration) {
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.id == id {
			s.release()
		}
	})
}

// release drops the stored bytes and metadata. Caller holds s.mu.
func (s *frontendDumpSlot) release() {
	s.id, s.name, s.data = "", "", nil
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *frontendDumpSlot) put(name string, data []byte) string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	s.mu.Lock()
	s.id, s.name, s.data, s.at = id, name, data, s.clock()
	s.arm(id, s.ttlOrDefault())
	s.mu.Unlock()
	return id
}

// get returns the dump for id. A full (non-HEAD) fetch shortens the release
// timer to the grace window so RAM is freed soon after the download while
// webview retries still work.
func (s *frontendDumpSlot) get(id string, full bool) (string, []byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return "", nil, false
	}
	if s.clock().Sub(s.at) > s.ttlOrDefault() {
		s.release()
		return "", nil, false
	}
	if id == "" || id != s.id {
		return "", nil, false
	}
	if full {
		s.arm(s.id, s.graceOrDefault())
	}
	return s.name, s.data, true
}

// readDumpBody reads the request body into a single buffer, pre-sized from
// Content-Length so growth never doubles the peak allocation.
func readDumpBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	var buf bytes.Buffer
	if n := r.ContentLength; n > 0 {
		if n > frontendDumpMaxBytes {
			n = frontendDumpMaxBytes
		}
		buf.Grow(int(n))
	}
	if _, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, frontendDumpMaxBytes)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// handleFrontendDump serves /api/frontend-dump. POST stores the zip body and
// answers {id,name,bytes}; POST ?save=1 writes it to Downloads instead
// (frontend_dump_save.go); GET ?id= returns it as an attachment.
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
		if r.ContentLength > frontendDumpMaxBytes {
			http.Error(w, "dump too large", http.StatusRequestEntityTooLarge)
			return
		}
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/zip" {
			http.Error(w, "content type must be application/zip", http.StatusUnsupportedMediaType)
			return
		}
		if !d.frontendDump.upload.TryLock() {
			http.Error(w, "another dump upload is in progress", http.StatusTooManyRequests)
			return
		}
		defer d.frontendDump.upload.Unlock()
		body, err := readDumpBody(w, r)
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				http.Error(w, "dump too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "dump unreadable", http.StatusBadRequest)
			return
		}
		if !bytes.HasPrefix(body, frontendDumpMagic) {
			http.Error(w, "not a zip", http.StatusBadRequest)
			return
		}
		name := r.URL.Query().Get("name")
		if !frontendDumpNameRE.MatchString(name) {
			name = "werkschaft-frontend-dump-" + d.frontendDump.clock().Format(frontendDumpDefaultStamp) + ".zip"
		}
		if r.URL.Query().Get("save") == "1" {
			answerFrontendDumpSave(w, name, body)
			return
		}
		id := d.frontendDump.put(name, body)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": name, "bytes": len(body)})
	case http.MethodGet, http.MethodHead:
		if crossSiteFetch(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		name, data, ok := d.frontendDump.get(r.URL.Query().Get("id"), r.Method == http.MethodGet)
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
