// updates_cache.go owns the daemon's cached remote latest-version check for
// the harness CLIs (ticket 261226 section 3, decisions (7693), (8982),
// (8984), (8988), (9165)).
//
// Storage (ai-docs/manuals/performance.md): memory is the source of truth.
// The log under the runner directory is read once, when the cache first sees
// that directory; each completed check (success, partial or total failure)
// appends one JSONL line, the last valid line wins on load, and the log is
// rewritten as its last record once it passes updatesCompactAt lines. An
// empty runner directory keeps the cache in memory only.
//
// Network: one GET per npm-backed catalog target, to the registry's exact
// /<package>/latest endpoint, with a fixed 8s timeout and 64 KiB body cap
// that an injected client cannot widen, no redirects, and no cookie jar.
// Failures degrade silently into a sanitized per-harness reason; raw error
// text (which can carry URLs) never reaches the snapshot. A harness whose
// check fails keeps its last known good version (see mergeUpdates).
package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessupdate"
)

const (
	// updatesCacheFile sits beside the runner's harness-versions.jsonl.
	updatesCacheFile = "harness-updates.jsonl"
	// updatesCacheTTL is the fixed remote-check lifetime (decision (7693)).
	updatesCacheTTL = 24 * time.Hour
	// updatesForceInterval is the minimum spacing of forced checks (9165).
	updatesForceInterval = 2 * time.Second
	// updatesHTTPTimeout bounds one registry request (8982).
	updatesHTTPTimeout = 8 * time.Second
	// updatesMaxBody caps one registry response body (8982).
	updatesMaxBody = 64 << 10
	// updatesCompactAt is the log line count past which it is rewritten.
	updatesCompactAt = 64
	// updatesMaxLogRead bounds the one-time load; only the log's tail is read.
	updatesMaxLogRead = 256 << 10
	// updatesMaxCheckError bounds a loaded check_error.
	updatesMaxCheckError = 512
	// npmRegistryBase is the public npm registry origin.
	npmRegistryBase = "https://registry.npmjs.org"
)

// Remote check states of one harness (the wire's remote_check values). A
// harness no completed check has covered reports "error" with no version.
const (
	remoteCheckOK          = "ok"
	remoteCheckDisabled    = "disabled"
	remoteCheckUnsupported = "unsupported"
	remoteCheckError       = "error"
)

// updatesLatest is one harness's remote result: Version is the registry's
// latest release (set only with Status "ok").
type updatesLatest struct {
	Version string `json:"version,omitempty"`
	Status  string `json:"status"`
}

// updatesSnapshot is a value copy of the cache state; callers own its map.
// It is also the shape of one persisted log line.
//
//   - CheckedAt is the Unix-millisecond completion time of the last
//     completed remote check, 0 when none (or when checks are disabled).
//   - CheckError is a sanitized "<name>: <reason>; ..." summary of the
//     harnesses that check failed, empty when all succeeded.
//   - Latest has one entry per catalog harness, keyed by name. A harness
//     the last check failed for keeps the "ok" entry of an earlier check,
//     if any; otherwise it reports "error".
type updatesSnapshot struct {
	CheckedAt  int64                    `json:"checked_at"`
	CheckError string                   `json:"check_error,omitempty"`
	Latest     map[string]updatesLatest `json:"latest"`
}

// updatesFlight is one in-progress remote check; done closes when it ends.
type updatesFlight struct {
	done chan struct{}
	dir  string
}

// updatesCache is the daemon-owned remote check cache. Its zero value is
// ready to use; the daemon calls shutdown once to cancel and join any
// background check.
type updatesCache struct {
	// Test seams. A nil client uses http.DefaultTransport; only its
	// Transport is used. A nil now uses time.Now.
	client *http.Client
	now    func() time.Time

	mu        sync.Mutex
	dir       string // bound runner dir; "" until the first non-empty one
	last      updatesSnapshot
	flight    *updatesFlight
	lastForce time.Time
	bg        context.Context
	cancel    context.CancelFunc
	closed    bool
	wg        sync.WaitGroup

	fileMu    sync.Mutex
	fileLines int // lines in the bound dir's log, guarded by fileMu
}

