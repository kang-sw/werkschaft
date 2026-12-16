package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Only the Go test executable can be discovered as a host.
func testPiRuntime(t *testing.T, ready bool) *wspiruntime.Manager {
	t.Helper()
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return wspiruntime.NewManager(wspiruntime.Options{
		CacheRoot: t.TempDir(),
		LookPath:  func(string) (string, error) { return exe, nil },
		Probe: func(context.Context, string, bool) (string, error) {
			if !ready {
				return "", errors.New("host unavailable")
			}
			return "22.19.0", nil
		},
	})
}

func piDoLocal(t *testing.T, d *Daemon, method, path, body string) (int, string) {
	t.Helper()
	req := authRequest(method, path, body)
	req.AddCookie(authCookie(t, d))
	req.Header.Set("Origin", "http://"+req.Host)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := authServe(d, req)
	return rec.Code, rec.Body.String()
}

func TestPiAccountRoutesAccessControlAndStatus(t *testing.T) {
	d := authFixture(t)
	d.home = t.TempDir()
	d.lan = true
	lanToken, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	d.credentials = wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), "auth", wscred.AccountSlotsFileName))
	t.Cleanup(d.accountSlots.Close)
	d.piRuntime = testPiRuntime(t, false)
	d.piLogin.daemon = d

	localPeer := authRequest(http.MethodGet, "/", "").RemoteAddr
	lanPeer := net.JoinHostPort(net.IPv4(192, 0, 2, 9).String(), "8888")
	routes := []struct{ method, path string }{
		{http.MethodPost, "pi/runtime/install"},
		{http.MethodPost, "pi/runtime/uninstall"},
		{http.MethodPost, "pi/login/start"},
		{http.MethodGet, "pi/login/status"},
		{http.MethodPost, "pi/login/complete"},
		{http.MethodPost, "pi/login/cancel"},
		{http.MethodGet, "pi/login/ws"},
	}
	for _, route := range routes {
		t.Run(route.path, func(t *testing.T) {
			path := accountPrefix + route.path
			// LAN viewers get 404 as if routes do not exist.
			for _, v := range []viewer{
				{peer: lanPeer, host: "dashboard.example", cookie: lanToken},
				{peer: lanPeer, host: "localhost:43210", cookie: lanToken},
				{peer: localPeer, host: "dashboard.example", cookie: lanToken},
			} {
				if w := serve(d, v, route.method, path, "{}"); w.Code != http.StatusNotFound {
					t.Fatalf("LAN %s = %d, want 404", route.path, w.Code)
				}
			}
			// Endpoint bearer token is not admitted.
			req := authRequest(route.method, path, "{}")
			req.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
			req.Header.Set("Origin", "http://"+req.Host)
			if w := authServe(d, req); w.Code != http.StatusUnauthorized {
				t.Fatalf("endpoint bearer admitted on %s: %d", route.path, w.Code)
			}
			// Cross-origin POST and WS are refused with 403.
			if route.method == http.MethodPost || route.path == "pi/login/ws" {
				req := authRequest(route.method, path, "{}")
				req.AddCookie(authCookie(t, d))
				req.Header.Set("Origin", "https://evil.example")
				if w := authServe(d, req); w.Code != http.StatusForbidden {
					t.Fatalf("cross-origin admitted on %s: %d", route.path, w.Code)
				}
			}
			// Cross-site Sec-Fetch-Site is refused with 403.
			reqCS := authRequest(route.method, path, "{}")
			reqCS.AddCookie(authCookie(t, d))
			reqCS.Header.Set("Sec-Fetch-Site", "cross-site")
			if w := authServe(d, reqCS); w.Code != http.StatusForbidden {
				t.Fatalf("cross-site fetch admitted on %s: %d", route.path, w.Code)
			}
			// Wrong HTTP method gets 405.
			wrongMethod := http.MethodGet
			if route.method == http.MethodGet {
				wrongMethod = http.MethodPost
			}
			code, _ := piDoLocal(t, d, wrongMethod, path, "")
			if code != http.StatusMethodNotAllowed {
				t.Fatalf("wrong method %s %s = %d, want 405", wrongMethod, route.path, code)
			}
		})
	}

	// Non-upgrade GET to pi/login/ws with same Origin gets 426 Upgrade Required.
	code, _ := piDoLocal(t, d, http.MethodGet, accountPrefix+"pi/login/ws?attempt=abc", "")
	if code != http.StatusUpgradeRequired {
		t.Fatalf("non-upgrade ws GET = %d, want 426", code)
	}

	// /api/account/status exposes pi_runtime and slots["pi-rpc"] while keeping
	// claude/codex and slot_login_modes unchanged.
	code, body := piDoLocal(t, d, http.MethodGet, accountPrefix+"status", "")
	if code != http.StatusOK {
		t.Fatalf("GET status = %d (%s)", code, body)
	}
	var st struct {
		Slots          map[string][]wscred.AccountSlotView `json:"slots"`
		SlotLoginModes map[string][]string                 `json:"slot_login_modes"`
		PiRuntime      *piRuntimeStatusView                `json:"pi_runtime"`
	}
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.PiRuntime == nil || st.PiRuntime.Installed || st.PiRuntime.Version != wspiruntime.PinnedVersion {
		t.Fatalf("unexpected pi_runtime in status: %+v", st.PiRuntime)
	}
	if len(st.Slots["pi-rpc"]) == 0 || len(st.Slots["claude"]) == 0 || len(st.Slots["codex"]) == 0 {
		t.Fatalf("expected pi-rpc, claude, codex slots in status: %+v", st.Slots)
	}
	if _, leaked := st.SlotLoginModes["pi-rpc"]; leaked {
		t.Fatalf("pi-rpc must not appear in slot_login_modes: %+v", st.SlotLoginModes)
	}
}

