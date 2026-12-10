package wsdashboard

import "time"

// Live file tracking for preview cards: GET /s/<reply-id>/fs/watch?path=<p>
// [&root=<abs>] is a per-card live stream (WebSocket through serveWebSocket,
// so it never holds one of the browser's six HTTP/1.1 connections) addressed
// exactly like /fs/preview. Validation runs before the upgrade and a refusal
// is a plain HTTP error with no stream: 403 for a viewer that is not on this
// machine, 404 for a missing, outside-root, or symlink-escaping target or a
// kind outside watchableKind, and 429 when fileWatchMaxPaths distinct files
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