// check answers the cached remote state and schedules remote work.
//
// dir is the runner directory (wsagent.Options.Dir); the cache binds to the
// first non-empty dir and reads its log once. A check started with any
// other dir (including "") is kept in memory only.
//
// enabled is dashboard.harness_update_check_enabled. When false the cache
// does no network work and claims nothing: CheckedAt and CheckError are
// zero and npm-backed harnesses report "disabled". Harnesses without an npm
// package always report "unsupported".
//
// A non-forced call (GET) never calls rescan. When enabled and the last
// completed check is older than 24h (or absent) it starts one background
// check on a context owned by the cache, independent of ctx. It returns the
// cached snapshot at once, except on a cold cache (no completed check yet,
// in memory or in the log), where it waits for the in-flight check or ctx;
// the check itself is bounded by the 8s request timeout, so the first load
// can fill the update badge without a forced check.
//
// A forced call (POST) inside 2s of the previous accepted forced call
// returns the cached snapshot without remote work or rescan. Otherwise it
// starts a remote check (or joins the one in flight, including one a GET
// started) when enabled, calls rescan(ctx) once when non-nil, waits for the
// check or ctx, and returns the resulting snapshot.
func (c *updatesCache) check(ctx context.Context, dir string, enabled, force bool, rescan func(context.Context)) updatesSnapshot {
	c.mu.Lock()
	c.bindLocked(dir)
	now := c.clock()
	if !force {
		if enabled && c.expiredLocked(now) && c.flight == nil {
			c.startLocked(dir)
		}
		if fl := c.flight; enabled && fl != nil && c.last.CheckedAt == 0 {
			c.mu.Unlock()
			select {
			case <-fl.done:
			case <-ctx.Done():
			}
			c.mu.Lock()
		}
		snap := c.viewLocked(enabled)
		c.mu.Unlock()
		return snap
	}
	if since := now.Sub(c.lastForce); !c.lastForce.IsZero() && since >= 0 && since < updatesForceInterval {
		snap := c.viewLocked(enabled)
		c.mu.Unlock()
		return snap
	}
	c.lastForce = now
	var fl *updatesFlight
	if enabled {
		fl = c.flight
		if fl == nil {
			fl = c.startLocked(dir)
		}
	}
	c.mu.Unlock()

	if rescan != nil {
		rescan(ctx)
	}
	if fl != nil {
		select {
		case <-fl.done:
		case <-ctx.Done():
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.viewLocked(enabled)
}

// shutdown cancels any background check and waits for it to return. Later
// calls to check start no remote work.
func (c *updatesCache) shutdown() {
	c.mu.Lock()
	c.closed = true
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *updatesCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *updatesCache) expiredLocked(now time.Time) bool {
	if c.last.CheckedAt == 0 {
		return true
	}
	age := now.UnixMilli() - c.last.CheckedAt
	return age < 0 || age >= updatesCacheTTL.Milliseconds()
}

// bindLocked binds the first non-empty dir and loads its log once. A record
// held in memory from before the binding is kept when it is newer.
func (c *updatesCache) bindLocked(dir string) {
	if dir == "" || c.dir != "" {
		return
	}
	c.dir = dir
	c.fileMu.Lock()
	rec, lines := loadUpdatesLog(filepath.Join(dir, updatesCacheFile))
	c.fileLines = lines
	c.fileMu.Unlock()
	if rec.CheckedAt > c.last.CheckedAt {
		c.last = rec
	}
}

// startLocked starts one background check unless the cache is shut down.
func (c *updatesCache) startLocked(dir string) *updatesFlight {
	if c.closed {
		return nil
	}
	if c.bg == nil {
		c.bg, c.cancel = context.WithCancel(context.Background())
	}
	fl := &updatesFlight{done: make(chan struct{}), dir: dir}
	c.flight = fl
	c.wg.Add(1)
	go c.run(c.bg, fl)
	return fl
}

func (c *updatesCache) run(bg context.Context, fl *updatesFlight) {
	defer c.wg.Done()
	rec := fetchUpdates(bg, registryClient(c.client))
	// Merge and publish in one critical section: singleflight leaves a
	// bind's log load as the only other writer of c.last, and shutdown
	// cancels under c.mu, so a check either lands whole or not at all.
	c.mu.Lock()
	persist := false
	if bg.Err() == nil {
		rec = mergeUpdates(c.last, rec)
		rec.CheckedAt = c.clock().UnixMilli()
		c.last = rec
		persist = fl.dir != "" && fl.dir == c.dir
	}
	c.mu.Unlock()
	if persist {
		c.appendLog(filepath.Join(fl.dir, updatesCacheFile), rec)
	}
	c.mu.Lock()
	c.flight = nil
	close(fl.done)
	c.mu.Unlock()
}

// mergeUpdates folds a completed check into the previous record: a
// harness the check failed for keeps prev's validated "ok" entry, if any,
// so a transient registry failure does not hide a known release; every
// successful answer replaces prev's. CheckError stays the check's own
// sanitized failure summary. rec's map is fresh and is updated in place.
func mergeUpdates(prev, rec updatesSnapshot) updatesSnapshot {
	for name, e := range rec.Latest {
		if e.Status == remoteCheckOK {
			continue
		}
		old, ok := prev.Latest[name]
		if !ok || old.Status != remoteCheckOK {
			continue
		}
		if _, _, valid := parseVersion(old.Version); valid {
			rec.Latest[name] = updatesLatest{Version: old.Version, Status: remoteCheckOK}
		}
	}
	return rec
}

// viewLocked copies the state into a fresh snapshot.
func (c *updatesCache) viewLocked(enabled bool) updatesSnapshot {
	targets := wsharnessupdate.Catalog()
	out := updatesSnapshot{Latest: make(map[string]updatesLatest, len(targets))}
	if enabled {
		out.CheckedAt = c.last.CheckedAt
		out.CheckError = c.last.CheckError
	}
	for _, t := range targets {
		switch {
		case t.NPMPackage == "":
			out.Latest[t.Name] = updatesLatest{Status: remoteCheckUnsupported}
		case !enabled:
			out.Latest[t.Name] = updatesLatest{Status: remoteCheckDisabled}
		default:
			e, ok := c.last.Latest[t.Name]
			if !ok {
				e = updatesLatest{Status: remoteCheckError}
			}
			out.Latest[t.Name] = e
		}
	}
	return out
}

// registryClient copies only base's Transport: no jar, no redirect policy,
// no client timeout an injected client could use to widen the bounds.
func registryClient(base *http.Client) *http.Client {
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if base != nil {
		cl.Transport = base.Transport
	}
	return cl
}

// fetchUpdates checks every npm-backed catalog target concurrently.
func fetchUpdates(ctx context.Context, client *http.Client) updatesSnapshot {
	var targets []wsharnessupdate.Target
	for _, t := range wsharnessupdate.Catalog() {
		if t.NPMPackage != "" {
			targets = append(targets, t)
		}
	}
	type result struct{ version, reason string }
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, pkg string) {
			defer wg.Done()
			v, reason := fetchNPMLatest(ctx, client, pkg)
			results[i] = result{v, reason}
		}(i, t.NPMPackage)
	}
	wg.Wait()
	rec := updatesSnapshot{Latest: make(map[string]updatesLatest, len(targets))}
	var failed []string
	for i, t := range targets {
		if r := results[i]; r.reason == "" {
			rec.Latest[t.Name] = updatesLatest{Version: r.version, Status: remoteCheckOK}
		} else {
			failed = append(failed, t.Name+": "+r.reason)
			rec.Latest[t.Name] = updatesLatest{Status: remoteCheckError}
		}
	}
	rec.CheckError = strings.Join(failed, "; ")
	return rec
}

