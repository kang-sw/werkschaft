package wsdashboard

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Review-fix tests for the native Pi login: controller exclusion, SSE
// disconnect grace, process-tree kill, memory-first provider cache and the
// bridge-output hardening. A second fake Pi (WS_PI_NATIVE_HELPER2) covers
// scenarios the primary helper does not.

func TestPiNativeHelper2Process(t *testing.T) {
	scenario := os.Getenv("WS_PI_NATIVE_HELPER2")
	if scenario == "" {
		return
	}
	switch scenario {
	case "berr":
		piNativeHelperNotify(map[string]any{"type": "error", "code": "login_failed", "message": "sk-secret-123 upstream detail"})
		os.Exit(1)
	case "bigline":
		_, _ = os.Stdout.WriteString(strings.Repeat("a", 2<<20) + "\n")
		time.Sleep(time.Hour)
	case "sleep":
		time.Sleep(time.Hour)
	}
	os.Exit(0)
}

func (f *nativeFixture) useHelper2(scenario string) {
	f.d.piNative.command = func(cmd *exec.Cmd) {
		cmd.Args = []string{cmd.Path, "-test.run=^TestPiNativeHelper2Process$"}
		cmd.Env = append(cmd.Env, "WS_PI_NATIVE_HELPER2="+scenario)
	}
}

type piStubHost struct{ TerminalHost }

func waitNativeIdle(t *testing.T, f *nativeFixture, what string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for f.d.piNative.isRunning() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if f.d.piNative.isRunning() {
		t.Fatalf("native login still running: %s", what)
	}
}

// openNativeSSE opens the events stream and returns after its first (hello) event.
func openNativeSSE(t *testing.T, f *nativeFixture, attempt string) (closeFn func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, f.srv.URL+"/api/account/pi/native-login/events?attempt="+attempt, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	rd := bufio.NewReader(resp.Body)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			cancel()
			t.Fatalf("stream ended before hello: %v", err)
		}
		if strings.HasPrefix(line, "event: hello") {
			break
		}
	}
	var once bool
	closeFn = func() {
		if !once {
			once = true
			cancel()
			_ = resp.Body.Close()
		}
	}
	t.Cleanup(closeFn)
	return closeFn
}

func TestPiNativeBlocksPTYStartAndSlotRemoval(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.holders = piStubHost{}
	code, out := f.do(t, http.MethodPost, "pi/native-login/start", map[string]any{"provider": "openai", "method": "api_key", "label": "Work"})
	if code != http.StatusOK {
		t.Fatalf("native start = %d %v", code, out)
	}
	slotID := out["slot_id"].(string)

	if code, out := f.do(t, http.MethodPost, "pi/login/start", map[string]any{"label": "Other"}); code != http.StatusConflict || out["error"] != "login_in_progress" {
		t.Fatalf("PTY start during native login = %d %v", code, out)
	}
	if f.d.piLogin.isRunning() {
		t.Fatal("rejected PTY start leaked its starting flag")
	}
	if !f.d.piLoginBusyForSlot(piRPCHarnessName, slotID) {
		t.Fatal("slot not busy during native login")
	}
	if code, out := f.do(t, http.MethodPost, "slots/remove", map[string]any{"harness": piRPCHarnessName, "slot_id": slotID}); code != http.StatusConflict || out["error"] != "login_in_progress" {
		t.Fatalf("slot removal during native login = %d %v", code, out)
	}
	if f.d.piLoginBusyForSlot(piRPCHarnessName, "unrelated") {
		t.Fatal("an unrelated slot must not be busy during a native login")
	}
}

func TestPiNativeLogoutStartingBlocksPTYAndSlotRemoval(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "apikey", true)
	f.d.holders = piStubHost{}
	f.d.piNative.mu.Lock()
	f.d.piNative.starting = true // a logout one-shot has no attempt, only the flag
	f.d.piNative.mu.Unlock()
	if code, out := f.do(t, http.MethodPost, "pi/login/start", map[string]any{"label": "Other"}); code != http.StatusConflict || out["error"] != "login_in_progress" {
		t.Fatalf("PTY start during native logout = %d %v", code, out)
	}
	if !f.d.piLoginBusyForSlot(piRPCHarnessName, "any") {
		t.Fatal("slots must be busy while a native logout is starting")
	}
	f.d.piNative.mu.Lock()
	f.d.piNative.starting = false
	f.d.piNative.mu.Unlock()
}

