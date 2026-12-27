package wsdashboard

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

type liveBuildError struct {
	Generation uint64 `json:"generation"`
	Message    string `json:"message"`
}

type generationAssetRecord struct {
	gen uint64
	id  string
}

// Generation wakes, connects and pages share compiled builds. Native source
// notifications publish a new immutable generation for in-place edits.
var liveBuilds struct {
	buildMu   sync.Mutex
	mu        sync.Mutex
	record    *generationAssetRecord
	lastError *liveBuildError
}

func recordLiveBuildError(snap *wsdevassets.Snapshot, err error) {
	// A hold is not a build failure: it clears by itself and is reported
	// through held/hold_reason, while a recorded error would outlive it.
	if snap.Root == nil || err == nil || errors.Is(err, wsdevassets.ErrHeld) {
		return
	}
	liveBuilds.mu.Lock()
	defer liveBuilds.mu.Unlock()
	if liveBuilds.lastError == nil || snap.Gen >= liveBuilds.lastError.Generation {
		liveBuilds.lastError = &liveBuildError{snap.Gen, err.Error()}
	}
}

// storedLastLiveBuildError reads only the historical record; it never
// touches the current publication, so a status response stays coherent
// with the snapshot it was captured from.
func storedLastLiveBuildError() *liveBuildError {
	liveBuilds.mu.Lock()
	defer liveBuilds.mu.Unlock()
	if liveBuilds.lastError == nil {
		return nil
	}
	err := *liveBuilds.lastError
	return &err
}

// lastLiveBuildErrorFor folds the captured snapshot's own build error into
// the historical record and returns it. Request paths pass the snapshot
// from their one coherent status capture instead of re-reading Current.
func lastLiveBuildErrorFor(snap *wsdevassets.Snapshot) *liveBuildError {
	if snap != nil {
		recordLiveBuildError(snap, snap.BuildError())
	}
	return storedLastLiveBuildError()
}

func lastLiveBuildError() *liveBuildError {
	return lastLiveBuildErrorFor(wsdevassets.Current())
}

func generationAssets() (*wsdevassets.Snapshot, generationAssetRecord) {
	liveBuilds.buildMu.Lock()
	defer liveBuilds.buildMu.Unlock()
	// Capture after entering the build flight. A delayed stream can then
	// coalesce intervening swaps without rebuilding an obsolete generation or
	// pairing a newer record's id with an older snapshot's wake channel.
	snap := wsdevassets.Current()
	if liveBuilds.record != nil && liveBuilds.record.gen == snap.Gen {
		return snap, *liveBuilds.record
	}
	record := generationAssetRecord{gen: snap.Gen}
	if assets, err := loadDashboardAssetsFor(snap); err == nil {
		record.id = assets.data.ID
	} else {
		recordLiveBuildError(snap, err)
		record.id = fmt.Sprintf("dev-error-%d", snap.Gen)
	}
	liveBuilds.record = &record
	return snap, record
}

// SemVer build metadata does not change the prerelease identity. A dotted
// prerelease such as dev.1 is intentionally a release for the swap gate.
var devVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-dev(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

func devBuildKind(version string) string {
	if devVersion.MatchString(version) {
		return "dev"
	}
	return "release"
}

// Only explicit status and swap requests read the opt-in; page renders do not.
func (d *Daemon) devSwapGate() (allowed bool, refusal string) {
	return swapAllowed(d.endpoint.Version, d.config)
}

// writeDevLiteralPage is independent of every asset loader and template.
func writeDevLiteralPage(w http.ResponseWriter, status int, title, body, referrer string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", referrer)
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%s</title><style>body{margin:3rem auto;padding:0 1.5rem;max-width:56rem;background:#141518;color:#e7e7e4;font:16px/1.6 system-ui}main{background:#1e2024;padding:2rem;border-radius:12px}a{color:#7aa2ff}pre{white-space:pre-wrap;overflow-wrap:anywhere;background:#2b2d32;padding:1rem;border-radius:8px}button{background:#c0262d;color:#fff;border:0;border-radius:8px;padding:1rem 1.5rem;font:700 1rem system-ui;cursor:pointer}dt{color:#a2a6ad}dd{margin:0 0 1rem;overflow-wrap:anywhere}</style></head><body><main><h1>%s</h1>%s</main></body></html>`, html.EscapeString(title), html.EscapeString(title), body)
}

// writeLiveAssetError reports only live failures; callers retain their exact
// embedded response behavior when it returns false. A held live source
// (wsdevassets.ErrHeld: the route has no last-good output while the tree is
// mid Git operation or conflicted) answers 503 instead of 500.
func writeLiveAssetError(w http.ResponseWriter, r *http.Request, snap *wsdevassets.Snapshot, err error, fullPage bool) bool {
	if snap.Root == nil || err == nil {
		return false
	}
	if errors.Is(err, wsdevassets.ErrHeld) {
		writeLiveHoldError(w, r, err, fullPage)
		return true
	}
	recordLiveBuildError(snap, err)
	if !localViewer(r) {
		http.Error(w, "render failed", http.StatusInternalServerError)
	} else if !fullPage {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	} else {
		body := "<pre>" + html.EscapeString(err.Error()) + "</pre>" + liveRecoveryForm(r)
		writeDevLiteralPage(w, http.StatusInternalServerError, "Live assets render failed", body, "no-referrer")
	}
	return true
}

// liveRecoveryForm is the revert-and-reload form plus the /dev/ems link
// shared by the live failure and hold recovery pages; it returns to r's URL
// when that is a valid return target.
func liveRecoveryForm(r *http.Request) string {
	label := "Revert live source and reload"
	if devRecoveryKorean(r) {
		label = "라이브 소스 복구하고 새로고침"
	}
	returnTo := r.URL.RequestURI()
	if !validDevReturnTo(returnTo) {
		returnTo = ""
	}
	return `<form method="POST" action="/dev/ems/revert"><input type="hidden" name="return_to" value="` + html.EscapeString(returnTo) + `"><button type="submit">` + label + `</button></form><p><a href="/dev/ems">Open emergency recovery</a></p>`
}

// writeLiveHoldError answers a held live source without last-good output. A
// hold is not a build failure, so it is not recorded as last_error: status
// readers see it through held/hold_reason, and it clears by itself once the
// tree is clean, whereas a recorded error would outlive it.
func writeLiveHoldError(w http.ResponseWriter, r *http.Request, err error, fullPage bool) {
	if !localViewer(r) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "live source held", http.StatusServiceUnavailable)
		return
	}
	if !fullPage {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	body := "<pre>" + html.EscapeString(err.Error()) + `</pre><p>The live source tree has a Git operation in progress or conflict markers, and this page has no last-good build to serve. It recovers automatically once the tree is clean; reload then, or revert to the embedded assets.</p>` + liveRecoveryForm(r)
	writeDevLiteralPage(w, http.StatusServiceUnavailable, "Live source held", body, "no-referrer")
}

// Recovery must not initialize the locale asset loader, even on its first request.
func devRecoveryKorean(r *http.Request) bool {
	if c, err := r.Cookie("ws_dashboard_lang"); err == nil && c.Value != "" {
		return strings.EqualFold(c.Value, "ko")
	}
	best, korean := -1.0, false
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if value, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if parsed, err := strconv.ParseFloat(value, 64); err == nil {
				q = parsed
			}
		}
		if q > 0 && q > best {
			best, korean = q, strings.EqualFold(tag, "ko") || strings.HasPrefix(strings.ToLower(tag), "ko-")
		}
	}
	return korean
}

