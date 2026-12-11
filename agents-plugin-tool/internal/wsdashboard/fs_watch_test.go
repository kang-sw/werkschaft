package wsdashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func fileWatchRequest(method, root, path string) *http.Request {
	r := httptest.NewRequest(method, "http://127.0.0.1/s/host0/fs/watch?root="+url.QueryEscape(root)+"&path="+url.QueryEscape(path), nil)
	r.RemoteAddr = "127.0.0.1:12345"
	return r
}
func watchRouteStatus(d *Daemon, r *http.Request) *httptest.ResponseRecorder {
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	w := httptest.NewRecorder()
	d.handleFSRoutes(w, r.WithContext(ctx), LocalBrowseAnchor, "watch")
	return w
}

func TestFSWatchRefusals(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "good.txt"), "hello")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	writeFile(t, outside, "outside")
	d := &Daemon{}
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
		status int
	}{
		{"method", func(r *http.Request) { r.Method = http.MethodPost }, 405},
		{"remote", func(r *http.Request) { r.RemoteAddr = "192.168.1.2:12345" }, 403},
		{"foreign origin", func(r *http.Request) { r.Header.Set("Origin", "http://foreign.example") }, 403},
		{"cross site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"host0 no root", func(r *http.Request) { r.URL.RawQuery = "path=good.txt" }, 404},
		{"host0 relative root", func(r *http.Request) { r.URL.RawQuery = "root=relative&path=good.txt" }, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := fileWatchRequest(http.MethodGet, root, "good.txt")
			tc.mutate(r)
			r.Header.Set("Upgrade", "websocket")
			w := watchRouteStatus(d, r)
			if w.Code != tc.status || strings.Contains(w.Header().Get("Content-Type"), "event-stream") {
				t.Fatalf("response=%d %s", w.Code, w.Body)
			}
		})
	}
	for _, path := range []string{"../outside.txt", outside, "missing.txt", ".", "folder", "clip.mp4", "song.mp3", "paper.pdf", "change.diff", "change.patch", "binary.txt", "invalid.txt", "big.txt"} {
		if !filepath.IsAbs(path) && !strings.Contains(filepath.ToSlash(path), "/") && path != "." && path != "missing.txt" && path != "folder" {
			content := "content"
			if path == "binary.txt" {
				content = "bad\x00text"
			}
			if path == "invalid.txt" {
				content = "bad\xff"
			}
			writeFile(t, filepath.Join(root, path), content)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	big, err := os.OpenFile(filepath.Join(root, "big.txt"), os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err = big.Truncate(fileViewMax + 1); err != nil {
		t.Fatal(err)
	}
	big.Close()
	for _, path := range []string{"../outside.txt", outside, "missing.txt", ".", "folder", "clip.mp4", "song.mp3", "paper.pdf", "change.diff", "change.patch", "binary.txt", "invalid.txt", "big.txt"} {
		t.Run(path, func(t *testing.T) {
			w := watchRouteStatus(d, fileWatchRequest(http.MethodGet, root, path))
			if w.Code != 404 {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body)
			}
		})
	}
	t.Run("symlink escape", func(t *testing.T) {
		if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if w := watchRouteStatus(d, fileWatchRequest(http.MethodGet, root, "escape.txt")); w.Code != 404 {
			t.Fatalf("escape: %d", w.Code)
		}
	})
}

func TestFSWatchCapacityAndUnsupported(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "good.txt"), "good")
	h := newFileWatchHub()
	h.maxPaths = 0
	d := &Daemon{fileWatches: h}
	if w := watchRouteStatus(d, fileWatchRequest(http.MethodGet, root, "good.txt")); w.Code != 429 {
		t.Fatalf("cap: %d", w.Code)
	}
	h.maxPaths = 1
	h.start = func(string, func(), func()) (func(), error) { return nil, errors.ErrUnsupported }
	if w := watchRouteStatus(d, fileWatchRequest(http.MethodGet, root, "good.txt")); w.Code != 503 {
		t.Fatalf("unsupported: %d", w.Code)
	}
}

func TestFSWatchablePreviewPolicy(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, remote := fsViewers(t, f)
	outside, links := escapeTree(t, f)
	for _, name := range []string{"notes.md", "page.svg", "clip.mp4", "song.mp3", "paper.pdf", "change.diff", "binary.txt"} {
		content := "content"
		if name == "binary.txt" {
			content = "binary\x00"
		}
		writeFile(t, filepath.Join(f.project, name), content)
	}
	tests := []struct {
		path, kind string
		allowed    bool
	}{
		{"notes.txt", "text", true}, {"notes.md", "markdown", true}, {"docs/page.html", "frame", true},
		{"page.svg", "frame", true}, {"shot.png", "image", true}, {"clip.mp4", "video", false},
		{"song.mp3", "audio", false}, {"paper.pdf", "pdf", false}, {"change.diff", "diff", false},
		{"binary.txt", "none", false}, {filepath.Join(outside, "secret.txt"), "text", false},
	}
	if links {
		tests = append(tests, struct {
			path, kind string
			allowed    bool
		}{"alias.txt", "text", true}, struct {
			path, kind string
			allowed    bool
		}{"escape.txt", "text", false})
	}
	for _, tc := range tests {
		for _, v := range []viewer{local, remote} {
			if v.name == remote.name && (filepath.IsAbs(tc.path) || tc.path == "escape.txt" || tc.path == "alias.txt") {
				continue
			}
			code, a := fsPreview(t, f, v, "path="+url.QueryEscape(tc.path))
			want := tc.allowed && v.name == local.name && fileWatchSupported()
			if code != 200 || a.Kind != tc.kind || a.Watchable != want {
				t.Errorf("%s %s: %d %+v want watchable=%t", v.name, tc.path, code, a, want)
			}
		}
	}
	for _, name := range []string{"docs/page.html", "page.svg"} {
		rec := serve(f.d, local, http.MethodGet, "/s/host0/fs/preview?root="+url.QueryEscape(f.project)+"&path="+url.QueryEscape(name), "")
		var a fsPreviewAnswer
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || a.Kind != "text" || !a.Source || a.Watchable != fileWatchSupported() {
			t.Fatalf("host0 source: %d %+v", rec.Code, a)
		}
	}
}

