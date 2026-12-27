package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type updatesFakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newUpdatesFakeClock() *updatesFakeClock {
	return &updatesFakeClock{t: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)}
}

func (c *updatesFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *updatesFakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// updatesFakeRegistry is an in-process RoundTripper; tests never touch the
// network. handle defaults to a 200 answer with the package's version.
type updatesFakeRegistry struct {
	mu      sync.Mutex
	urls    []string
	headers []http.Header
	handle  func(*http.Request) (*http.Response, error)
}

func (f *updatesFakeRegistry) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.urls = append(f.urls, r.URL.String())
	f.headers = append(f.headers, r.Header.Clone())
	handle := f.handle
	f.mu.Unlock()
	if handle == nil {
		return updatesOK(r), nil
	}
	return handle(r)
}

func (f *updatesFakeRegistry) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.urls)
}

func (f *updatesFakeRegistry) requested() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.urls)
}

// gatedRegistry blocks every request until gate closes (or the request's
// context ends) and signals entered as each request arrives.
func gatedRegistry() (reg *updatesFakeRegistry, gate chan struct{}, entered chan struct{}) {
	gate = make(chan struct{})
	entered = make(chan struct{}, 64)
	reg = &updatesFakeRegistry{handle: func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		select {
		case <-gate:
			return updatesOK(r), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}}
	return reg, gate, entered
}

func npmTargetsOrSkip(t *testing.T) []wsharnessupdate.Target {
	t.Helper()
	var out []wsharnessupdate.Target
	for _, tg := range wsharnessupdate.Catalog() {
		if tg.NPMPackage != "" {
			out = append(out, tg)
		}
	}
	if len(out) == 0 {
		t.Skip("catalog has no npm-backed harness")
	}
	return out
}

// updatesTestVersion is the fake registry's latest version of pkg.
func updatesTestVersion(pkg string) string {
	for i, tg := range wsharnessupdate.Catalog() {
		if tg.NPMPackage == pkg {
			return fmt.Sprintf("3.4.%d", i+1)
		}
	}
	return "0.0.1"
}

func updatesPkgOf(r *http.Request) string {
	p := strings.TrimPrefix(r.URL.Path, "/")
	return strings.TrimSuffix(p, "/latest")
}

func updatesResp(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       r,
	}
}

func updatesOK(r *http.Request) *http.Response {
	return updatesResp(r, http.StatusOK, `{"name":"x","version":"`+updatesTestVersion(updatesPkgOf(r))+`"}`)
}

func newUpdatesTestCache(t *testing.T, rt http.RoundTripper, clk *updatesFakeClock) *updatesCache {
	t.Helper()
	c := &updatesCache{client: &http.Client{Transport: rt}, now: clk.Now}
	t.Cleanup(c.shutdown)
	return c
}

// awaitUpdatesIdle waits for the in-flight check, if any, to finish.
func awaitUpdatesIdle(t *testing.T, c *updatesCache) {
	t.Helper()
	c.mu.Lock()
	fl := c.flight
	c.mu.Unlock()
	if fl != nil {
		wstestutil.WaitSignal(t, "updates check finished", fl.done)
	}
}

func noRescan(t *testing.T) func(context.Context) {
	return func(context.Context) { t.Error("rescan called on a non-forced check") }
}

func assertUpdatesFresh(t *testing.T, snap updatesSnapshot, clk *updatesFakeClock) {
	t.Helper()
	if snap.CheckedAt != clk.Now().UnixMilli() || snap.CheckError != "" {
		t.Errorf("snapshot CheckedAt=%d CheckError=%q, want %d and no error", snap.CheckedAt, snap.CheckError, clk.Now().UnixMilli())
	}
	for _, tg := range wsharnessupdate.Catalog() {
		want := updatesLatest{Status: remoteCheckUnsupported}
		if tg.NPMPackage != "" {
			want = updatesLatest{Version: updatesTestVersion(tg.NPMPackage), Status: remoteCheckOK}
		}
		if got := snap.Latest[tg.Name]; got != want {
			t.Errorf("Latest[%s] = %+v, want %+v", tg.Name, got, want)
		}
	}
	if len(snap.Latest) != len(wsharnessupdate.Catalog()) {
		t.Errorf("Latest has %d entries, want one per catalog harness", len(snap.Latest))
	}
}

func updatesLogLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// canceledCtx makes a cold GET start its check without waiting for it.
func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestUpdatesCacheColdGetWaitsForFirstCheck(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg, gate, entered := gatedRegistry()
	c := newUpdatesTestCache(t, reg, clk)

	// A cold GET whose request ends first reports allowed statuses only.
	snap := c.check(canceledCtx(), "", true, false, noRescan(t))
	if snap.CheckedAt != 0 || snap.CheckError != "" {
		t.Fatalf("canceled cold GET = %+v, want an unchecked snapshot", snap)
	}
	for _, tg := range targets {
		if got := snap.Latest[tg.Name]; got != (updatesLatest{Status: remoteCheckError}) {
			t.Errorf("unchecked Latest[%s] = %+v, want an error status without a version", tg.Name, got)
		}
	}

	// Another cold GET joins the same check and returns its result.
	res := make(chan updatesSnapshot, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		res <- c.check(context.Background(), "", true, false, noRescan(t))
	}()
	t.Cleanup(func() { <-finished })
	wstestutil.WaitSignal(t, "registry request", entered)
	close(gate)
	wstestutil.WaitSignal(t, "cold GET returned", finished)
	assertUpdatesFresh(t, <-res, clk)
	if reg.count() != len(targets) {
		t.Errorf("cold GETs made %d requests, want %d", reg.count(), len(targets))
	}
}

func TestUpdatesCacheLazyGetServesCacheAndRefreshesAfterTTL(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg := &updatesFakeRegistry{}
	c := newUpdatesTestCache(t, reg, clk)
	dir := wstestutil.CanonicalTempDir(t)
	ctx := context.Background()

	c.check(ctx, dir, true, false, noRescan(t))
	awaitUpdatesIdle(t, c)

	var want []string
	for _, tg := range targets {
		want = append(want, npmRegistryBase+"/"+tg.NPMPackage+"/latest")
	}
	slices.Sort(want)
	got := reg.requested()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("requested %q, want exactly %q", got, want)
	}
	assertUpdatesFresh(t, c.check(ctx, dir, true, false, noRescan(t)), clk)

	clk.Advance(updatesCacheTTL - time.Millisecond)
	c.check(ctx, dir, true, false, noRescan(t))
	c.mu.Lock()
	idle := c.flight == nil
	c.mu.Unlock()
	if !idle || reg.count() != len(targets) {
		t.Fatalf("GET inside the TTL started a check (idle=%v, requests=%d)", idle, reg.count())
	}

	// An expired GET answers the stale result while its refresh is blocked.
	gated, gate, entered := gatedRegistry()
	reg.mu.Lock()
	reg.handle = gated.handle
	reg.mu.Unlock()
	staleAt := clk.Now().Add(-(updatesCacheTTL - time.Millisecond)).UnixMilli()
	clk.Advance(time.Millisecond)
	if stale := c.check(ctx, dir, true, false, noRescan(t)); stale.CheckedAt != staleAt {
		t.Errorf("expired GET = %+v, want the cached result from %d", stale, staleAt)
	}
	wstestutil.WaitSignal(t, "refresh reached the registry", entered)
	// GETs during the refresh join it instead of starting another.
	c.check(ctx, dir, true, false, noRescan(t))
	close(gate)
	awaitUpdatesIdle(t, c)
	if reg.count() != 2*len(targets) {
		t.Fatalf("expired GET made %d requests in total, want %d", reg.count(), 2*len(targets))
	}
	assertUpdatesFresh(t, c.check(ctx, dir, true, false, noRescan(t)), clk)
}

func TestUpdatesCacheSnapshotIsACopy(t *testing.T) {
	npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	c := newUpdatesTestCache(t, &updatesFakeRegistry{}, clk)
	snap := c.check(context.Background(), "", true, true, nil)
	for k := range snap.Latest {
		snap.Latest[k] = updatesLatest{Version: "9.9.9", Status: "mutated"}
	}
	assertUpdatesFresh(t, c.check(context.Background(), "", true, false, nil), clk)
}