func TestPiRuntimeLegacyPostsOnlyReportReadiness(t *testing.T) {
	var requests atomic.Int32
	old := http.DefaultTransport
	http.DefaultTransport = usageRoundTrip(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return nil, errors.New("unexpected download")
	})
	t.Cleanup(func() { http.DefaultTransport = old })

	for _, tc := range []struct {
		name  string
		ready bool
	}{{"ready", true}, {"unavailable", false}} {
		t.Run(tc.name, func(t *testing.T) {
			d := authFixture(t)
			d.home = t.TempDir()
			d.piRuntime = testPiRuntime(t, tc.ready)
			d.onPiRuntimeChanged = func() { t.Error("readiness POST invalidated choices") }
			d.broker = newBroker(&streamStats{})
			sub, cancel := d.broker.subscribe()
			defer cancel()
			get := func() piRuntimeStatusView {
				t.Helper()
				code, body := piDoLocal(t, d, http.MethodGet, accountPrefix+"status", "")
				var account accountStatus
				if code != http.StatusOK || json.Unmarshal([]byte(body), &account) != nil || account.PiRuntime == nil {
					t.Fatalf("account status = %d %s", code, body)
				}
				return *account.PiRuntime
			}
			before := get()
			if before.Installed != tc.ready || before.Installing || before.Version != wspiruntime.PinnedVersion ||
				(before.BinaryPath != "") != tc.ready || (before.InstallDir != "") != tc.ready || (before.Error == "") != tc.ready {
				t.Fatalf("initial readiness = %+v", before)
			}
			for _, action := range []string{"install", "uninstall"} {
				path := accountPrefix + "pi/runtime/" + action
				if code, _ := piDoLocal(t, d, http.MethodPost, path, `{"url":"invalid"}`); code != http.StatusBadRequest {
					t.Fatalf("unexpected body accepted for %s: %d", action, code)
				}
				code, body := piDoLocal(t, d, http.MethodPost, path, "{}")
				var got piRuntimeStatusView
				if code != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || got != before || strings.Contains(body, `"progress"`) {
					t.Fatalf("%s = %d %s, want %+v", action, code, body, before)
				}
				if after := get(); after != before {
					t.Fatalf("readiness changed after %s: %+v", action, after)
				}
			}
			select {
			case <-sub.ch:
				t.Fatal("readiness check published an account change")
			default:
			}
		})
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("runtime discovery and legacy POSTs made %d HTTP requests", n)
	}
}

