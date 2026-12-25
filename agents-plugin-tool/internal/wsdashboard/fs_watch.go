package wsdashboard

import (
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Live file tracking for preview cards: GET /s/<reply-id>/fs/watch?path=<p>
// [&root=<abs>] is a per-card live stream (WebSocket through serveWebSocket,
// so it never holds one of the browser's six HTTP/1.1 connections) addressed
// exactly like /fs/preview. Validation runs before the upgrade and a refusal
// is a plain HTTP error with no stream: 403 for a viewer that is not on this
// machine, 404 for a missing, outside-root, or symlink-escaping target or a
// kind outside watchableKind, 503 when native watching cannot start, and
// 429 when fileWatchMaxPaths distinct files
// are already watched (a subscriber to a watched file shares its watch).
//
// Events carry no file content; the card re-fetches /fs/preview:
//
//   - fileWatchEventChange with data {} once per coalesced burst;
//   - fileWatchEventEnd with data {"reason": fileWatchEndDeleted or
//     fileWatchEndFailed}, after which the server closes the stream.
//
// The /fs/preview answer carries watchable: true exactly when the same policy
// would admit a watch, so a client never needs to probe the route.
const (
	// fileWatchMaxPaths bounds the distinct canonical files watched by one
	// daemon.
	fileWatchMaxPaths = 32
	// fileWatchDebounce coalesces a burst (an atomic temp+rename save, an
	// editor's truncate-then-write) into one change.
	fileWatchDebounce = 240 * time.Millisecond
	// fileWatchGrace is how long a vanished target may take to reappear (an
	// unlink+recreate save) before the watch ends with fileWatchEndDeleted.
	fileWatchGrace = 2 * time.Second

	fileWatchEventChange = "change"
	fileWatchEventEnd    = "end"
	fileWatchEndDeleted  = "deleted"
	fileWatchEndFailed   = "failed"
)

// watchableKind is the one kind allowlist shared by the watch route and the
// preview answer's watchable field: text (text, code, and an HTML or SVG file
// shown as its source), markdown, frame (a session HTML or SVG file), and
// image. Video, audio, PDF, diff, and none are refused.
func watchableKind(kind string) bool {
	switch kind {
	case "text", "markdown", "frame", "image":
		return true
	}
	return false
}

// previewFileContained reuses the viewer opener's resolved target. Local
// preview reads may leave root; editing and watching require both spellings
// to remain strictly below it. In-root symlinks are accepted here; editing
// separately refuses final symlinks.
func previewFileContained(root, rel, real string) bool {
	if _, ok := relativeInside(root, rel); !ok || real == "" {
		return false
	}
	wsstate.CountFileIO("preview_containment_root")
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	p, err := filepath.Rel(realRoot, real)
	return err == nil && insideRel(p)
}

func fileWatchSupported() bool {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		return true
	}
	return false
}

func fileWatchViewer(r *http.Request) bool {
	return localViewer(r) && !crossSiteFetch(r) && wsOriginAllowed(r)
}

func (d *Daemon) handleFSWatch(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !fileWatchViewer(r) {
		http.Error(w, "local same-origin browser required", http.StatusForbidden)
		return
	}
	deny := d.fileViewer(r).newDenySet()
	root, session, ok := d.browseRootWith(r, replyID, deny)
	if !ok {
		fsNotFound(w)
		return
	}
	path := r.URL.Query().Get("path")
	f, rel, real, info, ok := openPreviewViewerFile(r, deny, root, path)
	if !ok {
		fsNotFound(w)
		return
	}
	if !previewFileContained(root, rel, real) {
		f.Close()
		fsNotFound(w)
		return
	}
	a, _, _, ok := d.classifyFSPreview(r, replyID, root, path, rel, f, info, session)
	f.Close()
	if !ok || !watchableKind(a.Kind) {
		fsNotFound(w)
		return
	}
	upgrade := wsUpgrade(r)
	flusher, canFlush := w.(http.Flusher)
	_, canHijack := w.(http.Hijacker)
	if (upgrade && !canHijack) || (!upgrade && !canFlush) {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sub, release, err := d.fileWatchHub().subscribe(real)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, errFileWatchCap) {
			status = http.StatusTooManyRequests
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	defer release()
	run := func(sink streamSink) {
		interval := d.keepAlive
		if interval <= 0 {
			interval = 15 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-sink.gone():
				return
			case <-d.stop:
				return
			case <-ticker.C:
				if sink.keepAlive() != nil {
					return
				}
			case <-sub.change:
				if sink.event(fileWatchEventChange, []byte("{}")) != nil || sink.flush() != nil {
					return
				}
			case reason := <-sub.end:
				_ = sink.event(fileWatchEventEnd, []byte(`{"reason":"`+reason+`"}`))
				_ = sink.flush()
				return
			}
		}
	}
	if upgrade {
		d.serveWebSocket(w, r, run)
		return
	}
	sink := newSSESink(w, r, flusher)
	defer func() { _ = sink.rc.SetWriteDeadline(time.Time{}) }()
	// Publish headers now, even if the file stays unchanged.
	if sink.flush() != nil {
		return
	}
	run(sink)
}
