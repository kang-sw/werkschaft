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
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newSlotReauthDaemon(t *testing.T) *Daemon {
	t.Helper()
	d := authFixture(t)
	d.dir = t.TempDir()
	d.log = &syncLogBuf{}
	d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(d.dir, "auth", wscred.AccountSlotsFileName))
	t.Cleanup(d.accountSlots.Close)
	t.Cleanup(d.slotSignIn.stop)
	d.openSystem = func(string) error { t.Error("unexpected browser launch"); return nil }
	return d
}

func slotReauthCredential(harness, generation string) (string, []byte) {
	switch harness {
	case "codex":
		return "auth.json", []byte(fmt.Sprintf(`{"tokens":{"access_token":%q}}`, generation))
	case "claude":
		return ".credentials.json", []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q}}`, generation))
	case "agy":
		return filepath.Join(".gemini", "antigravity-cli", "antigravity-oauth-token"),
			[]byte(fmt.Sprintf(`{"token":{"access_token":%q},"id_token_email":"new@example.com"}`, generation))
	default:
		panic("unsupported fixture harness")
	}
}

func addSlotReauthFixture(t *testing.T, d *Daemon, harness, id string) (wscred.AccountSlot, string, []byte) {
	t.Helper()
	dir, err := wscred.CreateManagedSlotDirUnder(d.dir, harness, id)
	if err != nil {
		t.Fatal(err)
	}
	rel, original := slotReauthCredential(harness, "original-test-credential")
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	slot, err := d.accountSlots.AddSlot(wscred.AccountSlot{
		ID: id, Harness: harness, Label: "My custom label", ConfigDir: dir, Managed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return slot, path, original
}

func waitSlotReauth(t *testing.T, d *Daemon, what string, ready func(accountSlotSignInStatus) bool) accountSlotSignInStatus {
	t.Helper()
	var st accountSlotSignInStatus
	wstestutil.Wait(t, what, func() (bool, string) {
		w := requestAccount(t, d, http.MethodGet, "slots/sign-in/status", "")
		st = accountSlotSignInStatus{}
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			return false, err.Error()
		}
		return ready(st), fmt.Sprintf("%+v", st)
	})
	return st
}

func startSlotReauth(t *testing.T, d *Daemon, harness, mode string, reauth bool) accountSlotSignInStatus {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"harness": harness, "slot_id": " Work ", "mode": mode, "reauth": reauth,
		"activate": true, "copy_only": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	w := requestAccount(t, d, http.MethodPost, "slots/sign-in/start", string(body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"reauth"`) != reauth {
		t.Fatalf("reauth omitempty contract: %s", w.Body.String())
	}
	var st accountSlotSignInStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func finishSlotReauthInput(t *testing.T, d *Daemon, attempt, input string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"attempt": attempt, "input": input})
	if err != nil {
		t.Fatal(err)
	}
	w := requestAccount(t, d, http.MethodPost, "slots/sign-in/complete", string(body))
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"reauth":true`) {
		t.Fatalf("reauth complete = %d %s", w.Code, w.Body.String())
	}
}

func assertSlotReauthBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("credential content preserved/updated=%v read error=%v", bytes.Equal(got, want), err)
	}
}

func assertSlotReauthMetadata(t *testing.T, d *Daemon, slot wscred.AccountSlot, active string) {
	t.Helper()
	got, ok := d.accountSlots.ResolveSlot(slot.Harness, slot.ID)
	if !ok || got != slot {
		t.Fatalf("slot metadata changed: %+v exists=%v", got, ok)
	}
	if got := d.accountSlots.ActiveSlot(slot.Harness).ID; got != active {
		t.Fatalf("active slot = %q, want %q", got, active)
	}
	if got := len(d.accountSlots.Slots(slot.Harness)); got != 2 {
		t.Fatalf("slots including implicit default = %d, want 2", got)
	}
}

// All CLIs block on input so the test observes their live attempt before
// releasing them; device login simulates its external approval on that pipe.
func TestAccountSlotReauthSuccessAndFreshStatus(t *testing.T) {
	for _, tc := range []struct{ harness, mode string }{
		{"codex", "browser"}, {"codex", "device_auth"}, {"claude", "browser"}, {"agy", "browser"},
	} {
		t.Run(tc.harness+"/"+tc.mode, func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, original := addSlotReauthFixture(t, d, tc.harness, "work")
			_, updated := slotReauthCredential(tc.harness, "refreshed-test-credential")
			callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				d.slotSignIn.mu.Lock()
				stdin := d.slotSignIn.stdin
				d.slotSignIn.mu.Unlock()
				d.slotSignIn.stdinMu.Lock()
				_, err := io.WriteString(stdin, "approved\n")
				d.slotSignIn.stdinMu.Unlock()
				if err != nil {
					t.Errorf("fake callback delivery: %v", err)
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(callback.Close)
			u, _ := url.Parse(callback.URL)
			port := u.Port()
			script := writeFakeSlotLoginScript(t, fmt.Sprintf(`
