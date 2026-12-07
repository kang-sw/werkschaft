package wsext

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestSupervisorConfigUpdated(t *testing.T) {
	for _, action := range []string{"applied", "retry_recommended", "restart_required", "reauth_required", "invalid", "error", "cancel", "broken", "legacy"} {
		t.Run(action, func(t *testing.T) {
			behavior := "config_" + action
			if action == "legacy" {
				behavior = ""
			}
			sup, _, creds, dir, _, _ := makeExecHelperSupervisor(t, behavior, TimingConfig{CrashGiveUpCount: 1})
			spec := execSpec("config-demo", dir, RunModeOnDemand)
			if _, err := sup.Register(spec, false); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if got := sup.NotifyConfigUpdated(ctx, spec.ID, nil, nil); got.Action != "not_running" {
				t.Fatalf("%+v", got)
			}
			if _, err := sup.SetEnabled(ctx, spec.ID, true); err != nil {
				t.Fatal(err)
			}
			if got := sup.NotifyConfigUpdated(ctx, spec.ID, nil, nil); got.Action != "not_running" {
				t.Fatalf("standby: %+v", got)
			}
			if err := sup.Call(ctx, spec.ID, MethodExtPing, map[string]any{}, nil); err != nil {
				t.Fatal(err)
			}
			before, _ := sup.Snapshot(spec.ID)
			if _, err := sup.SetConfig(spec.ID, map[string]any{"endpoint": "new"}); err != nil {
				t.Fatal(err)
			}
			if _, err := creds.SetExtensionPluginConfigSecret(spec.ID, "api_token", wscred.NewSecret("updated-secret")); err != nil {
				t.Fatal(err)
			}
			callCtx := ctx
			if action == "cancel" {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				callCtx = cancelled
			}
			got := sup.NotifyConfigUpdated(callCtx, spec.ID, []string{"endpoint", "a"}, []string{"z", "api_token"})
			want := action
			if action == "invalid" || action == "error" || action == "cancel" || action == "broken" {
				want = "restart_required"
			}
			if action == "legacy" {
				want = "restarted"
			}
			if got.Action != want {
				t.Fatalf("outcome %+v want %s", got, want)
			}
			raw, _ := json.Marshal(got)
			if strings.Contains(string(raw), "updated-secret") {
				t.Fatal("secret leaked")
			}
			snap, _ := sup.Snapshot(spec.ID)
			if snap.ConfigRestartRequired != (want == "restart_required") {
				t.Fatalf("hint %+v", snap)
			}
			if action == "reauth_required" && (snap.AuthState != AuthStateReauthRequired || snap.Status != StateReauthRequired) {
				t.Fatalf("auth %+v", snap)
			}
			if action == "retry_recommended" {
				if snap.ConfigApplyAction != action {
					t.Fatalf("retry %+v", snap)
				}
				if _, err := sup.TestConnection(ctx, spec.ID); err != nil {
					t.Fatal(err)
				}
				snap, _ = sup.Snapshot(spec.ID)
				if snap.ConfigApplyAction != "" {
					t.Fatalf("retry not cleared %+v", snap)
				}
			}
			if action == "restart_required" {
				if _, err := sup.Restart(ctx, spec.ID); err != nil {
					t.Fatal(err)
				}
				snap, _ = sup.Snapshot(spec.ID)
				if snap.ConfigRestartRequired || snap.ConfigApplyAction != "" {
					t.Fatalf("restart not cleared %+v", snap)
				}
			}
			if action == "legacy" {
				if !got.Fallback || !got.Restarted || snap.PID == before.PID {
					t.Fatalf("fallback %+v %+v", got, snap)
				}
				var inspected InitializeParams
				if err := sup.Call(ctx, spec.ID, "test/inspect", map[string]any{}, &inspected); err != nil {
					t.Fatal(err)
				}
				if inspected.Config["endpoint"] != "new" || inspected.ConfigSecrets["api_token"] != "updated-secret" {
					t.Fatal("restart did not receive saved config and secrets")
				}
			}
		})
	}
}

func TestSupervisorConfigUpdatedFallbackFailure(t *testing.T) {
	sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "", TimingConfig{})
	spec := execSpec("config-fail", dir, RunModeOnDemand)
	ctx := context.Background()
	if _, err := sup.Register(spec, true); err != nil {
		t.Fatal(err)
	}
	if err := sup.Call(ctx, spec.ID, MethodExtPing, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	sup.opts.BeforeStart = func(spec PluginSpec) (PluginSpec, error) { return spec, ErrTrustConsentRequired }
	out := sup.NotifyConfigUpdated(ctx, spec.ID, nil, nil)
	snap, _ := sup.Snapshot(spec.ID)
	if out.Action != "restart_required" || !out.Fallback || out.Restarted || out.Error == "" || !snap.ConfigRestartRequired {
		t.Fatalf("outcome %+v snapshot %+v", out, snap)
	}
}

func TestConfigApplyFeedback(t *testing.T) {
	secret := "secret\x01value"
	got := configApplyFeedback("before "+secret+"\x00 after", map[string]string{"key": secret})
	if got != "before [redacted] after" {
		t.Fatalf("feedback %q", got)
	}
	if got := configApplyFeedback(strings.Repeat("界", maxStderrLineBytes), nil); len(got) > maxStderrLineBytes {
		t.Fatal("feedback exceeded bound")
	}
}
