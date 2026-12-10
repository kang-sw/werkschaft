package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHarnessAuthDefaultLoginEnv(t *testing.T) {
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			traits := HarnessTraits{PreserveDefaultLoginEnv: harness == "claude"}
			home := t.TempDir()
			userHome := func() (string, error) { return home, nil }
			builtin := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
				Harness: harness, Getenv: func(string) string { return "" }, UserHomeDir: userHome,
			})
			key := wscred.SlotConfigEnvKey(harness)
			for _, tc := range []struct {
				name, inherited, explicit, want string
			}{
				{name: "unset"},
				{name: "inherited_builtin", inherited: builtin},
				{name: "inherited_literal", inherited: builtin + string(filepath.Separator) + "."},
				{name: "inherited_other", inherited: filepath.Join(home, "other"), want: filepath.Join(home, "other")},
				{name: "explicit", inherited: filepath.Join(home, "ignored"), explicit: filepath.Join(home, "daemon"),
					want: filepath.Join(home, "daemon", filepath.Base(builtin))},
				{name: "explicit_builtin", inherited: filepath.Join(home, "ignored"), explicit: home},
			} {
				t.Run(tc.name, func(t *testing.T) {
					base := []string{"KEEP=value", key + "=" + tc.inherited}
					if tc.inherited == "" {
						base = base[:1]
					}
					original := append([]string(nil), base...)
					got := traits.defaultLoginEnv(harness, tc.explicit, base, func(k string) string {
						if k == key {
							return tc.inherited
						}
						return ""
					}, userHome)
					want := []string{"KEEP=value"}
					if tc.want != "" {
						want = append(want, key+"="+tc.want)
					}
					if harness == "claude" && tc.explicit == "" {
						want = original
					}
					if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(base, original) {
						t.Fatalf("env=%v want=%v; base mutated=%v", got, want, !reflect.DeepEqual(base, original))
					}
				})
			}
			t.Run("symlinked_builtin", func(t *testing.T) {
				if err := os.MkdirAll(builtin, 0o700); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(home, "alias")
				if err := os.Symlink(builtin, link); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				got := traits.defaultLoginEnv(harness, "", []string{key + "=" + link}, func(string) string { return link }, userHome)
				want := []string{}
				if harness == "claude" {
					want = []string{key + "=" + link}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("alias env=%v want=%v", got, want)
				}
			})
			t.Run("unresolved", func(t *testing.T) {
				got := traits.defaultLoginEnv(harness, "", []string{key + "=stale"}, func(string) string { return "" },
					func() (string, error) { return "", errors.New("no user home") })
				if harness == "claude" {
					if !reflect.DeepEqual(got, []string{key + "=stale"}) {
						t.Fatalf("inherited env was changed: %v", got)
					}
				} else if len(got) != 0 {
					t.Fatalf("unresolved home was not stripped: %v", got)
				}
			})
		})
	}
}

func newDefaultHarnessAuthDaemon(t *testing.T) *Daemon {
	t.Helper()
	d := newSlotReauthDaemon(t)
	d.harnesses = HarnessTraitSet{
		"claude": {Binary: &HarnessBinaryTraits{}},
		"codex":  {Binary: &HarnessBinaryTraits{}},
	}
	t.Cleanup(func() {
		d.harnessAuth.stop()
		d.slotSignIn.stop()
		wstestutil.Wait(t, "both login processes reaped", func() (bool, string) {
			d.slotSignIn.mu.Lock()
			defer d.slotSignIn.mu.Unlock()
			d.harnessAuth.mu.Lock()
			defer d.harnessAuth.mu.Unlock()
			return d.slotSignIn.cancel == nil && d.harnessAuth.cancel == nil, "login cancellation pending"
		})
		// Fresh slot cleanup follows clearing cancel; join it before TempDir removal.
		if st := d.slotSignIn.status(); st.SlotID != "" && st.State != "succeeded" {
			dir := filepath.Join(d.dir, "slots", st.Harness, st.SlotID)
			wstestutil.Wait(t, "slot staging cleanup", func() (bool, string) {
				_, err := os.Stat(dir)
				return os.IsNotExist(err), fmt.Sprint(err)
			})
		}
	})
	return d
}