echo "https://accounts.google.com/o/oauth2/auth?client_id=fixture"
echo "http://localhost:%s/callback"
echo "https://auth.openai.com/codex/device"
echo "ABCD-56789"
IFS= read -r approval || exit 1
printf '%%s' %s > %s
`, port, shellQuote(string(updated)), shellQuote(path)))
			d.slotLoginCmd = func(harness string, mode wscred.SlotLoginMode) (string, []string, error) {
				if harness != tc.harness || string(mode) != tc.mode {
					return "", nil, errors.New("unexpected login spec")
				}
				return "/bin/sh", []string{script}, nil
			}
			started := startSlotReauth(t, d, tc.harness, tc.mode, true)
			if !started.Reauth || started.Label != slot.Label || started.SlotID != "work" {
				t.Fatalf("start metadata = %+v", started)
			}
			waitSlotReauth(t, d, "CLI ready", func(s accountSlotSignInStatus) bool {
				return s.StdinReady && s.AuthorizeURL != "" && s.CallbackReady && s.UserCode != ""
			})
			assertSlotReauthBytes(t, path, original)
			if tc.mode == "device_auth" {
				d.slotSignIn.mu.Lock()
				stdin := d.slotSignIn.stdin
				d.slotSignIn.mu.Unlock()
				d.slotSignIn.stdinMu.Lock()
				_, err := io.WriteString(stdin, "approved\n")
				d.slotSignIn.stdinMu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			} else {
				input := "fixture-auth-code"
				if tc.harness == "codex" {
					input = callback.URL + "/callback?code=fixture"
				} else if tc.harness == "agy" {
					input = agyTestCallbackURL
				}
				finishSlotReauthInput(t, d, started.Attempt, input)
			}
			st := waitSlotReauth(t, d, "reauth succeeded", func(s accountSlotSignInStatus) bool { return s.State == "succeeded" })
			if !st.Reauth || st.Label != slot.Label {
				t.Fatalf("completed status = %+v", st)
			}
			assertSlotReauthBytes(t, path, updated)
			assertSlotReauthMetadata(t, d, slot, "default")
			wstestutil.Wait(t, "account changed", func() (bool, string) { return d.accountRev.Load() > 0, "notification pending" })
			for _, route := range []string{"slots/sign-in/status", "status"} {
				w := requestAccount(t, d, http.MethodGet, route, "")
				if strings.Contains(w.Body.String(), "test-credential") {
					t.Fatal("status leaked credential material")
				}
			}
			if strings.Contains(d.log.(*syncLogBuf).String(), "test-credential") {
				t.Fatal("log leaked credential material")
			}
		})
	}

	t.Run("fresh_add_omits_reauth", func(t *testing.T) {
		d := newSlotReauthDaemon(t)
		script := writeFakeSlotLoginScript(t, `printf '{"tokens":{"access_token":"fresh"}}' > "$CODEX_HOME/auth.json"`)
		d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
			return "/bin/sh", []string{script}, nil
		}
		startSlotReauth(t, d, "codex", "browser", false)
		waitSlotReauth(t, d, "fresh login succeeded", func(s accountSlotSignInStatus) bool { return s.State == "succeeded" })
		w := requestAccount(t, d, http.MethodGet, "slots/sign-in/status", "")
		if strings.Contains(w.Body.String(), `"reauth"`) {
			t.Fatalf("fresh status has reauth: %s", w.Body.String())
		}
		wstestutil.Wait(t, "fresh account changed", func() (bool, string) { return d.accountRev.Load() > 0, "notification pending" })
	})
}

func TestAccountSlotReauthRejectsInvalidTargets(t *testing.T) {
	cases := []struct {
		id, kind, reason string
		code             int
	}{
		{"unknown", "", "account_slot_not_found", http.StatusNotFound},
		{"", "", "invalid_slot_id", http.StatusBadRequest},
		{"default", "", "invalid_slot_id", http.StatusBadRequest},
		{"../escape", "", "invalid_slot_id", http.StatusBadRequest},
		{"work", "custom", "unmanaged_slot_unsupported", http.StatusBadRequest},
		{"work", "outside", "invalid_config_dir", http.StatusBadRequest},
		{"work", "root", "invalid_config_dir", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.id+"/"+tc.kind, func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				t.Error("invalid target reached CLI resolution")
				return "", nil, errors.New("unexpected")
			}
			if tc.kind != "" {
				dir := t.TempDir()
				if tc.kind == "root" {
					dir = filepath.Join(d.dir, "slots", "codex")
				}
				if _, err := d.accountSlots.AddSlot(wscred.AccountSlot{
					ID: "work", Harness: "codex", Label: "Custom", ConfigDir: dir, Managed: tc.kind != "custom",
				}); err != nil {
					t.Fatal(err)
				}
			}
			body, _ := json.Marshal(map[string]any{"harness": "codex", "slot_id": tc.id, "reauth": true})
			w := requestAccount(t, d, http.MethodPost, "slots/sign-in/start", string(body))
			if w.Code != tc.code || !strings.Contains(w.Body.String(), strconv.Quote(tc.reason)) {
				t.Fatalf("rejection = %d %s, want %d %s", w.Code, w.Body.String(), tc.code, tc.reason)
			}
		})
	}
}

// CLI resolution is between the first lookup and locked preparation. Mutating
// the registry there deterministically exercises the second ownership check.
func TestAccountSlotReauthRechecksTargetBeforeArming(t *testing.T) {
	for _, kind := range []string{"removed", "custom", "outside"} {
		t.Run(kind, func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, original := addSlotReauthFixture(t, d, "codex", "work")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				if err := d.accountSlots.RemoveSlot("codex", "work"); err != nil {
					t.Fatal(err)
				}
				if kind != "removed" {
					if kind == "custom" {
						slot.Managed = false
					} else {
						slot.ConfigDir = t.TempDir()
					}
					if _, err := d.accountSlots.AddSlot(slot); err != nil {
						t.Fatal(err)
					}
				}
				return "unused-cli", nil, nil
			}
			w := requestAccount(t, d, http.MethodPost, "slots/sign-in/start", `{"harness":"codex","slot_id":"work","reauth":true}`)
			code, reason := http.StatusBadRequest, "invalid_config_dir"
			if kind == "removed" {
				code, reason = http.StatusNotFound, "account_slot_not_found"
			} else if kind == "custom" {
				reason = "unmanaged_slot_unsupported"
			}
			if w.Code != code || !strings.Contains(w.Body.String(), reason) {
				t.Fatalf("locked rejection = %d %s", w.Code, w.Body.String())
			}
			if d.slotSignInBusyForSlot("codex", "work") {
				t.Fatal("rejected start armed cancel")
			}
			assertSlotReauthBytes(t, path, original)
		})
	}
}

func TestAccountSlotReauthFailuresPreserveOrRestoreCredentials(t *testing.T) {
	for _, harness := range []string{"codex", "claude", "agy"} {
		for _, tc := range []struct {
			name, damage, outcome, reason string
			rotated                       bool
		}{
			{"unchanged", "", "exit 0", "auth_not_ready", false},
			{"cli_failure", "", "exit 1", "login_failed", false},
			{"truncated_failure", ": > ", "exit 1", "login_failed", false},
			{"deleted_failure", "rm -f ", "exit 1", "login_failed", false},
			{"unparseable_success", "printf '{' > ", "exit 0", "auth_not_ready", false},
			{"cancel", "", "cancel", "", false},
			{"truncated_cancel", ": > ", "cancel", "", false},
			{"deleted_cancel", "rm -f ", "cancel", "", false},
			{"timeout", "", "timeout", "timed_out", false},
			{"truncated_timeout", ": > ", "timeout", "timed_out", false},
			{"preflight_fail", "", "preflight", "auth_not_ready", false},
			{"damaged_preflight", "", "damaged_preflight", "auth_not_ready", false},
			{"valid_rotation_failure", "rotate", "exit 1", "login_failed", true},
			{"valid_rotation_cancel", "rotate", "cancel", "", true},
		} {
			t.Run(harness+"/"+tc.name, func(t *testing.T) {
				d := newSlotReauthDaemon(t)
				slot, path, original := addSlotReauthFixture(t, d, harness, "work")
				_, rotated := slotReauthCredential(harness, "concurrent-rotation-test-credential")
				damage := ""
				if tc.damage == "rotate" {
					damage = "printf '%s' " + shellQuote(string(rotated)) + " > " + shellQuote(path)
				} else if tc.damage != "" {
					damage = tc.damage + shellQuote(path)
				}
				outcome := tc.outcome
				if outcome == "preflight" || outcome == "damaged_preflight" {
					d.slotAuthPreflight = func(string, string) error {
						if tc.outcome == "damaged_preflight" {
							if err := os.WriteFile(path, nil, 0o644); err != nil {
								t.Error(err)
							}
						}
						return errors.New("fixture preflight failure")
					}
					outcome = "exit 0"
				}
				if outcome == "cancel" || outcome == "timeout" {
					// The child waits for input indefinitely; cancellation must kill it.
					outcome = "IFS= read -r unused; exit 1"
				}
				script := writeFakeSlotLoginScript(t, damage+"\necho https://accounts.google.com/oauth/authorize\n"+outcome)
				d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
					return "/bin/sh", []string{script}, nil
				}
				if tc.outcome == "timeout" {
					// This is the production attempt timeout, not a scheduling assertion.
					d.slotSignInTimeout = time.Until(wstestutil.Deadline(t, time.Second))
				}
				started := startSlotReauth(t, d, harness, "browser", true)
				if tc.outcome == "cancel" || tc.outcome == "timeout" {
					waitSlotReauth(t, d, "CLI reached cancellation gate", func(s accountSlotSignInStatus) bool { return s.AuthorizeURL != "" })
					// Damage/rotation happened before the CLI published its URL.
					if tc.outcome == "cancel" {
						w := requestAccount(t, d, http.MethodPost, "slots/remove",
							fmt.Sprintf(`{"harness":%q,"slot_id":"work","delete_dir":true}`, harness))
						if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "login_in_progress") {
							t.Fatalf("remove active reauth = %d %s", w.Code, w.Body.String())
						}
						if !d.slotSignInBusyForSlot(harness, " work ") || d.slotSignInBusyForSlot(harness, "other") || d.slotSignInBusyForSlot("pi-rpc", "work") {
							t.Fatal("busy guard did not scope the harness and slot")
						}
						w = requestAccount(t, d, http.MethodPost, "slots/sign-in/cancel", fmt.Sprintf(`{"attempt":%q}`, started.Attempt))
						if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"reauth":true`) {
							t.Fatalf("cancel = %d %s", w.Code, w.Body.String())
						}
					}
				}
				st := waitSlotReauth(t, d, "terminal reauth failure", func(s accountSlotSignInStatus) bool {
					return s.State == "failed" || s.State == "cancelled"
				})
				wantState := "failed"
				if tc.outcome == "cancel" {
					wantState = "cancelled"
				}
				if st.State != wantState || st.Reason != tc.reason || !st.Reauth {
					t.Fatalf("terminal status = %+v, want %s/%s", st, wantState, tc.reason)
				}
				// No polling after the terminal state: restoration must precede it.
				want := original
				if tc.rotated {
					want = rotated
				}
				assertSlotReauthBytes(t, path, want)
				if runtime.GOOS != "windows" {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != 0o600 {
						t.Fatalf("credential mode is not 0600: info=%v err=%v", info, err)
					}
				}
				if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-restore-*")); err != nil || len(matches) != 0 {
					t.Fatalf("restore temp files remain: %d err=%v", len(matches), err)
				}
				if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-q-*")); err != nil || len(matches) != 0 {
					t.Fatalf("quarantine temp dirs remain: %d err=%v", len(matches), err)
				}
				assertSlotReauthMetadata(t, d, slot, "default")
				if d.slotSignInBusyForSlot(harness, "work") {
					t.Fatal("completed attempt still busy")
				}
			})
		}
	}
}