// fetchNPMLatest reads pkg's latest version. On failure reason is a fixed
// phrase, never raw error text.
func fetchNPMLatest(ctx context.Context, client *http.Client, pkg string) (version, reason string) {
	fail := func(reason string) (string, string) { return "", reason }
	ctx, cancel := context.WithTimeout(ctx, updatesHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, npmRegistryBase+"/"+pkg+"/latest", nil)
	if err != nil {
		return fail("invalid request")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fail(fetchFailureReason(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Sprintf("HTTP %d", resp.StatusCode))
	}
	if resp.ContentLength > updatesMaxBody {
		return fail("response too large")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, updatesMaxBody+1))
	if err != nil {
		return fail(fetchFailureReason(err))
	}
	if len(body) > updatesMaxBody {
		return fail("response too large")
	}
	var doc struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return fail("invalid response")
	}
	v := strings.TrimSpace(doc.Version)
	if _, _, ok := parseVersion(v); !ok {
		return fail("invalid response")
	}
	return v, ""
}

func fetchFailureReason(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "network error"
}

// loadUpdatesLog reads the tail of path once and returns its last valid
// record and the line count the next append continues from. A torn or
// unparsable line is skipped; an overlong, untrimmed or torn log is
// rewritten as its last record so later appends start on a clean line.
func loadUpdatesLog(path string) (updatesSnapshot, int) {
	f, err := os.Open(path)
	if err != nil {
		return updatesSnapshot{}, 0
	}
	partial := false
	if st, err := f.Stat(); err == nil && st.Size() > updatesMaxLogRead {
		if _, err := f.Seek(st.Size()-updatesMaxLogRead, io.SeekStart); err == nil {
			partial = true
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, updatesMaxLogRead))
	f.Close()
	if err != nil {
		return updatesSnapshot{}, 0
	}
	torn := len(raw) > 0 && raw[len(raw)-1] != '\n'
	lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	if partial && len(lines) > 0 {
		lines = lines[1:] // the first line may start mid-record
	}
	var best updatesSnapshot
	count := 0
	for _, line := range lines {
		if len(line) == 0 {
			continue
		}
		count++
		var rec updatesSnapshot
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec, ok := sanitizeUpdatesRecord(rec); ok {
			best = rec
		}
	}
	if !partial && !torn && count <= updatesCompactAt {
		return best, count
	}
	return best, rewriteUpdatesLog(path, best)
}