func waitDefaultHarnessAuth(t *testing.T, d *Daemon, what string, ready func(harnessAuthSignInStatus) bool) harnessAuthSignInStatus {
	t.Helper()
	var st harnessAuthSignInStatus
	wstestutil.Wait(t, what, func() (bool, string) {
		w := requestAccount(t, d, http.MethodGet, "harness-auth/status", "")
		var payload struct {
			Providers []harnessAuthSnapshot   `json:"providers"`
			SignIn    harnessAuthSignInStatus `json:"sign_in"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			return false, err.Error()
		}
		st = payload.SignIn
		for _, p := range payload.Providers {
			// Provider and global status are read separately; retry if the
			// process advanced between them.
			if p.Harness == st.Harness && p.SignIn != st {
				return false, "provider and global status advancing"
			}
		}
		return ready(st), fmt.Sprintf("%+v", st)
	})
	return st
}

func startDefaultHarnessAuth(t *testing.T, d *Daemon, harness, mode string, copyOnly bool) harnessAuthSignInStatus {
	t.Helper()
	w := requestAccount(t, d, http.MethodPost, "harness-auth/start",
		fmt.Sprintf(`{"harness":%q,"mode":%q,"copy_only":%v}`, harness, mode, copyOnly))
	if w.Code != http.StatusAccepted {
		t.Fatalf("start=%d %s", w.Code, w.Body)
	}
	var st harnessAuthSignInStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	wantMode := mode
	if wantMode == "" {
		wantMode = "browser"
	}
	if st.Mode != wantMode || st.Harness != harness || st.Attempt == "" {
		t.Fatalf("start status=%+v", st)
	}
	return st
}

func assertDefaultHarnessAuthCleared(t *testing.T, st harnessAuthSignInStatus) {
	t.Helper()
	if st.AuthorizeURL != "" || st.VerifyURL != "" || st.UserCode != "" ||
		st.CallbackReady || st.StdinReady || st.BrowserError {
		t.Fatalf("terminal auth fields retained: %+v", st)
	}
}

func TestHarnessAuthDefaultProviders(t *testing.T) {
	d := authFixture(t)
	d.harnesses = HarnessTraitSet{
		"claude": {Binary: &HarnessBinaryTraits{}}, "codex": {Binary: &HarnessBinaryTraits{}},
		"pi": {Binary: &HarnessBinaryTraits{}}, "agy": {Binary: &HarnessBinaryTraits{}},
	}
	providers := d.harnessAuthProviders()
	if len(providers) != 2 || providers[0].harness != "claude" || providers[1].harness != "codex" {
		t.Fatalf("nil plan usage providers=%+v", providers)
	}
	for _, p := range providers {
		want := harnessAuthSnapshot{Harness: p.harness, Label: p.harness}
		if got := p.state(); !reflect.DeepEqual(got, want) || p.clearHoldAndReverify != nil ||
			p.signInBlocked != nil || p.opensAuthorizeURL {
			t.Fatalf("default provider contract=%+v state=%+v", p, got)
		}
		w := requestAccount(t, d, http.MethodPost, "harness-auth/reverify", fmt.Sprintf(`{"harness":%q}`, p.harness))
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "cli_unavailable") {
			t.Fatalf("reverify=%d %s", w.Code, w.Body)
		}
	}
	d.planUsage = newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	t.Cleanup(func() { d.planUsage.close(context.Background()) })
	providers = d.harnessAuthProviders()
	if len(providers) != 3 || providers[0].harness != "agy" || providers[1].harness != "claude" || providers[2].harness != "codex" {
		t.Fatalf("plan usage provider order=%+v", providers)
	}
	d.harnesses = nil
	if got := d.harnessAuthProviders(); len(got) != 1 || got[0].harness != "agy" {
		t.Fatalf("unregistered CLI providers=%+v", got)
	}
}

func TestHarnessAuthDefaultBrowserCallbackSuccessAndCancel(t *testing.T) {
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			d := newDefaultHarnessAuthDaemon(t)
			var opened atomic.Int32
			d.openSystem = func(string) error { opened.Add(1); return nil }
			slot, err := d.accountSlots.AddSlot(wscred.AccountSlot{
				ID: "work", Harness: harness, Label: "Work", Managed: true, ConfigDir: t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := d.accountSlots.SetActive(harness, slot.ID); err != nil {
				t.Fatal(err)
			}
			registryPath := filepath.Join(d.dir, "auth", wscred.AccountSlotsFileName)
			before, err := os.ReadFile(registryPath)
			if err != nil {
				t.Fatal(err)
			}
			callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("code") != "fixture" {
					t.Error("callback query missing")
				}
				d.harnessAuth.mu.Lock()
				stdin := d.harnessAuth.stdin
				d.harnessAuth.mu.Unlock()
				d.harnessAuth.stdinMu.Lock()
				_, err := io.WriteString(stdin, "approved\n")
				d.harnessAuth.stdinMu.Unlock()
				if err != nil {
					t.Errorf("callback stdin: %v", err)
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(callback.Close)
			u, _ := url.Parse(callback.URL)
			argsFile := filepath.Join(t.TempDir(), "args")
			script := writeFakeSlotLoginScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %s
echo "https://auth.example/authorize?redirect_uri=http%%3A%%2F%%2Flocalhost%%3A%s%%2Fcallback"
IFS= read -r approval || exit 1
exit 0
`, shellQuote(argsFile), u.Port()))
			// Exercise the real resolver and its pre-args, rather than the hook.
			d.harnesses[harness].Binary.Launch = func() (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			started := startDefaultHarnessAuth(t, d, harness, "", false)
			st := waitDefaultHarnessAuth(t, d, "browser callback ready", func(s harnessAuthSignInStatus) bool {
				return s.StdinReady && s.CallbackReady && s.AuthorizeURL != ""
			})
			if st.Mode != "browser" {
				t.Fatalf("browser status=%+v", st)
			}
			w := requestAccount(t, d, http.MethodPost, "harness-auth/complete",
				fmt.Sprintf(`{"attempt":%q,"input":%q}`, started.Attempt, callback.URL+"/callback?code=fixture"))
			if w.Code != http.StatusAccepted {
				t.Fatalf("complete=%d %s", w.Code, w.Body)
			}
			st = waitDefaultHarnessAuth(t, d, "default login success", func(s harnessAuthSignInStatus) bool { return s.State == "succeeded" })
			assertDefaultHarnessAuthCleared(t, st)
			wstestutil.Wait(t, "account changed after default login", func() (bool, string) { return d.accountRev.Load() > 0, "no notification" })
			after, err := os.ReadFile(registryPath)
			if err != nil || !bytes.Equal(before, after) || d.accountSlots.ActiveSlot(harness).ID != slot.ID ||
				len(d.accountSlots.Slots(harness)) != 2 {
				t.Fatalf("default login changed slot registry: err=%v", err)
			}
			_, wantArgs, _, _ := wscred.SlotLoginCommandSpec(harness, wscred.SlotLoginModeBrowser)
			gotArgs, err := os.ReadFile(argsFile)
			if err != nil || string(gotArgs) != strings.Join(wantArgs, "\n")+"\n" {
				t.Fatalf("CLI args=%q want=%v err=%v", gotArgs, wantArgs, err)
			}
			started = startDefaultHarnessAuth(t, d, harness, "browser", false)
			waitDefaultHarnessAuth(t, d, "second login ready", func(s harnessAuthSignInStatus) bool { return s.AuthorizeURL != "" })
			w = requestAccount(t, d, http.MethodPost, "harness-auth/cancel", fmt.Sprintf(`{"attempt":%q}`, started.Attempt))
			if w.Code != http.StatusAccepted {
				t.Fatalf("cancel=%d %s", w.Code, w.Body)
			}
			st = waitDefaultHarnessAuth(t, d, "default login cancelled", func(s harnessAuthSignInStatus) bool { return s.State == "cancelled" })
			assertDefaultHarnessAuthCleared(t, st)
			// Completion joins both output scanners, proving all printed URLs
			// were processed before this negative browser-open assertion.
			if opened.Load() != 0 {
				t.Fatalf("daemon opened a CLI browser login %d times", opened.Load())
			}
		})
	}
}