func dialPiLoginWS(t *testing.T, base string, d *Daemon, wsPath string) *termClient {
	t.Helper()
	url := "ws" + strings.TrimPrefix(base, "http") + wsPath
	cfg, err := websocket.NewConfig(url, base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Header.Set("Cookie", localhostTestCookie(t, d).String())
	conn, err := websocket.DialConfig(cfg)
	if err != nil {
		t.Fatalf("pi login websocket %s: %v", wsPath, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	c := &termClient{conn: conn}
	go func() {
		for {
			var raw string
			if err := websocket.Message.Receive(conn, &raw); err != nil {
				c.mu.Lock()
				c.ended = true
				c.mu.Unlock()
				return
			}
			var frame termFrame
			if json.Unmarshal([]byte(raw), &frame) != nil {
				continue
			}
			c.mu.Lock()
			switch frame.T {
			case "hello":
				c.hello = &frame
			case "out":
				c.seqs, c.recs = append(c.seqs, frame.Seq), append(c.recs, frame.Data)
				c.out.Write(frame.Data)
			case "exit":
				c.seqs, c.recs = append(c.seqs, frame.Seq), append(c.recs, nil)
				c.exit = &frame
			case "gap":
				c.gaps = append(c.gaps, frame)
			case "closed":
				c.closed = true
			case "ping":
				_ = websocket.Message.Send(conn, `{"t":"pong"}`)
			}
			c.mu.Unlock()
		}
	}()
	return c
}

func piLoginHTTPDo(t *testing.T, f *pageFixture, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, f.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(localhostTestCookie(t, f.d))
	req.Header.Set("Origin", f.base)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := termHTTP.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var buf strings.Builder
	b := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(b)
		if n > 0 {
			buf.Write(b[:n])
		}
		if rerr != nil {
			break
		}
	}
	return resp.StatusCode, buf.String()
}

// Register after the first hub opens so this runs before its service cleanup,
// and before assertions so failure paths also stop every login/terminal child.
func cleanupPiLoginChildren(t *testing.T, holdersDir string) {
	t.Helper()
	t.Cleanup(func() {
		h := newTermGoHub(t, holdersDir, 0)
		defer h.Close()
		h.Scan()
		var pids []int
		for _, holder := range h.List().Holders {
			if holder.Child != nil && holder.Child.PID > 0 {
				pids = append(pids, holder.Child.PID)
			}
		}
		result, release := h.StopAllFenced()
		release()
		if len(result.Remaining) != 0 {
			t.Errorf("pi login fixture survivors: %+v", result.Remaining)
		}
		for _, pid := range pids {
			wstestutil.Wait(t, "pi login fixture child exited", func() (bool, string) {
				return !wsstate.ProcessAlive(pid), "child still alive"
			})
		}
	})
}

func TestPiLoginPTYEndToEndCancelErrorsExistingAndClose(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	holdersDir, python := termHoldersDir(t)

	// Interactive fake Pi login script over PTY:
	// - prints READY plus env hygiene check
	// - reads lines:
	//   - "LOGIN" writes valid auth.json into PI_CODING_AGENT_DIR and prints AUTH_WRITTEN
	//   - "QUIT" exits 0
	//   - "FAIL" exits 0 without writing auth.json
	scriptPath := filepath.Join(t.TempDir(), "fake-pi-login.py")
	script := `import json, os, sys
dir_path = os.environ.get("PI_CODING_AGENT_DIR", "")
leaked = [k for k in os.environ if k.startswith(("CLAUDE", "CODEX_", "ORCA_", "WS_PI_")) or k == "PI_OFFLINE"]
print("READY dir=" + dir_path + " skip=" + os.environ.get("PI_SKIP_VERSION_CHECK", "") + " tel=" + os.environ.get("PI_TELEMETRY", "") + " leaked=" + ",".join(leaked) + " argv=" + " ".join(sys.argv[1:]), flush=True)
for line in sys.stdin:
    cmd = line.strip()
    if cmd == "LOGIN":
        with open(os.path.join(dir_path, "auth.json"), "w") as f:
            json.dump({"openai": {"type": "api_key", "key": "sk-fake-secret"}}, f)
        print("AUTH_WRITTEN", flush=True)
    elif cmd == "QUIT":
        print("BYE", flush=True)
        sys.exit(0)
    elif cmd == "FAIL":
        sys.exit(0)
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Poison parent env to verify scrubbing in piLoginEnv.
	t.Setenv("PI_OFFLINE", "1")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CODEX_HOME", "/poison/codex")
	t.Setenv("ORCA_SECRET", "1")
	t.Setenv("WS_PI_LEAK", "1")

	mgr := testPiRuntime(t, true)
	slotsReg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(slotsReg.Close)

	var invalidations atomic.Int32
	holderMgr := newTermGoHub(t, holdersDir, 0)
	cleanupPiLoginChildren(t, holdersDir)
	f := startPageFixture(t,
		withHolders(holderMgr),
		func(o *DaemonOptions) {
			o.PiRuntime = mgr
			o.AccountSlots = slotsReg
			o.OnPiRuntimeChanged = func() { invalidations.Add(1) }
			o.piLoginDisconnectGrace = 250 * time.Millisecond
			o.piLoginCommand = func(provider string) (string, []string, error) {
				if provider != "" {
					return python, []string{"-u", scriptPath, "auth", "login", provider}, nil
				}
				return python, []string{"-u", scriptPath, "--no-session"}, nil
			}
		},
	)

	// 1. Invalid provider name rejected with 400 invalid_provider.
	for _, bad := range []string{"-flag", "../escape", "has space", "UPPER"} {
		code, body := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Bad","provider":"`+bad+`"}`)
		if code != http.StatusBadRequest || !strings.Contains(body, "invalid_provider") {
			t.Fatalf("bad provider %q = %d (%s), want 400 invalid_provider", bad, code, body)
		}
	}

	// 2. End-to-end new-slot PTY login: start -> WS hello/out/in/size ->
	//    complete before auth (422, PTY stays alive) -> write auth -> exit ->
	//    AddSlot commit + RegisterTempSlotDir + choices invalidation.
	code, body := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Work Pi","provider":"openai","rows":30,"cols":100}`)
	if code != http.StatusOK {
		t.Fatalf("start login = %d (%s), want 200", code, body)
	}
	var started piLoginStatus
	if err := json.Unmarshal([]byte(body), &started); err != nil {
		t.Fatal(err)
	}
	if started.State != "running" || started.Attempt == "" || started.SlotID == "" || started.Provider != "openai" || !strings.Contains(started.WSPath, started.Attempt) {
		t.Fatalf("unexpected start response: %+v", started)
	}
	stagingDir := filepath.Join(f.d.dir, "slots", "pi-rpc", started.SlotID)
	if !slices.Contains(wscred.RegisteredSlotDirs(), filepath.Clean(stagingDir)) {
		t.Fatalf("staging dir %q not protected by RegisterTempSlotDir while running", stagingDir)
	}

	// Concurrent login is excluded while runtime readiness stays readable.
	if c2, b2 := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Second"}`); c2 != http.StatusConflict || !strings.Contains(b2, "login_in_progress") {
		t.Fatalf("concurrent start = %d (%s), want 409 login_in_progress", c2, b2)
	}
	if c3, b3 := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/runtime/uninstall", `{}`); c3 != http.StatusOK || !strings.Contains(b3, `"installed":true`) {
		t.Fatalf("uninstall during login = %d (%s), want unchanged readiness", c3, b3)
	}

	// Connect WebSocket, verify hello + READY output + scrubbed env + resize.
	ws := dialPiLoginWS(t, f.base, f.d, started.WSPath)
	ws.waitText(t, "READY ")
	outText := ws.text()
	if !strings.Contains(outText, "skip=1 tel=0 leaked= argv=auth login openai") {
		t.Fatalf("env/argv hygiene failed in PTY output: %q", outText)
	}
	ws.mu.Lock()
	gotHello := ws.hello
	ws.mu.Unlock()
	if gotHello == nil || gotHello.State != "running" || gotHello.Rows != 30 || gotHello.Cols != 100 {
		t.Fatalf("hello frame = %+v, want running 30x100", gotHello)
	}
	ws.send(t, `{"t":"size","rows":32,"cols":110}`)

	// Calling complete before auth.json exists returns 422 auth_not_ready without killing PTY.
	if cc, cb := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/complete", `{"attempt":"`+started.Attempt+`"}`); cc != http.StatusUnprocessableEntity || !strings.Contains(cb, "auth_not_ready") {
		t.Fatalf("premature complete = %d (%s), want 422 auth_not_ready", cc, cb)
	}

	// Type LOGIN + QUIT over WS -> writes auth.json, exits -> daemon commits slot.
	invBefore := invalidations.Load()
	ws.typeLine(t, "LOGIN")
	ws.waitText(t, "AUTH_WRITTEN")
	ws.typeLine(t, "QUIT")

	termWait(t, "pi login succeeds on child exit", func() bool {
		return f.d.piLogin.status().State == "succeeded"
	})
	finalSt := f.d.piLogin.status()
	if finalSt.AuthReady == nil || !*finalSt.AuthReady {
		t.Fatalf("final status missing auth_ready=true: %+v", finalSt)
	}
	slot, ok := slotsReg.ResolveSlot("pi-rpc", started.SlotID)
	if !ok || slot.Label != "Work Pi" || !slot.Managed {
		t.Fatalf("committed slot = (%+v, %v), want managed Work Pi", slot, ok)
	}
	if invalidations.Load() <= invBefore {
		t.Fatal("expected OnPiRuntimeChanged on login success")
	}

	// 3. Cancel cleanup: removes uncommitted staging dir and stops holder.
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"To Cancel"}`)
	if code != http.StatusOK {
		t.Fatalf("start cancel test = %d (%s)", code, body)
	}
	var cancelAtt piLoginStatus
	_ = json.Unmarshal([]byte(body), &cancelAtt)
	cancelDir := filepath.Join(f.d.dir, "slots", "pi-rpc", cancelAtt.SlotID)
	if _, err := os.Stat(cancelDir); err != nil {
		t.Fatalf("expected staging dir %q to exist", cancelDir)
	}
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/cancel", `{"attempt":"`+cancelAtt.Attempt+`"}`)
	if code != http.StatusOK || !strings.Contains(body, `"cancelled"`) {
		t.Fatalf("cancel = %d (%s), want 200 cancelled", code, body)
	}
	if _, err := os.Stat(cancelDir); !os.IsNotExist(err) {
		t.Fatalf("cancel left uncommitted staging dir behind: %v", err)
	}
	if slices.Contains(wscred.RegisteredSlotDirs(), filepath.Clean(cancelDir)) {
		t.Fatalf("cancel leaked temp deny entry for %q", cancelDir)
	}

	// 4. Unready exit cleanup: child exits without writing auth.json -> state=failed, dir removed.
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Will Fail"}`)
	if code != http.StatusOK {
		t.Fatalf("start fail test = %d (%s)", code, body)
	}
	var failAtt piLoginStatus
	_ = json.Unmarshal([]byte(body), &failAtt)
	failDir := filepath.Join(f.d.dir, "slots", "pi-rpc", failAtt.SlotID)
	wsFail := dialPiLoginWS(t, f.base, f.d, failAtt.WSPath)
	wsFail.waitText(t, "READY ")
	wsFail.typeLine(t, "FAIL")
	termWait(t, "unready exit fails", func() bool {
		st := f.d.piLogin.status()
		return st.Attempt == failAtt.Attempt && st.State == "failed" && st.Reason == "auth_not_ready"
	})
	if _, err := os.Stat(failDir); !os.IsNotExist(err) {
		t.Fatalf("unready exit left staging dir behind: %v", err)
	}

	// 5. WebSocket disconnect grace period auto-cancels and cleans up uncommitted dir.
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Drop WS"}`)
	if code != http.StatusOK {
		t.Fatalf("start grace test = %d (%s)", code, body)
	}
	var graceAtt piLoginStatus
	_ = json.Unmarshal([]byte(body), &graceAtt)
	graceDir := filepath.Join(f.d.dir, "slots", "pi-rpc", graceAtt.SlotID)
	wsGrace := dialPiLoginWS(t, f.base, f.d, graceAtt.WSPath)
	wsGrace.waitText(t, "READY ")
	_ = wsGrace.conn.Close()
	termWait(t, "disconnect grace cancels attempt", func() bool {
		st := f.d.piLogin.status()
		return st.Attempt == graceAtt.Attempt && st.State == "cancelled" && st.Reason == "disconnected"
	})
	if _, err := os.Stat(graceDir); !os.IsNotExist(err) {
		t.Fatalf("disconnect grace left staging dir behind: %v", err)
	}

	// 6. Existing-slot re-auth: blocks POST /api/account/slots/remove (409 login_in_progress),
	//    and cancelling NEVER deletes the existing slot's directory!
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"slot_id":"`+started.SlotID+`","existing":true}`)
	if code != http.StatusOK {
		t.Fatalf("start existing re-auth = %d (%s)", code, body)
	}
	var existAtt piLoginStatus
	_ = json.Unmarshal([]byte(body), &existAtt)
	if !existAtt.Existing {
		t.Fatalf("expected existing=true in response: %+v", existAtt)
	}
	codeRem, bodyRem := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"slots/remove", `{"harness":"pi-rpc","slot_id":"`+started.SlotID+`","delete_dir":true}`)
	if codeRem != http.StatusConflict || !strings.Contains(bodyRem, "login_in_progress") {
		t.Fatalf("remove busy slot = %d (%s), want 409 login_in_progress", codeRem, bodyRem)
	}
	codeInst, bodyInst := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/runtime/install", `{}`)
	if codeInst != http.StatusOK || !strings.Contains(bodyInst, `"installed":true`) {
		t.Fatalf("install during active login = %d (%s), want unchanged readiness", codeInst, bodyInst)
	}
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/cancel", `{"attempt":"`+existAtt.Attempt+`"}`)
	if code != http.StatusOK {
		t.Fatalf("cancel existing re-auth = %d (%s)", code, body)
	}
	if _, err := os.Stat(stagingDir); err != nil {
		t.Fatalf("cancelling existing slot re-auth deleted slot directory: %v", err)
	}

	// 7. Active login stopped cleanly on Daemon.Close() (holder stopped + uncommitted dir removed).
	code, body = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Close Cleanup"}`)
	if code != http.StatusOK {
		t.Fatalf("start close cleanup = %d (%s)", code, body)
	}
	var closeAtt piLoginStatus
	_ = json.Unmarshal([]byte(body), &closeAtt)
	closeDir := filepath.Join(f.d.dir, "slots", "pi-rpc", closeAtt.SlotID)
	f.d.Close()
	if _, err := os.Stat(closeDir); !os.IsNotExist(err) {
		t.Fatalf("Daemon.Close() left uncommitted staging dir behind: %v", err)
	}
	// Verify no pi-login holder remains running.
	checkMgr := newTermGoHub(t, holdersDir, 0)
	defer checkMgr.Close()
	checkMgr.Scan()
	for _, h := range checkMgr.List().Holders {
		var meta piLoginHolderSession
		if json.Unmarshal(h.Session, &meta) == nil && meta.Kind == piLoginHolderKind {
			t.Fatalf("Daemon.Close() left pi-login holder %s running", h.ID)
		}
	}
}

