package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/text/unicode/norm"
)

// fileBackedFakeKeychain stores synthetic Keychain items in a temp JSON file so
// child login helper scripts spawned by runSlotSignIn can read/write/delete
// entries for CLAUDE_CONFIG_DIR without touching the host's real macOS Keychain.
type fileBackedFakeKeychain struct {
	mu                     sync.Mutex
	path                   string
	afterRead              func(string)
	beforeWriteIfMissing   func()
	beforeWriteIfUnchanged func()
}

func newFileBackedFakeKeychain(t *testing.T) *fileBackedFakeKeychain {
	t.Helper()
	fk := &fileBackedFakeKeychain{path: filepath.Join(t.TempDir(), "fake-keychain.json")}
	if err := os.WriteFile(fk.path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wscred.SetClaudeKeychainForTest(fk))
	return fk
}

func (f *fileBackedFakeKeychain) loadLocked() map[string]string {
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return map[string]string{}
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]string{}
	}
	return m
}

func (f *fileBackedFakeKeychain) saveLocked(m map[string]string) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(f.path, raw, 0o600)
}

func (f *fileBackedFakeKeychain) Read(service string) ([]byte, error) {
	f.mu.Lock()
	m := f.loadLocked()
	v, ok := m[service]
	var out []byte
	if ok {
		out = []byte(v)
	}
	afterRead := f.afterRead
	f.mu.Unlock()
	if afterRead != nil {
		afterRead(service)
	}
	if !ok {
		return nil, fs.ErrNotExist
	}
	return out, nil
}

func (f *fileBackedFakeKeychain) Write(service string, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.loadLocked()
	m[service] = string(payload)
	return f.saveLocked(m)
}