func TestHarnessAuthDefaultDeviceModeAndHook(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		copyOnly, browserFailure bool
	}{
		{name: "open"}, {name: "copy_only", copyOnly: true}, {name: "browser_failure", browserFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDefaultHarnessAuthDaemon(t)
			const verifyURL = "https://auth.openai.com/codex/device"
			var opened atomic.Int32
			d.openSystem = func(target string) error {
				if target != verifyURL {
					t.Errorf("opened %q, want verify URL", target)
				}
				opened.Add(1)
				if tc.browserFailure {
					return errors.New("browser unavailable")
				}
				return nil
			}
			capture := filepath.Join(t.TempDir(), "mode")
			script := writeFakeSlotLoginScript(t, fmt.Sprintf(`
printf '%%s' "$1" > %s
echo "https://auth.example/authorize"
echo "%s"
echo "ABCD-56789"
echo "%s"
IFS= read -r approval || exit 1
`, shellQuote(capture), verifyURL, verifyURL))
			d.harnessAuthCmd = func(harness string, mode wscred.SlotLoginMode) (string, []string, error) {
				if harness != "codex" {
					return "", nil, errors.New("wrong harness")
				}
				return "/bin/sh", []string{script, string(mode)}, nil
			}
			started := startDefaultHarnessAuth(t, d, "codex", "device_auth", tc.copyOnly)
			waitDefaultHarnessAuth(t, d, "device fields and browser result", func(s harnessAuthSignInStatus) bool {
				return s.VerifyURL == verifyURL && s.UserCode == "ABCD-56789" && s.StdinReady &&
					s.BrowserError == tc.browserFailure && (tc.copyOnly || opened.Load() == 1)
			})
			for _, input := range []string{"pasted-code", "http://localhost:1455/callback?code=fixture"} {
				w := requestAccount(t, d, http.MethodPost, "harness-auth/complete",
					fmt.Sprintf(`{"attempt":%q,"input":%q}`, started.Attempt, input))
				if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "callback_not_ready") {
					t.Fatalf("device paste=%d %s", w.Code, w.Body)
				}
			}
			// Simulate external approval through the fake CLI's pipe.
			d.harnessAuth.mu.Lock()
			stdin := d.harnessAuth.stdin
			d.harnessAuth.mu.Unlock()
			d.harnessAuth.stdinMu.Lock()
			_, err := io.WriteString(stdin, "approved\n")
			d.harnessAuth.stdinMu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			st := waitDefaultHarnessAuth(t, d, "device success", func(s harnessAuthSignInStatus) bool { return s.State == "succeeded" })
			assertDefaultHarnessAuthCleared(t, st)
			wstestutil.Wait(t, "device account changed", func() (bool, string) { return d.accountRev.Load() > 0, "no notification" })
			wantOpen := int32(1)
			if tc.copyOnly {
				wantOpen = 0
			}
			if opened.Load() != wantOpen {
				t.Fatalf("browser launches=%d want=%d", opened.Load(), wantOpen)
			}
			gotMode, err := os.ReadFile(capture)
			if err != nil || string(gotMode) != "device_auth" {
				t.Fatalf("hook CLI mode=%q err=%v", gotMode, err)
			}
			started = startDefaultHarnessAuth(t, d, "codex", "browser", true)
			waitDefaultHarnessAuth(t, d, "mode-aware browser hook ready", func(s harnessAuthSignInStatus) bool { return s.UserCode != "" })
			gotMode, err = os.ReadFile(capture)
			if err != nil || string(gotMode) != "browser" {
				t.Fatalf("hook browser mode=%q err=%v", gotMode, err)
			}
			w := requestAccount(t, d, http.MethodPost, "harness-auth/cancel", fmt.Sprintf(`{"attempt":%q}`, started.Attempt))
			if w.Code != http.StatusAccepted {
				t.Fatalf("cancel=%d %s", w.Code, w.Body)
			}
			assertDefaultHarnessAuthCleared(t, waitDefaultHarnessAuth(t, d, "mode hook cancelled", func(s harnessAuthSignInStatus) bool { return s.State == "cancelled" }))
		})
	}
}

