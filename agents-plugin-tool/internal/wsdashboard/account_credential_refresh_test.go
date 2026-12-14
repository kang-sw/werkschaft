package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type recordedSignIn struct {
	Harness string
	SlotID  string
}

type stubSignInAgentHost struct {
	stubAgentHost
	mu      sync.Mutex
	signIns []recordedSignIn
	meta    map[string]AgentSessionMeta
}

func (h *stubSignInAgentHost) AccountSignedIn(harness, slotID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.signIns = append(h.signIns, recordedSignIn{Harness: harness, SlotID: slotID})
}

func (h *stubSignInAgentHost) signInSnapshot() []recordedSignIn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]recordedSignIn(nil), h.signIns...)
}

func (h *stubSignInAgentHost) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.meta[replyID]
	if !ok {
		return AgentSessionMeta{}, false
	}
	if m.HarnessInstructions != nil {
		cp := *m.HarnessInstructions
		cp.Stale = append([]string(nil), cp.Stale...)
		m.HarnessInstructions = &cp
	}
	return m, true
}

func (h *stubSignInAgentHost) setCredMeta(replyID string, stale, queued bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.meta == nil {
		h.meta = map[string]AgentSessionMeta{}
	}
	m := h.meta[replyID]
	m.Hosted = true
	m.HasProcess = true
	m.CredentialStale = stale
	m.AuthRefreshQueued = queued
	h.meta[replyID] = m
}

var _ AgentSignInHost = (*stubSignInAgentHost)(nil)
var _ AgentSessionMetaHost = (*stubSignInAgentHost)(nil)

func TestAuthRefreshDefaultSlotSignInHook(t *testing.T) {
	t.Run("succeeded_notifies_default_slot", func(t *testing.T) {
		for _, harness := range []string{"claude", "codex"} {
			t.Run(harness, func(t *testing.T) {
				d := newDefaultHarnessAuthDaemon(t)
				host := &stubSignInAgentHost{}
				d.agents = host
				script := writeFakeSlotLoginScript(t, "exit 0")
				d.harnessAuthCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
					return "/bin/sh", []string{script}, nil
				}
				startDefaultHarnessAuth(t, d, harness, "browser", true)
				waitDefaultHarnessAuth(t, d, "default login succeeded", func(s harnessAuthSignInStatus) bool {
					return s.State == "succeeded"
				})
				got := host.signInSnapshot()
				if len(got) != 1 || got[0] != (recordedSignIn{Harness: harness, SlotID: wscred.DefaultAccountSlotID}) {
					t.Fatalf("AccountSignedIn calls = %+v, want [{%s default}]", got, harness)
				}
			})
		}
	})

	t.Run("failed_and_cancelled_do_not_notify_host", func(t *testing.T) {
		for _, outcome := range []string{"failed", "cancelled"} {
			t.Run(outcome, func(t *testing.T) {
				d := newDefaultHarnessAuthDaemon(t)
				host := &stubSignInAgentHost{}
				d.agents = host
				body := "exit 1"
				if outcome == "cancelled" {
					body = "echo https://auth.example/authorize\nIFS= read -r unused; exit 1"
				}
				script := writeFakeSlotLoginScript(t, body)
				d.harnessAuthCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
					return "/bin/sh", []string{script}, nil
				}
				started := startDefaultHarnessAuth(t, d, "codex", "browser", true)
				if outcome == "cancelled" {
					waitDefaultHarnessAuth(t, d, "default cancel gate", func(s harnessAuthSignInStatus) bool {
						return s.AuthorizeURL != ""
					})
					w := requestAccount(t, d, http.MethodPost, "harness-auth/cancel", fmt.Sprintf(`{"attempt":%q}`, started.Attempt))
					if w.Code != http.StatusAccepted {
						t.Fatalf("cancel = %d %s", w.Code, w.Body.String())
					}
				}
				st := waitDefaultHarnessAuth(t, d, "default login terminal", func(s harnessAuthSignInStatus) bool {
					return s.State == "failed" || s.State == "cancelled"
				})
				if st.State != outcome {
					t.Fatalf("state = %q, want %q (%+v)", st.State, outcome, st)
				}
				if got := host.signInSnapshot(); len(got) != 0 {
					t.Fatalf("%s unexpectedly called AccountSignedIn: %+v", outcome, got)
				}
			})
		}
	})
}