func TestAccountSlotReauthRestorePreservesLateConcurrentRotation(t *testing.T) {
	for _, harness := range []string{"codex", "claude", "agy"} {
		for _, tc := range []struct {
			name        string
			damageKind  string
			publishCall int
		}{
			{"deleted", "deleted", 1},
			{"truncated", "truncated", 1},
			{"truncated_post_quarantine", "truncated", 2},
		} {
			t.Run(harness+"/"+tc.name, func(t *testing.T) {
				d := newSlotReauthDaemon(t)
				slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
				_, rotated := slotReauthCredential(harness, "late-concurrent-rotation-credential")
				damage := "rm -f " + shellQuote(path)
				if tc.damageKind == "truncated" {
					damage = ": > " + shellQuote(path)
				}
				script := writeFakeSlotLoginScript(t, damage+"\nexit 1")
				d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
					return "/bin/sh", []string{script}, nil
				}
				hookCalls := 0
				d.slotRestoreHooks.beforePublish = func(attempt int, _ bool) {
					hookCalls = attempt
					if attempt == tc.publishCall {
						// Publish a fresh valid rotation right after the final SlotAuthReady
						// check and before backup publication; recovery must not clobber it.
						if err := os.WriteFile(path, rotated, 0o600); err != nil {
							t.Errorf("publish concurrent rotation: %v", err)
						}
					}
				}
				startSlotReauth(t, d, harness, "browser", true)
				st := waitSlotReauth(t, d, "late-race reauth failed", func(s accountSlotSignInStatus) bool {
					return s.State == "failed"
				})
				if st.Reason != "login_failed" || !st.Reauth {
					t.Fatalf("status = %+v", st)
				}
				if hookCalls != tc.publishCall {
					t.Fatalf("beforePublish calls = %d, want %d", hookCalls, tc.publishCall)
				}
				assertSlotReauthBytes(t, path, rotated)
				if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-*")); err != nil || len(matches) != 0 {
					t.Fatalf("temp restore artifacts remain: %v err=%v", matches, err)
				}
				assertSlotReauthMetadata(t, d, slot, "default")
			})
		}

		t.Run(harness+"/winner_recovery_preserves_newer_rotation", func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
			_, rotated1 := slotReauthCredential(harness, "quarantined-winner-rotation-1")
			_, rotated2 := slotReauthCredential(harness, "newer-concurrent-rotation-2")
			script := writeFakeSlotLoginScript(t, ": > "+shellQuote(path)+"\nexit 1")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			winnerPublishAttempts := 0
			d.slotRestoreHooks = slotRestoreHooks{
				beforeQuarantine: func(attempt int, recoveringWinner bool) {
					if attempt == 1 && !recoveringWinner {
						// Writer 1 lands a valid rotation right before quarantine moves it.
						if err := os.WriteFile(path, rotated1, 0o600); err != nil {
							t.Errorf("publish rotated1: %v", err)
						}
					} else if attempt == 2 && recoveringWinner {
						// Writer 2 finishes and publishes an even newer valid rotation
						// after SlotAuthReady returned false on its incomplete write.
						if err := os.WriteFile(path, rotated2, 0o600); err != nil {
							t.Errorf("publish rotated2: %v", err)
						}
					}
				},
				beforePublish: func(attempt int, recoveringWinner bool) {
					if recoveringWinner {
						winnerPublishAttempts++
					}
					if attempt == 2 && recoveringWinner {
						// Writer 2 starts an incomplete write so exclusive publish of rotated1
						// hits ErrExist and SlotAuthReady sees false.
						if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
							t.Errorf("write incomplete writer2 file: %v", err)
						}
					}
				},
			}
			startSlotReauth(t, d, harness, "browser", true)
			st := waitSlotReauth(t, d, "winner recovery newer-rotation failed", func(s accountSlotSignInStatus) bool {
				return s.State == "failed"
			})
			if st.Reason != "login_failed" || !st.Reauth {
				t.Fatalf("status = %+v", st)
			}
			if winnerPublishAttempts < 2 {
				t.Fatalf("winner publish attempts = %d, want >= 2", winnerPublishAttempts)
			}
			assertSlotReauthBytes(t, path, rotated2)
			if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-*")); err != nil || len(matches) != 0 {
				t.Fatalf("temp restore artifacts remain: %v err=%v", matches, err)
			}
			assertSlotReauthMetadata(t, d, slot, "default")
		})

		t.Run(harness+"/winner_recovery_discards_incomplete_and_restores_winner", func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
			_, rotated1 := slotReauthCredential(harness, "quarantined-winner-over-incomplete")
			script := writeFakeSlotLoginScript(t, ": > "+shellQuote(path)+"\nexit 1")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			d.slotRestoreHooks = slotRestoreHooks{
				beforeQuarantine: func(attempt int, recoveringWinner bool) {
					if attempt == 1 && !recoveringWinner {
						if err := os.WriteFile(path, rotated1, 0o600); err != nil {
							t.Errorf("publish rotated1: %v", err)
						}
					}
				},
				beforePublish: func(attempt int, recoveringWinner bool) {
					if attempt == 2 && recoveringWinner {
						// Leave a permanently incomplete file blocking rotated1's first publish.
						if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
							t.Errorf("write incomplete file: %v", err)
						}
					}
				},
			}
			startSlotReauth(t, d, harness, "browser", true)
			st := waitSlotReauth(t, d, "winner recovery over incomplete failed", func(s accountSlotSignInStatus) bool {
				return s.State == "failed"
			})
			if st.Reason != "login_failed" || !st.Reauth {
				t.Fatalf("status = %+v", st)
			}
			assertSlotReauthBytes(t, path, rotated1)
			if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-*")); err != nil || len(matches) != 0 {
				t.Fatalf("temp restore artifacts remain: %v err=%v", matches, err)
			}
			assertSlotReauthMetadata(t, d, slot, "default")
		})

		t.Run(harness+"/winner_recovery_retains_quarantined_winner_on_publish_error", func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
			_, rotated1 := slotReauthCredential(harness, "retained-quarantined-winner-publish-err")
			script := writeFakeSlotLoginScript(t, ": > "+shellQuote(path)+"\nexit 1")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			inWinnerRecovery := false
			d.slotRestoreHooks = slotRestoreHooks{
				beforeQuarantine: func(attempt int, recoveringWinner bool) {
					if attempt == 1 && !recoveringWinner {
						if err := os.WriteFile(path, rotated1, 0o600); err != nil {
							t.Errorf("publish rotated1: %v", err)
						}
					}
				},
				beforePublish: func(_ int, recoveringWinner bool) {
					inWinnerRecovery = recoveringWinner
				},
				publishExclusive: func(stagedPath, dstPath string) error {
					if inWinnerRecovery {
						return os.ErrPermission
					}
					return publishPrivateFileExclusive(stagedPath, dstPath)
				},
			}
			startSlotReauth(t, d, harness, "browser", true)
			st := waitSlotReauth(t, d, "winner publish error failed", func(s accountSlotSignInStatus) bool {
				return s.State == "failed"
			})
			if st.Reason != "login_failed" || !st.Reauth {
				t.Fatalf("status = %+v", st)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected absent destination after publish error, err=%v", err)
			}
			if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-restore-*")); err != nil || len(matches) != 0 {
				t.Fatalf("stale restore backup files remain: %v err=%v", matches, err)
			}
			retained, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-q-*"))
			if err != nil || len(retained) != 1 {
				t.Fatalf("retained quarantine dirs = %v err=%v, want 1", retained, err)
			}
			if !wscred.SlotAuthReady(harness, retained[0]) {
				t.Fatal("retained quarantine dir does not hold a ready credential")
			}
			assertSlotReauthBytes(t, wscred.SlotCredentialFilePath(harness, retained[0]), rotated1)
			if runtime.GOOS != "windows" {
				info, statErr := os.Stat(retained[0])
				if statErr != nil || info.Mode().Perm() != 0o700 {
					t.Fatalf("retained quarantine dir mode = %v err=%v, want 0700", info, statErr)
				}
			}
			assertSlotReauthMetadata(t, d, slot, "default")
		})

		t.Run(harness+"/winner_recovery_retains_quarantined_winner_on_exhausted_retries", func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
			_, rotated1 := slotReauthCredential(harness, "retained-quarantined-winner-retries")
			script := writeFakeSlotLoginScript(t, ": > "+shellQuote(path)+"\nexit 1")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			d.slotRestoreHooks = slotRestoreHooks{
				beforeQuarantine: func(attempt int, recoveringWinner bool) {
					if attempt == 1 && !recoveringWinner {
						if err := os.WriteFile(path, rotated1, 0o600); err != nil {
							t.Errorf("publish rotated1: %v", err)
						}
					}
				},
				beforePublish: func(_ int, recoveringWinner bool) {
					if recoveringWinner {
						// Repeatedly inject an incomplete blocker until maxRestoreAttempts exhausts.
						if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
							t.Errorf("write incomplete blocker: %v", err)
						}
					}
				},
			}
			startSlotReauth(t, d, harness, "browser", true)
			st := waitSlotReauth(t, d, "winner exhausted retries failed", func(s accountSlotSignInStatus) bool {
				return s.State == "failed"
			})
			if st.Reason != "login_failed" || !st.Reauth {
				t.Fatalf("status = %+v", st)
			}
			retained, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-q-*"))
			if err != nil || len(retained) != 1 {
				t.Fatalf("retained quarantine dirs = %v err=%v, want 1", retained, err)
			}
			if !wscred.SlotAuthReady(harness, retained[0]) {
				t.Fatal("retained quarantine dir does not hold a ready credential")
			}
			assertSlotReauthBytes(t, wscred.SlotCredentialFilePath(harness, retained[0]), rotated1)
			assertSlotReauthMetadata(t, d, slot, "default")
		})
	}
}

