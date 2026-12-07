package wsext

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

func TestSupervisorConfigSaveTransactionsAreOrdered(t *testing.T) {
	sup, state, creds, dir, _, _ := makeExecHelperSupervisor(t, "config_record", TimingConfig{})
	ctx := context.Background()
	spec := execSpec("config-race", dir, RunModeOnDemand)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	sup.opts.OnRequest = func(_ context.Context, _, method string, _ json.RawMessage) (any, error) {
		if method != "test/config_gate" {
			return nil, fmt.Errorf("unexpected %s", method)
		}
		close(entered)
		<-release
		return map[string]any{}, nil
	}
	if _, err := sup.Register(spec, true); err != nil {
		t.Fatal(err)
	}
	if err := sup.Call(ctx, spec.ID, MethodExtPing, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	var workers sync.WaitGroup
	defer func() { unblock(); workers.Wait() }()
	workers.Add(1)
	save := func(value string) {
		defer workers.Done()
		unlock := sup.LockConfigUpdate(spec.ID)
		defer unlock()
		if _, err := sup.SetConfig(spec.ID, map[string]any{"endpoint": value}); err != nil {
			done <- err
			return
		}
		if _, err := creds.SetExtensionPluginConfigSecret(spec.ID, "api_token", wscred.NewSecret("secret-"+value)); err != nil {
			done <- err
			return
		}
		out := sup.NotifyConfigUpdated(ctx, spec.ID, []string{"endpoint"}, []string{"api_token"})
		if out.Action != "applied" {
			done <- fmt.Errorf("apply %s: %+v", value, out)
			return
		}
		done <- nil
	}
	go save("a")
	wstestutil.WaitSignal(t, "first save entered adapter", entered)
	// A is blocked inside the adapter. Its transaction must still own the gate,
	// including the secrets already persisted before the notification was sent.
	sup.mu.Lock()
	gate := sup.configUpdateGates[spec.ID]
	sup.mu.Unlock()
	if gate.TryLock() {
		gate.Unlock()
		unblock()
		t.Fatal("save released its gate while RPC was outstanding")
	}
	attempted := make(chan struct{})
	workers.Add(1)
	go func() { close(attempted); save("b") }()
	wstestutil.WaitSignal(t, "second save submitted", attempted)
	unblock()
	for i := 0; i < 2; i++ {
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
		select {
		case err := <-done:
			timer.Stop()
			if err != nil {
				t.Fatal(err)
			}
		case <-timer.C:
			t.Fatal("save transaction did not finish")
		}
	}
	var applied ConfigUpdatedParams
	if err := sup.Call(ctx, spec.ID, "test/config_applied", map[string]any{}, &applied); err != nil {
		t.Fatal(err)
	}
	persisted, _, err := state.Get(spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	secrets, err := creds.ExtensionPluginConfigSecrets(spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied.Config, persisted.Config) || applied.ConfigSecrets["api_token"] != secrets["api_token"].Reveal() || applied.Config["endpoint"] != "b" {
		t.Fatalf("adapter did not finish with the final saved configuration")
	}
}

func TestSupervisorConfigFallbackDoesNotReplaceConcurrentLifecycle(t *testing.T) {
	for _, operation := range []string{"restart", "upgrade", "disable"} {
		t.Run(operation, func(t *testing.T) {
			sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "", TimingConfig{})
			ctx := context.Background()
			spec := execSpec("fallback-race", dir, RunModeOnDemand)
			if _, err := sup.Register(spec, true); err != nil {
				t.Fatal(err)
			}
			if err := sup.Call(ctx, spec.ID, MethodExtPing, map[string]any{}, nil); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			sup.beforeConfigFallback = func() { close(entered); <-release }
			done := make(chan ConfigApplyOutcome, 1)
			var worker sync.WaitGroup
			worker.Add(1)
			defer func() { unblock(); worker.Wait() }()
			go func() { defer worker.Done(); done <- sup.NotifyConfigUpdated(ctx, spec.ID, nil, nil) }()
			wstestutil.WaitSignal(t, "method-not-found reply reached fallback boundary", entered)
			var err error
			switch operation {
			case "restart":
				_, err = sup.Restart(ctx, spec.ID)
			case "upgrade":
				spec.RunMode = RunModeBackground
				_, err = sup.OnUpgrade(ctx, spec)
			case "disable":
				_, err = sup.SetEnabled(ctx, spec.ID, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			replacement, _ := sup.Snapshot(spec.ID)
			unblock()
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
			defer timer.Stop()
			var out ConfigApplyOutcome
			select {
			case out = <-done:
			case <-timer.C:
				t.Fatal("fallback did not finish")
			}
			after, _ := sup.Snapshot(spec.ID)
			if out.Action != "not_running" || out.Restarted || after.PID != replacement.PID || after.Enabled != replacement.Enabled || after.ConfigRestartRequired {
				t.Fatalf("stale fallback changed %s: outcome %+v before %+v after %+v", operation, out, replacement, after)
			}
		})
	}
}

// The post-shutdown epoch check is deliberately completed before OnUpgrade.
// Only startup admission can prevent this stale fallback from launching the
// upgraded on-demand adapter that the upgrade intentionally left in standby.
func TestSupervisorConfigFallbackStartupAdmissionFencedByUpgrade(t *testing.T) {
	sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "", TimingConfig{})
	ctx := context.Background()
	spec := execSpec("fallback-admission", dir, RunModeOnDemand)
	var starts atomic.Int32
	sup.opts.BeforeStart = func(spec PluginSpec) (PluginSpec, error) {
		starts.Add(1)
		return spec, nil
	}
	if _, err := sup.Register(spec, true); err != nil {
		t.Fatal(err)
	}
	if err := sup.Call(ctx, spec.ID, MethodExtPing, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if starts.Load() != 1 {
		t.Fatal("initial adapter was not started exactly once")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	sup.beforeConfigFallbackStart = func() { close(entered); <-release }
	var worker sync.WaitGroup
	worker.Add(1)
	defer func() { unblock(); worker.Wait() }()
	done := make(chan ConfigApplyOutcome, 1)
	go func() { defer worker.Done(); done <- sup.NotifyConfigUpdated(ctx, spec.ID, nil, nil) }()
	wstestutil.WaitSignal(t, "fallback passed post-shutdown check before startup admission", entered)
	spec.Command = append(spec.Command, "upgraded-standby")
	upgraded, err := sup.OnUpgrade(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Running || !upgraded.Enabled || upgraded.RunMode != RunModeOnDemand {
		t.Fatalf("upgrade should leave enabled standby: %+v", upgraded)
	}
	unblock()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer timer.Stop()
	var out ConfigApplyOutcome
	select {
	case out = <-done:
	case <-timer.C:
		t.Fatal("fallback did not finish")
	}
	after, _ := sup.Snapshot(spec.ID)
	if starts.Load() != 1 || after.Running || after.PID != 0 || out.Restarted || out.Action != "not_running" || after.ConfigRestartRequired || after.ConfigApplyAction != "" || after.ConfigApplyMessage != "" {
		t.Fatalf("stale fallback admitted a startup or failure hint: starts=%d outcome=%+v snapshot=%+v", starts.Load(), out, after)
	}
}