func newAuthRefreshPiPTYFixture(t *testing.T, host *stubSignInAgentHost) *termFixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), wsholder.DirName)
	h := newTermGoHub(t, dir, 0, &termPTYTransport{})
	runtime := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	seedInstalledPiRuntime(t, runtime)
	registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	shell := terminalNativeShell(t)
	f := startPageFixture(t, withHolders(h), func(o *DaemonOptions) {
		o.Agents = host
		o.PiRuntime = runtime
		o.AccountSlots = registry
		o.terminalShell = func() terminalShell { return shell }
		o.piLoginCommand = func(string) (string, []string, error) { return shell.Argv[0], shell.Argv[1:], nil }
	})
	return &termFixture{pageFixture: f, manager: h}
}

func TestAuthRefreshPiPTYSignInHook(t *testing.T) {
	host := &stubSignInAgentHost{}
	f := newAuthRefreshPiPTYFixture(t, host)

	// 1. Succeeded new-slot completion via pi/login/complete notifies host.
	started := nativePiStart(t, f, "pty-work")
	ws1 := dialPiLoginWS(t, f.base, f.d, started.WSPath)
	ws1.waitText(t, "READY[")
	terminalNativeSend(t, ws1, "LOGIN")
	ws1.waitText(t, "AUTH_WRITTEN")
	code, body := piLoginHTTPDo(t, f.pageFixture, http.MethodPost, accountPrefix+"pi/login/complete", fmt.Sprintf(`{"attempt":%q}`, started.Attempt))
	if code != http.StatusOK {
		t.Fatalf("complete = %d %s", code, body)
	}
	got := host.signInSnapshot()
	if len(got) != 1 || got[0] != (recordedSignIn{Harness: piRPCHarnessName, SlotID: started.SlotID}) {
		t.Fatalf("after PTY complete: AccountSignedIn calls = %+v, want [{%s %s}]", got, piRPCHarnessName, started.SlotID)
	}

	// 2. Succeeded existing-slot re-auth completion via child exit notifies host.
	reauthBody, _ := json.Marshal(map[string]any{"slot_id": started.SlotID, "existing": true, "rows": 24, "cols": 80})
	code, body = piLoginHTTPDo(t, f.pageFixture, http.MethodPost, accountPrefix+"pi/login/start", string(reauthBody))
	if code != http.StatusOK {
		t.Fatalf("start existing reauth = %d %s", code, body)
	}
	var reauthSt piLoginStatus
	if err := json.Unmarshal([]byte(body), &reauthSt); err != nil {
		t.Fatal(err)
	}
	ws2 := dialPiLoginWS(t, f.base, f.d, reauthSt.WSPath)
	ws2.waitText(t, "READY[")
	terminalNativeSend(t, ws2, "LOGIN")
	ws2.waitText(t, "AUTH_WRITTEN")
	terminalNativeSend(t, ws2, "exit")
	wstestutil.Wait(t, "existing PTY reauth succeeded on child exit", func() (bool, string) {
		st := f.d.piLogin.status()
		return st.Attempt == reauthSt.Attempt && st.State == "succeeded", fmt.Sprintf("%+v", st)
	})
	got = host.signInSnapshot()
	if len(got) != 2 || got[1] != (recordedSignIn{Harness: piRPCHarnessName, SlotID: started.SlotID}) {
		t.Fatalf("after PTY existing-slot exit: AccountSignedIn calls = %+v", got)
	}

	// 3. Failed child exit without auth.json does NOT notify host.
	failSt := nativePiStart(t, f, "pty-fail")
	ws3 := dialPiLoginWS(t, f.base, f.d, failSt.WSPath)
	ws3.waitText(t, "READY[")
	terminalNativeSend(t, ws3, "exit")
	wstestutil.Wait(t, "unready PTY login failed", func() (bool, string) {
		st := f.d.piLogin.status()
		return st.Attempt == failSt.Attempt && st.State == "failed", fmt.Sprintf("%+v", st)
	})
	if len(host.signInSnapshot()) != 2 {
		t.Fatalf("failed PTY login called AccountSignedIn: %+v", host.signInSnapshot())
	}

	// 4. Cancelled login does NOT notify host.
	cancelSt := nativePiStart(t, f, "pty-cancel")
	ws4 := dialPiLoginWS(t, f.base, f.d, cancelSt.WSPath)
	ws4.waitText(t, "READY[")
	code, body = piLoginHTTPDo(t, f.pageFixture, http.MethodPost, accountPrefix+"pi/login/cancel", fmt.Sprintf(`{"attempt":%q}`, cancelSt.Attempt))
	if code != http.StatusOK || !strings.Contains(body, `"cancelled"`) {
		t.Fatalf("cancel = %d %s", code, body)
	}
	if len(host.signInSnapshot()) != 2 {
		t.Fatalf("cancelled PTY login called AccountSignedIn: %+v", host.signInSnapshot())
	}
}

