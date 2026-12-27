package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// postFullStop posts the full stop to d over a real connection with the
// given Authorization header ("" sends none), as the desktop shell does:
// no cookie and no Origin.
func postFullStop(t *testing.T, d *Daemon, authorization string) (int, string) {
	return postFullStopSuffix(t, d, authorization, "")
}

// postFullStopSuffix is postFullStop with a raw query suffix ("?k=v")
// appended to the full-stop path, for the override-parameter cases.
func postFullStopSuffix(t *testing.T, d *Daemon, authorization, suffix string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpointURL(d.Endpoint(), FullStopPath)+suffix, nil)
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func decodeFullStop(t *testing.T, body string) FullStopResult {
	t.Helper()
	var out FullStopResult
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("full stop body: %v\n%s", err, body)
	}
	return out
}

func assertRunning(t *testing.T, d *Daemon, why string) {
	t.Helper()
	// Every caller has already received the refusal response, so the
	// handler that could have stopped the daemon has returned; on those
	// paths no close was launched (a close launches only after a 202
	// answer). The check is therefore causal, not a timed quiescence
	// wait: a stopped daemon would already have closed Done.
	select {
	case <-d.Done():
		t.Fatalf("the daemon stopped %s", why)
	default:
	}
}

// TestFullStopRequiresTheEndpointToken pins the full stop's credential: the
// endpoint file's token as a bearer, exactly as /shutdown. A missing,
// wrong, or scheme-less token, or the LAN token, is answered 401
// unauthorized (never the guard's login_required, which the shell reads as
// a daemon without the route), and stops nothing; a read is not exempt.
func TestFullStopRequiresTheEndpointToken(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	f := startPageFixture(t, lanMode, withHolders(holders))
	ep := f.d.Endpoint()
	last := "0"
	if strings.HasSuffix(ep.Token, "0") {
		last = "1"
	}
	for name, header := range map[string]string{
		"missing":   "",
		"wrong":     "Bearer " + ep.Token[:len(ep.Token)-1] + last,
		"no scheme": ep.Token,
		"LAN token": "Bearer " + readLANToken(t, f.dir),
	} {
		code, body := postFullStop(t, f.d, header)
		if code != http.StatusUnauthorized || !strings.Contains(body, "unauthorized") || strings.Contains(body, "login_required") {
			t.Errorf("%s token: %d %q, want 401 unauthorized", name, code, strings.TrimSpace(body))
		}
	}
	req, _ := http.NewRequest(http.MethodGet, endpointURL(ep, FullStopPath), nil)
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// As for /shutdown, the exemption covers the POST only, so a read
	// meets the access guard.
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET full stop = %d, want the guard's 401", resp.StatusCode)
	}
	if got := holders.callOrder(); len(got) != 0 {
		t.Fatalf("a refused full stop called %v", got)
	}
	assertRunning(t, f.d, "on a refused full stop")
}

// TestFullStopEndsEveryHolderBeforeTheDaemon pins the complete full stop:
// every holder is stopped first, the answer is 202 with shutting_down and
// the stopped holders, and only then does the daemon close (and the holder
// host with it), removing its endpoint file.
func TestFullStopEndsEveryHolderBeforeTheDaemon(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	f := startPageFixture(t, withHolders(holders))
	<-holders.running

	code, body := postFullStop(t, f.d, "Bearer "+f.d.Endpoint().Token)
	if code != http.StatusAccepted {
		t.Fatalf("full stop = %d %q, want 202", code, strings.TrimSpace(body))
	}
	got := decodeFullStop(t, body)
	if !got.ShuttingDown || !slices.Equal(got.Stopped, []string{"hlost", "hjob", "hlive"}) || got.Remaining == nil || len(got.Remaining) != 0 {
		t.Fatalf("full stop answer = %+v, want shutting_down with all three stopped and an empty remaining list", got)
	}
	waitDone(t, f.d)
	if order := holders.callOrder(); !slices.Equal(order, []string{"stopall", "close"}) {
		t.Fatalf("calls = %v, want the holders stopped before the host closed", order)
	}
	if _, err := os.Stat(filepath.Join(f.dir, endpointFileName)); !os.IsNotExist(err) {
		t.Fatalf("endpoint file after the full stop: %v", err)
	}
}

