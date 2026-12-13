package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeSupportChoicesHost struct {
	mu          sync.Mutex
	calls       []string
	invalidated []string
	entered     chan string
	release     chan struct{}
}

func (f *fakeSupportChoicesHost) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (f *fakeSupportChoicesHost) InvalidateChoices(harness string) {
	f.mu.Lock()
	f.invalidated = append(f.invalidated, harness)
	f.mu.Unlock()
}

func (f *fakeSupportChoicesHost) RefreshChoices(harness string) {
	if f.entered != nil {
		f.entered <- harness
	}
	if f.release != nil {
		<-f.release
	}
	f.mu.Lock()
	f.calls = append(f.calls, harness)
	f.mu.Unlock()
}

func (f *fakeSupportChoicesHost) refreshed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeSupportChoicesHost) invalidatedHarnesses() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.invalidated))
	copy(out, f.invalidated)
	return out
}

func waitSSEAccountChanged(t *testing.T, rail <-chan sseEvent, wantRev string) {
	t.Helper()
	wstestutil.WaitFor(t, 5*time.Second, "SSE account-changed rev="+wantRev, func() (bool, string) {
		for {
			select {
			case ev, ok := <-rail:
				if !ok {
					return false, "SSE channel closed"
				}
				if ev.name == "account-changed" && strings.Contains(ev.data, `"rev":`+wantRev) {
					return true, ""
				}
			default:
				return false, "waiting for rev=" + wantRev
			}
		}
	})
}

func waitEnteredHarness(t *testing.T, desc string, ch <-chan string) string {
	t.Helper()
	var got string
	wstestutil.WaitFor(t, 5*time.Second, desc, func() (bool, string) {
		select {
		case v := <-ch:
			got = v
			return true, ""
		default:
			return false, "waiting for RefreshChoices"
		}
	})
	return got
}