func TestHarnessAuthDefaultHookLoginEnvironment(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit_%v", explicit), func(t *testing.T) {
			d := newDefaultHarnessAuthDaemon(t)
			inherited := t.TempDir()
			t.Setenv("CODEX_HOME", inherited)
			wantHome := inherited
			if explicit {
				home := t.TempDir()
				d.planUsage = newTestPlanUsageStore(t.TempDir(), home, func(string) string { return "" })
				d.planUsage.explicitHome = home
				t.Cleanup(func() { d.planUsage.close(context.Background()) })
				wantHome = filepath.Join(home, ".codex")
			}
			slot, err := d.accountSlots.AddSlot(wscred.AccountSlot{
				ID: "work", Harness: "codex", ConfigDir: t.TempDir(), Managed: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := d.accountSlots.SetActive("codex", slot.ID); err != nil {
				t.Fatal(err)
			}
			capture := filepath.Join(t.TempDir(), "env")
			script := writeFakeSlotLoginScript(t, fmt.Sprintf(`
printf '%%s\n%%s' "$CODEX_HOME" "$BINARY_ENV" > %s
exit 0
`, shellQuote(capture)))
			d.harnessAuthCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			d.harnesses["codex"].Binary.Environment = func(env []string) []string {
				return replaceEnvVar(env, "BINARY_ENV", "applied")
			}
			startDefaultHarnessAuth(t, d, "codex", "", true)
			waitDefaultHarnessAuth(t, d, "hook environment login success", func(s harnessAuthSignInStatus) bool { return s.State == "succeeded" })
			wstestutil.Wait(t, "hook environment account changed", func() (bool, string) { return d.accountRev.Load() > 0, "no notification" })
			got, err := os.ReadFile(capture)
			if err != nil || string(got) != wantHome+"\napplied" {
				t.Fatalf("hook env=%q want=%q err=%v", got, wantHome+"\napplied", err)
			}
		})
	}
}