func TestPiLoginStartupSweepsOrphanHolders(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	holdersDir, python := termHoldersDir(t)

	legacyID := frozenLegacyPiOrphan(t, holdersDir, python)
	// Simulate a crash-orphaned Go pi-login left by a prior daemon.
	preMgr := newTermGoHub(t, holdersDir, 0)
	cleanupPiLoginChildren(t, holdersDir)
	meta, _ := json.Marshal(piLoginHolderSession{
		Kind:    piLoginHolderKind,
		Attempt: "orphan-attempt-1",
		SlotID:  "orphan-slot",
		Label:   "pi-login: orphan",
	})
	orphanID, err := preMgr.Launch(meta)
	if err != nil {
		t.Fatalf("Launch orphan holder: %v", err)
	}
	if _, err := preMgr.Spawn(orphanID, wsholder.SpawnSpec{
		Argv: []string{python, "-c", "import time; time.sleep(60)"},
		Mode: "pty",
		Rows: 24,
		Cols: 80,
	}); err != nil {
		t.Fatalf("Spawn orphan child: %v", err)
	}
	// Disconnect manager without stopping the holder (simulates daemon crash).
	terminalID, err := preMgr.Launch(json.RawMessage(`{"kind":"terminal"}`))
	if err != nil {
		t.Fatal(err)
	}
	shell := terminalNativeShell(t)
	terminal, err := preMgr.Spawn(terminalID, wsholder.SpawnSpec{Argv: shell.Argv, Env: shell.Env, Mode: "pty", Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	preMgr.Close()

	// Start a fresh daemon pointing at the same holdersDir -> startup sweeps the orphan.
	nextMgr := newTermGoHub(t, holdersDir, 0)
	_ = startPageFixture(t, withHolders(nextMgr))

	termWait(t, "startup sweeps Go and frozen legacy login while retaining terminal", func() bool {
		list := nextMgr.List().Holders
		return len(list) == 1 && list[0].ID == terminalID && list[0].ID != orphanID && list[0].ID != legacyID && list[0].Child != nil
	})
	if got := terminalChild(t, nextMgr, terminalID); got.PID != terminal.PID || got.State != "running" {
		t.Fatalf("orphan sweep harmed terminal: %+v", got)
	}
}

func TestPiLoginEnvScrubsParentHarnessVars(t *testing.T) {
	t.Setenv("PI_OFFLINE", "1")
	t.Setenv("PI_API_KEY", "secret")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CODEX_HOME", "/tmp/codex")
	t.Setenv("ORCA_TOKEN", "tok")
	t.Setenv("WS_PI_FOO", "bar")
	t.Setenv("USER_CUSTOM_KEEP", "kept-val")
	reserved := []string{"WS_HOSTED_SESSION", "WS_HOSTED_SESSION_KEY", "ws_mcp_token", "WS_MAILBOX", "WS_PI_LOGIN_ACTION", "WS_DESKTOP_ELECTRON_BINARY", "ELECTRON_RUN_AS_NODE", "NODE_OPTIONS", "NODE_PATH"}
	for _, key := range reserved {
		t.Setenv(key, "parent")
	}

	targetDir := filepath.Join(t.TempDir(), "slot-a")
	env := piLoginEnv(wspiruntime.RuntimeStatus{}, targetDir)
	if env["PI_CODING_AGENT_DIR"] != filepath.Clean(targetDir) {
		t.Fatalf("PI_CODING_AGENT_DIR = %q, want %q", env["PI_CODING_AGENT_DIR"], filepath.Clean(targetDir))
	}
	if env["PI_SKIP_VERSION_CHECK"] != "1" || env["PI_TELEMETRY"] != "0" || env["TERM"] != "xterm-256color" {
		t.Fatal("missing required Pi login env vars")
	}
	if env["USER_CUSTOM_KEEP"] != "kept-val" {
		t.Fatalf("dropped unrelated user env var")
	}
	for _, forbidden := range append(reserved, "PI_OFFLINE", "PI_API_KEY", "CLAUDECODE", "CODEX_HOME", "ORCA_TOKEN", "WS_PI_FOO") {
		if _, ok := env[forbidden]; ok {
			t.Fatalf("forbidden parent env var leaked: %s", forbidden)
		}
	}
}

type piLoginCaptureHost struct {
	piLoginStopTestHost
	spec wsholder.SpawnSpec
}

func (h *piLoginCaptureHost) Spawn(_ string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.spec = spec
	return wsholder.ChildStatus{}, nil
}

func TestPiLoginPTYSDKLaunchAndCancel(t *testing.T) {
	for _, tc := range []struct {
		name, request string
		args          []string
		electron      bool
	}{
		{"picker", `{"slot_id":"work"}`, []string{"--no-session", "-ne", "-ns", "-np", "--no-themes", "-na", "-nc"}, false},
		{"provider", `{"slot_id":"work","provider":"openai"}`, []string{"auth", "login", "openai"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := authFixture(t)
			d.home = t.TempDir()
			d.piRuntime = testPiRuntime(t, true)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if tc.electron {
				t.Setenv("WS_DESKTOP_ELECTRON_BINARY", exe)
			}
			t.Setenv("ELECTRON_RUN_AS_NODE", "parent")
			t.Setenv("PI_CODING_AGENT_DIR", "parent")
			d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(d.accountSlots.Close)
			host := &piLoginCaptureHost{}
			host.launchFn = func(json.RawMessage) (string, error) { return "gp-pi-login", nil }
			d.holders = host
			d.piLogin.daemon = d
			t.Cleanup(d.piLogin.stop)

			code, body := piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/login/start", tc.request)
			var login piLoginStatus
			if code != http.StatusOK || json.Unmarshal([]byte(body), &login) != nil || login.State != "running" {
				t.Fatalf("start = %d %s", code, body)
			}
			dir := filepath.Join(d.dir, "slots", piRPCHarnessName, "work")
			st := d.piRuntime.Status()
			want := append([]string{exe, st.EntryPath, "--pty"}, tc.args...)
			spec := host.spec
			if !filepath.IsAbs(st.EntryPath) || !slices.Equal(spec.Argv, want) || spec.Mode != "pty" || spec.Cwd != dir || spec.Env["PI_CODING_AGENT_DIR"] != dir {
				t.Fatalf("PTY launch = %q in %q with slot %q", spec.Argv, spec.Cwd, spec.Env["PI_CODING_AGENT_DIR"])
			}
			if value, exists := spec.Env["ELECTRON_RUN_AS_NODE"]; exists != tc.electron || exists && value != "1" {
				t.Fatalf("unexpected Electron mode %q", value)
			}
			code, body = piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/runtime/uninstall", "{}")
			if code != http.StatusOK || !strings.Contains(body, `"installed":true`) || d.piLogin.activeByAttempt(login.Attempt) == nil {
				t.Fatalf("readiness during login = %d %s", code, body)
			}
			code, body = piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/login/cancel", `{"attempt":"`+login.Attempt+`"}`)
			if code != http.StatusOK || host.stopCount() != 1 || d.piLogin.isRunning() {
				t.Fatalf("cancel = %d %s, stops = %d", code, body, host.stopCount())
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("cancel retained staging directory: %v", err)
			}
		})
	}
}

func TestSettingsPageEmitsXtermAssetAndAccountFlagForPiRuntime(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	// 1. piRuntime alone enables data-settings-account; without holders, data-term is omitted.
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	d.accountSlots = nil
	d.credentials = nil
	d.piRuntime = testPiRuntime(t, false)
	d.piLogin.daemon = d

	rec := settingsRequest(t, d, http.MethodGet, "/settings?scope=global&frame=1", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings?scope=global&frame=1 (no holders) = %d (%s)", rec.Code, rec.Body.String())
	}
	html := rec.Body.String()
	if !strings.Contains(html, "data-settings-account") {
		t.Fatalf("expected data-settings-account when piRuntime is set, got HTML without it")
	}
	if strings.Contains(html, `data-term="`) {
		t.Fatalf("expected data-term omitted when holders is nil")
	}

	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatalf("loadDashboardAssets: %v", err)
	}
	if strings.Contains(html, "/s/"+assets.data.FrameXtermFile) {
		t.Fatalf("expected FrameXtermFile stylesheet omitted when holders is nil")
	}

	// 2. With holders attached on a local request, data-term and FrameXtermFile stylesheet are emitted.
	holdersDir, _ := termHoldersDir(t)
	mgr := newTermGoHub(t, holdersDir, 0)
	defer mgr.Close()
	d.holders = mgr

	rec2 := settingsRequest(t, d, http.MethodGet, "/settings?scope=global&frame=1", "", "")
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /settings?scope=global&frame=1 (with holders) = %d (%s)", rec2.Code, rec2.Body.String())
	}
	html2 := rec2.Body.String()
	xtermName, xtermData := XtermAsset()
	if xtermName == "" || len(xtermData) == 0 {
		t.Fatalf("XtermAsset returned empty asset (%q, %d bytes)", xtermName, len(xtermData))
	}
	if !strings.Contains(html2, `data-term="`+xtermName+`"`) {
		t.Fatalf("expected data-term=%q in settings HTML", xtermName)
	}
	if !strings.Contains(html2, `/s/`+assets.data.FrameXtermFile) {
		t.Fatalf("expected FrameXtermFile stylesheet (/s/%s) in settings HTML", assets.data.FrameXtermFile)
	}
}