func atomicReplaceSlotCred(t *testing.T, dstPath string, data []byte) {
	t.Helper()
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".concurrent-rotate-*")
	if err != nil {
		t.Errorf("create concurrent rotation temp file: %v", err)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		t.Errorf("write concurrent rotation temp file: %v", err)
		return
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		t.Errorf("chmod concurrent rotation temp file: %v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		t.Errorf("close concurrent rotation temp file: %v", err)
		return
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		t.Errorf("atomically replace %s with concurrent rotation: %v", dstPath, err)
	}
}

func TestAccountSlotReauthCopyFallbackErrorPreservesConcurrentReplacement(t *testing.T) {
	for _, harness := range []string{"codex", "claude", "agy"} {
		t.Run(harness+"/fallback_succeeds", func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, original := addSlotReauthFixture(t, d, harness, "work")
			script := writeFakeSlotLoginScript(t, "rm -f "+shellQuote(path)+"\nexit 1")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			var linkCalls atomic.Int32
			d.slotRestoreHooks = slotRestoreHooks{
				publishOps: exclusivePublishOps{
					link: func(string, string) error {
						linkCalls.Add(1)
						return errors.ErrUnsupported
					},
				},
			}
			startSlotReauth(t, d, harness, "browser", true)
			st := waitSlotReauth(t, d, "fallback restore failed", func(s accountSlotSignInStatus) bool {
				return s.State == "failed"
			})
			if st.Reason != "login_failed" || !st.Reauth {
				t.Fatalf("status = %+v", st)
			}
			if linkCalls.Load() != 1 {
				t.Fatalf("link calls = %d, want 1", linkCalls.Load())
			}
			assertSlotReauthBytes(t, path, original)
			if runtime.GOOS != "windows" {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("restored mode = %v err=%v, want 0600", info, err)
				}
			}
			if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-*")); err != nil || len(matches) != 0 {
				t.Fatalf("temp restore artifacts remain: %v err=%v", matches, err)
			}
			assertSlotReauthMetadata(t, d, slot, "default")
		})

		for _, faultStage := range []string{"restrict", "write", "sync", "close"} {
			t.Run(harness+"/"+faultStage+"_error_preserves_atomic_replacement", func(t *testing.T) {
				d := newSlotReauthDaemon(t)
				slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
				_, rotated := slotReauthCredential(harness, "fallback-concurrent-replacement-"+faultStage)
				script := writeFakeSlotLoginScript(t, "rm -f "+shellQuote(path)+"\nexit 1")
				d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
					return "/bin/sh", []string{script}, nil
				}
				var linkCalls, faultCalls atomic.Int32
				ops := exclusivePublishOps{
					link: func(string, string) error {
						linkCalls.Add(1)
						return errors.ErrUnsupported
					},
				}
				switch faultStage {
				case "restrict":
					ops.restrict = func(*os.File, string) error {
						faultCalls.Add(1)
						atomicReplaceSlotCred(t, path, rotated)
						return errors.New("injected restrict failure")
					}
				case "write":
					ops.write = func(f *os.File, _ []byte) (int, error) {
						faultCalls.Add(1)
						n, _ := f.Write([]byte("{"))
						atomicReplaceSlotCred(t, path, rotated)
						return n, errors.New("injected write failure")
					}
				case "sync":
					ops.sync = func(*os.File) error {
						faultCalls.Add(1)
						atomicReplaceSlotCred(t, path, rotated)
						return errors.New("injected sync failure")
					}
				case "close":
					ops.close = func(f *os.File) error {
						faultCalls.Add(1)
						_ = f.Close()
						atomicReplaceSlotCred(t, path, rotated)
						return errors.New("injected close failure")
					}
				}
				d.slotRestoreHooks = slotRestoreHooks{publishOps: ops}
				startSlotReauth(t, d, harness, "browser", true)
				st := waitSlotReauth(t, d, "fallback fault reauth failed", func(s accountSlotSignInStatus) bool {
					return s.State == "failed"
				})
				if st.Reason != "login_failed" || !st.Reauth {
					t.Fatalf("status = %+v", st)
				}
				if linkCalls.Load() != 1 || faultCalls.Load() != 1 {
					t.Fatalf("linkCalls=%d faultCalls=%d, want 1/1", linkCalls.Load(), faultCalls.Load())
				}
				if !wscred.SlotAuthReady(harness, slot.ConfigDir) {
					t.Fatal("concurrently rotated credential is not ready after fallback error")
				}
				assertSlotReauthBytes(t, path, rotated)
				if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-*")); err != nil || len(matches) != 0 {
					t.Fatalf("temp restore artifacts remain: %v err=%v", matches, err)
				}
				if logOut := d.log.(*syncLogBuf).String(); strings.Contains(logOut, "credential restore failed") {
					t.Fatalf("unexpected restore failure log when valid replacement survived: %s", logOut)
				}
				assertSlotReauthMetadata(t, d, slot, "default")
			})
		}

		t.Run(harness+"/winner_sync_error_without_replacement_retains_quarantine", func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, harness, "work")
			_, rotated1 := slotReauthCredential(harness, "quarantined-winner-fallback-sync-err")
			script := writeFakeSlotLoginScript(t, ": > "+shellQuote(path)+"\nexit 1")
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			var inWinnerRecovery atomic.Bool
			var faultCalls atomic.Int32
			d.slotRestoreHooks = slotRestoreHooks{
				beforeQuarantine: func(attempt int, recoveringWinner bool) {
					if attempt == 1 && !recoveringWinner {
						if err := os.WriteFile(path, rotated1, 0o600); err != nil {
							t.Errorf("publish rotated1: %v", err)
						}
					}
				},
				beforePublish: func(_ int, recoveringWinner bool) {
					inWinnerRecovery.Store(recoveringWinner)
				},
				publishOps: exclusivePublishOps{
					link: func(stagedPath, dstPath string) error {
						if inWinnerRecovery.Load() {
							return errors.ErrUnsupported
						}
						return os.Link(stagedPath, dstPath)
					},
					sync: func(f *os.File) error {
						if inWinnerRecovery.Load() {
							faultCalls.Add(1)
							return errors.New("injected winner sync failure")
						}
						return f.Sync()
					},
				},
			}
			startSlotReauth(t, d, harness, "browser", true)
			st := waitSlotReauth(t, d, "winner fallback sync error failed", func(s accountSlotSignInStatus) bool {
				return s.State == "failed"
			})
			if st.Reason != "login_failed" || !st.Reauth {
				t.Fatalf("status = %+v", st)
			}
			if faultCalls.Load() != 1 {
				t.Fatalf("sync fault calls = %d, want 1", faultCalls.Load())
			}
			if logOut := d.log.(*syncLogBuf).String(); !strings.Contains(logOut, "credential restore failed") {
				t.Fatalf("expected restore failure log on unsynced winner error, got %q", logOut)
			}
			if matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-restore-*")); err != nil || len(matches) != 0 {
				t.Fatalf("stale restore backup files remain: %v err=%v", matches, err)
			}
			retained, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slot-auth-q-*"))
			if err != nil || len(retained) != 1 {
				t.Fatalf("retained quarantine dirs = %v err=%v, want 1", retained, err)
			}
			if !wscred.SlotAuthReady(harness, retained[0]) {
				t.Fatal("retained quarantine dir does not hold a ready credential")
			}
			assertSlotReauthBytes(t, wscred.SlotCredentialFilePath(harness, retained[0]), rotated1)
			assertSlotReauthMetadata(t, d, slot, "default")
		})
	}
}

