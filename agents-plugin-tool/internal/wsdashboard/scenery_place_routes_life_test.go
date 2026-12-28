package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// damage changes the last byte of a body and keeps the size of the file.
func (d *placeTestDisk) damage(t *testing.T, id string) {
	t.Helper()
	path := filepath.Join(d.path, placeFileName(id, "place"))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.LastIndex(data, placeTestEmpty)
	if at < 1 {
		t.Fatal("the place has no empty map tile")
	}
	data[at-1]++
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSceneryPlaceHTTPServices runs the real fetcher against bad services.
func TestSceneryPlaceHTTPServices(t *testing.T) {
	planet := placeTestPlanet(strings.Replace(placeTable.Map.Template, "{revision}", placeTestRevision, 1))
	tile := []byte("tile")
	limits := placeTable.Limits
	for _, test := range []struct {
		name           string
		metadata, tile placeTestReply
		code           int
		seen           string // may be asked for besides the metadata
	}{
		{"good replies", placeTestReply{body: planet}, placeTestReply{body: tile}, 200, "tile"},
		{"a redirect", placeTestReply{body: planet}, placeTestReply{status: 302, header: http.Header{"Location": {"https://example.com/secret"}}}, 502, "tile"},
		{"redirected metadata", placeTestReply{status: 301, header: http.Header{"Location": {"https://example.com/secret"}}}, placeTestReply{body: tile}, 502, ""},
		{"a foreign template", placeTestReply{body: placeTestPlanet("https://example.com/secret/{z}/{x}/{y}.pbf")}, placeTestReply{body: tile}, 502, ""},
		{"an error of the service", placeTestReply{body: planet}, placeTestReply{status: 500, body: []byte("secret")}, 502, "tile"},
		{"too many bytes", placeTestReply{body: planet}, placeTestReply{body: make([]byte, limits.TileBytes+1)}, 502, "tile"},
		{"too many chunks", placeTestReply{body: planet}, placeTestReply{body: make([]byte, limits.TileBytes+1), chunked: true}, 502, "tile"},
		{"too many expanded bytes", placeTestReply{body: planet}, placeTestReply{body: placeTestGzip(t, make([]byte, limits.ExpandedBytes+1)), encoding: "gzip"}, 502, "tile"},
		{"a cut reply", placeTestReply{body: planet}, placeTestReply{body: tile, cut: true}, 502, "tile"},
		{"a cut chunked reply", placeTestReply{body: planet}, placeTestReply{body: tile, chunked: true, cut: true}, 502, "tile"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := newPlaceTestServer(t, placeTestLoopback, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/planet" {
					test.metadata.ServeHTTP(w, r)
				} else {
					test.tile.ServeHTTP(w, r)
				}
			})
			h := newPlaceTestHTTP(t, nil)
			h.fetch = server.fetch
			search := h.openSearch()
			h.done(search, placeTestLookJSON)
			body := `{"op":"batch","search":"S","generation":1,"tiles":[{"service":"map","z":12,"x":1,"y":0}]}`
			w := h.post(search, body, test.code)
			if test.code == 200 {
				if _, bodies := placeTestFrame(t, w.Body.Bytes()); bodies[0] != string(tile) {
					t.Errorf("the tile is %q", bodies)
				}
			} else if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "http") {
				t.Errorf("the error repeats the service: %s", w.Body)
			}
			dials, requests := server.seen()
			for _, address := range dials {
				if address != "tiles.openfreemap.org:443" {
					t.Errorf("the daemon connected to %s", address)
				}
			}
			for _, r := range requests {
				if r.UserAgent() != "Werkschaft/0.57.0" || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("Referer") != "" {
					t.Errorf("the request has the headers %v", r.Header)
				}
				if r.URL.Path != "/planet" && test.seen == "" {
					t.Errorf("%s was asked for", r.URL)
				}
			}
		})
	}
}

// placeTestReader is a page that stops reading: a write returns only when the
// deadline of the connection has passed.
type placeTestReader struct {
	header       http.Header
	writing, cut chan struct{}
	once, ended  sync.Once
}

func (w *placeTestReader) Header() http.Header { return w.header }
func (w *placeTestReader) WriteHeader(int)     {}
func (w *placeTestReader) Flush()              {}

func (w *placeTestReader) Write([]byte) (int, error) {
	w.once.Do(func() { close(w.writing) })
	<-w.cut
	return 0, os.ErrDeadlineExceeded
}

func (w *placeTestReader) SetWriteDeadline(at time.Time) error {
	if at.Before(time.Now()) {
		w.ended.Do(func() { close(w.cut) })
	}
	return nil
}