func (f *fileBackedFakeKeychain) WriteIfMissing(service string, payload []byte) error {
	if f.beforeWriteIfMissing != nil {
		f.beforeWriteIfMissing()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.loadLocked()
	if _, ok := m[service]; ok {
		return fs.ErrExist
	}
	m[service] = string(payload)
	return f.saveLocked(m)
}

func (f *fileBackedFakeKeychain) WriteIfUnchanged(service string, expected, payload []byte) error {
	if f.beforeWriteIfUnchanged != nil {
		f.beforeWriteIfUnchanged()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.loadLocked()
	if current, ok := m[service]; !ok || current != string(expected) {
		return fs.ErrExist
	}
	m[service] = string(payload)
	return f.saveLocked(m)
}

func (f *fileBackedFakeKeychain) Delete(service string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.loadLocked()
	if _, ok := m[service]; !ok {
		return fs.ErrNotExist
	}
	delete(m, service)
	return f.saveLocked(m)
}

func (f *fileBackedFakeKeychain) hasService(svc string) bool {
	_, err := f.Read(svc)
	return err == nil
}

func TestClaudeKeychainSlotAddReauthUsageAndRemoveEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake claude login runs on unix")
	}

	fk := newFileBackedFakeKeychain(t)
	// Seed default unsuffixed entry to verify it is never read or deleted by named slot flows.
	if err := fk.Write(wscred.ClaudeKeychainServicePrefix, []byte(`{"claudeAiOauth":{"accessToken":"default-tok"}}`)); err != nil {
		t.Fatal(err)
	}

	d := newSlotReauthDaemon(t)
	home := t.TempDir()
	d.planUsage = newTestPlanUsageStore(t.TempDir(), home, func(string) string { return "" })
	d.planUsage.accountSlots = d.accountSlots
	t.Cleanup(func() { d.planUsage.close(context.Background()) })

	// Helper command for shell script to mutate fk.path using CLAUDE_CONFIG_DIR.
	writeKCScript := func(payload string) string {
		// Derive "Claude Code-credentials-" + sha256(NFC(CLAUDE_CONFIG_DIR))[:8] in Go
		// via known managed dir so test does not depend on python3/shasum binaries.
		slotDir := filepath.Join(d.dir, "slots", "claude", "kc-work")
		svc := wscred.ClaudeKeychainServiceName(slotDir)
		// Verify our test uses the exact expected prefix+8hex formula.
		sum := sha256.Sum256([]byte(norm.NFC.String(slotDir)))
		if want := "Claude Code-credentials-" + hex.EncodeToString(sum[:4]); svc != want {
			t.Fatalf("svc = %q, want %q", svc, want)
		}
		tmpOut, err := json.Marshal(map[string]string{
			wscred.ClaudeKeychainServicePrefix: `{"claudeAiOauth":{"accessToken":"default-tok"}}`,
			svc:                                payload,
		})
		if err != nil {
			t.Fatal(err)
		}
		return writeFakeSlotLoginScript(t, fmt.Sprintf(`
if [ -z "$CLAUDE_CONFIG_DIR" ]; then exit 1; fi
printf '%%s' %s > %s
`, shellQuote(string(tmpOut)), shellQuote(fk.path)))
	}

	// Step 1: Add a brand-new Keychain-only Claude slot (no .credentials.json written).
	payloadV1 := `{"claudeAiOauth":{"accessToken":"fixture-kc-v1","refreshToken":"fixture-ref-v1","subscriptionType":"max"}}`
	addScript := writeKCScript(payloadV1)
	d.slotLoginCmd = func(harness string, _ wscred.SlotLoginMode) (string, []string, error) {
		if harness != "claude" {
			return "", nil, fmt.Errorf("unexpected harness %s", harness)
		}
		return "/bin/sh", []string{addScript}, nil
	}

	wStart := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"claude","slot_id":"kc-work","label":"KC Work","mode":"browser","activate":true,"copy_only":true}`)
	if wStart.Code != http.StatusAccepted {
		t.Fatalf("add start = %d %s", wStart.Code, wStart.Body.String())
	}
	stAdd := waitSlotReauth(t, d, "keychain add succeeded", func(s accountSlotSignInStatus) bool {
		return s.State == "succeeded" || s.State == "failed"
	})
	if stAdd.State != "succeeded" {
		t.Fatalf("keychain add status = %+v", stAdd)
	}

	slot, ok := d.accountSlots.ResolveSlot("claude", "kc-work")
	if !ok {
		t.Fatal("kc-work slot not registered")
	}
	if _, err := os.Stat(filepath.Join(slot.ConfigDir, ".credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("expected no .credentials.json file for Keychain-only slot, got err=%v", err)
	}
	if !wscred.SlotAuthReady("claude", slot.ConfigDir) {
		t.Fatal("newly added Keychain-only Claude slot is not auth-ready")
	}
	if got := d.accountSlots.ActiveSlot("claude").ID; got != "kc-work" {
		t.Fatalf("active claude slot = %q, want kc-work", got)
	}
	if plan, _ := d.planUsage.detect(); plan != "max" {
		t.Fatalf("planUsage.detect() for active Keychain-backed Claude slot = %q, want max", plan)
	}

	// Step 2: Re-auth exiting 0 WITHOUT changing Keychain credentials -> rejected as auth_not_ready.
	unchangedScript := writeFakeSlotLoginScript(t, `exit 0`)
	d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "/bin/sh", []string{unchangedScript}, nil
	}
	wReauthSame := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"claude","slot_id":"kc-work","mode":"browser","reauth":true,"copy_only":true}`)
	if wReauthSame.Code != http.StatusAccepted {
		t.Fatalf("reauth unchanged start = %d %s", wReauthSame.Code, wReauthSame.Body.String())
	}
	stSame := waitSlotReauth(t, d, "unchanged reauth failed", func(s accountSlotSignInStatus) bool {
		return s.State == "succeeded" || s.State == "failed"
	})
	if stSame.State != "failed" || stSame.Reason != "auth_not_ready" {
		t.Fatalf("unchanged Keychain reauth status = %+v, want failed/auth_not_ready", stSame)
	}
	svc := wscred.ClaudeKeychainServiceName(slot.ConfigDir)
	if raw, err := fk.Read(svc); err != nil || string(raw) != payloadV1 {
		t.Fatalf("unchanged Keychain reauth altered stored item: got=%q err=%v", string(raw), err)
	}

	// Step 3: Failed re-auth that damages/deletes the Keychain entry -> restores original payloadV1.
	damagedMapJSON, err := json.Marshal(map[string]string{
		wscred.ClaudeKeychainServicePrefix: `{"claudeAiOauth":{"accessToken":"default-tok"}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	damageScript := writeFakeSlotLoginScript(t, fmt.Sprintf(`
printf '%%s' %s > %s
exit 1
`, shellQuote(string(damagedMapJSON)), shellQuote(fk.path)))
	d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "/bin/sh", []string{damageScript}, nil
	}
	wReauthDmg := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"claude","slot_id":"kc-work","mode":"browser","reauth":true,"copy_only":true}`)
	if wReauthDmg.Code != http.StatusAccepted {
		t.Fatalf("reauth damage start = %d %s", wReauthDmg.Code, wReauthDmg.Body.String())
	}
	stDmg := waitSlotReauth(t, d, "damaged reauth failed", func(s accountSlotSignInStatus) bool {
		return s.State == "succeeded" || s.State == "failed"
	})
	if stDmg.State != "failed" || stDmg.Reason != "login_failed" {
		t.Fatalf("damaged reauth status = %+v, want failed/login_failed", stDmg)
	}
	if raw, err := fk.Read(svc); err != nil || string(raw) != payloadV1 {
		t.Fatalf("damaged Keychain credential was not restored: got=%q err=%v", string(raw), err)
	}

	// Step 3b: A valid external rotation arriving between the failed readiness
	// check and restore publication must win the failed re-auth recovery.
	latePayload := `{"claudeAiOauth":{"accessToken":"fixture-kc-late","refreshToken":"fixture-ref-late","subscriptionType":"pro"}}`
	var lateRotationErr error
	fk.beforeWriteIfMissing = func() {
		lateRotationErr = fk.Write(svc, []byte(latePayload))
	}
	wReauthLate := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"claude","slot_id":"kc-work","mode":"browser","reauth":true,"copy_only":true}`)
	if wReauthLate.Code != http.StatusAccepted {
		t.Fatalf("reauth late-rotation start = %d %s", wReauthLate.Code, wReauthLate.Body.String())
	}
	stLate := waitSlotReauth(t, d, "late Keychain rotation reauth failed", func(s accountSlotSignInStatus) bool {
		return s.State == "succeeded" || s.State == "failed"
	})
	fk.beforeWriteIfMissing = nil
	if lateRotationErr != nil {
		t.Fatalf("late Keychain rotation: %v", lateRotationErr)
	}
	if stLate.State != "failed" || stLate.Reason != "login_failed" {
		t.Fatalf("late-rotation reauth status = %+v, want failed/login_failed", stLate)
	}
	if raw, err := fk.Read(svc); err != nil || string(raw) != latePayload {
		t.Fatalf("late Keychain rotation was overwritten: got=%q err=%v", string(raw), err)
	}

	// Step 4: Re-auth with a rotated Keychain credential -> succeeds and invalidates plan cache.
	payloadV2 := `{"claudeAiOauth":{"accessToken":"fixture-kc-v2","refreshToken":"fixture-ref-v2","subscriptionType":"team"}}`
	rotateScript := writeKCScript(payloadV2)
	d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "/bin/sh", []string{rotateScript}, nil
	}
	wReauthOK := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"claude","slot_id":"kc-work","mode":"browser","reauth":true,"copy_only":true}`)
	if wReauthOK.Code != http.StatusAccepted {
		t.Fatalf("reauth rotate start = %d %s", wReauthOK.Code, wReauthOK.Body.String())
	}
	stOK := waitSlotReauth(t, d, "rotated reauth succeeded", func(s accountSlotSignInStatus) bool {
		return s.State == "succeeded" || s.State == "failed"
	})
	if stOK.State != "succeeded" {
		t.Fatalf("rotated Keychain reauth status = %+v", stOK)
	}
	if raw, err := fk.Read(svc); err != nil || string(raw) != payloadV2 {
		t.Fatalf("rotated Keychain credential mismatch: got=%q err=%v", string(raw), err)
	}
	if plan, _ := d.planUsage.detect(); plan != "team" {
		t.Fatalf("planUsage.detect() after Keychain reauth = %q, want team", plan)
	}

	// Step 5: Removing the managed slot with delete_dir=true removes its Keychain item too,
	// without touching the unsuffixed default Keychain entry.
	wRm := requestAccount(t, d, http.MethodPost, "slots/remove",
		`{"harness":"claude","slot_id":"kc-work","delete_dir":true}`)
	if wRm.Code != http.StatusNoContent {
		t.Fatalf("slots/remove = %d %s", wRm.Code, wRm.Body.String())
	}
	if fk.hasService(svc) {
		t.Fatalf("slot Keychain service %q still present after delete_dir=true remove", svc)
	}
	if !fk.hasService(wscred.ClaudeKeychainServicePrefix) {
		t.Fatal("default Claude Code-credentials entry was deleted by managed slot removal")
	}

	// Step 6: Failed initial add rolls back Keychain entry as well as slotDir.
	failScript := writeKCScript(payloadV1)
	failAndExit := writeFakeSlotLoginScript(t, fmt.Sprintf("/bin/sh %s\nexit 1\n", shellQuote(failScript)))
	d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "/bin/sh", []string{failAndExit}, nil
	}
	wFailAdd := requestAccount(t, d, http.MethodPost, "slots/sign-in/start",
		`{"harness":"claude","slot_id":"kc-work","label":"KC Fail","mode":"browser","copy_only":true}`)
	if wFailAdd.Code != http.StatusAccepted {
		t.Fatalf("fail add start = %d %s", wFailAdd.Code, wFailAdd.Body.String())
	}
	stFailAdd := waitSlotReauth(t, d, "failed add finished", func(s accountSlotSignInStatus) bool {
		return s.State == "failed"
	})
	if stFailAdd.Reason != "login_failed" {
		t.Fatalf("fail add status = %+v", stFailAdd)
	}
	wstestutil.Wait(t, "slot cleanup after failed add", func() (bool, string) {
		return !fk.hasService(svc), "keychain entry still exists"
	})
}