func TestUpdatesCachePersistsAndLoadsOnce(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, updatesCacheFile)
	ctx := context.Background()

	c1 := newUpdatesTestCache(t, &updatesFakeRegistry{}, clk)
	assertUpdatesFresh(t, c1.check(ctx, dir, true, true, nil), clk)
	if lines := updatesLogLines(t, path); len(lines) != 1 {
		t.Fatalf("log has %d lines after one check, want 1", len(lines))
	}

	// A new daemon serves the stored check without any request.
	quiet := &updatesFakeRegistry{handle: func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected")
	}}
	c2 := newUpdatesTestCache(t, quiet, clk)
	assertUpdatesFresh(t, c2.check(ctx, dir, true, false, noRescan(t)), clk)

	// The log is read only when the dir is first bound.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	assertUpdatesFresh(t, c2.check(ctx, dir, true, false, noRescan(t)), clk)

	// A torn tail is skipped and the log is rewritten to end on a line.
	rec, _ := sanitizeUpdatesRecord(c1.check(ctx, dir, true, false, nil))
	raw, _ := json.Marshal(rec)
	if err := os.WriteFile(path, append(append(raw, '\n'), `{"checked_at":17`...), 0o600); err != nil {
		t.Fatal(err)
	}
	c3 := newUpdatesTestCache(t, quiet, clk)
	assertUpdatesFresh(t, c3.check(ctx, dir, true, false, noRescan(t)), clk)
	if lines := updatesLogLines(t, path); len(lines) != 1 || lines[0] != string(raw) {
		t.Errorf("torn log rewritten as %q, want the last record alone", lines)
	}

	// A hand-edited record claims nothing it cannot back.
	bad := updatesSnapshot{CheckedAt: clk.Now().UnixMilli(), Latest: map[string]updatesLatest{
		"not-a-harness":       {Version: "1.0.0", Status: remoteCheckOK},
		targets[0].Name:       {Version: "latest", Status: remoteCheckOK},
		targets[0].Name + "x": {Status: "weird"},
	}}
	raw, _ = json.Marshal(bad)
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	c4 := newUpdatesTestCache(t, quiet, clk)
	snap := c4.check(ctx, dir, true, false, noRescan(t))
	if _, ok := snap.Latest["not-a-harness"]; ok {
		t.Error("loaded an unknown harness")
	}
	if got := snap.Latest[targets[0].Name]; got != (updatesLatest{Status: remoteCheckError}) {
		t.Errorf("unparsable stored version loaded as %+v, want an error status", got)
	}
}

func TestUpdatesCacheCompaction(t *testing.T) {
	npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, updatesCacheFile)
	ctx := context.Background()

	var b bytes.Buffer
	last := clk.Now().UnixMilli()
	for i := updatesCompactAt + 5; i >= 0; i-- {
		raw, _ := json.Marshal(updatesSnapshot{CheckedAt: last - int64(i), CheckError: fmt.Sprint(i)})
		b.Write(append(raw, '\n'))
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newUpdatesTestCache(t, &updatesFakeRegistry{}, clk)
	snap := c.check(ctx, dir, true, false, noRescan(t))
	if snap.CheckedAt != last || snap.CheckError != "0" {
		t.Fatalf("loaded %+v, want the last line (checked_at %d)", snap, last)
	}
	if lines := updatesLogLines(t, path); len(lines) != 1 {
		t.Fatalf("oversized log has %d lines after load, want 1", len(lines))
	}

	// Appends past the cap rewrite instead of growing the log.
	for i := 0; i < updatesCompactAt+3; i++ {
		clk.Advance(updatesForceInterval)
		c.check(ctx, dir, true, true, nil)
		if n := len(updatesLogLines(t, path)); n > updatesCompactAt {
			t.Fatalf("log grew to %d lines, cap %d", n, updatesCompactAt)
		}
	}
	lines := updatesLogLines(t, path)
	var tail updatesSnapshot
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &tail); err != nil || tail.CheckedAt != clk.Now().UnixMilli() {
		t.Errorf("last log line %q (%v), want the latest check", lines[len(lines)-1], err)
	}

	// An oversized log is read from its tail only, and rewritten.
	b.Reset()
	pad := strings.Repeat(" ", 1024)
	for b.Len() <= updatesMaxLogRead {
		b.WriteString(`{"checked_at":1,"check_error":"old"}` + pad + "\n")
	}
	tail, _ = sanitizeUpdatesRecord(updatesSnapshot{CheckedAt: last, CheckError: "tail"})
	raw, _ := json.Marshal(tail)
	b.Write(append(raw, '\n'))
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	c2 := newUpdatesTestCache(t, &updatesFakeRegistry{}, clk)
	if snap := c2.check(ctx, dir, false, false, nil); snap.CheckedAt != 0 {
		t.Fatalf("disabled snapshot claims a check: %+v", snap)
	}
	c2.mu.Lock()
	loaded := c2.last
	c2.mu.Unlock()
	if loaded.CheckError != "tail" {
		t.Errorf("oversized log loaded %+v, want its last record", loaded)
	}
	if lines := updatesLogLines(t, path); len(lines) != 1 || lines[0] != string(raw) {
		t.Errorf("oversized log rewritten as %d lines, want the last record alone", len(lines))
	}
}

func TestUpdatesCacheEmptyDirStaysInMemory(t *testing.T) {
	npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	c := newUpdatesTestCache(t, &updatesFakeRegistry{}, clk)
	ctx := context.Background()
	assertUpdatesFresh(t, c.check(ctx, "", true, true, nil), clk)
	if _, err := os.Stat(updatesCacheFile); !os.IsNotExist(err) {
		t.Fatalf("an empty dir wrote %s relative to the working directory (%v)", updatesCacheFile, err)
	}

	// Binding a dir later keeps the newer in-memory result and writes
	// nothing until a check runs with that dir.
	dir := wstestutil.CanonicalTempDir(t)
	assertUpdatesFresh(t, c.check(ctx, dir, true, false, noRescan(t)), clk)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("binding wrote %d entries (%v), want none", len(entries), err)
	}
}