func TestAgySlotReauthClearsOnlyActiveAuthHoldAndReprobes(t *testing.T) {
	for _, active := range []bool{true, false} {
		t.Run(fmt.Sprintf("active=%v", active), func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, "agy", "work")
			script := agyLoginScript(t, filepath.Join(t.TempDir(), "input"), agyFinishOK)
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			base := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)
			okJSON := validAgyFixtureJSON(base.Add(time.Hour).Format(time.RFC3339), base.Add(24*time.Hour).Format(time.RFC3339))
			s, countFile, _ := fakeAgyEnv(t, "cat <<'EOF'\n"+okJSON+"\nEOF")
			s.now = func() time.Time { return base }
			s.accountSlots = d.accountSlots
			d.planUsage = s
			t.Cleanup(func() { s.close(context.Background()) })
			activeID := "default"
			if active {
				activeID = "work"
				if err := d.accountSlots.SetActive("agy", "work"); err != nil {
					t.Fatal(err)
				}
			}
			s.invalidateSlots()
			s.mu.Lock()
			s.agyAuthHold = true
			s.agyStatus = agyStatusSignInRequired
			s.agyLastProbe = base
			s.mu.Unlock()
			started := startSlotReauth(t, d, "agy", "browser", true)
			waitSlotReauth(t, d, "AgY waiting for code", func(st accountSlotSignInStatus) bool { return st.StdinReady && st.AuthorizeURL != "" })
			finishSlotReauthInput(t, d, started.Attempt, agyTestCode)
			waitSlotReauth(t, d, "AgY refreshed", func(st accountSlotSignInStatus) bool { return st.State == "succeeded" })
			wstestutil.Wait(t, "AgY notification", func() (bool, string) { return d.accountRev.Load() > 0, "notification pending" })
			s.probes.Wait()
			s.mu.Lock()
			hold, status, groups := s.agyAuthHold, s.agyStatus, len(s.agyGroups)
			s.mu.Unlock()
			count := fakeAgyCallCount(countFile)
			if active {
				if hold || status == agyStatusSignInRequired || count != 1 || groups != 2 {
					t.Fatalf("active reauth: hold=%v status=%s probes=%d groups=%d", hold, status, count, groups)
				}
			} else if !hold || status != agyStatusSignInRequired || count != 0 {
				t.Fatalf("inactive reauth: hold=%v status=%s probes=%d", hold, status, count)
			}
			// The login helper supplied a valid, different token with an email;
			// metadata must retain the user's custom label in either case.
			if !wscred.SlotAuthReady("agy", slot.ConfigDir) {
				t.Fatal("AgY credential is not ready")
			}
			if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), agyTestTokenSecret) {
				t.Fatal("AgY login did not update the token in place")
			}
			assertSlotReauthMetadata(t, d, slot, activeID)
		})
	}
}