func TestAccountBinaryRescanAndSelectRefreshSupportChoices(t *testing.T) {
	sup := &fakeSupportChoicesHost{
		entered: make(chan string, 4),
		release: make(chan struct{}),
	}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Support = sup })
	f.d.accountRev.Store(0)

	claudeStatus := HarnessBinaryStatus{BinaryPath: "", BinarySource: "not_found"}
	codexStatus := HarnessBinaryStatus{BinaryPath: "/usr/bin/codex", BinarySource: "path"}
	claudeChanged := true
	selectedCodex := ""
	f.d.harnesses = HarnessTraitSet{
		"claude": {Binary: &HarnessBinaryTraits{
			Command: "claude",
			Status:  func() HarnessBinaryStatus { return claudeStatus },
			Rescan: func(context.Context) {
				if claudeChanged {
					claudeStatus = HarnessBinaryStatus{
						BinaryPath:   "/opt/homebrew/bin/claude",
						BinarySource: "path",
						Version:      "2.1.0",
						DiscoveredBinaries: []HarnessBinaryCandidate{
							{Path: "/opt/homebrew/bin/claude", Source: "path", Version: "2.1.0", Recommended: true},
						},
					}
				}
			},
		}},
		"codex": {Binary: &HarnessBinaryTraits{
			Command:  "codex",
			Status:   func() HarnessBinaryStatus { return codexStatus },
			Validate: func(string) error { return nil },
			Select: func(p string) error {
				selectedCodex = p
				codexStatus = HarnessBinaryStatus{ConfiguredOverride: p, BinaryPath: p, BinarySource: "explicit"}
				return nil
			},
			Rescan: func(context.Context) {},
		}},
	}

	rail := openSSE(t, f.base+"/rail/events")
	_, _ = collect(rail)

	// 1. Rescan discovers claude while codex is unchanged: InvalidateChoices
	// runs synchronously before account-changed, RefreshChoices runs
	// asynchronously only for "claude", and emits a follow-up account-changed
	// SSE event ONLY after RefreshChoices returns.
	var hookMu sync.Mutex
	var hookSeq []string
	f.d.accountChangedHook = func() {
		hookMu.Lock()
		hookSeq = append(hookSeq, strings.Join(sup.invalidatedHarnesses(), ","))
		hookMu.Unlock()
	}
	w := requestAccount(t, f.d, http.MethodPost, "harness-binary/rescan", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rescan=%d %s", w.Code, w.Body.String())
	}
	hookMu.Lock()
	hookSnap := append([]string(nil), hookSeq...)
	hookMu.Unlock()
	if len(hookSnap) == 0 || hookSnap[0] != "claude" {
		t.Fatalf("InvalidateChoices did not run synchronously before initial accountChanged: hooks=%v", hookSnap)
	}
	waitSSEAccountChanged(t, rail, "1")

	gotHarness := waitEnteredHarness(t, "RefreshChoices entered", sup.entered)
	if gotHarness != "claude" {
		t.Fatalf("RefreshChoices harness = %q, want claude", gotHarness)
	}
	select {
	case extra := <-sup.entered:
		t.Fatalf("unexpected extra RefreshChoices call for %q", extra)
	default:
	}
	if got := f.d.accountRev.Load(); got != 1 {
		t.Fatalf("accountRev before RefreshChoices completion = %d, want 1", got)
	}

	close(sup.release)
	waitSSEAccountChanged(t, rail, "2")
	if got := sup.refreshed(); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("refreshed = %v, want [claude]", got)
	}

	// 2. Rescan when no harness status changed must not refresh Support.
	claudeChanged = false
	sup.release = make(chan struct{})
	close(sup.release)
	w = requestAccount(t, f.d, http.MethodPost, "harness-binary/rescan", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("second rescan=%d %s", w.Code, w.Body.String())
	}
	waitSSEAccountChanged(t, rail, "3")
	if got := sup.refreshed(); len(got) != 1 {
		t.Fatalf("no-op rescan triggered RefreshChoices: %v", got)
	}

	// 3. Selecting a harness binary triggers RefreshChoices for that harness.
	w = requestAccount(t, f.d, http.MethodPost, "harness-binary/select", `{"harness":"codex","path":"/custom/codex"}`)
	if w.Code != http.StatusOK || selectedCodex != "/custom/codex" {
		t.Fatalf("select=%d %s selected=%q", w.Code, w.Body.String(), selectedCodex)
	}
	gotSelect := waitEnteredHarness(t, "RefreshChoices after select", sup.entered)
	if gotSelect != "codex" {
		t.Fatalf("select RefreshChoices = %q, want codex", gotSelect)
	}
	waitSSEAccountChanged(t, rail, "5")
}