func TestUpdatesCacheDisabledMakesNoClaims(t *testing.T) {
	npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	dir := wstestutil.CanonicalTempDir(t)
	ctx := context.Background()
	seed := newUpdatesTestCache(t, &updatesFakeRegistry{}, clk)
	seed.check(ctx, dir, true, true, nil)

	quiet := &updatesFakeRegistry{handle: func(r *http.Request) (*http.Response, error) {
		t.Errorf("disabled cache requested %s", r.URL)
		return nil, errors.New("unexpected")
	}}
	c := newUpdatesTestCache(t, quiet, clk)
	clk.Advance(2 * updatesCacheTTL) // expired: an enabled GET would check
	check := func(force bool, rescan func(context.Context)) {
		t.Helper()
		snap := c.check(ctx, dir, false, force, rescan)
		if snap.CheckedAt != 0 || snap.CheckError != "" {
			t.Errorf("disabled snapshot claims a check: %+v", snap)
		}
		for _, tg := range wsharnessupdate.Catalog() {
			want := updatesLatest{Status: remoteCheckUnsupported}
			if tg.NPMPackage != "" {
				want = updatesLatest{Status: remoteCheckDisabled}
			}
			if got := snap.Latest[tg.Name]; got != want {
				t.Errorf("disabled Latest[%s] = %+v, want %+v", tg.Name, got, want)
			}
		}
	}
	check(false, noRescan(t))
	rescans := 0
	check(true, func(context.Context) { rescans++ })
	if rescans != 1 {
		t.Errorf("disabled forced check rescanned %d times, want 1", rescans)
	}
	c.mu.Lock()
	idle := c.flight == nil
	c.mu.Unlock()
	if !idle || quiet.count() != 0 {
		t.Fatalf("disabled cache started remote work (idle=%v, requests=%d)", idle, quiet.count())
	}
}

func TestUpdatesCacheOfflineFailureIsCachedAndSanitized(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	dir := wstestutil.CanonicalTempDir(t)
	ctx := context.Background()
	const secret = "hunter2"
	failing := &updatesFakeRegistry{handle: func(r *http.Request) (*http.Response, error) {
		if updatesPkgOf(r) == targets[0].NPMPackage {
			return nil, fmt.Errorf("dial tcp: lookup https://user:%s@%s: no such host", secret, r.URL.Host)
		}
		return updatesResp(r, http.StatusServiceUnavailable, secret), nil
	}}
	c := newUpdatesTestCache(t, failing, clk)
	snap := c.check(ctx, dir, true, false, noRescan(t))
	awaitUpdatesIdle(t, c)
	snap = c.check(ctx, dir, true, false, noRescan(t))
	if snap.CheckedAt != clk.Now().UnixMilli() {
		t.Fatalf("failed check not recorded: %+v", snap)
	}
	if !strings.Contains(snap.CheckError, targets[0].Name+": network error") {
		t.Errorf("CheckError = %q, want %q's network error", snap.CheckError, targets[0].Name)
	}
	for _, tg := range targets[1:] {
		if !strings.Contains(snap.CheckError, tg.Name+": HTTP 503") {
			t.Errorf("CheckError = %q, want %q's HTTP 503", snap.CheckError, tg.Name)
		}
	}
	for _, leak := range []string{secret, "registry", "://", "user"} {
		if strings.Contains(snap.CheckError, leak) {
			t.Errorf("CheckError %q leaks %q", snap.CheckError, leak)
		}
	}
	for _, tg := range targets {
		if got := snap.Latest[tg.Name]; got != (updatesLatest{Status: remoteCheckError}) {
			t.Errorf("Latest[%s] = %+v, want an error status", tg.Name, got)
		}
	}

	// The failure holds for the TTL: repeated GETs and a restart do not
	// storm the registry.
	for i := 0; i < 3; i++ {
		c.check(ctx, dir, true, false, noRescan(t))
	}
	c.mu.Lock()
	idle := c.flight == nil
	c.mu.Unlock()
	if !idle || failing.count() != len(targets) {
		t.Fatalf("cached failure re-requested (idle=%v, requests=%d)", idle, failing.count())
	}
	restarted := newUpdatesTestCache(t, failing, clk)
	if got := restarted.check(ctx, dir, true, false, noRescan(t)); got.CheckError != snap.CheckError {
		t.Errorf("restart loaded CheckError %q, want %q", got.CheckError, snap.CheckError)
	}
	restarted.mu.Lock()
	idle = restarted.flight == nil
	restarted.mu.Unlock()
	if !idle {
		t.Error("restart re-checked a cached failure inside the TTL")
	}
}