type blockingPiLoginHost struct {
	TerminalHost
	onLaunch func()
}

func (b *blockingPiLoginHost) Launch(session json.RawMessage) (string, error) {
	if b.onLaunch != nil {
		b.onLaunch()
	}
	return b.TerminalHost.Launch(session)
}

func TestPiLoginImmediateExitAndStartingRace(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	holdersDir, python := termHoldersDir(t)

	mgr := testPiRuntime(t, true)
	slotsReg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(slotsReg.Close)

	holderMgr := newTermGoHub(t, holdersDir, 0)
	cleanupPiLoginChildren(t, holdersDir)
	var launchGateMu sync.Mutex
	var launchEntered chan struct{}
	var releaseLaunch chan struct{}
	host := &blockingPiLoginHost{
		TerminalHost: holderMgr,
		onLaunch: func() {
			launchGateMu.Lock()
			entered, release := launchEntered, releaseLaunch
			launchGateMu.Unlock()
			if entered != nil {
				close(entered)
			}
			if release != nil {
				<-release
			}
		},
	}

	f := startPageFixture(t,
		withHolders(host),
		func(o *DaemonOptions) {
			o.PiRuntime = mgr
			o.AccountSlots = slotsReg
			o.piLoginCommand = func(provider string) (string, []string, error) {
				// Exits immediately without writing auth.json.
				return python, []string{"-c", "import sys; sys.exit(0)"}, nil
			}
		},
	)

	// 1. Immediate child exit on new slot returns terminal failed state (no ws_path)
	//    and cleans up the staging directory cleanly, even under concurrent status/cancel/complete calls.
	for i := 0; i < 4; i++ {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/complete", `{}`)
		}()
		go func() {
			defer wg.Done()
			_, _ = piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/cancel", `{}`)
		}()
		code, body := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Fast Exit"}`)
		wg.Wait()
		if code != http.StatusOK {
			t.Fatalf("iter %d start = %d (%s), want 200", i, code, body)
		}
		var st piLoginStatus
		if err := json.Unmarshal([]byte(body), &st); err != nil {
			t.Fatalf("iter %d decode: %v", i, err)
		}
		// Either finalized immediately (empty ws_path, terminal failed/cancelled) or running with valid ws_path that settles to failed/cancelled.
		if st.State == "running" {
			if st.WSPath == "" {
				t.Fatalf("iter %d running status missing ws_path: %+v", i, st)
			}
		} else if st.WSPath != "" {
			t.Fatalf("iter %d terminal status %q must not carry ws_path: %+v", i, st.State, st)
		}
		termWait(t, "fast-exit login settles", func() bool {
			return !f.d.piLogin.isRunning()
		})
		stagingDir := filepath.Join(f.d.dir, "slots", "pi-rpc", st.SlotID)
		if _, err := os.Stat(stagingDir); !os.IsNotExist(err) {
			t.Fatalf("iter %d fast exit left staging dir %q behind: %v", i, stagingDir, err)
		}
	}

	// 2. Existing slot with immediate child exit preserves the slot directory and settles cleanly.
	existingDir := filepath.Join(t.TempDir(), "existing-pi-slot")
	if err := os.MkdirAll(existingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := slotsReg.AddSlot(wscred.AccountSlot{
		ID:        "exist-fast",
		Harness:   piRPCHarnessName,
		Label:     "Exist Fast",
		ConfigDir: existingDir,
		Managed:   true,
	}); err != nil {
		t.Fatal(err)
	}
	code, body := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"slot_id":"exist-fast","existing":true}`)
	if code != http.StatusOK {
		t.Fatalf("existing fast-exit start = %d (%s), want 200", code, body)
	}
	termWait(t, "existing fast-exit settles succeeded", func() bool {
		st := f.d.piLogin.status()
		return !f.d.piLogin.isRunning() && st.State == "succeeded"
	})
	if _, err := os.Stat(existingDir); err != nil {
		t.Fatalf("existing fast-exit removed slot dir: %v", err)
	}

	// 3. While c.starting is true (blocked in Launch), concurrent /complete and /cancel
	//    return 409 login_in_progress, and concurrent piLogin.stop() synchronizes cleanly under c.finalMu.
	entered := make(chan struct{})
	release := make(chan struct{})
	launchGateMu.Lock()
	launchEntered, releaseLaunch = entered, release
	launchGateMu.Unlock()

	startResCh := make(chan struct {
		code int
		body string
	}, 1)
	go func() {
		c, b := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Blocked Start"}`)
		startResCh <- struct {
			code int
			body string
		}{c, b}
	}()

	releaseStart := sync.OnceFunc(func() { close(release) })
	defer releaseStart()
	wstestutil.WaitSignal(t, "login start reached Launch", entered)

	if cc, cb := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/complete", `{}`); cc != http.StatusConflict || !strings.Contains(cb, "login_in_progress") {
		t.Fatalf("complete while starting = %d (%s), want 409 login_in_progress", cc, cb)
	}
	if cc, cb := piLoginHTTPDo(t, f, http.MethodPost, accountPrefix+"pi/login/cancel", `{}`); cc != http.StatusConflict || !strings.Contains(cb, "login_in_progress") {
		t.Fatalf("cancel while starting = %d (%s), want 409 login_in_progress", cc, cb)
	}

	// Close controller while start is in flight, then unblock Launch -> must return 503 and leave no leaks.
	f.d.piLogin.stop()
	releaseStart()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-ctx.Done():
		t.Fatal("login start did not return after controller stop")
	case res := <-startResCh:
		if res.code != http.StatusServiceUnavailable || !strings.Contains(res.body, "pty_unavailable") {
			t.Fatalf("start after stop() = %d (%s), want 503 pty_unavailable", res.code, res.body)
		}
	}
	if f.d.piLogin.isRunning() {
		t.Fatal("controller remained running after stopped start cleanup")
	}
}