// sanitizeUpdatesRecord keeps only catalog harnesses with a known status and
// a parsable version, so a hand-edited log cannot make false claims.
func sanitizeUpdatesRecord(in updatesSnapshot) (updatesSnapshot, bool) {
	if in.CheckedAt <= 0 {
		return updatesSnapshot{}, false
	}
	out := updatesSnapshot{CheckedAt: in.CheckedAt, CheckError: in.CheckError, Latest: map[string]updatesLatest{}}
	if len(out.CheckError) > updatesMaxCheckError {
		out.CheckError = strings.ToValidUTF8(out.CheckError[:updatesMaxCheckError], "")
	}
	for _, t := range wsharnessupdate.Catalog() {
		e, ok := in.Latest[t.Name]
		if t.NPMPackage == "" || !ok {
			continue
		}
		switch e.Status {
		case remoteCheckOK:
			if _, _, ok := parseVersion(e.Version); ok {
				out.Latest[t.Name] = updatesLatest{Version: e.Version, Status: remoteCheckOK}
				continue
			}
			out.Latest[t.Name] = updatesLatest{Status: remoteCheckError}
		case remoteCheckError:
			out.Latest[t.Name] = updatesLatest{Status: remoteCheckError}
		}
	}
	return out, true
}

// rewriteUpdatesLog replaces path with rec alone (or nothing) and returns
// the resulting line count.
func rewriteUpdatesLog(path string, rec updatesSnapshot) int {
	var data []byte
	if rec.CheckedAt > 0 {
		raw, err := json.Marshal(rec)
		if err != nil {
			return 0
		}
		data = append(raw, '\n')
	}
	if writeAtomicPrivateFile(path, data) != nil {
		return 0
	}
	if data == nil {
		return 0
	}
	return 1
}

// appendLog records one completed check: an appended line, or a rewrite
// once the log would pass updatesCompactAt lines. Failures are non-fatal;
// memory stays authoritative.
func (c *updatesCache) appendLog(path string, rec updatesSnapshot) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	c.fileMu.Lock()
	defer c.fileMu.Unlock()
	if c.fileLines+1 > updatesCompactAt {
		c.fileLines = rewriteUpdatesLog(path, rec)
		return
	}
	if appendUpdatesLine(path, append(raw, '\n')) == nil {
		c.fileLines++
	}
}

func appendUpdatesLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