func TestUpdatesCacheFetchFailureReasons(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"},
		{fmt.Errorf("Get %q: %w", "https://x", context.DeadlineExceeded), "timeout"},
		{context.Canceled, "canceled"},
		{errors.New("connection refused"), "network error"},
	}
	for _, c := range cases {
		if got := fetchFailureReason(c.err); got != c.want {
			t.Errorf("fetchFailureReason(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestUpdatesCacheForceAwaitsRescansAndThrottles(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg := &updatesFakeRegistry{}
	c := newUpdatesTestCache(t, reg, clk)
	dir := wstestutil.CanonicalTempDir(t)
	ctx := context.Background()
	var rescans int
	var mu sync.Mutex
	rescan := func(context.Context) { mu.Lock(); rescans++; mu.Unlock() }
	rescanCount := func() int { mu.Lock(); defer mu.Unlock(); return rescans }

	assertUpdatesFresh(t, c.check(ctx, dir, true, true, rescan), clk)
	if rescanCount() != 1 || reg.count() != len(targets) {
		t.Fatalf("forced check: rescans=%d requests=%d, want 1 and %d", rescanCount(), reg.count(), len(targets))
	}

	clk.Advance(updatesForceInterval - time.Millisecond)
	if snap := c.check(ctx, dir, true, true, rescan); snap.CheckedAt != clk.Now().Add(-(updatesForceInterval - time.Millisecond)).UnixMilli() {
		t.Errorf("throttled force returned %+v, want the cached snapshot", snap)
	}
	if rescanCount() != 1 || reg.count() != len(targets) {
		t.Fatalf("throttled force did work: rescans=%d requests=%d", rescanCount(), reg.count())
	}

	clk.Advance(time.Millisecond)
	assertUpdatesFresh(t, c.check(ctx, dir, true, true, rescan), clk)
	if rescanCount() != 2 || reg.count() != 2*len(targets) {
		t.Fatalf("force after the interval: rescans=%d requests=%d, want 2 and %d", rescanCount(), reg.count(), 2*len(targets))
	}
}

func TestUpdatesCacheConcurrentForceIsThrottled(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg, gate, entered := gatedRegistry()
	c := newUpdatesTestCache(t, reg, clk)
	ctx := context.Background()
	var rescans int
	var mu sync.Mutex
	rescan := func(context.Context) { mu.Lock(); rescans++; mu.Unlock() }

	res := make(chan updatesSnapshot, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		res <- c.check(ctx, "", true, true, rescan)
	}()
	t.Cleanup(func() { <-finished })
	wstestutil.WaitSignal(t, "first forced check reached the registry", entered)

	// A second forced call at the same instant answers the cache at once.
	if snap := c.check(ctx, "", true, true, rescan); snap.CheckedAt != 0 {
		t.Errorf("concurrent force returned %+v, want the unchecked cache", snap)
	}
	close(gate)
	wstestutil.WaitSignal(t, "first forced check returned", finished)
	assertUpdatesFresh(t, <-res, clk)
	mu.Lock()
	defer mu.Unlock()
	if rescans != 1 || reg.count() != len(targets) {
		t.Errorf("concurrent forces: rescans=%d requests=%d, want 1 and %d", rescans, reg.count(), len(targets))
	}
}

func TestUpdatesCacheForceJoinsLazyCheckAndStillRescans(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg, gate, entered := gatedRegistry()
	c := newUpdatesTestCache(t, reg, clk)
	ctx := context.Background()

	c.check(canceledCtx(), "", true, false, noRescan(t))
	wstestutil.WaitSignal(t, "lazy check reached the registry", entered)
	c.mu.Lock()
	lazy := c.flight
	c.mu.Unlock()

	rescanned := make(chan struct{})
	res := make(chan updatesSnapshot, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		res <- c.check(ctx, "", true, true, func(context.Context) { close(rescanned) })
	}()
	t.Cleanup(func() { <-finished })
	wstestutil.WaitSignal(t, "joined force rescanned", rescanned)
	c.mu.Lock()
	joined := c.flight == lazy
	c.mu.Unlock()
	if !joined {
		t.Error("force started a second check instead of joining the lazy one")
	}
	close(gate)
	wstestutil.WaitSignal(t, "joined force returned", finished)
	assertUpdatesFresh(t, <-res, clk)
	if reg.count() != len(targets) {
		t.Errorf("join made %d requests, want %d", reg.count(), len(targets))
	}
}

func TestUpdatesCacheForceReturnsOnRequestCancel(t *testing.T) {
	npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg, gate, entered := gatedRegistry()
	c := newUpdatesTestCache(t, reg, clk)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	res := make(chan updatesSnapshot, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		res <- c.check(ctx, "", true, true, nil)
	}()
	t.Cleanup(func() { <-finished })
	wstestutil.WaitSignal(t, "forced check reached the registry", entered)
	cancel()
	wstestutil.WaitSignal(t, "canceled force returned", finished)
	if snap := <-res; snap.CheckedAt != 0 {
		t.Errorf("canceled force returned %+v, want the unchecked cache", snap)
	}
	// The check outlives the request and still lands.
	close(gate)
	awaitUpdatesIdle(t, c)
	assertUpdatesFresh(t, c.check(context.Background(), "", true, false, noRescan(t)), clk)
}

func TestUpdatesCacheShutdownCancelsAndJoins(t *testing.T) {
	npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	reg, _, entered := gatedRegistry()
	c := newUpdatesTestCache(t, reg, clk)
	dir := wstestutil.CanonicalTempDir(t)
	ctx := context.Background()

	c.check(canceledCtx(), dir, true, false, noRescan(t))
	wstestutil.WaitSignal(t, "lazy check reached the registry", entered)
	c.shutdown() // returns only after the blocked check observed cancellation
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("canceled check wrote %d entries (%v), want none", len(entries), err)
	}
	before := reg.count()
	rescans := 0
	snap := c.check(ctx, dir, true, true, func(context.Context) { rescans++ })
	c.mu.Lock()
	idle := c.flight == nil
	c.mu.Unlock()
	if snap.CheckedAt != 0 || !idle || reg.count() != before || rescans != 1 {
		t.Errorf("after shutdown: %+v idle=%v requests=%d rescans=%d; want no remote work, one rescan", snap, idle, reg.count()-before, rescans)
	}
}

func TestUpdatesCacheHTTPBounds(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	pkg := targets[0].NPMPackage
	wantURL := npmRegistryBase + "/" + pkg + "/latest"
	padded := func(n int) string {
		head := `{"version":"5.6.7"`
		return head + strings.Repeat(" ", n-len(head)-1) + "}"
	}
	cases := []struct {
		name   string
		resp   func(*http.Request) *http.Response
		ver    string
		reason string
	}{
		{"body at the cap", func(r *http.Request) *http.Response { return updatesResp(r, 200, padded(updatesMaxBody)) }, "5.6.7", ""},
		{"body over the cap", func(r *http.Request) *http.Response {
			resp := updatesResp(r, 200, padded(updatesMaxBody+1))
			resp.ContentLength = -1
			return resp
		}, "", "response too large"},
		{"declared length over the cap", func(r *http.Request) *http.Response {
			resp := updatesResp(r, 200, `{"version":"5.6.7"}`)
			resp.ContentLength = updatesMaxBody + 1
			return resp
		}, "", "response too large"},
		{"redirect not followed", func(r *http.Request) *http.Response {
			resp := updatesResp(r, http.StatusFound, "")
			resp.Header.Set("Location", "https://example.invalid/elsewhere")
			return resp
		}, "", "HTTP 302"},
		{"not json", func(r *http.Request) *http.Response { return updatesResp(r, 200, "<html>") }, "", "invalid response"},
		{"not a version", func(r *http.Request) *http.Response { return updatesResp(r, 200, `{"version":"latest"}`) }, "", "invalid response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := &updatesFakeRegistry{}
			reg.handle = func(r *http.Request) (*http.Response, error) {
				dl, ok := r.Context().Deadline()
				if left := time.Until(dl); !ok || left <= 0 || left > updatesHTTPTimeout {
					t.Errorf("request deadline %v (set=%v), want at most %v ahead", left, ok, updatesHTTPTimeout)
				}
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Errorf("request carries credentials: %v", r.Header)
				}
				return tc.resp(r), nil
			}
			jar, err := cookiejar.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			u, _ := url.Parse(npmRegistryBase)
			jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "secret"}})
			injected := &http.Client{
				Transport:     reg,
				Jar:           jar,
				Timeout:       time.Hour,
				CheckRedirect: func(*http.Request, []*http.Request) error { return nil },
			}
			ver, reason := fetchNPMLatest(context.Background(), registryClient(injected), pkg)
			if ver != tc.ver || reason != tc.reason {
				t.Errorf("fetchNPMLatest = (%q, %q), want (%q, %q)", ver, reason, tc.ver, tc.reason)
			}
			if got := reg.requested(); len(got) != 1 || got[0] != wantURL {
				t.Errorf("requested %q, want exactly [%q]", got, wantURL)
			}
		})
	}
}