func TestPiNativeLoginUnavailable(t *testing.T) {
	f := newNativeFixture(t, "apikey", false)
	for _, action := range []string{"pi/native-login/start", "pi/native-login/logout", "pi/login/start"} {
		body := map[string]any{"provider": "openai"}
		if action == "pi/native-login/start" {
			body["method"] = "oauth"
		}
		if code, out := f.do(t, http.MethodPost, action, body); code != http.StatusConflict || out["error"] != "runtime_not_installed" {
			t.Fatalf("%s with unavailable host = %d %v", action, code, out)
		}
	}
	if f.d.piNative.isRunning() || f.d.piLogin.isRunning() || len(f.managedDirs(t)) != 0 {
		t.Fatal("refused login or logout left an attempt or staging directory")
	}
}

func TestPiNativeNeverConnectedCancelsAfterGrace(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.piNative.disconnectGrace = 250 * time.Millisecond
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Idle"})
	waitNativeIdle(t, f, "no browser ever subscribed")
	att, _ := f.d.piNative.byID(attempt)
	if att == nil || attTerminal(att) != "cancelled" {
		t.Fatal("attempt missing or not cancelled")
	}
	if got := f.managedDirs(t); len(got) != 0 {
		t.Fatalf("staging dir leaked: %v", got)
	}
}

func TestPiNativeSSEDisconnectGraceCancels(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.piNative.disconnectGrace = 600 * time.Millisecond
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Tab"})
	closeSSE := openNativeSSE(t, f, attempt)
	time.Sleep(1200 * time.Millisecond) // longer than the grace: a live subscriber keeps it alive
	if !f.d.piNative.isRunning() {
		t.Fatal("attempt cancelled while a subscriber was connected")
	}
	closeSSE() // the tab goes away
	waitNativeIdle(t, f, "the last subscriber left")
	att, _ := f.d.piNative.byID(attempt)
	if att == nil || attTerminal(att) != "cancelled" {
		t.Fatal("attempt missing or not cancelled")
	}
	evs, _, _ := att.snapshotAfter(0)
	if last := evs[len(evs)-1]; last.Name != "cancelled" || !strings.Contains(string(last.Data), "disconnected") {
		t.Fatalf("terminal event = %s %s", last.Name, last.Data)
	}
}

func TestPiNativeSSEReconnectKeepsAttempt(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.piNative.disconnectGrace = 900 * time.Millisecond
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Flaky"})
	openNativeSSE(t, f, attempt)()
	closeSSE := openNativeSSE(t, f, attempt) // EventSource reconnect inside the grace window
	time.Sleep(1800 * time.Millisecond)
	if !f.d.piNative.isRunning() {
		t.Fatal("reconnect did not disarm the disconnect-grace timer")
	}
	closeSSE()
	waitNativeIdle(t, f, "second disconnect")
}

func TestPiNativeKillTreeSkipsExitedChild(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	spawn := func() (*exec.Cmd, <-chan struct{}) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPiNativeHelper2Process$")
		cmd.Env = append(os.Environ(), "WS_PI_NATIVE_HELPER2=sleep")
		configureSlotLoginCmd(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		dead := make(chan struct{})
		go func() { _ = cmd.Wait(); close(dead) }()
		return cmd, dead
	}
	cmd, dead := spawn()
	defer func() { killSlotLoginProcessTree(cmd); <-dead }()
	att := newPiNativeAttempt("x")
	att.cmd = cmd
	close(att.exited) // the attempt believes the child was reaped: no kill may be sent
	att.killTree()
	select {
	case <-dead:
		t.Fatal("killTree signalled a child that was already marked exited")
	case <-time.After(300 * time.Millisecond):
	}

	cmd2, dead2 := spawn()
	att2 := newPiNativeAttempt("y")
	att2.cmd = cmd2
	att2.killTree() // still running: it must be killed
	select {
	case <-dead2:
	case <-time.After(5 * time.Second):
		killSlotLoginProcessTree(cmd2)
		t.Fatal("killTree did not stop a running child")
	}
}

func TestPiNativeBridgeErrorMessageNotForwarded(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "apikey", true)
	f.useHelper2("berr")
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Err"})
	evs := until(t, f.events(t, attempt, ""), "error")
	last := evs[len(evs)-1]
	if strings.Contains(last.Raw, "sk-secret-123") || strings.Contains(last.Raw, "upstream") {
		t.Fatalf("raw bridge message leaked over SSE: %s", last.Raw)
	}
	if last.Data["code"] != "login_failed" || last.Data["message"] != "Sign-in failed." {
		t.Fatalf("error payload = %v", last.Data)
	}
}

func TestPiNativeOversizedBridgeLineFailsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "apikey", true)
	f.useHelper2("bigline")
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Big"})
	evs := until(t, f.events(t, attempt, ""), "error")
	if evs[len(evs)-1].Data["code"] != "login_failed" {
		t.Fatalf("terminal = %v", evs[len(evs)-1].Data)
	}
	waitNativeIdle(t, f, "oversized line")

	if err := readPiNativeFrames(strings.NewReader(strings.Repeat("b", piNativeMaxLine+10)+"\n"), nil); err == nil {
		t.Fatal("oversized line did not surface a scanner error")
	}
	if err := readPiNativeFrames(strings.NewReader("{}\n"), nil); err != nil {
		t.Fatalf("normal stream = %v", err)
	}
}

func TestPiNativeFinishedAttemptReleasedAfterRetention(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "links", true)
	f.d.piNative.lastRetain = 150 * time.Millisecond
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Ret"})
	att, _ := f.d.piNative.byID(attempt)
	until(t, f.events(t, attempt, ""), "done")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := f.d.piNative.byID(attempt); got == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got, _ := f.d.piNative.byID(attempt); got != nil {
		t.Fatal("finished attempt still reachable after the retention window")
	}
	if att != nil {
		att.mu.Lock()
		n := len(att.events)
		att.mu.Unlock()
		if n != 0 {
			t.Fatalf("sign-in events retained after the window: %d", n)
		}
	}
}

func TestPiNativeEnvAllowlistWindowsEssentials(t *testing.T) {
	for _, k := range []string{"SYSTEMDRIVE", "ALLUSERSPROFILE", "COMMONPROGRAMFILES", "SYSTEMROOT"} {
		if !piNativeEnvAllowed(k) {
			t.Errorf("%s must reach the bridge", k)
		}
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "AWS_SECRET_ACCESS_KEY", "DEEPSEEK_API_KEY"} {
		if piNativeEnvAllowed(k) {
			t.Errorf("%s must not reach the bridge", k)
		}
	}
}

func TestPiSlotProvidersMemoryFirst(t *testing.T) {
	var c piSlotProvidersCache
	dir := t.TempDir()
	if got := c.get(dir); got != nil {
		t.Fatalf("no auth.json: %v", got)
	}
	if c.readCount() != 1 {
		t.Fatalf("cold reads = %d", c.readCount())
	}
	piNativeHelperWriteAuth(dir, "openai", map[string]any{"type": "api_key", "key": "k"})
	for i := 0; i < 5; i++ {
		if got := c.get(dir); got != nil {
			t.Fatalf("steady-state poll re-read the disk: %v", got)
		}
	}
	if c.readCount() != 1 {
		t.Fatalf("steady-state polls read disk %d times", c.readCount())
	}
	c.invalidate(dir)
	got := c.get(dir)
	if len(got) != 1 || got[0].ID != "openai" || got[0].Name != piCatalogByID["openai"].Name || got[0].Name == "" {
		t.Fatalf("after invalidate = %+v", got)
	}
	// Removing the directory proves later calls neither stat nor read.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if got := c.get(dir); len(got) != 1 {
			t.Fatalf("memory-first get lost the list: %v", got)
		}
	}
	if c.readCount() != 2 {
		t.Fatalf("reads = %d, want 2", c.readCount())
	}
	c.invalidateAll()
	if got := c.get(dir); got != nil || c.readCount() != 3 {
		t.Fatalf("after invalidateAll: %v reads=%d", got, c.readCount())
	}
}

func TestPiNativeStatusBuildDoesNoDiskIO(t *testing.T) {
	f := newNativeFixture(t, "apikey", true)
	dir := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	piNativeHelperWriteAuth(dir, "openai", map[string]any{"type": "api_key", "key": "k"})
	if _, err := f.reg.AddSlot(wscred.AccountSlot{ID: "work", Harness: piRPCHarnessName, Label: "Work", ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
	piSlotProviders.invalidateAll()
	views := f.d.piSlotsWithProviders()
	base := piSlotProviders.readCount()
	var work []wscred.PiSlotProvider
	for _, v := range views {
		if v.ID == "work" {
			work = v.PiProviders
		}
	}
	if len(work) != 1 || work[0].Name != piCatalogByID["openai"].Name {
		t.Fatalf("work providers = %+v", work)
	}
	if err := os.RemoveAll(dir); err != nil { // a stat or read would now see no auth.json
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		f.d.piSlotsWithProviders()
	}
	if got := piSlotProviders.readCount(); got != base {
		t.Fatalf("repeated status builds read disk %d more times", got-base)
	}
	if v := f.d.piSlotsWithProviders(); len(v) == 0 {
		t.Fatal("no slot views")
	} else {
		for _, s := range v {
			if s.ID == "work" && len(s.PiProviders) != 1 {
				t.Fatalf("memory list lost: %+v", s.PiProviders)
			}
		}
	}
}

func attTerminal(att *piNativeAttempt) string {
	att.mu.Lock()
	defer att.mu.Unlock()
	return att.terminal
}