func validDevReturnTo(target string) bool {
	if target == "" || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.Contains(target, `\`) {
		return false
	}
	for _, c := range target {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	u, err := url.Parse(target)
	return err == nil && u.Scheme == "" && u.Host == "" && path.Clean(u.Path) != "/dev/ems/revert"
}

func (d *Daemon) handleDevEMS(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !readMethod(w, r) {
		return
	}
	status := wsdevassets.CurrentStatus()
	snap := status.Snapshot
	state, path := "inactive", ""
	if snap.Root != nil {
		state, path = "active", snap.Root.Dir()
	}
	body := ""
	if r.URL.Query().Get("reverted") == "1" {
		body = "<p>Reverted to embedded assets.</p>"
	}
	hold := "no"
	if status.Held {
		hold = "held: " + status.HoldReason
	}
	body += fmt.Sprintf("<dl><dt>Live source</dt><dd>%s</dd><dt>Path</dt><dd>%s</dd><dt>Generation</dt><dd>%d</dd><dt>Epoch</dt><dd>%d</dd><dt>Retiring</dt><dd>%d</dd><dt>Build</dt><dd>%s</dd><dt>Held</dt><dd>%s</dd></dl>", state, html.EscapeString(path), snap.Gen, status.Epoch, status.Retiring, devBuildKind(d.endpoint.Version), html.EscapeString(hold))
	if err := lastLiveBuildErrorFor(snap); err != nil {
		body += fmt.Sprintf("<h2>Last live build error (generation %d)</h2><pre>%s</pre>", err.Generation, html.EscapeString(err.Message))
	}
	body += `<form method="POST" action="/dev/ems/revert"><button type="submit">Revert to embedded assets</button></form>`
	writeDevLiteralPage(w, http.StatusOK, "Emergency recovery", body, "same-origin")
}

func (d *Daemon) handleDevRevert(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	returnTo := ""
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err == nil {
		returnTo = r.PostForm.Get("return_to")
	}
	if !validDevReturnTo(returnTo) {
		returnTo = "/dev/ems?reverted=1"
	}
	status, running := d.swapDevAssets(nil)
	if !running {
		http.Error(w, "dashboard is stopping", http.StatusServiceUnavailable)
		return
	}
	fmt.Fprintf(d.log, "dashboard: reverted live assets to embedded generation=%d\n", status.Snapshot.Gen)
	http.Redirect(w, r, returnTo, http.StatusSeeOther)
}

func (d *Daemon) handleDevLiveSource(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !readMethod(w, r) {
		return
	}
	allowed, refusal := d.devSwapGate()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, d.devLiveSourceStatus(wsdevassets.CurrentStatus(), allowed, refusal))
}

func (d *Daemon) devLiveSourceStatus(status wsdevassets.PublicationStatus, allowed bool, refusal string) map[string]any {
	snap := status.Snapshot
	path := ""
	if snap.Root != nil {
		path = snap.Root.Dir()
	}
	return map[string]any{
		"active": snap.Root != nil, "path": path, "generation": snap.Gen,
		"epoch": status.Epoch, "retiring": status.Retiring,
		"build": devBuildKind(d.endpoint.Version), "swap_allowed": allowed,
		"swap_refusal": refusal, "last_error": lastLiveBuildErrorFor(snap), "ems_url": "/dev/ems",
		"held": status.Held, "hold_reason": status.HoldReason,
	}
}