// updatesSetHandle swaps the fake registry's answer for later requests.
func updatesSetHandle(reg *updatesFakeRegistry, h func(*http.Request) (*http.Response, error)) {
	reg.mu.Lock()
	reg.handle = h
	reg.mu.Unlock()
}

// updatesNewerVersion is a second release of pkg, distinct from
// updatesTestVersion, so a refresh that advances is observable.
func updatesNewerVersion(pkg string) string {
	return "4" + strings.TrimPrefix(updatesTestVersion(pkg), "3")
}

func updatesNewer(r *http.Request) *http.Response {
	return updatesResp(r, http.StatusOK, `{"version":"`+updatesNewerVersion(updatesPkgOf(r))+`"}`)
}

// assertUpdatesLatest checks every npm-backed entry against want (by
// harness name); a name missing from want must report an error status.
func assertUpdatesLatest(t *testing.T, label string, snap updatesSnapshot, want map[string]string) {
	t.Helper()
	for _, tg := range wsharnessupdate.Catalog() {
		if tg.NPMPackage == "" {
			continue
		}
		exp := updatesLatest{Status: remoteCheckError}
		if v, ok := want[tg.Name]; ok {
			exp = updatesLatest{Version: v, Status: remoteCheckOK}
		}
		if got := snap.Latest[tg.Name]; got != exp {
			t.Errorf("%s: Latest[%s] = %+v, want %+v", label, tg.Name, got, exp)
		}
	}
}