func TestHarnessAuthDefaultRejectsInvalidMode(t *testing.T) {
	d := newDefaultHarnessAuthDaemon(t)
	d.planUsage = newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	t.Cleanup(func() { d.planUsage.close(context.Background()) })
	d.harnessAuthCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		t.Error("invalid mode resolved command")
		return "", nil, errors.New("unexpected")
	}
	for _, tc := range []struct{ harness, mode string }{
		{"claude", "device_auth"}, {"codex", "bogus"}, {"agy", "device_auth"},
	} {
		w := requestAccount(t, d, http.MethodPost, "harness-auth/start",
			fmt.Sprintf(`{"harness":%q,"mode":%q}`, tc.harness, tc.mode))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "harness_auth_unsupported") {
			t.Fatalf("%s/%s=%d %s", tc.harness, tc.mode, w.Code, w.Body)
		}
	}
}

func TestHarnessAuthAndSlotSignInExclusion(t *testing.T) {
	for _, first := range []string{"harness-auth/start", "slots/sign-in/start"} {
		t.Run(first, func(t *testing.T) {
			d := newDefaultHarnessAuthDaemon(t)
			// Keep the CLI alive so cancel stays armed through the opposing check.
			script := writeFakeSlotLoginScript(t, "IFS= read -r approval")
			hook := func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			d.harnessAuthCmd, d.slotLoginCmd = hook, hook
			w := requestAccount(t, d, http.MethodPost, first, defaultLoginStartBody(first))
			if w.Code != http.StatusAccepted {
				t.Fatalf("first=%d %s", w.Code, w.Body)
			}
			for _, route := range []string{"harness-auth/start", "slots/sign-in/start"} {
				w := requestAccount(t, d, http.MethodPost, route, defaultLoginStartBody(route))
				if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "sign_in_in_progress") {
					t.Fatalf("second %s=%d %s", route, w.Code, w.Body)
				}
			}
		})
	}
}