func TestAgySlotReauthGeminiSetupFailurePreservesSlotDir(t *testing.T) {
	d := newSlotReauthDaemon(t)
	slot, path, original := addSlotReauthFixture(t, d, "agy", "work")
	// A blocked .gemini path cannot simultaneously contain a ready token.
	// Move the prior tree aside and retain it under slotHome, then block setup;
	// the early failure must preserve both that tree and the blocking file.
	geminiDir := wscred.AgyGeminiDir(slot.ConfigDir)
	savedDir := geminiDir + ".saved"
	if err := os.Rename(geminiDir, savedDir); err != nil {
		t.Fatal(err)
	}
	blocker := []byte("existing setup blocker")
	if err := os.WriteFile(geminiDir, blocker, 0o600); err != nil {
		t.Fatal(err)
	}
	d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "must-not-launch", nil, nil
	}
	w := requestAccount(t, d, http.MethodPost, "slots/sign-in/start", `{"harness":"agy","slot_id":"work","reauth":true}`)
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "slot_dir_failed") {
		t.Fatalf("setup failure = %d %s", w.Code, w.Body.String())
	}
	assertSlotReauthBytes(t, geminiDir, blocker)
	assertSlotReauthBytes(t, filepath.Join(savedDir, "antigravity-cli", filepath.Base(path)), original)
	assertSlotReauthMetadata(t, d, slot, "default")
	if d.slotSignInBusyForSlot("agy", "work") {
		t.Fatal("setup failure armed an attempt")
	}
}