func newAuthRefreshNativeFixture(t *testing.T, scenario string, host *stubSignInAgentHost, reg *wscred.AccountSlotRegistry, dir string) *nativeFixture {
	t.Helper()
	cache := t.TempDir()
	mgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: cache})
	seedInstalledPiRuntime(t, mgr)
	if reg == nil {
		reg = wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
	}
	if dir == "" {
		dir = t.TempDir()
	}
	logbuf := &nativeLogBuffer{}
	d := &Daemon{
		dir: dir, home: t.TempDir(), log: logbuf, stop: make(chan struct{}),
		piRuntime: mgr, accountSlots: reg, agents: host,
	}
	d.piNative.command = func(string, string) (string, []string, map[string]string) {
		return os.Args[0], []string{"-test.run=^TestPiNativeHelperProcess$"}, map[string]string{"WS_PI_NATIVE_HELPER": scenario}
	}
	srv := httptest.NewServer(http.HandlerFunc(d.handleAccount))
	t.Cleanup(func() {
		srv.Close()
		d.piNative.stop(d)
	})
	return &nativeFixture{d: d, srv: srv, reg: reg, log: logbuf}
}

func waitNativeEvent(t *testing.T, ch <-chan nativeSSEEvent, name string) []nativeSSEEvent {
	t.Helper()
	var got []nativeSSEEvent
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 15*time.Second))
	defer cancel()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed before %q; got %v", name, eventNames(got))
			}
			got = append(got, ev)
			if ev.Name == name {
				return got
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %q; got %v", name, eventNames(got))
		}
	}
}

func TestAuthRefreshPiNativeSignInHook(t *testing.T) {
	host := &stubSignInAgentHost{}
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	daemonDir := t.TempDir()

	// 1. Succeeded new-slot native login notifies host.
	f1 := newAuthRefreshNativeFixture(t, "apikey", host, reg, daemonDir)
	code, out := f1.do(t, http.MethodPost, "pi/native-login/start", map[string]any{
		"provider": "openai", "method": "api_key", "label": "Native Work",
	})
	if code != http.StatusOK {
		t.Fatalf("start = %d %v", code, out)
	}
	att1 := out["attempt"].(string)
	ch1 := f1.events(t, att1, "")
	waitNativeEvent(t, ch1, "prompt")
	if code, resp := f1.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{
		"attempt": att1, "prompt_id": "p1", "value": "sk-native-secret",
	}); code != http.StatusOK {
		t.Fatalf("respond = %d %v", code, resp)
	}
	done1 := waitNativeEvent(t, ch1, "done")
	slotID, _ := done1[len(done1)-1].Data["slot_id"].(string)
	if slotID == "" {
		t.Fatalf("done event missing slot_id: %v", done1[len(done1)-1].Data)
	}
	got := host.signInSnapshot()
	if len(got) != 1 || got[0] != (recordedSignIn{Harness: piRPCHarnessName, SlotID: slotID}) {
		t.Fatalf("after native success: AccountSignedIn calls = %+v, want [{%s %s}]", got, piRPCHarnessName, slotID)
	}

	// 2. Succeeded existing-slot re-auth notifies host for that slot.
	f2 := newAuthRefreshNativeFixture(t, "apikey", host, reg, daemonDir)
	code, out = f2.do(t, http.MethodPost, "pi/native-login/start", map[string]any{
		"slot_id": slotID, "provider": "openai", "method": "api_key",
	})
	if code != http.StatusOK {
		t.Fatalf("existing start = %d %v", code, out)
	}
	att2 := out["attempt"].(string)
	ch2 := f2.events(t, att2, "")
	waitNativeEvent(t, ch2, "prompt")
	if code, resp := f2.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{
		"attempt": att2, "prompt_id": "p1", "value": "sk-native-secret-2",
	}); code != http.StatusOK {
		t.Fatalf("existing respond = %d %v", code, resp)
	}
	waitNativeEvent(t, ch2, "done")
	got = host.signInSnapshot()
	if len(got) != 2 || got[1] != (recordedSignIn{Harness: piRPCHarnessName, SlotID: slotID}) {
		t.Fatalf("after native reauth: AccountSignedIn calls = %+v", got)
	}

	// 3. Failed native login (exit without done) does NOT notify host.
	f3 := newAuthRefreshNativeFixture(t, "silent", host, reg, daemonDir)
	code, out = f3.do(t, http.MethodPost, "pi/native-login/start", map[string]any{
		"provider": "openai", "method": "api_key",
	})
	if code != http.StatusOK {
		t.Fatalf("silent start = %d %v", code, out)
	}
	waitNativeEvent(t, f3.events(t, out["attempt"].(string), ""), "error")
	if len(host.signInSnapshot()) != 2 {
		t.Fatalf("failed native login called AccountSignedIn: %+v", host.signInSnapshot())
	}

	// 4. Cancelled native login does NOT notify host.
	f4 := newAuthRefreshNativeFixture(t, "block", host, reg, daemonDir)
	code, out = f4.do(t, http.MethodPost, "pi/native-login/start", map[string]any{
		"provider": "openai", "method": "api_key",
	})
	if code != http.StatusOK {
		t.Fatalf("cancel start = %d %v", code, out)
	}
	att4 := out["attempt"].(string)
	ch4 := f4.events(t, att4, "")
	waitNativeEvent(t, ch4, "prompt")
	if code, resp := f4.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": att4}); code != http.StatusOK {
		t.Fatalf("cancel = %d %v", code, resp)
	}
	waitNativeEvent(t, ch4, "cancelled")
	if len(host.signInSnapshot()) != 2 {
		t.Fatalf("cancelled native login called AccountSignedIn: %+v", host.signInSnapshot())
	}
}