func TestSceneryPlaceHTTPStuckReaders(t *testing.T) {
	h := newPlaceTestHTTP(t, nil)
	place := newPlaceTestPlace(placePoint{Lat: 1, Lon: 2}, 1, 1000)
	place.save(t, h.disk)
	target := sceneryPlaceRoute + "/" + place.Entry.ID
	var all sync.WaitGroup
	for range placeMostReads {
		stuck := &placeTestReader{header: http.Header{}, writing: make(chan struct{}), cut: make(chan struct{})}
		r := h.request(http.MethodGet, target, "")
		all.Add(1)
		go func() {
			defer all.Done()
			h.d.Handler().ServeHTTP(stuck, r)
		}()
		wstestutil.WaitSignal(t, "a reader to get stuck", stuck.writing)
	}
	h.get(target, 503)
	h.get(sceneryPlaceRoute, 200)

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		h.d.closeSceneryPlaces()
		h.d.closeSceneryPlaces()
	}()
	wstestutil.WaitSignal(t, "the places to close", closed)
	all.Wait()
	// Close, not Stat: Windows Stat does not report os.ErrClosed.
	if err := h.disk.dir.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the cache is still open (%v)", err)
	}
	h.get(target, 503)
	h.post("", placeTestOpenJSON, 503)
}

func TestSceneryPlaceHTTPLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("starts disk-backed dashboard daemons with real listeners")
	}
	dir := wstestutil.CanonicalTempDir(t)
	start := func(change func(*DaemonOptions)) (*Daemon, error) {
		options := DaemonOptions{Dir: dir, Home: t.TempDir(), Version: "1.0.0", LockWait: 200 * time.Millisecond, Harnesses: testHarnessTraits()}
		if change != nil {
			change(&options)
		}
		return StartDaemon(options)
	}
	must := func() *Daemon {
		t.Helper()
		d, err := start(nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		registerLocalhostTestDaemon(t, d)
		return d
	}
	client := &http.Client{Transport: localhostTestHTTPTransport()}
	t.Cleanup(client.CloseIdleConnections)
	get := func(d *Daemon, path string) (int, string) {
		t.Helper()
		response, err := client.Get(endpointURL(d.Endpoint(), sceneryPlaceRoute+path))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, string(body)
	}
	closed := func(name string, m *placeManager) {
		t.Helper()
		if err := m.disk.dir.Close(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s left the cache open (%v)", name, err)
		}
	}

	d := must()
	place := newPlaceTestPlace(placePoint{Lat: 1, Lon: 2}, 1, placeTable.Limits.TileBytes)
	place.save(t, d.sceneryPlaces.disk)
	for range 2 { // the second time on the same connection
		if status, body := get(d, "/"+place.Entry.ID); status != 200 || body != string(place.frame(t)) {
			t.Errorf("the place gave %d with %d bytes", status, len(body))
		}
	}
	if _, err := d.sceneryPlaces.execute(context.Background(), placeCommand{Op: "open"}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d.Close()
	closed("Close", d.sceneryPlaces)

	// A start that fails after the cache was opened closes it as well.
	var failed *Daemon
	_, err := start(func(options *DaemonOptions) {
		options.OnMetaReady = func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) { failed = d }
		options.writeEndpointFn = func(string, Endpoint) error { return os.ErrPermission }
	})
	if !errors.Is(err, os.ErrPermission) || failed == nil || failed.sceneryPlaces == nil {
		t.Fatalf("the start gave %v", err)
	}
	closed("the failed start", failed.sceneryPlaces)

	d = must()
	if status, body := get(d, "/"+place.Entry.ID); status != 200 || body != string(place.frame(t)) {
		t.Errorf("after a restart the place gave %d with %d bytes", status, len(body))
	}
	d.Close()

	// Another daemon directory has its own places, and a daemon without a
	// usable cache still serves everything else.
	dir = wstestutil.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, placeDiskDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d = must()
	if status, _ := get(d, ""); status != 404 || d.sceneryPlaces != nil {
		t.Errorf("a daemon without the cache gave %d", status)
	}
	if w := authServe(d, authRequest(http.MethodGet, "/health", "")); w.Code != 200 {
		t.Errorf("/health gave %d", w.Code)
	}
	d.Close()
	dir = wstestutil.CanonicalTempDir(t)
	d = must()
	if status, body := get(d, ""); status != 200 || body != `{"entries":[]}` {
		t.Errorf("a new daemon directory gave %d %s", status, body)
	}
}