func updatesWantAll(targets []wsharnessupdate.Target, version func(string) string) map[string]string {
	out := map[string]string{}
	for _, tg := range targets {
		out[tg.Name] = version(tg.NPMPackage)
	}
	return out
}

// A failed check after a good one keeps every known release, records the
// sanitized failure and its own completion time, persists the merged state
// across a restart, and a later successful check replaces and clears it.
func TestUpdatesCacheFailureKeepsLastKnownGood(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, updatesCacheFile)
	ctx := context.Background()
	reg := &updatesFakeRegistry{}
	c := newUpdatesTestCache(t, reg, clk)
	good := updatesWantAll(targets, updatesTestVersion)

	assertUpdatesFresh(t, c.check(ctx, dir, true, true, nil), clk)

	// Total failure: every harness keeps its known release.
	const secret = "hunter2"
	updatesSetHandle(reg, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial tcp https://user:%s@%s: refused", secret, r.URL.Host)
	})
	clk.Advance(updatesForceInterval)
	failedAt := clk.Now().UnixMilli()
	snap := c.check(ctx, dir, true, true, nil)
	if snap.CheckedAt != failedAt {
		t.Fatalf("failed check CheckedAt = %d, want its completion %d", snap.CheckedAt, failedAt)
	}
	for _, tg := range targets {
		if !strings.Contains(snap.CheckError, tg.Name+": network error") {
			t.Errorf("CheckError = %q, want %s's network error", snap.CheckError, tg.Name)
		}
	}
	if strings.Contains(snap.CheckError, secret) || strings.Contains(snap.CheckError, "://") {
		t.Errorf("CheckError %q leaks the raw cause", snap.CheckError)
	}
	assertUpdatesLatest(t, "after total failure", snap, good)

	// The completed failure holds the fixed TTL: GETs inside it do not retry.
	requests := reg.count()
	clk.Advance(updatesCacheTTL - time.Millisecond)
	assertUpdatesLatest(t, "GET inside the TTL", c.check(ctx, dir, true, false, noRescan(t)), good)
	c.mu.Lock()
	idle := c.flight == nil
	c.mu.Unlock()
	if !idle || reg.count() != requests {
		t.Fatalf("GET inside the TTL after a failure retried (idle=%v, requests=%d)", idle, reg.count()-requests)
	}

	// The merged record is what the log keeps; a restart serves it as is.
	lines := updatesLogLines(t, path)
	var stored updatesSnapshot
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.CheckedAt != failedAt || stored.CheckError != snap.CheckError {
		t.Errorf("stored record %+v, want checked_at %d and the check error", stored, failedAt)
	}
	assertUpdatesLatest(t, "stored record", stored, good)
	quiet := &updatesFakeRegistry{handle: func(r *http.Request) (*http.Response, error) {
		t.Errorf("restart requested %s inside the TTL", r.URL)
		return nil, errors.New("unexpected")
	}}
	restarted := newUpdatesTestCache(t, quiet, clk)
	got := restarted.check(ctx, dir, true, false, noRescan(t))
	if got.CheckedAt != failedAt || got.CheckError != snap.CheckError {
		t.Errorf("restart loaded %+v, want the failed check's time and error", got)
	}
	assertUpdatesLatest(t, "after restart", got, good)

	// A later successful check replaces every entry and clears the error.
	updatesSetHandle(reg, func(r *http.Request) (*http.Response, error) { return updatesNewer(r), nil })
	clk.Advance(time.Millisecond) // the TTL has now passed
	c.check(ctx, dir, true, false, noRescan(t))
	awaitUpdatesIdle(t, c)
	fresh := c.check(ctx, dir, true, false, noRescan(t))
	if fresh.CheckedAt != clk.Now().UnixMilli() || fresh.CheckError != "" {
		t.Errorf("successful refresh = CheckedAt %d CheckError %q, want %d and none", fresh.CheckedAt, fresh.CheckError, clk.Now().UnixMilli())
	}
	assertUpdatesLatest(t, "after recovery", fresh, updatesWantAll(targets, updatesNewerVersion))
}