func TestAuthRefreshHeadRenderingStampAndLiveSSE(t *testing.T) {
	t.Run("head_region_rendering", func(t *testing.T) {
		now := testNow
		s := liveSession("authlead", "/a", now)
		s.Hosted = true

		renderHead := func(stale, queued bool) string {
			t.Helper()
			v := buildSessionView(pageInputs{
				Session:           s,
				Snapshot:          liveSnap(now, wslive.Lead{}),
				Now:               now,
				Lookup:            lookupOf(nil, nil),
				CredentialStale:   stale,
				AuthRefreshQueued: queued,
			})
			regions, err := renderSessionRegions(v, nil)
			if err != nil {
				t.Fatal(err)
			}
			return string(regions[regionHead].HTML)
		}

		assertContains(t, "clean head", renderHead(false, false),
			[]string{`tph-id`},
			[]string{`data-credential-stale`, `data-auth-refresh-queued`})
		assertContains(t, "stale head", renderHead(true, false),
			[]string{`data-credential-stale="1"`},
			[]string{`data-auth-refresh-queued`})
		assertContains(t, "stale and queued head", renderHead(true, true),
			[]string{`data-credential-stale="1"`, `data-auth-refresh-queued="1"`},
			nil)
	})

	t.Run("cold_view_clears_credential_flags", func(t *testing.T) {
		dir, project := t.TempDir(), t.TempDir()
		nowFn := func() time.Time { return testNow }
		writeTestReg(t, dir, Registration{
			ReplyID:      "coldauth",
			Project:      project,
			Harness:      "claude",
			Agent:        true,
			Hosted:       true,
			RegisteredAt: stampFor(testNow),
			HeartbeatAt:  stampFor(testNow),
		})
		pages := newPageFake()
		pages.setPage("coldauth", PageContent{})
		index := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: nowFn})
		t.Cleanup(index.Close)
		index.Refresh()
		index.Settle()

		host := &stubSignInAgentHost{meta: map[string]AgentSessionMeta{}}
		host.setCredMeta("coldauth", true, true)
		metaStore, _ := openTestMetaStore(t, dir)
		sess, ok := index.Session("coldauth")
		if !ok {
			t.Fatal("index missing coldauth")
		}
		raw, err := json.Marshal(sess)
		if err != nil {
			t.Fatal(err)
		}
		if err := metaStore.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{
			ReplyID:         "coldauth",
			Location:        wsmeta.ArchiveArchived,
			BucketDate:      "20261214",
			ArchiveActivity: testNow.UnixMilli(),
			DateSource:      "activity",
			RowJSON:         raw,
		}}, nil); err != nil {
			t.Fatal(err)
		}
		coldReader := pageReader{
			dir:       dir,
			index:     index,
			source:    pages,
			entries:   newEntryFiles(),
			snapshots: &SnapshotCache{},
			agents:    host,
			now:       nowFn,
			coldID:    "coldauth",
			coldDir:   SessionDir(dir, "coldauth"),
			archive:   newSessionArchive(&Daemon{dir: dir, meta: metaStore, index: index, log: io.Discard}),
		}
		view, _, _, ok, err := coldReader.readSessionWith("coldauth", nil, true, true)
		if !ok || err != nil {
			t.Fatalf("cold readSessionWith ok=%v err=%v", ok, err)
		}
		if view.CredentialStale || view.AuthRefreshQueued {
			t.Fatalf("cold view retained flags: stale=%v queued=%v", view.CredentialStale, view.AuthRefreshQueued)
		}
	})

	t.Run("session_stamp_invalidates_on_credential_state", func(t *testing.T) {
		host := &stubSignInAgentHost{meta: map[string]AgentSessionMeta{}}
		f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = host })
		id := "livesession"
		reader := f.d.pagesIn("en")

		_, in, ok := reader.readSession(id)
		if !ok {
			t.Fatalf("readSession: ok=%v", ok)
		}
		stamp := func() string {
			t.Helper()
			s, ok := reader.sessionStamp(id, in)
			if !ok {
				t.Fatal("sessionStamp returned ok=false")
			}
			return s
		}

		host.setCredMeta(id, false, false)
		sClean := stamp()
		host.setCredMeta(id, true, false)
		sStale := stamp()
		host.setCredMeta(id, true, true)
		sStaleQueued := stamp()
		host.setCredMeta(id, false, true)
		sQueuedOnly := stamp()

		seen := map[string]string{
			sClean:       "clean",
			sStale:       "stale",
			sStaleQueued: "stale+queued",
			sQueuedOnly:  "queued-only",
		}
		if len(seen) != 4 {
			t.Fatalf("expected 4 distinct stamps across credential states, got %d (%v)", len(seen), seen)
		}
	})

	t.Run("live_sse_head_swap", func(t *testing.T) {
		id := "livesession"
		host := &stubSignInAgentHost{meta: map[string]AgentSessionMeta{}}
		host.setCredMeta(id, false, false)
		f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = host })

		events := openSSE(t, f.base+"/s/"+id+"/events")

		waitHead := func(desc string, match func(string) bool) string {
			t.Helper()
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 15*time.Second))
			defer cancel()
			for {
				select {
				case ev, ok := <-events:
					if !ok {
						t.Fatalf("SSE stream closed while waiting for head (%s)", desc)
					}
					if ev.name != "region" {
						continue
					}
					var r regionEvent
					if json.Unmarshal([]byte(ev.data), &r) != nil || r.Name != regionHead {
						continue
					}
					html := string(r.HTML)
					if match(html) {
						return html
					}
				case <-ctx.Done():
					t.Fatalf("timed out waiting for head frame (%s)", desc)
				}
			}
		}

		initial := waitHead("initial clean", func(html string) bool {
			return strings.Contains(html, "tph-chips")
		})
		assertContains(t, "initial clean head", initial, nil, []string{`data-credential-stale`, `data-auth-refresh-queued`})

		host.setCredMeta(id, true, false)
		f.d.agentChanged(id, "")
		staleHTML := waitHead("credential stale", func(html string) bool {
			return strings.Contains(html, `data-credential-stale="1"`)
		})
		assertContains(t, "stale SSE head", staleHTML, []string{`data-credential-stale="1"`}, []string{`data-auth-refresh-queued`})

		host.setCredMeta(id, true, true)
		f.d.agentChanged(id, "")
		waitHead("auth refresh queued", func(html string) bool {
			return strings.Contains(html, `data-credential-stale="1"`) &&
				strings.Contains(html, `data-auth-refresh-queued="1"`)
		})

		host.setCredMeta(id, false, false)
		f.d.agentChanged(id, "")
		waitHead("refreshed clean", func(html string) bool {
			return strings.Contains(html, "tph-chips") &&
				!strings.Contains(html, `data-credential-stale`) &&
				!strings.Contains(html, `data-auth-refresh-queued`)
		})
	})
}