type piLoginStopTestHost struct {
	TerminalHost
	mu       sync.Mutex
	calls    int
	listing  wsholder.Listing
	stopFn   func(id string, call int) error
	launchFn func(session json.RawMessage) (string, error)
}

func (h *piLoginStopTestHost) Launch(session json.RawMessage) (string, error) {
	if h.launchFn != nil {
		return h.launchFn(session)
	}
	if h.TerminalHost != nil {
		return h.TerminalHost.Launch(session)
	}
	return "", errors.New("launch disabled in unit fixture")
}

func (h *piLoginStopTestHost) List() wsholder.Listing {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listing
}

func (h *piLoginStopTestHost) Stop(id string) error {
	h.mu.Lock()
	h.calls++
	n := h.calls
	fn := h.stopFn
	h.mu.Unlock()
	if fn != nil {
		return fn(id, n)
	}
	return nil
}

func (h *piLoginStopTestHost) stopCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

func newPiLoginFinalizeFixture(t *testing.T, stopFn func(id string, call int) error) (*Daemon, *piLoginAttempt, *piLoginStopTestHost, *bytes.Buffer) {
	t.Helper()
	var logBuf bytes.Buffer
	host := &piLoginStopTestHost{stopFn: stopFn}
	runtimeMgr := testPiRuntime(t, true)
	slotsReg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), "auth", wscred.AccountSlotsFileName))
	t.Cleanup(slotsReg.Close)
	d := &Daemon{
		dir:          t.TempDir(),
		log:          &logBuf,
		stop:         make(chan struct{}),
		endpoint:     Endpoint{Port: 43210, Token: "endpoint-secret"},
		holders:      host,
		piRuntime:    runtimeMgr,
		accountSlots: slotsReg,
	}
	d.piLogin.daemon = d
	att := &piLoginAttempt{
		attempt:  "att-1",
		holderID: "gp-pilogin-1",
		slotID:   "slot-1",
		label:    "Slot 1",
		existing: true,
		host:     host,
		viewers:  map[*termViewer]struct{}{},
	}
	d.piLogin.active = att
	return d, att, host, &logBuf
}