func TestAccountSlotReauthStartFailureAndInvalidPriorCredential(t *testing.T) {
	for _, kind := range []string{"missing_executable", "expired_before_start", "missing_prior", "empty_prior", "invalid_prior"} {
		t.Run(kind, func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, original := addSlotReauthFixture(t, d, "codex", "work")
			if kind == "missing_prior" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if kind == "empty_prior" || kind == "invalid_prior" {
				prior := []byte{}
				if kind == "invalid_prior" {
					prior = []byte("{")
				}
				if err := os.WriteFile(path, prior, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, updated := slotReauthCredential("codex", "refreshed-test-credential")
			script := writeFakeSlotLoginScript(t, "printf '%s' "+shellQuote(string(updated))+" > "+shellQuote(path))
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				if kind == "missing_executable" {
					return filepath.Join(t.TempDir(), "not-a-cli"), nil, nil
				}
				return "/bin/sh", []string{script}, nil
			}
			if kind == "expired_before_start" {
				d.slotSignInTimeout = time.Nanosecond
			}
			startSlotReauth(t, d, "codex", "browser", true)
			st := waitSlotReauth(t, d, "attempt completed", func(s accountSlotSignInStatus) bool {
				return s.State == "succeeded" || s.State == "failed"
			})
			if kind == "missing_executable" || kind == "expired_before_start" {
				reason := "cli_unavailable"
				if kind == "expired_before_start" {
					reason = "timed_out"
				}
				if st.State != "failed" || st.Reason != reason {
					t.Fatalf("status = %+v", st)
				}
				assertSlotReauthBytes(t, path, original)
			} else {
				if st.State != "succeeded" {
					t.Fatalf("status = %+v", st)
				}
				assertSlotReauthBytes(t, path, updated)
				wstestutil.Wait(t, "account changed", func() (bool, string) { return d.accountRev.Load() > 0, "notification pending" })
			}
			assertSlotReauthMetadata(t, d, slot, "default")
		})
	}
}