func TestAccountSlotsAndHarnessAuthRefreshSupportChoices(t *testing.T) {
	sup := &fakeSupportChoicesHost{entered: make(chan string, 8)}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Support = sup })
	f.d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(f.d.dir, "auth", wscred.AccountSlotsFileName))
	t.Cleanup(f.d.accountSlots.Close)
	if runtime.GOOS != "windows" {
		planUsage, _, _ := fakeAgyEnv(t, "exit 0")
		f.d.planUsage = planUsage
		t.Cleanup(func() { planUsage.close(context.Background()) })
	} else {
		f.d.planUsage = newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
		t.Cleanup(func() { f.d.planUsage.close(context.Background()) })
	}

	if _, err := f.d.accountSlots.AddSlot(wscred.AccountSlot{
		ID: "work", Harness: "codex", Label: "Work", ConfigDir: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.accountSlots.AddSlot(wscred.AccountSlot{
		ID: "spare", Harness: "codex", Label: "Spare", ConfigDir: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}

	rail := openSSE(t, f.base+"/rail/events")
	_, _ = collect(rail)

	// 1. Harness-level slot switch triggers RefreshChoices("codex") + follow-up SSE.
	w := requestAccount(t, f.d, http.MethodPost, "slots/switch", `{"harness":"codex","slot_id":"work"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("slots/switch=%d %s", w.Code, w.Body.String())
	}
	if got := waitEnteredHarness(t, "RefreshChoices on switch", sup.entered); got != "codex" {
		t.Fatalf("switch RefreshChoices = %q, want codex", got)
	}
	waitSSEAccountChanged(t, rail, "2")

	// 2. Removing an inactive slot ("spare") must NOT refresh choices.
	w = requestAccount(t, f.d, http.MethodPost, "slots/remove", `{"harness":"codex","slot_id":"spare"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("slots/remove spare=%d %s", w.Code, w.Body.String())
	}
	waitSSEAccountChanged(t, rail, "3")
	select {
	case unexpected := <-sup.entered:
		t.Fatalf("removing inactive slot triggered RefreshChoices for %q", unexpected)
	default:
	}

	// 3. Removing the active slot ("work") falls back to default and refreshes codex.
	w = requestAccount(t, f.d, http.MethodPost, "slots/remove", `{"harness":"codex","slot_id":"work"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("slots/remove active=%d %s", w.Code, w.Body.String())
	}
	if got := waitEnteredHarness(t, "RefreshChoices on active remove", sup.entered); got != "codex" {
		t.Fatalf("active remove RefreshChoices = %q, want codex", got)
	}
	waitSSEAccountChanged(t, rail, "5")

	// 4. Published slot switch still refreshes choices even when switchErr != nil.
	if _, err := f.d.accountSlots.AddSlot(wscred.AccountSlot{
		ID: "scrubbed", Harness: "codex", Label: "Scrubbed", ConfigDir: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	f.d.setActiveSlotWithRevision = func(harness, slotID string) (uint64, bool, error) {
		return 11, true, errors.New("scrub warning")
	}
	w = requestAccount(t, f.d, http.MethodPost, "slots/switch", `{"harness":"codex","slot_id":"scrubbed"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("published switchErr=%d %s, want 503", w.Code, w.Body.String())
	}
	if got := waitEnteredHarness(t, "RefreshChoices on published switch with error", sup.entered); got != "codex" {
		t.Fatalf("published switchErr RefreshChoices = %q, want codex", got)
	}
	waitSSEAccountChanged(t, rail, "7")

	// 5. Harness auth reverify triggers RefreshChoices("agy") + follow-up SSE.
	if runtime.GOOS != "windows" {
		w = requestAccount(t, f.d, http.MethodPost, "harness-auth/reverify", `{"harness":"agy"}`)
		if w.Code != http.StatusAccepted {
			t.Fatalf("harness-auth/reverify=%d %s", w.Code, w.Body.String())
		}
		if got := waitEnteredHarness(t, "RefreshChoices on reverify", sup.entered); got != "agy" {
			t.Fatalf("reverify RefreshChoices = %q, want agy", got)
		}
		waitSSEAccountChanged(t, rail, "9")
	}
}

func TestAccountSlotSignInSuccessRefreshesSupportChoices(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess slot login")
	}
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake login runs on unix")
	}
	sup := &fakeSupportChoicesHost{entered: make(chan string, 4)}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Support = sup })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	f.d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(f.d.dir, "auth", wscred.AccountSlotsFileName))
	t.Cleanup(f.d.accountSlots.Close)
	t.Cleanup(f.d.slotSignIn.stop)
	f.d.openSystem = func(string) error { return nil }

	script := writeFakeSlotLoginScript(t, `
if [ -n "$CODEX_HOME" ]; then
  printf '{"tokens":{"access_token":"tok"}}\n' > "$CODEX_HOME/auth.json"
  exit 0
fi
exit 1
`)
	f.d.slotLoginCmd = func(harness string, mode wscred.SlotLoginMode) (string, []string, error) {
		return script, nil, nil
	}

	w := requestAccount(t, f.d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"codex","slot_id":"work","label":"Work","mode":"browser","activate":true}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("slots/sign-in/start=%d %s", w.Code, w.Body.String())
	}

	if got := waitEnteredHarness(t, "RefreshChoices after slot sign-in", sup.entered); got != "codex" {
		t.Fatalf("slot sign-in RefreshChoices = %q, want codex", got)
	}
	wstestutil.WaitFor(t, 5*time.Second, "slot sign-in status succeeded", func() (bool, string) {
		sw := requestAccount(t, f.d, http.MethodGet, "slots/sign-in/status", "")
		var st struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(sw.Body.Bytes(), &st)
		return st.State == "succeeded", st.State
	})
}