func TestFSWatchAdmittedTargets(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"note.txt", "note.md", "page.html", "image.png"} {
		writeFile(t, filepath.Join(root, name), "content")
	}
	if err := os.Symlink(filepath.Join(root, "note.txt"), filepath.Join(root, "alias.txt")); err == nil {
		// The canonical key below must match the target, not the alias spelling.
	} else {
		t.Logf("symlink unavailable: %v", err)
	}
	h := newFileWatchHub()
	var starts, stops atomic.Int32
	h.start = func(path string, _ func(), _ func()) (func(), error) {
		starts.Add(1)
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil || canonical != path {
			t.Errorf("noncanonical key %q (%v)", path, err)
		}
		return func() { stops.Add(1) }, nil
	}
	d := &Daemon{fileWatches: h}
	for _, name := range []string{"note.txt", "note.md", "page.html", "image.png", "alias.txt"} {
		if _, err := os.Lstat(filepath.Join(root, name)); err != nil {
			continue
		}
		if w := watchRouteStatus(d, fileWatchRequest(http.MethodGet, root, name)); w.Code != 200 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if starts.Load() < 4 || starts.Load() != stops.Load() {
		t.Fatalf("starts=%d stops=%d", starts.Load(), stops.Load())
	}
}

type fileWatchStream struct {
	events <-chan sseEvent
	close  func()
}

func openFileWatchStream(t *testing.T, h *fileWatchHub, root, path string) fileWatchStream {
	t.Helper()
	d := &Daemon{fileWatches: h, keepAlive: time.Second}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { d.handleFSRoutes(w, r, LocalBrowseAnchor, "watch") }))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/s/host0/fs/watch?root="+url.QueryEscape(root)+"&path="+url.QueryEscape(path), nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		cancel()
		t.Fatalf("stream status %d", resp.StatusCode)
	}
	events := make(chan sseEvent, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(events)
		scanner := bufio.NewScanner(resp.Body)
		var event sseEvent
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data = strings.TrimPrefix(line, "data: ")
			case line == "" && event.name != "":
				select {
				case events <- event:
				case <-ctx.Done():
					return
				}
				event = sseEvent{}
			}
		}
	}()
	closeStream := func() { cancel(); resp.Body.Close(); wstestutil.WaitSignal(t, "watch stream reader joined", done) }
	t.Cleanup(closeStream)
	return fileWatchStream{events: events, close: closeStream}
}
func receiveFileWatchEvent(t *testing.T, events <-chan sseEvent, want string) sseEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatalf("stream closed before %s", want)
			}
			if event.name == want {
				return event
			}
			t.Fatalf("unexpected event: %+v", event)
		case <-timer.C:
			t.Fatalf("waiting for %s", want)
		}
	}
}

func TestFSWatchDisconnectCleanup(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "note.txt"), "hello")
	h := newFileWatchHub()
	var stops atomic.Int32
	h.start = func(string, func(), func()) (func(), error) { return func() { stops.Add(1) }, nil }
	stream := openFileWatchStream(t, h, root, "note.txt")
	stream.close()
	wstestutil.Wait(t, "disconnect releases watch", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.entries) == 0 && stops.Load() == 1, fmt.Sprintf("entries=%d stops=%d", len(h.entries), stops.Load())
	})
}

func TestFSWatchAtomicSaveAndDelete(t *testing.T) {
	if !fileWatchSupported() {
		t.Skip("native file watching unsupported")
	}
	root := t.TempDir()
	path := filepath.Join(root, "note.txt")
	writeFile(t, path, "before")
	h := newFileWatchHub()
	h.grace = 25 * time.Millisecond // Correctness: observe terminal deletion, not elapsed latency.
	stream := openFileWatchStream(t, h, root, "note.txt")
	tmp := filepath.Join(root, "replacement")
	writeFile(t, tmp, "after")
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	event := receiveFileWatchEvent(t, stream.events, fileWatchEventChange)
	if event.data != "{}" {
		t.Fatalf("change payload %q", event.data)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	event = receiveFileWatchEvent(t, stream.events, fileWatchEventEnd)
	if event.data != `{"reason":"deleted"}` {
		t.Fatalf("end payload %q", event.data)
	}
	stream.close()
	wstestutil.Wait(t, "terminal watch removed", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.entries) == 0, fmt.Sprintf("entries=%d", len(h.entries))
	})
}

func TestFSPreviewSingleContainmentResolution(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	writeFile(t, filepath.Join(f.project, "notes.txt"), "editable text")
	before := wsstate.FileIOCounters()["file_io_preview_containment_root"]
	code, a := fsPreview(t, f, local, "path=notes.txt")
	after := wsstate.FileIOCounters()["file_io_preview_containment_root"]
	if code != 200 || !a.Editable || a.Watchable != fileWatchSupported() {
		t.Fatalf("preview: %d %+v", code, a)
	}
	if after-before != 1 {
		t.Fatalf("root resolutions=%d, want 1", after-before)
	}
}