func TestHarnessAuthAndSlotSignInConcurrentStart(t *testing.T) {
	for iteration := 0; iteration < 6; iteration++ {
		t.Run(fmt.Sprint(iteration), func(t *testing.T) {
			d := newDefaultHarnessAuthDaemon(t)
			script := writeFakeSlotLoginScript(t, "IFS= read -r approval")
			// Both routes reach command resolution before either may proceed.
			entered := make(chan struct{}, 2)
			release := make(chan struct{})
			results := make(chan *httptest.ResponseRecorder, 2)
			var responses []*httptest.ResponseRecorder
			collect := func() (bool, string) {
				select {
				case w := <-results:
					responses = append(responses, w)
				default:
				}
				return len(responses) == 2, fmt.Sprintf("%d responses", len(responses))
			}
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
				wstestutil.Wait(t, "join both start requests", collect)
			})
			hook := func(string, wscred.SlotLoginMode) (string, []string, error) {
				entered <- struct{}{}
				<-release
				return "/bin/sh", []string{script}, nil
			}
			d.harnessAuthCmd, d.slotLoginCmd = hook, hook
			start := make(chan struct{})
			for _, route := range []string{"harness-auth/start", "slots/sign-in/start"} {
				go func() {
					<-start
					results <- requestAccount(t, d, http.MethodPost, route, defaultLoginStartBody(route))
				}()
			}
			close(start)
			wstestutil.WaitSignal(t, "first start at command barrier", entered)
			wstestutil.WaitSignal(t, "second start at command barrier", entered)
			close(release)
			wstestutil.Wait(t, "both start responses", collect)
			accepted, rejected := 0, 0
			for _, w := range responses {
				switch w.Code {
				case http.StatusAccepted:
					accepted++
				case http.StatusConflict:
					if !strings.Contains(w.Body.String(), "sign_in_in_progress") {
						t.Fatalf("wrong conflict=%s", w.Body)
					}
					rejected++
				default:
					t.Fatalf("unexpected response=%d %s", w.Code, w.Body)
				}
			}
			d.slotSignIn.mu.Lock()
			d.harnessAuth.mu.Lock()
			armed := 0
			if d.slotSignIn.cancel != nil {
				armed++
			}
			if d.harnessAuth.cancel != nil {
				armed++
			}
			d.harnessAuth.mu.Unlock()
			d.slotSignIn.mu.Unlock()
			if accepted != 1 || rejected != 1 || armed != 1 {
				t.Fatalf("accepted=%d rejected=%d armed=%d", accepted, rejected, armed)
			}
		})
	}
}

func TestAccountSlotSignInDefaultRemainsInvalid(t *testing.T) {
	d := newDefaultHarnessAuthDaemon(t)
	for _, harness := range []string{"claude", "codex", "agy"} {
		for _, reauth := range []bool{false, true} {
			w := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
				fmt.Sprintf(`{"harness":%q,"slot_id":"default","reauth":%v}`, harness, reauth))
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_slot_id") {
				t.Fatalf("%s reauth=%v: %d %s", harness, reauth, w.Code, w.Body)
			}
		}
	}
}

// The auth route rejects unknown request fields, while the slot route needs
// a distinct managed slot ID.
func defaultLoginStartBody(route string) string {
	if route == "slots/sign-in/start" {
		return `{"harness":"codex","slot_id":"work","copy_only":true}`
	}
	return `{"harness":"codex","copy_only":true}`
}