func TestPiLoginFinalizeDistinguishesUnknownHolderIncompleteAndDefinite(t *testing.T) {
	t.Run("definite_unknown_holder_marks_stopped", func(t *testing.T) {
		d, att, host, logBuf := newPiLoginFinalizeFixture(t, func(string, int) error {
			return wsholder.ErrUnknownHolder
		})
		d.piLogin.finalMu.Lock()
		st := d.finalizePiLoginLocked(att, "cancelled", "", nil, true, false)
		pending := len(d.piLogin.pendingStop)
		d.piLogin.finalMu.Unlock()

		if st.State != "cancelled" {
			t.Fatalf("status = %+v, want cancelled", st)
		}
		if host.stopCount() != 1 {
			t.Fatalf("Stop calls = %d, want 1", host.stopCount())
		}
		if !att.isHolderStopped() || pending != 0 {
			t.Fatalf("definite ErrUnknownHolder did not mark stopped cleanly (stopped=%v, pending=%d)", att.isHolderStopped(), pending)
		}
		if err := att.stopHolder(); err != nil || host.stopCount() != 1 {
			t.Fatalf("repeat stopHolder = (%v, calls=%d), want (nil, 1)", err, host.stopCount())
		}
		if logBuf.Len() != 0 {
			t.Fatalf("unexpected error log on definite ErrUnknownHolder: %s", logBuf.String())
		}
	})

	t.Run("incomplete_retries_and_succeeds", func(t *testing.T) {
		d, att, host, logBuf := newPiLoginFinalizeFixture(t, func(_ string, call int) error {
			if call == 1 {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return nil
		})
		d.piLogin.finalMu.Lock()
		_ = d.finalizePiLoginLocked(att, "cancelled", "", nil, true, false)
		pending := len(d.piLogin.pendingStop)
		d.piLogin.finalMu.Unlock()

		if host.stopCount() != 2 {
			t.Fatalf("Stop calls = %d, want 2", host.stopCount())
		}
		if !att.isHolderStopped() || pending != 0 {
			t.Fatalf("expected stopped after retry (stopped=%v, pending=%d)", att.isHolderStopped(), pending)
		}
		if !strings.Contains(logBuf.String(), "incomplete") {
			t.Fatalf("expected incomplete census warning log, got %q", logBuf.String())
		}
	})

	t.Run("incomplete_exhausted_retried_by_login_start", func(t *testing.T) {
		d, att, host, _ := newPiLoginFinalizeFixture(t, func(_ string, call int) error {
			if call <= 3 {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return wsholder.ErrUnknownHolder
		})
		host.launchFn = func(json.RawMessage) (string, error) {
			return "", errors.New("abort_after_retry_hook")
		}
		d.piLogin.finalMu.Lock()
		_ = d.finalizePiLoginLocked(att, "cancelled", "", nil, true, false)
		pending := len(d.piLogin.pendingStop)
		d.piLogin.finalMu.Unlock()

		if host.stopCount() != 3 {
			t.Fatalf("Stop calls = %d, want 3", host.stopCount())
		}
		if att.isHolderStopped() {
			t.Fatal("ErrUnknownHolderIncomplete falsely marked pi-login holder stopped")
		}
		if pending != 1 {
			t.Fatalf("pendingStop = %d, want 1 preserved for retry", pending)
		}
		if d.piLogin.isRunning() {
			t.Fatal("controller remained active/locked after finalization")
		}

		code, body := piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/login/start", `{"label":"Retry Hook"}`)
		if code != http.StatusInternalServerError || !strings.Contains(body, "login_start_failed") {
			t.Fatalf("start retry hook = %d (%s), want 500 login_start_failed", code, body)
		}
		if host.stopCount() != 4 {
			t.Fatalf("Stop calls after handleAccountPiLoginStart = %d, want 4", host.stopCount())
		}
		if !att.isHolderStopped() {
			t.Fatal("expected handleAccountPiLoginStart to mark holder stopped on definite ErrUnknownHolder")
		}
		d.piLogin.finalMu.Lock()
		pendingAfter := len(d.piLogin.pendingStop)
		d.piLogin.finalMu.Unlock()
		if pendingAfter != 0 {
			t.Fatalf("pendingStop after handleAccountPiLoginStart = %d, want 0", pendingAfter)
		}
	})

	t.Run("incomplete_exhausted_retried_by_controller_stop", func(t *testing.T) {
		d, att, host, _ := newPiLoginFinalizeFixture(t, func(_ string, call int) error {
			if call <= 3 {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return nil
		})
		d.piLogin.finalMu.Lock()
		_ = d.finalizePiLoginLocked(att, "cancelled", "", nil, true, false)
		pending := len(d.piLogin.pendingStop)
		d.piLogin.finalMu.Unlock()

		if host.stopCount() != 3 || pending != 1 || att.isHolderStopped() {
			t.Fatalf("unexpected pre-stop state (calls=%d, pending=%d, stopped=%v)", host.stopCount(), pending, att.isHolderStopped())
		}

		d.piLogin.stop()
		if host.stopCount() != 4 {
			t.Fatalf("Stop calls after piLogin.stop() = %d, want 4", host.stopCount())
		}
		if !att.isHolderStopped() {
			t.Fatal("expected piLogin.stop() to mark pending holder stopped")
		}
		d.piLogin.finalMu.Lock()
		pendingAfter := len(d.piLogin.pendingStop)
		d.piLogin.finalMu.Unlock()
		if pendingAfter != 0 {
			t.Fatalf("pendingStop after piLogin.stop() = %d, want 0", pendingAfter)
		}
	})
}

func TestPiLoginFinalizeReleasesFinalMuAcrossStopIOAndSerializesCallers(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() {
		releaseOnce.Do(func() { close(release) })
	}

	d, att, host, _ := newPiLoginFinalizeFixture(t, func(string, int) error {
		enterOnce.Do(func() { close(entered) })
		<-release
		return nil
	})
	stagingDir, err := wscred.CreateManagedSlotDirUnder(d.dir, piRPCHarnessName, "slot-release")
	if err != nil {
		t.Fatal(err)
	}
	att.existing = false
	att.slotID = "slot-release"
	att.dir = stagingDir
	att.releaseTempDeny = wscred.RegisterTempSlotDir(stagingDir)
	d.slotAuthPreflight = func(string, string) error { return nil }

	finalizeDone := make(chan struct{})
	var finalizeSt piLoginStatus
	go func() {
		defer close(finalizeDone)
		d.piLogin.finalMu.Lock()
		finalizeSt = d.finalizePiLoginLocked(att, "cancelled", "user_cancel", nil, false, false)
		d.piLogin.finalMu.Unlock()
	}()
	t.Cleanup(func() {
		unblock()
		<-finalizeDone
	})

	wstestutil.WaitSignal(t, "finalize entered stopHolder", entered)

	// finalMu must not be held across stopHolder I/O: concurrent callers acquire finalMu immediately.
	retryDone := make(chan struct{})
	go func() {
		d.piLogin.retryPendingStops()
		close(retryDone)
	}()
	wstestutil.WaitSignal(t, "retryPendingStops acquires finalMu while stopHolder is blocked", retryDone)

	// Concurrent complete and cancel must release finalMu to wait on finalizedCh rather than
	// committing a slot or returning stale running state.
	var waitHits atomic.Int32
	bothWaiting := make(chan struct{})
	d.piLogin.onWaitFinalized = func() {
		if waitHits.Add(1) == 2 {
			close(bothWaiting)
		}
	}

	type httpRes struct {
		code int
		body string
	}
	completeCh := make(chan httpRes, 1)
	cancelCh := make(chan httpRes, 1)
	go func() {
		c, b := piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/login/complete", `{"attempt":"att-1"}`)
		completeCh <- httpRes{c, b}
	}()
	go func() {
		c, b := piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/login/cancel", `{"attempt":"att-1"}`)
		cancelCh <- httpRes{c, b}
	}()

	wstestutil.WaitSignal(t, "both complete and cancel entered finalizedCh wait", bothWaiting)

	// Even with concurrent complete/cancel waiting on finalizedCh, finalMu stays unblocked.
	retryDone2 := make(chan struct{})
	go func() {
		d.piLogin.retryPendingStops()
		close(retryDone2)
	}()
	wstestutil.WaitSignal(t, "retryPendingStops acquires finalMu with waiting complete/cancel", retryDone2)

	unblock()

	<-finalizeDone
	if finalizeSt.State != "cancelled" || finalizeSt.Reason != "user_cancel" {
		t.Fatalf("finalize status = %+v, want cancelled/user_cancel", finalizeSt)
	}
	compRes := <-completeCh
	if compRes.code != http.StatusConflict || !strings.Contains(compRes.body, "login_not_active") {
		t.Fatalf("concurrent complete = %d (%s), want 409 login_not_active", compRes.code, compRes.body)
	}
	cancRes := <-cancelCh
	if cancRes.code != http.StatusOK || !strings.Contains(cancRes.body, `"cancelled"`) {
		t.Fatalf("concurrent cancel = %d (%s), want 200 cancelled", cancRes.code, cancRes.body)
	}
	if _, ok := d.accountSlots.ResolveSlot(piRPCHarnessName, att.slotID); ok {
		t.Fatalf("concurrent complete committed slot %q during in-flight cancel", att.slotID)
	}
	if _, err := os.Stat(stagingDir); !os.IsNotExist(err) {
		t.Fatalf("staging dir %q remained after finalize: %v", stagingDir, err)
	}
	if host.stopCount() != 1 || !att.isHolderStopped() {
		t.Fatalf("unexpected stop state (calls=%d, stopped=%v)", host.stopCount(), att.isHolderStopped())
	}
}

func TestPiLoginQueuedChildExitSkipsReadyAndAddSlotWhenAlreadyFinalizing(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() {
		releaseOnce.Do(func() { close(release) })
	}

	d, att, host, _ := newPiLoginFinalizeFixture(t, func(string, int) error {
		enterOnce.Do(func() { close(entered) })
		<-release
		return nil
	})
	stagingDir, err := wscred.CreateManagedSlotDirUnder(d.dir, piRPCHarnessName, "slot-queued-exit")
	if err != nil {
		t.Fatal(err)
	}
	att.existing = false
	att.slotID = "slot-queued-exit"
	att.dir = stagingDir
	att.releaseTempDeny = wscred.RegisterTempSlotDir(stagingDir)

	var preflightCalls atomic.Int32
	d.slotAuthPreflight = func(string, string) error {
		preflightCalls.Add(1)
		return nil
	}

	type httpRes struct {
		code int
		body string
	}
	cancelDone := make(chan struct{})
	var cancRes httpRes
	go func() {
		defer close(cancelDone)
		c, b := piDoLocal(t, d, http.MethodPost, accountPrefix+"pi/login/cancel", `{"attempt":"att-1"}`)
		cancRes = httpRes{c, b}
	}()
	t.Cleanup(func() {
		unblock()
		<-cancelDone
	})

	wstestutil.WaitSignal(t, "cancel entered stopHolder", entered)

	// Simulate a queued handlePiLoginChildExit arriving after cancel claimed finalization
	// and released finalMu across stopHolder(). It must bail out without running
	// readiness checks or registering a dangling slot.
	exitDone := make(chan struct{})
	go func() {
		d.handlePiLoginChildExit(att)
		close(exitDone)
	}()
	wstestutil.WaitSignal(t, "queued child exit bails out while stopHolder is blocked", exitDone)

	if preflightCalls.Load() != 0 {
		t.Fatalf("queued child exit checked slot readiness during cancel (%d calls)", preflightCalls.Load())
	}
	if _, ok := d.accountSlots.ResolveSlot(piRPCHarnessName, att.slotID); ok {
		t.Fatalf("queued child exit committed dangling slot %q while cancel was finalizing", att.slotID)
	}

	unblock()

	<-cancelDone
	if cancRes.code != http.StatusOK || !strings.Contains(cancRes.body, `"cancelled"`) {
		t.Fatalf("cancel = %d (%s), want 200 cancelled", cancRes.code, cancRes.body)
	}
	if preflightCalls.Load() != 0 {
		t.Fatalf("unexpected readiness check after cancel (%d calls)", preflightCalls.Load())
	}
	if _, ok := d.accountSlots.ResolveSlot(piRPCHarnessName, att.slotID); ok {
		t.Fatalf("slot %q registered after cancel completed", att.slotID)
	}
	if _, err := os.Stat(stagingDir); !os.IsNotExist(err) {
		t.Fatalf("staging dir %q remained after cancel: %v", stagingDir, err)
	}
	if host.stopCount() != 1 || !att.isHolderStopped() {
		t.Fatalf("unexpected stop state (calls=%d, stopped=%v)", host.stopCount(), att.isHolderStopped())
	}
}

func TestPiLoginSweepOrphanLogsIncompleteCensusError(t *testing.T) {
	var logBuf bytes.Buffer
	meta1, _ := json.Marshal(piLoginHolderSession{Kind: piLoginHolderKind, Attempt: "a1", SlotID: "s1"})
	meta2, _ := json.Marshal(piLoginHolderSession{Kind: piLoginHolderKind, Attempt: "a2", SlotID: "s2"})
	host := &piLoginStopTestHost{
		listing: wsholder.Listing{
			Holders: []wsholder.Info{
				{ID: "gp-definite", Session: meta1},
				{ID: "gp-incomplete", Session: meta2},
			},
		},
		stopFn: func(id string, _ int) error {
			if id == "gp-incomplete" {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return wsholder.ErrUnknownHolder
		},
	}
	d := &Daemon{
		log:     &logBuf,
		holders: host,
	}
	d.sweepOrphanPiLoginHolders()
	out := logBuf.String()
	if !strings.Contains(out, "swept orphan pi-login holder gp-definite\n") {
		t.Fatalf("expected definite ErrUnknownHolder logged as swept, got:\n%s", out)
	}
	if !strings.Contains(out, "sweep orphan pi-login holder gp-incomplete: ") || strings.Contains(out, "swept orphan pi-login holder gp-incomplete") {
		t.Fatalf("expected ErrUnknownHolderIncomplete logged as error (not swept), got:\n%s", out)
	}
}