// TestFullStopReportsRemainingHoldersAndKeepsTheDaemon pins the partial
// failure: a holder the stop could not end is answered 409 with its reason,
// shutting_down false and the others stopped; the daemon keeps running and
// listing it, and an ordinary /shutdown still stops only the daemon.
func TestFullStopReportsRemainingHoldersAndKeepsTheDaemon(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	holders.stopErr["hjob"] = wsholder.ErrStartTimeMismatch
	f := startPageFixture(t, withHolders(holders))
	local := viewer{peer: "127.0.0.1:50000", host: "127.0.0.1:" + strconv.Itoa(f.d.Endpoint().Port), localCookie: true}

	code, body := postFullStop(t, f.d, "Bearer "+f.d.Endpoint().Token)
	if code != http.StatusConflict {
		t.Fatalf("full stop with a holder left = %d %q, want 409", code, strings.TrimSpace(body))
	}
	got := decodeFullStop(t, body)
	if got.ShuttingDown || !slices.Equal(got.Stopped, []string{"hlost", "hlive"}) || len(got.Remaining) != 1 ||
		got.Remaining[0].ID != "hjob" || got.Remaining[0].PID != 4200 || !strings.Contains(got.Remaining[0].Error, "start time") {
		t.Fatalf("full stop answer = %+v, want hjob remaining with its reason", got)
	}
	assertRunning(t, f.d, "with a holder remaining")
	if list := decodeHolderList(t, serve(f.d, local, http.MethodGet, "/holders", "")); len(list.Holders) != 1 || list.Holders[0].ID != "hjob" {
		t.Errorf("holders after the incomplete stop = %+v, want hjob only", list.Holders)
	}
	if err := RequestShutdown(context.Background(), &http.Client{Timeout: 5 * time.Second}, f.d.Endpoint(), ShutdownMetadata{CallerVersion: "0.0.0", Intent: ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, f.d)
	if order := holders.callOrder(); !slices.Equal(order, []string{"stopall", "close"}) {
		t.Fatalf("calls = %v, want the ordinary shutdown to only close the host", order)
	}
}

// TestOrdinaryShutdownLeavesTheHolders pins that /shutdown keeps its
// meaning beside the full stop: the daemon stops and its holders outlive it.
func TestOrdinaryShutdownLeavesTheHolders(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	f := startPageFixture(t, withHolders(holders))
	if err := RequestShutdown(context.Background(), &http.Client{Timeout: 5 * time.Second}, f.d.Endpoint(), ShutdownMetadata{CallerVersion: "0.0.0", Intent: ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, f.d)
	if order := holders.callOrder(); !slices.Equal(order, []string{"close"}) {
		t.Fatalf("calls = %v, want only the host's close", order)
	}
	if got := holders.stops(); len(got) != 0 {
		t.Fatalf("an ordinary shutdown stopped %v", got)
	}
}

// TestFullStopWithoutAHolderHostStopsTheDaemon: a daemon that runs no
// holder host has none to stop, so the full stop is a complete one.
func TestFullStopWithoutAHolderHostStopsTheDaemon(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	code, body := postFullStop(t, d, "Bearer "+d.Endpoint().Token)
	if code != http.StatusAccepted {
		t.Fatalf("full stop = %d %q, want 202", code, strings.TrimSpace(body))
	}
	if got := decodeFullStop(t, body); !got.ShuttingDown || got.Stopped == nil || len(got.Stopped) != 0 || got.Remaining == nil || len(got.Remaining) != 0 {
		t.Fatalf("full stop answer = %+v, want shutting_down with empty lists", got)
	}
	waitDone(t, d)
}

// TestFullStopOfAStoppingDaemonStopsNothing: once the daemon is closing, a
// full stop is answered 503 and its holders are left as they are, so the
// caller does not report a full quit that did not happen.
func TestFullStopOfAStoppingDaemonStopsNothing(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	f := startPageFixture(t, withHolders(holders))
	f.d.Close()
	req := httptest.NewRequest(http.MethodPost, FullStopPath, nil)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Host = "127.0.0.1:" + strconv.Itoa(f.d.Endpoint().Port)
	req.Header.Set("Authorization", "Bearer "+f.d.Endpoint().Token)
	rec := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "shutting_down") {
		t.Fatalf("full stop of a closing daemon = %d %q, want 503 shutting_down", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	if order := holders.callOrder(); !slices.Equal(order, []string{"close"}) {
		t.Fatalf("calls = %v, want no StopAll", order)
	}
}

// idleProxySession is a hosted session with nothing in flight: it drains at
// once, so a daemon Close never waits on it.
type idleProxySession struct{}

func (idleProxySession) Serve(context.Context, io.ReadWriteCloser) {}
func (idleProxySession) Drain(context.Context) bool                { return true }

// openProxyConn registers one hosted session directly (launcher marks a
// raw-stream launcher session, otherwise a token session). The returned
// close ends it, as its serving goroutine would; it also runs at cleanup,
// before the daemon's own Close cleanup, and only once.
func openProxyConn(t *testing.T, d *Daemon, launcher bool) func() {
	t.Helper()
	local, remote := net.Pipe()
	pc := &proxyConn{stream: local, session: idleProxySession{}, launcher: launcher}
	if !d.addProxyConn(pc) {
		t.Fatal("the daemon refused a hosted session before the full stop")
	}
	var once sync.Once
	end := func() {
		once.Do(func() {
			_ = local.Close()
			_ = remote.Close()
			d.removeProxyConn(pc)
		})
	}
	t.Cleanup(end)
	return end
}

// fullStopProxySessions reads the wire field itself, so the test pins its
// JSON name and integer type rather than the Go struct alone.
func fullStopProxySessions(t *testing.T, body string) any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("full stop body: %v\n%s", err, body)
	}
	return raw["proxy_sessions"]
}

// TestFullStopAnswerCountsOpenLauncherSessions pins the 202 answer's
// external-client signal: proxy_sessions counts the launcher sessions open
// on the raw-stream route when the answer is written (before Close drains
// them), and never a daemon-hosted token session, which has no launcher to
// start a successor daemon.
func TestFullStopAnswerCountsOpenLauncherSessions(t *testing.T) {
	h := &echoHandler{}
	d := startProxyTestDaemon(t, h)
	conn, reader, status := proxyUpgrade(t, d, d.Endpoint().Token)
	if !strings.Contains(status, "101") {
		t.Fatalf("upgrade = %q, want 101", status)
	}
	// The accept line is written after the session is registered, so the
	// count includes it by the time sendHello returns.
	if accept := sendHello(t, conn, reader, testHello(nil)); !accept.OK {
		t.Fatalf("hello refused: %s", accept.Reason)
	}
	endToken := openProxyConn(t, d, false)
	code, body := postFullStop(t, d, "Bearer "+d.Endpoint().Token)
	// The token session ends as its harness would, so Close's drain does
	// not wait out its tail on it.
	endToken()
	if code != http.StatusAccepted {
		t.Fatalf("full stop = %d %q, want 202", code, strings.TrimSpace(body))
	}
	if got := fullStopProxySessions(t, body); got != float64(1) {
		t.Fatalf("proxy_sessions = %#v in %s, want 1 (the launcher session only)", got, body)
	}
	if got := decodeFullStop(t, body); !got.ShuttingDown || got.ProxySessions != 1 {
		t.Fatalf("full stop answer = %+v, want shutting_down with one launcher session", got)
	}
	waitDone(t, d)
}

// TestFullStopConflictAndQuietAnswersCarryProxySessions pins the field on
// the 409 answer (the daemon keeps serving) and its explicit zero on a 202
// with no hosted session.
func TestFullStopConflictAndQuietAnswersCarryProxySessions(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	holders.stopErr["hjob"] = wsholder.ErrStartTimeMismatch
	f := startPageFixture(t, withHolders(holders))
	openProxyConn(t, f.d, true)
	openProxyConn(t, f.d, true)
	openProxyConn(t, f.d, false)
	code, body := postFullStop(t, f.d, "Bearer "+f.d.Endpoint().Token)
	if code != http.StatusConflict {
		t.Fatalf("full stop with a holder left = %d %q, want 409", code, strings.TrimSpace(body))
	}
	if got := fullStopProxySessions(t, body); got != float64(2) {
		t.Fatalf("409 proxy_sessions = %#v in %s, want 2", got, body)
	}
	assertRunning(t, f.d, "with a holder remaining")

	quiet := startTestDaemon(t, t.TempDir(), "1.0.0")
	code, body = postFullStop(t, quiet, "Bearer "+quiet.Endpoint().Token)
	if code != http.StatusAccepted {
		t.Fatalf("full stop = %d %q, want 202", code, strings.TrimSpace(body))
	}
	if got := fullStopProxySessions(t, body); got != float64(0) {
		t.Fatalf("202 proxy_sessions = %#v in %s, want an explicit 0", got, body)
	}
	waitDone(t, quiet)
}

// TestUnexemptMachinePostIsLoginRequired pins the refusal an older daemon
// gives the full stop: its access exemption names only /shutdown, so a
// bearer-only POST to a path outside the exemption meets the localhost
// guard's 401 login_required before any route. The desktop shell reads
// that answer (and a 404) as a daemon without the full stop, distinct from
// the route's own 401 unauthorized.
func TestUnexemptMachinePostIsLoginRequired(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	req, _ := http.NewRequest(http.MethodPost, endpointURL(d.Endpoint(), "/shutdown/other"), nil)
	req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized || body["error"] != "login_required" {
		t.Fatalf("bearer-only POST outside the exemption = %d %v, want 401 login_required", resp.StatusCode, body)
	}
	assertRunning(t, d, "on a refused request")
}

// fullStopLogStub is a HolderHost whose StopAllFenced answers a fixed
// result, so a test can drive the route with remaining entries (secret-
// bearing lock domains, session blobs, oversized lists) the fakeHolders
// fixture cannot express.
type fullStopLogStub struct {
	mu     sync.Mutex
	result wsholder.StopAllResult
	calls  []string
}

func (*fullStopLogStub) Run() {}

func (s *fullStopLogStub) Close() {
	s.mu.Lock()
	s.calls = append(s.calls, "close")
	s.mu.Unlock()
}

func (*fullStopLogStub) List() wsholder.Listing {
	return wsholder.Listing{Holders: []wsholder.Info{}, Failures: []wsholder.StartFailure{}}
}

func (*fullStopLogStub) Stop(string) error { return wsholder.ErrUnknownHolder }

func (s *fullStopLogStub) StopAllFenced() (wsholder.StopAllResult, func()) {
	s.mu.Lock()
	s.calls = append(s.calls, "stopall")
	s.mu.Unlock()
	return s.result, func() {}
}

// fullStopLogRecords extracts the projected per-item records and the
// aggregate summary from a captured daemon log, and fails when the
// summary is not after every item record.
func fullStopLogRecords(t *testing.T, raw string) ([]map[string]any, string) {
	t.Helper()
	var records []map[string]any
	summary := ""
	lastItem, summaryAt := -1, -1
	for i, line := range strings.Split(raw, "\n") {
		if payload, ok := strings.CutPrefix(line, "dashboard: full stop remaining "); ok {
			var rec map[string]any
			if err := json.Unmarshal([]byte(payload), &rec); err != nil {
				t.Fatalf("remaining record %q: %v", payload, err)
			}
			records = append(records, rec)
			lastItem = i
			continue
		}
		if strings.Contains(line, "full stop incomplete:") {
			summary, summaryAt = line, i
		}
	}
	if summary == "" {
		t.Fatalf("no full-stop summary in log:\n%s", raw)
	}
	if summaryAt < lastItem {
		t.Fatalf("the summary line precedes item records in log:\n%s", raw)
	}
	return records, summary
}

// TestFullStopLogsProjectedRemainingAndKeepsThe409Wire pins the log
// projection on the real route: the 409 answer carries the wire values
// unchanged (secret-bearing fields included, as the wire always has),
// while the daemon log carries only allowlisted, format-checked values
// -- safe ids, pids, causes, a UUID lock domain and known error
// templates -- and never a session blob, a cancel credential, an
// endpoint, or a secret that rode in on any allowed string field.
func TestFullStopLogsProjectedRemainingAndKeepsThe409Wire(t *testing.T) {
	const uuidDomain = "3f8a1c2e-1234-4a5b-8c9d-0123456789ab"
	secretID := "https://user:SECRET_ID_PASS@holder.internal:9999/h?token=SECRET_ID_TOKEN"
	secretCause := "Bearer SECRET_CAUSE_TOKEN"
	secretDomain := "https://user:SECRET_DOMAIN_PASS@lock.internal/domain?token=SECRET_DOMAIN_TOKEN"
	secretError := "dial https://user:SECRET_ERROR_PASS@holder.internal:9999/?token=SECRET_ERROR_TOKEN Bearer SECRET_ERROR_BEARER\ninjected SECRET_ERROR_LINE"
	secretCoreError := "detached: attachment epoch was replaced SECRET_CORE_TOKEN https://user:SECRET_CORE_PASS@core.internal/x"
	stub := &fullStopLogStub{result: wsholder.StopAllResult{
		Stopped: []string{"hlost"},
		Remaining: []wsholder.StopFailure{
			{
				Info: wsholder.Info{
					ID: "hjob", PID: 4200, Attached: false, Cause: wsholder.CauseProtocol,
					Session: json.RawMessage(`{"cancel_token":"SECRET_SESSION_TOKEN_1","cancel_address":"https://user:SECRET_SESSION_PASS@db.internal:9999/cancel"}`),
				},
				LockDomain: uuidDomain,
				Error:      wsholder.ErrStartTimeMismatch.Error(),
			},
			{
				Info: wsholder.Info{
					ID: secretID, PID: 4300, Attached: true, Cause: wsholder.Cause(secretCause),
					Session: json.RawMessage(`{"session":"SECRET_SESSION_BLOB","cancel_token":"SECRET_SESSION_TOKEN_2","cancel_address":"SECRET_SESSION_ADDRESS_2"}`),
				},
				LockDomain: secretDomain,
				Error:      secretError,
			},
			{
				Info:  wsholder.Info{ID: "gc-0123456789abcdef0123456789abcdef-1", PID: 4400, Attached: true},
				Error: secretCoreError,
			},
			{
				Info: wsholder.Info{
					ID: "durable.idle9", Attached: false, Cause: wsholder.CauseNoAnswer,
					Session: json.RawMessage(`{"cancel_token":"SECRET_SESSION_TOKEN_4"}`),
				},
				Error: "the durable session record is unavailable",
			},
		},
	}}
	logw := &syncBuffer{}
	f := startPageFixture(t, withHolders(stub), func(o *DaemonOptions) { o.Log = logw })

	code, body := postFullStop(t, f.d, "Bearer "+f.d.Endpoint().Token)
	if code != http.StatusConflict {
		t.Fatalf("full stop with holders left = %d %q, want 409", code, strings.TrimSpace(body))
	}
	// The wire is unchanged: every raw value, secrets included, rides
	// the 409 answer exactly as before this logging existed.
	got := decodeFullStop(t, body)
	if len(got.Remaining) != 4 || got.Remaining[1].ID != secretID || string(got.Remaining[1].Cause) != secretCause ||
		got.Remaining[1].LockDomain != secretDomain || got.Remaining[1].Error != secretError ||
		got.Remaining[0].LockDomain != uuidDomain || got.Remaining[2].Error != secretCoreError {
		t.Fatalf("409 wire changed:\n%s", body)
	}
	for _, secret := range []string{
		"SECRET_ID_PASS", "SECRET_ID_TOKEN", "SECRET_CAUSE_TOKEN", "SECRET_DOMAIN_PASS",
		"SECRET_DOMAIN_TOKEN", "SECRET_ERROR_PASS", "SECRET_ERROR_TOKEN", "SECRET_ERROR_BEARER",
		"SECRET_ERROR_LINE", "SECRET_SESSION_TOKEN_1", "SECRET_SESSION_PASS", "SECRET_SESSION_BLOB",
		"SECRET_SESSION_TOKEN_2", "SECRET_SESSION_ADDRESS_2", "SECRET_SESSION_TOKEN_4",
		"SECRET_CORE_TOKEN", "SECRET_CORE_PASS", "cancel_token",
	} {
		if !strings.Contains(body, secret) && secret != "cancel_token" {
			t.Fatalf("test setup: the 409 wire should carry %q unchanged", secret)
		}
	}

	rawLog := logw.String()
	for _, leaked := range []string{
		"SECRET_ID_PASS", "SECRET_ID_TOKEN", "SECRET_CAUSE_TOKEN", "SECRET_DOMAIN_PASS",
		"SECRET_DOMAIN_TOKEN", "SECRET_ERROR_PASS", "SECRET_ERROR_TOKEN", "SECRET_ERROR_BEARER",
		"SECRET_ERROR_LINE", "SECRET_SESSION_TOKEN_1", "SECRET_SESSION_PASS", "SECRET_SESSION_BLOB",
		"SECRET_SESSION_TOKEN_2", "SECRET_SESSION_ADDRESS_2", "SECRET_SESSION_TOKEN_4",
		"SECRET_CORE_TOKEN", "SECRET_CORE_PASS", "holder.internal", "lock.internal",
		"db.internal", "core.internal", "cancel_token", "cancel_address", "\r",
	} {
		if strings.Contains(rawLog, leaked) {
			t.Errorf("daemon log leaked %q:\n%s", leaked, rawLog)
		}
	}
	records, summary := fullStopLogRecords(t, rawLog)
	if len(records) != 4 {
		t.Fatalf("logged %d remaining records, want 4:\n%s", len(records), rawLog)
	}
	if !strings.Contains(summary, "1 session(s) stopped, 4 remain (total=4 logged=4 omitted=0)") {
		t.Fatalf("summary = %q, want stopped/total/logged/omitted counts last", summary)
	}
	safe := records[0]
	if safe["id"] != "hjob" || safe["pid"] != float64(4200) || safe["attached"] != false ||
		safe["cause"] != "protocol" || safe["lock_domain"] != uuidDomain ||
		safe["error"] != wsholder.ErrStartTimeMismatch.Error() {
		t.Errorf("safe record = %v, want the full allowlisted projection", safe)
	}
	secret := records[1]
	for _, field := range []string{"id", "cause", "lock_domain", "session"} {
		if _, present := secret[field]; present {
			t.Errorf("secret-bearing record carried %q: %v", field, secret)
		}
	}
	if secret["pid"] != float64(4300) || secret["attached"] != true || secret["error"] != fullStopErrorRedacted {
		t.Errorf("secret-bearing record = %v, want pid/attached plus the redacted classification", secret)
	}
	core := records[2]
	if core["id"] != "gc-0123456789abcdef0123456789abcdef-1" || core["pid"] != float64(4400) ||
		core["attached"] != true || core["error"] != "detached" {
		t.Errorf("core record = %v, want the safe id and code classification only", core)
	}
	if _, present := core["cause"]; present {
		t.Errorf("core record carried an empty cause: %v", core)
	}
	durable := records[3]
	if durable["id"] != "durable.idle9" || durable["attached"] != false ||
		durable["cause"] != "no_answer" || durable["error"] != "the durable session record is unavailable" {
		t.Errorf("durable record = %v, want the durable id projection", durable)
	}
	if _, present := durable["pid"]; present {
		t.Errorf("durable record carried a zero pid: %v", durable)
	}
}

// TestFullStopLogCapsItemRecordsAt1000: a remaining list past the
// emission ceiling logs the first 1000 records and reports the rest as
// omitted in the final summary; the wire still carries every item.
func TestFullStopLogCapsItemRecordsAt1000(t *testing.T) {
	remaining := make([]wsholder.StopFailure, 0, 1001)
	for i := 0; i < 1001; i++ {
		remaining = append(remaining, wsholder.StopFailure{
			Info:  wsholder.Info{ID: fmt.Sprintf("h%04d", i), PID: 5000 + i, Cause: wsholder.CauseProtocol},
			Error: wsholder.ErrStartTimeMismatch.Error(),
		})
	}
	stub := &fullStopLogStub{result: wsholder.StopAllResult{Stopped: []string{}, Remaining: remaining}}
	logw := &syncBuffer{}
	f := startPageFixture(t, withHolders(stub), func(o *DaemonOptions) { o.Log = logw })

	code, body := postFullStop(t, f.d, "Bearer "+f.d.Endpoint().Token)
	if code != http.StatusConflict {
		t.Fatalf("full stop = %d, want 409", code)
	}
	if got := decodeFullStop(t, body); len(got.Remaining) != 1001 || got.Remaining[1000].ID != "h1000" {
		t.Fatalf("409 wire remaining = %d items, want all 1001 including h1000", len(got.Remaining))
	}
	rawLog := logw.String()
	records, summary := fullStopLogRecords(t, rawLog)
	if len(records) != 1000 {
		t.Fatalf("logged %d records, want the 1000 cap", len(records))
	}
	if records[0]["id"] != "h0000" || records[999]["id"] != "h0999" {
		t.Fatalf("logged ids = %v .. %v, want h0000..h0999", records[0]["id"], records[999]["id"])
	}
	if strings.Contains(rawLog, `"id":"h1000"`) {
		t.Fatal("the daemon log carried the item past the cap")
	}
	if !strings.Contains(summary, "(total=1001 logged=1000 omitted=1)") {
		t.Fatalf("summary = %q, want total/logged/omitted past the cap", summary)
	}
}

// TestFullStopRemainingProjection pins the value-level format checks:
// known holder, exec, durable and UUID domain shapes survive; values
// shaped like endpoints or credentials do not; pids are positive-only.
func TestFullStopRemainingProjection(t *testing.T) {
	const uuidDomain = "3f8a1c2e-1234-4a5b-8c9d-0123456789ab"
	longGC := "gc-" + strings.Repeat("a", 65)
	for _, tc := range []struct {
		name    string
		failure wsholder.StopFailure
		want    fullStopRemainingDiagnostic
	}{
		{
			name:    "safe holder",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob", PID: 4200, Cause: wsholder.CauseToken}, LockDomain: uuidDomain, Error: "the holder still runs after the stop"},
			want:    fullStopRemainingDiagnostic{ID: "hjob", PID: 4200, Cause: "token", LockDomain: uuidDomain, Error: "the holder still runs after the stop"},
		},
		{
			name:    "exec three-word id",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "exec_alpha-beta-gamma", PID: 7}},
			want:    fullStopRemainingDiagnostic{ID: "exec_alpha-beta-gamma", PID: 7},
		},
		{
			name:    "exec legacy id",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "exec-1760000000000-0123456789abcdef", PID: 7}},
			want:    fullStopRemainingDiagnostic{ID: "exec-1760000000000-0123456789abcdef", PID: 7},
		},
		{
			name:    "long mapped go-child id",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: longGC, PID: 7}},
			want:    fullStopRemainingDiagnostic{ID: longGC, PID: 7},
		},
		{
			name:    "durable id",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "durable.idle9", PID: -3, Cause: wsholder.Cause("Bearer SECRET_CAUSE")}, LockDomain: "domain"},
			want:    fullStopRemainingDiagnostic{ID: "durable.idle9"},
		},
		{
			name:    "secret-shaped id and domain",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "https://u:SECRET_PW@h.internal/x", PID: 9}, LockDomain: "Bearer SECRET_DOMAIN"},
			want:    fullStopRemainingDiagnostic{PID: 9},
		},
	} {
		if got := projectFullStopRemaining(tc.failure); got != tc.want {
			t.Errorf("%s: projection = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestFullStopErrorProjection pins which stop-failure texts survive: the
// repo's own sentences and templates (with wrapped tails dropped) and
// machine-code classifications, never arbitrary free text.
func TestFullStopErrorProjection(t *testing.T) {
	longDidNotEnd := "holder process " + strings.Repeat("9", 600) + " did not end"
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{wsholder.ErrStartTimeMismatch.Error(), wsholder.ErrStartTimeMismatch.Error()},
		{wsholder.ErrUnknownHolderIncomplete.Error(), wsholder.ErrUnknownHolderIncomplete.Error()},
		{wsholder.ErrStopping.Error(), wsholder.ErrStopping.Error()},
		{wsholder.ErrExitAckPending.Error(), wsholder.ErrExitAckPending.Error()},
		{wsholder.ErrExitAckPending.Error() + " SECRET_TAIL", fullStopErrorRedacted},
		{context.DeadlineExceeded.Error(), context.DeadlineExceeded.Error()},
		{"holder: not attached\nSECRET_JOINED_TAIL", "holder: not attached"},
		{"the start time of process 4200 could not be read, so it was not killed: open /Users/x/SECRET_PATH/exit.json: permission denied",
			"the start time of process 4200 could not be read, so it was not killed"},
		{"the locked job's containment domain is not proven empty: dial https://user:SECRET_PW@remote.internal",
			"the locked job's containment domain is not proven empty"},
		{"the locked job's containment domain is not proven empty", "the locked job's containment domain is not proven empty"},
		{"holder process 4200 did not end", "holder process 4200 did not end"},
		{"invalid holder pid -3; not killed", "invalid holder pid -3; not killed"},
		{"Go child remains live: gc-abc SECRET_TAIL", "Go child remains live"},
		{"the durable session could not be marked closed: acknowledge input: SECRET_TAIL",
			"the durable session could not be marked closed"},
		{"detached: attachment epoch was replaced SECRET_TAIL", "detached"},
		{"not_found: SECRET_TAIL", "not_found"},
		{"holder: bad_request: spawn cwd SECRET_PATH", "holder: bad_request"},
		{"holder: made_up_code: SECRET_TAIL", fullStopErrorRedacted},
		{"madeupcode: SECRET_TAIL", fullStopErrorRedacted},
		{"dial tcp https://user:SECRET_PW@holder.internal:9999", fullStopErrorRedacted},
		{"holder process SECRET_PID did not end", fullStopErrorRedacted},
		{"ok so far\nSECRET_LINE_INJECTION", fullStopErrorRedacted},
		{"Bearer SECRET_TOKEN", fullStopErrorRedacted},
		{longDidNotEnd, string([]rune(longDidNotEnd)[:fullStopDiagnosticMaxString])},
	} {
		if got := safeFullStopError(tc.in); got != tc.want {
			t.Errorf("safeFullStopError(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// ignoreUnverifiedFullStopStub is a HolderHost offering the opt-in
// unverified-remote full stop, answering a fixed result per method so a
// route test can pin exactly which method the query selected.
type ignoreUnverifiedFullStopStub struct {
	mu            sync.Mutex
	calls         []string
	defaultResult wsholder.StopAllResult
	ignoreResult  wsholder.StopAllResult
}

func (*ignoreUnverifiedFullStopStub) Run() {}

func (s *ignoreUnverifiedFullStopStub) Close() {
	s.mu.Lock()
	s.calls = append(s.calls, "close")
	s.mu.Unlock()
}

func (*ignoreUnverifiedFullStopStub) List() wsholder.Listing {
	return wsholder.Listing{Holders: []wsholder.Info{}, Failures: []wsholder.StartFailure{}}
}

func (*ignoreUnverifiedFullStopStub) Stop(string) error { return wsholder.ErrUnknownHolder }

func (s *ignoreUnverifiedFullStopStub) StopAllFenced() (wsholder.StopAllResult, func()) {
	s.mu.Lock()
	s.calls = append(s.calls, "stopall")
	s.mu.Unlock()
	return s.defaultResult, func() {}
}

func (s *ignoreUnverifiedFullStopStub) StopAllFencedIgnoreUnverifiedRemote() (wsholder.StopAllResult, func()) {
	s.mu.Lock()
	s.calls = append(s.calls, "ignore-unverified")
	s.mu.Unlock()
	return s.ignoreResult, func() {}
}

func (s *ignoreUnverifiedFullStopStub) callOrder() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

// TestFullStopIgnoreUnverifiedRemoteExactQueryOnly pins the override gate:
// only the exact single ?ignore_unverified_remote=1 selects the opt-in
// holder method; absent, duplicated, empty or differently valued
// parameters all keep the fail-closed default stop.
func TestFullStopIgnoreUnverifiedRemoteExactQueryOnly(t *testing.T) {
	const uuidDomain = "3f8a1c2e-1234-4a5b-8c9d-0123456789ab"
	marked := wsholder.StopFailure{
		Info:                     wsholder.Info{ID: "ended-remote"},
		LockDomain:               uuidDomain,
		LockProfile:              "builder",
		RemoteUnverifiedTerminal: true,
		Error:                    "the locked job's containment domain is not proven empty",
	}
	for _, tc := range []struct {
		name       string
		suffix     string
		wantIgnore bool
	}{
		{"absent", "", false},
		{"exact", "?ignore_unverified_remote=1", true},
		{"exact-with-other-param", "?other=1&ignore_unverified_remote=1", true},
		{"duplicated-exact", "?ignore_unverified_remote=1&ignore_unverified_remote=1", false},
		{"duplicated-mixed", "?ignore_unverified_remote=1&ignore_unverified_remote=0", false},
		{"true-value", "?ignore_unverified_remote=true", false},
		{"zero-value", "?ignore_unverified_remote=0", false},
		{"empty-value", "?ignore_unverified_remote=", false},
		{"bare-key", "?ignore_unverified_remote", false},
		{"leading-zero", "?ignore_unverified_remote=01", false},
		{"padded-value", "?ignore_unverified_remote=%201", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &ignoreUnverifiedFullStopStub{
				defaultResult: fullStopResultWithFailure(marked),
				ignoreResult:  wsholder.StopAllResult{Stopped: []string{}, Remaining: []wsholder.StopFailure{}},
			}
			f := startPageFixture(t, withHolders(stub))
			code, body := postFullStopSuffix(t, f.d, "Bearer "+f.d.Endpoint().Token, tc.suffix)
			wantCall := "stopall"
			wantCode := http.StatusConflict
			if tc.wantIgnore {
				wantCall = "ignore-unverified"
				wantCode = http.StatusAccepted
			}
			if code != wantCode {
				t.Fatalf("full stop (%s) = %d %q, want %d", tc.suffix, code, strings.TrimSpace(body), wantCode)
			}
			if tc.wantIgnore {
				waitDone(t, f.d)
				if order := stub.callOrder(); !slices.Equal(order, []string{wantCall, "close"}) {
					t.Fatalf("calls = %v, want [%s close]", order, wantCall)
				}
				return
			}
			assertRunning(t, f.d, "on a default full stop")
			if order := stub.callOrder(); !slices.Equal(order, []string{wantCall}) {
				t.Fatalf("calls = %v, want [%s]", order, wantCall)
			}
			got := decodeFullStop(t, body)
			if len(got.Remaining) != 1 || !got.Remaining[0].RemoteUnverifiedTerminal || got.Remaining[0].LockProfile != "builder" {
				t.Fatalf("default full stop answer = %+v, want the marked entry kept", got)
			}
		})
	}
}

func fullStopResultWithFailure(failure wsholder.StopFailure) wsholder.StopAllResult {
	return wsholder.StopAllResult{Stopped: []string{}, Remaining: []wsholder.StopFailure{failure}}
}

// TestFullStopIgnoreUnverifiedRemoteWithoutOptInHostStaysDefault pins that
// a holder host without the opt-in method keeps the plain StopAllFenced
// even for an exact override request (the override is never faked).
func TestFullStopIgnoreUnverifiedRemoteWithoutOptInHostStaysDefault(t *testing.T) {
	holders := newFakeHolders()
	holders.listing = holderFixtureListing()
	f := startPageFixture(t, withHolders(holders))

	code, body := postFullStopSuffix(t, f.d, "Bearer "+f.d.Endpoint().Token, "?ignore_unverified_remote=1")
	if code != http.StatusAccepted {
		t.Fatalf("full stop = %d %q, want 202 via the default stop", code, strings.TrimSpace(body))
	}
	waitDone(t, f.d)
	if order := holders.callOrder(); !slices.Equal(order, []string{"stopall", "close"}) {
		t.Fatalf("calls = %v, want the default stopall then close", order)
	}
}

// TestFullStopRemainingProjectionRemoteCleanup pins the remote-cleanup
// log projection: a validated profile and an allowlisted cleanup value
// (or the explicit unrecorded marker for remote-shaped entries) are kept,
// secret-shaped values are never copied, and the unverified marker is
// projected only for a consistent safe-profile/unrecorded entry.
func TestFullStopRemainingProjectionRemoteCleanup(t *testing.T) {
	const uuidDomain = "3f8a1c2e-1234-4a5b-8c9d-0123456789ab"
	for _, tc := range []struct {
		name    string
		failure wsholder.StopFailure
		want    fullStopRemainingDiagnostic
	}{
		{
			name:    "marked remote unverified",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob"}, LockDomain: uuidDomain, LockProfile: "builder-1", RemoteUnverifiedTerminal: true, Error: "the locked job's containment domain is not proven empty"},
			want:    fullStopRemainingDiagnostic{ID: "hjob", LockDomain: uuidDomain, LockProfile: "builder-1", RemoteCleanupState: "unrecorded", RemoteUnverifiedTerminal: true, Error: "the locked job's containment domain is not proven empty"},
		},
		{
			name:    "unsafe profile never copied",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob"}, LockDomain: uuidDomain, LockProfile: "bad SECRET_PROFILE", RemoteUnverifiedTerminal: true},
			want:    fullStopRemainingDiagnostic{ID: "hjob", LockDomain: uuidDomain, RemoteCleanupState: "unrecorded"},
		},
		{
			name:    "acked cleanup allowlisted",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob"}, LockDomain: uuidDomain, LockProfile: "builder", RemoteCleanupState: "acked", RemoteUnverifiedTerminal: true},
			want:    fullStopRemainingDiagnostic{ID: "hjob", LockDomain: uuidDomain, LockProfile: "builder", RemoteCleanupState: "acked"},
		},
		{
			name:    "never_started cleanup allowlisted",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob"}, LockDomain: uuidDomain, LockProfile: "builder", RemoteCleanupState: "never_started"},
			want:    fullStopRemainingDiagnostic{ID: "hjob", LockDomain: uuidDomain, LockProfile: "builder", RemoteCleanupState: "never_started"},
		},
		{
			name:    "garbage cleanup reads unrecorded",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob"}, LockDomain: uuidDomain, LockProfile: "builder", RemoteCleanupState: "SECRET_STATE"},
			want:    fullStopRemainingDiagnostic{ID: "hjob", LockDomain: uuidDomain, LockProfile: "builder", RemoteCleanupState: "unrecorded"},
		},
		{
			name:    "local domain omits remote fields",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob"}, LockDomain: uuidDomain},
			want:    fullStopRemainingDiagnostic{ID: "hjob", LockDomain: uuidDomain},
		},
		{
			name:    "non-remote failure omits remote fields",
			failure: wsholder.StopFailure{Info: wsholder.Info{ID: "hjob", PID: 7}},
			want:    fullStopRemainingDiagnostic{ID: "hjob", PID: 7},
		},
	} {
		if got := projectFullStopRemaining(tc.failure); got != tc.want {
			t.Errorf("%s: projection = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestFullStopLogsRemoteProfileAndUnrecordedCleanup pins the daemon-log
// records end to end: bounded allowlisted lock_profile /
// remote_cleanup_state fields appear (empty cleanup as unrecorded), and no
// Session or secret-shaped profile/cleanup value reaches the log.
func TestFullStopLogsRemoteProfileAndUnrecordedCleanup(t *testing.T) {
	const uuidDomain = "3f8a1c2e-1234-4a5b-8c9d-0123456789ab"
	logw := &syncBuffer{}
	logFullStopRemaining(logw, 1, []wsholder.StopFailure{
		{
			Info:                     wsholder.Info{ID: "ended-remote", Session: json.RawMessage(`{"cancel_token":"SECRET_SESSION_TOKEN"}`)},
			LockDomain:               uuidDomain,
			LockProfile:              "builder-1",
			RemoteUnverifiedTerminal: true,
			Error:                    "the locked job's containment domain is not proven empty: dial https://user:SECRET_PW@remote.internal",
		},
		{
			Info:                     wsholder.Info{ID: "ended-secret", Session: json.RawMessage(`{"cancel_token":"SECRET_SESSION_TOKEN_2"}`)},
			LockDomain:               uuidDomain,
			LockProfile:              "bad SECRET_PROFILE",
			RemoteCleanupState:       "SECRET_STATE",
			RemoteUnverifiedTerminal: true,
			Error:                    "the locked job's containment domain is not proven empty",
		},
	})
	rawLog := logw.String()
	for _, leaked := range []string{"SECRET_SESSION_TOKEN", "SECRET_PROFILE", "SECRET_STATE", "SECRET_PW", "cancel_token"} {
		if strings.Contains(rawLog, leaked) {
			t.Errorf("daemon log leaked %q:\n%s", leaked, rawLog)
		}
	}
	records, summary := fullStopLogRecords(t, rawLog)
	if len(records) != 2 || !strings.Contains(summary, "1 session(s) stopped, 2 remain") {
		t.Fatalf("records=%v summary=%q\n%s", records, summary, rawLog)
	}
	if records[0]["lock_profile"] != "builder-1" || records[0]["remote_cleanup_state"] != "unrecorded" || records[0]["remote_unverified_terminal"] != true {
		t.Errorf("marked record = %v, want profile, unrecorded cleanup and marker", records[0])
	}
	if _, present := records[1]["lock_profile"]; present {
		t.Errorf("secret-profile record carried lock_profile: %v", records[1])
	}
	if records[1]["remote_cleanup_state"] != "unrecorded" {
		t.Errorf("secret record = %v, want explicit unrecorded cleanup", records[1])
	}
	if _, present := records[1]["remote_unverified_terminal"]; present {
		t.Errorf("secret-profile record carried the marker: %v", records[1])
	}
}