// Each harness merges on its own: a failure keeps only that harness's
// known release (or reports error when it never had one), and every
// successful answer advances, even within the same check.
func TestUpdatesCachePartialFailureMergesPerHarness(t *testing.T) {
	targets := npmTargetsOrSkip(t)
	clk := newUpdatesFakeClock()
	ctx := context.Background()
	failing := targets[0].NPMPackage
	reg := &updatesFakeRegistry{handle: func(r *http.Request) (*http.Response, error) {
		if updatesPkgOf(r) == failing {
			return updatesResp(r, http.StatusServiceUnavailable, "{}"), nil
		}
		return updatesOK(r), nil
	}}
	c := newUpdatesTestCache(t, reg, clk)

	// Cold partial failure: the failed harness has nothing to keep.
	snap := c.check(ctx, "", true, true, nil)
	want := updatesWantAll(targets[1:], updatesTestVersion)
	assertUpdatesLatest(t, "cold partial failure", snap, want)
	if snap.CheckError != targets[0].Name+": HTTP 503" || snap.CheckedAt != clk.Now().UnixMilli() {
		t.Errorf("cold partial failure = CheckedAt %d CheckError %q", snap.CheckedAt, snap.CheckError)
	}

	// The harness recovers while the others fail: all keep a release.
	updatesSetHandle(reg, func(r *http.Request) (*http.Response, error) {
		if updatesPkgOf(r) == failing {
			return updatesNewer(r), nil
		}
		return nil, context.DeadlineExceeded
	})
	clk.Advance(updatesForceInterval)
	snap = c.check(ctx, "", true, true, nil)
	want[targets[0].Name] = updatesNewerVersion(failing)
	assertUpdatesLatest(t, "swapped partial failure", snap, want)
	for _, tg := range targets[1:] {
		if !strings.Contains(snap.CheckError, tg.Name+": timeout") {
			t.Errorf("CheckError = %q, want %s's timeout", snap.CheckError, tg.Name)
		}
	}
	if strings.Contains(snap.CheckError, targets[0].Name+":") {
		t.Errorf("CheckError = %q names the harness that succeeded", snap.CheckError)
	}

	// The first harness fails again while the rest advance.
	updatesSetHandle(reg, func(r *http.Request) (*http.Response, error) {
		if updatesPkgOf(r) == failing {
			return updatesResp(r, http.StatusOK, `{"version":"latest"}`), nil
		}
		return updatesNewer(r), nil
	})
	clk.Advance(updatesForceInterval)
	snap = c.check(ctx, "", true, true, nil)
	assertUpdatesLatest(t, "advance around a failure", snap, updatesWantAll(targets, updatesNewerVersion))
	if snap.CheckError != targets[0].Name+": invalid response" {
		t.Errorf("CheckError = %q, want only %s's invalid response", snap.CheckError, targets[0].Name)
	}
}

func TestUpdatesCacheMergeKeepsOnlyValidatedReleases(t *testing.T) {
	prev := updatesSnapshot{CheckedAt: 1, Latest: map[string]updatesLatest{
		"kept":    {Version: "1.2.3", Status: remoteCheckOK},
		"bogus":   {Version: "latest", Status: remoteCheckOK},
		"errored": {Status: remoteCheckError},
		"newer":   {Version: "1.0.0", Status: remoteCheckOK},
	}}
	rec := updatesSnapshot{CheckError: "x", Latest: map[string]updatesLatest{
		"kept":    {Status: remoteCheckError},
		"bogus":   {Status: remoteCheckError},
		"errored": {Status: remoteCheckError},
		"newer":   {Version: "2.0.0", Status: remoteCheckOK},
		"fresh":   {Status: remoteCheckError},
	}}
	got := mergeUpdates(prev, rec)
	want := map[string]updatesLatest{
		"kept":    {Version: "1.2.3", Status: remoteCheckOK},
		"bogus":   {Status: remoteCheckError},
		"errored": {Status: remoteCheckError},
		"newer":   {Version: "2.0.0", Status: remoteCheckOK},
		"fresh":   {Status: remoteCheckError},
	}
	if got.CheckError != "x" || len(got.Latest) != len(want) {
		t.Fatalf("merged = %+v", got)
	}
	for k, w := range want {
		if got.Latest[k] != w {
			t.Errorf("merged[%s] = %+v, want %+v", k, got.Latest[k], w)
		}
	}
}
