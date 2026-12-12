package wsext

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestHelperExtProcesses acts as both an exec-runtime test adapter and a
// kill-on-close host helper when invoked via os.Executable() with
// WS_EXT_TEST_HELPER set.
func TestHelperExtProcesses(t *testing.T) {
	mode := os.Getenv("WS_EXT_TEST_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "adapter":
		runTestExecAdapter()
		os.Exit(0)
	case "host":
		runTestKillHostHelper(t)
		os.Exit(0)
	case "orphan_probe":
		// Deliberately ignore stdin EOF and block; only kill-on-close (Windows
		// Job Object / Linux Pdeathsig) can terminate this process on host kill.
		pidFile := os.Getenv("WS_EXT_ORPHAN_PID_FILE")
		if pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
		}
		<-time.After(60 * time.Second) // Block until killed.
	case "eof_probe":
		// Conforming adapter: blocks reading stdin and exits immediately on EOF
		// (works on all platforms including macOS when the host dies).
		pidFile := os.Getenv("WS_EXT_ORPHAN_PID_FILE")
		if pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
		}
		buf := make([]byte, 64)
		for {
			if _, err := os.Stdin.Read(buf); err != nil {
				os.Exit(0)
			}
		}
	}
}

func runTestKillHostHelper(t *testing.T) {
	pidFile := os.Getenv("WS_EXT_ORPHAN_PID_FILE")
	childMode := os.Getenv("WS_EXT_HOST_CHILD_MODE")
	if childMode == "" {
		childMode = "orphan_probe"
	}
	exe, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	cmd := exec.Command(exe, "-test.run=^TestHelperExtProcesses$")
	cmd.Env = append(os.Environ(),
		"WS_EXT_TEST_HELPER="+childMode,
		"WS_EXT_ORPHAN_PID_FILE="+pidFile,
	)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		os.Exit(4)
	}
	defer stdinPipe.Close()
	mp, err := startManagedProcess(cmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "startManagedProcess failed: %v\n", err)
		os.Exit(3)
	}
	wstestutil.Wait(t, "helper child PID published", func() (bool, string) {
		b, err := os.ReadFile(pidFile)
		return err == nil && strings.TrimSpace(string(b)) != "", fmt.Sprintf("PID file: %q, %v", b, err)
	})
	fmt.Printf("READY %d\n", mp.PID())
	_ = os.Stdout.Sync()
	<-time.After(60 * time.Second) // Block until killed.
}

func runTestExecAdapter() {
	behavior := os.Getenv("WS_EXT_ADAPTER_BEHAVIOR")
	if path := os.Getenv("WS_EXT_ADAPTER_BEHAVIOR_FILE"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		behavior = strings.TrimSpace(string(raw))
	}
	if behavior == "crash_immediately" {
		fmt.Fprintln(os.Stderr, "fatal startup crash")
		os.Exit(1)
	}
	reader := bufio.NewReader(os.Stdin)
	eof := make(chan struct{})
	var writeMu sync.Mutex
	send := func(v any) {
		raw, _ := json.Marshal(v)
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = os.Stdout.Write(append(raw, '\n'))
	}
	var lastInit InitializeParams
	var appliedMu sync.Mutex
	var lastApplied ConfigUpdatedParams
	var syncCount atomic.Int64
	var pingCount int
	var cancelledMu sync.Mutex
	var cancelledChallenges []string
	var nextID int64 = 100
	pendingCh := map[int64]chan map[string]any{}
	var pendingMu sync.Mutex

	callHost := func(method string, params any) map[string]any {
		id := atomic.AddInt64(&nextID, 1)
		ch := make(chan map[string]any, 1)
		pendingMu.Lock()
		pendingCh[id] = ch
		pendingMu.Unlock()
		send(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		return <-ch
	}

	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			close(eof)
			if behavior == "ignore_eof" {
				<-time.After(30 * time.Second) // Block until force-killed.
			}
			return
		}
		line = []byte(strings.TrimSpace(string(line)))
		if len(line) == 0 {
			continue
		}
		var env rpcEnvelope
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		// Response to an Ext -> Host request.
		if env.Method == "" {
			var id int64
			if json.Unmarshal(env.ID, &id) == nil {
				var rawResp map[string]any
				_ = json.Unmarshal(line, &rawResp)
				pendingMu.Lock()
				ch, exists := pendingCh[id]
				delete(pendingCh, id)
				pendingMu.Unlock()
				if exists {
					ch <- rawResp
				}
			}
			continue
		}

		method := env.Method
		id := env.ID
		rawParams := env.Params

		go func(method string, id any, rawParams []byte) {
			switch method {
			case MethodExtInitialize:
				_ = json.Unmarshal(rawParams, &lastInit)
				if behavior == "hang_initialize" {
					if pidFile := os.Getenv("WS_EXT_INIT_PID_FILE"); pidFile != "" {
						_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
					}
					// Hang inside ext/initialize until killed or stdin EOF.
					<-eof
					return
				}
				fmt.Fprintln(os.Stderr, "exec adapter initialized on stderr")
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  MethodExtLog,
					"params":  LogNotification{Level: "info", Message: "adapter started", Fields: map[string]any{"pid": os.Getpid()}},
				})
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  MethodExtProgress,
					"params":  ProgressNotification{Task: "sync", Scope: "inbox", Done: 5, Total: 10},
				})
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": InitializeResult{
						Protocol:     ProtocolV1,
						Capabilities: []string{"chat", "sync_push"},
						Limits: AdapterLimits{
							MaxTextBytes:         16384,
							MaxAttachmentsPerMsg: 5,
							MaxAttachmentBytes:   10485760,
							SupportedReactions:   []string{"+1"},
						},
						AuthState: AuthStateAuthenticated,
					},
				})

			case MethodSyncStart:
				syncCount.Add(1)
				if behavior == "sync_unsupported" {
					send(map[string]any{"jsonrpc": "2.0", "id": id, "error": &RPCError{Code: JSONRPCMethodNotFound, Message: "Method not found"}})
				} else {
					send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				}
			case "test/sync_count":
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"count": syncCount.Load()}})
			case MethodExtPing:
				// Ping proves the host accepted initialize before the fixture crashes.
				if behavior == "crash_after_init" {
					os.Exit(2)
				}
				pingCount++
				if behavior == "drop_pings" {
					// Never answer pings so host hits PingMissLimit and restarts.
					return
				}
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})

			case MethodExtShutdown:
				if behavior == "ignore_eof" {
					// Hang past ShutdownDrainWindow so host must kill us.
					return
				}
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				if behavior != "exit_on_eof_only" {
					os.Exit(0)
				}

			case MethodExtConfigUpdated:
				if behavior == "config_record" {
					var params ConfigUpdatedParams
					_ = json.Unmarshal(rawParams, &params)
					if params.Config["endpoint"] == "a" {
						callHost("test/config_gate", map[string]any{})
					}
					appliedMu.Lock()
					lastApplied = params
					appliedMu.Unlock()
					send(map[string]any{"jsonrpc": "2.0", "id": id, "result": ConfigUpdatedResult{Action: ConfigUpdateActionApplied}})
					return
				}
				if behavior == "config_broken" {
					os.Exit(1)
				}
				if !strings.HasPrefix(behavior, "config_") {
					send(map[string]any{"jsonrpc": "2.0", "id": id, "error": &RPCError{Code: JSONRPCMethodNotFound, Message: "unsupported"}})
					return
				}
				var params ConfigUpdatedParams
				_ = json.Unmarshal(rawParams, &params)
				if behavior == "config_error" {
					send(map[string]any{"jsonrpc": "2.0", "id": id, "error": &RPCError{Code: JSONRPCInternalError, Message: "private " + params.ConfigSecrets["api_token"]}})
					return
				}
				if params.Config["endpoint"] != "new" || params.ConfigSecrets["api_token"] != "updated-secret" || strings.Join(params.ChangedKeys, ",") != "a,endpoint" || strings.Join(params.ChangedSecretKeys, ",") != "api_token,z" {
					send(map[string]any{"jsonrpc": "2.0", "id": id, "error": &RPCError{Code: JSONRPCInvalidParams, Message: "wrong config payload"}})
					return
				}
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": ConfigUpdatedResult{Action: strings.TrimPrefix(behavior, "config_"), Message: "adapter feedback"}})
			case "test/config_applied":
				appliedMu.Lock()
				params := lastApplied
				appliedMu.Unlock()
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": params})
			case MethodExtTestConnection:
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": TestConnectionResult{
						OK:      true,
						State:   StateConnected,
						Message: "healthy",
					},
				})

			case "test/inspect":
				cancelledMu.Lock()
				cancelled := append([]string(nil), cancelledChallenges...)
				cancelledMu.Unlock()
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"pid":                  os.Getpid(),
						"instance_id":          lastInit.InstanceID,
						"config":               lastInit.Config,
						"config_secrets":       lastInit.ConfigSecrets,
						"runtime_session":      lastInit.RuntimeSession,
						"network":              lastInit.Network,
						"cancelled_challenges": cancelled,
					},
				})

			case "test/session_ops":
				// 1. Save runtime_session (including a 64-bit integer beyond float64 precision)
				r1 := callHost(MethodAuthSessionSave, json.RawMessage(`{"runtime_session":{"token":"sess-v2","step":2,"user_id":1100000000000000001}}`))
				// 2. Attempt to overwrite config_secrets (must be refused with -32602)
				r2 := callHost(MethodAuthSessionSave, map[string]any{
					"runtime_session": map[string]any{"token": "sess-v2"},
					"config_secrets":  map[string]any{"api_token": "hacked"},
				})
				// 3. Call reserved & unknown methods (must all be -32601)
				rAction := callHost(MethodExtAction, map[string]any{})
				rHostEv := callHost(MethodHostEvent, map[string]any{})
				rUnk := callHost("unknown/does_not_exist", map[string]any{})
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"save":       r1,
						"bad_save":   r2,
						"ext_action": rAction,
						"host_event": rHostEv,
						"unknown":    rUnk,
					},
				})

			case "test/session_clear":
				r := callHost(MethodAuthSessionClear, map[string]any{})
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": r})

			case "test/start_reauth":
				r := callHost(MethodAuthReauthRequired, AuthChallengeResult{
					Status:      AuthStatusChallenge,
					ChallengeID: "chg-step-1",
					FieldsSchema: []AuthFieldSchema{
						{Key: "cookie", Type: "multiline_secret", Required: true},
						{Key: "sso_url", Type: "external_url"},
					},
					ChallengeAssetBlobID: "blob_01opaque_qr_asset",
					QRText:               "https://auth.example.invalid/qr/1",
					Message:              "Scan QR or paste session cookie",
				})
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": r})

			case MethodAuthSubmit:
				var p AuthSubmitParams
				_ = json.Unmarshal(rawParams, &p)
				if p.Action == AuthActionCancel {
					cancelledMu.Lock()
					cancelledChallenges = append(cancelledChallenges, p.ChallengeID)
					cancelledMu.Unlock()
					send(map[string]any{"jsonrpc": "2.0", "method": "test/auth_cancelled", "params": p})
					send(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": AuthChallengeResult{
							Status:  AuthStatusFailed,
							Message: "cancelled",
						},
					})
					return
				}
				switch p.ChallengeID {
				case "chg-step-1":
					send(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": AuthChallengeResult{
							Status:      AuthStatusChallenge,
							ChallengeID: "chg-step-2",
							FieldsSchema: []AuthFieldSchema{
								{Key: "otp", Type: "secret", Required: true},
							},
							Message: "Enter 6-digit OTP",
						},
					})
				case "chg-step-2":
					// Save runtime_session before replying authenticated!
					_ = callHost(MethodAuthSessionSave, map[string]any{
						"runtime_session": map[string]any{"otp_verified": true, "code": p.Values["otp"]},
					})
					send(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": AuthChallengeResult{
							Status:  AuthStatusAuthenticated,
							Message: "authenticated",
						},
					})
				default:
					send(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": AuthChallengeResult{
							Status:  AuthStatusFailed,
							Message: "unknown challenge",
						},
					})
				}

			default:
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"error":   &RPCError{Code: JSONRPCMethodNotFound, Message: "Method not found"},
				})
			}
		}(method, id, rawParams)
	}
}

func makeExecHelperSupervisor(t *testing.T, behavior string, timing TimingConfig) (*Supervisor, *StateStore, *wscred.Store, string, *[]LogEntry, *sync.Mutex) {
	t.Helper()
	root := t.TempDir()
	stateStore := NewStateStore(filepath.Join(root, StateFileName))
	credStore := wscred.NewStore(filepath.Join(root, "auth", wscred.FileName))
	pluginDir := filepath.Join(root, "extensions", "demo-exec")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var logMu sync.Mutex
	var logs []LogEntry
	env := append(os.Environ(), "WS_EXT_TEST_HELPER=adapter")
	if behavior != "" {
		env = append(env, "WS_EXT_ADAPTER_BEHAVIOR="+behavior)
	}
	sup, err := NewSupervisor(SupervisorOptions{
		StateStore: stateStore,
		CredStore:  credStore,
		Timing:     timing,
		BaseEnv:    env,
		LookPath: func(name string) (string, error) {
			if name == "test-adapter" {
				return exe, nil
			}
			return exec.LookPath(name)
		},
		OnLog: func(e LogEntry) {
			logMu.Lock()
			logs = append(logs, e)
			logMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewSupervisor: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sup.Close(ctx)
	})
	return sup, stateStore, credStore, pluginDir, &logs, &logMu
}

func execSpec(id, dir, runMode string) PluginSpec {
	return PluginSpec{
		ID:                id,
		Dir:               dir,
		Runtime:           RuntimeExec,
		Command:           []string{"test-adapter", "-test.run=^TestHelperExtProcesses$"},
		RunMode:           runMode,
		TrustConsentValid: true,
		SecretConfigKeys:  []string{"api_token"},
	}
}

func TestSupervisorLifecycleModes2TierCredsAndAuthStateMachine(t *testing.T) {
	timing := TimingConfig{
		InitializeTimeout:      5 * time.Second,
		PingInterval:           200 * time.Millisecond,
		PingTimeout:            2 * time.Second,
		PingMissLimit:          3,
		ShutdownDrainWindow:    500 * time.Millisecond,
		OnDemandIdleStop:       350 * time.Millisecond,
		ReauthChallengeTimeout: 5 * time.Second,
	}
	sup, stateStore, credStore, pluginDir, logs, logMu := makeExecHelperSupervisor(t, "exit_on_eof_only", timing)

	// Pre-populate tier-1 config_secrets (user-managed) and tier-2 runtime_session.
	if _, err := credStore.SetExtensionPluginConfigSecret("demo-exec", "api_token", wscred.NewSecret("user-static-secret-1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := credStore.SaveExtensionPluginRuntimeSession("demo-exec", map[string]any{"token": "sess-v1"}); err != nil {
		t.Fatal(err)
	}

	// 1. Disabled plugin runs 0 processes and refuses Call.
	snap, err := sup.Register(execSpec("demo-exec", pluginDir, RunModeBackground), false)
	if err != nil {
		t.Fatalf("Register disabled: %v", err)
	}
	if snap.Running || snap.PID != 0 || snap.InstanceID == "" {
		t.Fatalf("disabled snap = %+v, want not running with minted instance_id", snap)
	}
	instanceID := snap.InstanceID
	if err := sup.Call(context.Background(), "demo-exec", "test/inspect", nil, nil); !errors.Is(err, ErrPluginDisabled) {
		t.Fatalf("Call on disabled = %v, want ErrPluginDisabled", err)
	}

	// SetConfig strips declared SecretConfigKeys so secrets never hit extensions-state.json.
	if _, err := sup.SetConfig("demo-exec", map[string]any{
		"server_url": "https://chat.example.invalid",
		"api_token":  "must-be-stripped",
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	psDisk, _, _ := stateStore.Get("demo-exec")
	if _, leaked := psDisk.Config["api_token"]; leaked {
		t.Fatal("secret config key leaked into extensions-state.json")
	}

	// 2. Enable in background mode -> auto-spawns and hydrates ext/initialize.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := sup.SetEnabled(ctx, "demo-exec", true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if err := sup.WaitRunning(ctx, "demo-exec"); err != nil {
		t.Fatalf("WaitRunning: %v", err)
	}

	var inspected map[string]any
	if err := sup.Call(ctx, "demo-exec", "test/inspect", nil, &inspected); err != nil {
		t.Fatalf("test/inspect: %v", err)
	}
	if inspected["instance_id"] != instanceID {
		t.Fatalf("adapter saw instance_id=%v, want %s", inspected["instance_id"], instanceID)
	}
	secMap := inspected["config_secrets"].(map[string]any)
	if secMap["api_token"] != "user-static-secret-1234" {
		t.Fatalf("adapter config_secrets = %#v", secMap)
	}
	sessMap := inspected["runtime_session"].(map[string]any)
	if sessMap["token"] != "sess-v1" {
		t.Fatalf("adapter runtime_session = %#v", sessMap)
	}
	netMap := inspected["network"].(map[string]any)
	if netMap["tls_verify"] != true {
		t.Fatalf("adapter network.tls_verify = %v, want true", netMap["tls_verify"])
	}

	// Snapshot JSON must never leak config_secrets or runtime_session.
	snapNow, _ := sup.Snapshot("demo-exec")
	snapJSON, _ := json.Marshal(snapNow)
	for _, secret := range []string{"user-static-secret-1234", "sess-v1"} {
		if strings.Contains(string(snapJSON), secret) {
			t.Fatalf("snapshot leaked secret %q: %s", secret, snapJSON)
		}
	}

	// Verify ext/test_connection and stderr + ext/log routing.
	tc, err := sup.TestConnection(ctx, "demo-exec")
	if err != nil || !tc.OK || tc.State != StateConnected {
		t.Fatalf("TestConnection = (%+v, %v)", tc, err)
	}
	logMu.Lock()
	var sawStderr, sawExtLog bool
	for _, entry := range *logs {
		if entry.Source == "stderr" && strings.Contains(entry.Message, "exec adapter initialized") {
			sawStderr = true
		}
		if entry.Source == MethodExtLog && entry.Message == "adapter started" {
			sawExtLog = true
		}
	}
	logMu.Unlock()
	if !sawStderr || !sawExtLog {
		t.Fatalf("logs missing stderr=%v ext/log=%v", sawStderr, sawExtLog)
	}

	// 3. 2-tier wscred isolation + reserved/unknown -32601 via live adapter RPCs.
	var ops map[string]any
	if err := sup.Call(ctx, "demo-exec", "test/session_ops", nil, &ops); err != nil {
		t.Fatalf("test/session_ops: %v", err)
	}
	badSaveErr := ops["bad_save"].(map[string]any)["error"].(map[string]any)
	if int(badSaveErr["code"].(float64)) != JSONRPCInvalidParams {
		t.Fatalf("bad_save error = %#v, want -32602", badSaveErr)
	}
	for _, key := range []string{"ext_action", "host_event", "unknown"} {
		e := ops[key].(map[string]any)["error"].(map[string]any)
		if int(e["code"].(float64)) != JSONRPCMethodNotFound {
			t.Fatalf("%s error = %#v, want -32601", key, e)
		}
	}
	// Verify tier-1 config_secrets stayed untouched while tier-2 updated to sess-v2
	// with exact 64-bit integer precision preserved.
	storedSecrets, _ := credStore.ExtensionPluginConfigSecrets("demo-exec")
	if storedSecrets["api_token"].Reveal() != "user-static-secret-1234" {
		t.Fatal("tier-1 config_secrets was modified")
	}
	storedSessRaw, _ := credStore.ExtensionPluginRuntimeSessionRaw("demo-exec")
	if !strings.Contains(string(storedSessRaw), `"token":"sess-v2"`) || !strings.Contains(string(storedSessRaw), `"user_id":1100000000000000001`) {
		t.Fatalf("runtime_session = %s, want sess-v2 and exact 64-bit user_id", storedSessRaw)
	}
	// Verify re-hydration through ext/initialize preserves exact 64-bit integer.
	if _, err := sup.Restart(ctx, "demo-exec"); err != nil {
		t.Fatalf("Restart after session_save: %v", err)
	}
	var inspectedRaw json.RawMessage
	if err := sup.Call(ctx, "demo-exec", "test/inspect", nil, &inspectedRaw); err != nil {
		t.Fatalf("test/inspect after restart: %v", err)
	}
	if !strings.Contains(string(inspectedRaw), `"user_id":1100000000000000001`) {
		t.Fatalf("re-hydrated ext/initialize lost 64-bit integer precision: %s", inspectedRaw)
	}

	// 4. Multi-step interactive re-auth loop (including opaque challenge_asset_blob_id).
	if err := sup.Call(ctx, "demo-exec", "test/start_reauth", nil, nil); err != nil {
		t.Fatalf("test/start_reauth: %v", err)
	}
	snapAuth, _ := sup.Snapshot("demo-exec")
	if snapAuth.Status != StateReauthRequired || snapAuth.ActiveChallenge == nil {
		t.Fatalf("expected active challenge, got %+v", snapAuth)
	}
	if snapAuth.ActiveChallenge.ChallengeID != "chg-step-1" ||
		snapAuth.ActiveChallenge.ChallengeAssetBlobID != "blob_01opaque_qr_asset" ||
		snapAuth.ActiveChallenge.QRText != "https://auth.example.invalid/qr/1" ||
		len(snapAuth.ActiveChallenge.FieldsSchema) != 2 {
		t.Fatalf("step-1 challenge mismatch: %+v", snapAuth.ActiveChallenge)
	}
	// Mismatched challenge_id must be rejected locally.
	if _, err := sup.SubmitAuth(ctx, "demo-exec", "wrong-id", map[string]string{}); !errors.Is(err, ErrChallengeMismatch) {
		t.Fatalf("SubmitAuth wrong-id err = %v, want ErrChallengeMismatch", err)
	}
	// Step 1 -> Step 2 challenge.
	res2, err := sup.SubmitAuth(ctx, "demo-exec", "chg-step-1", map[string]string{"cookie": "line1\nline2"})
	if err != nil || res2.Status != AuthStatusChallenge || res2.ChallengeID != "chg-step-2" {
		t.Fatalf("SubmitAuth step 1 = (%+v, %v)", res2, err)
	}
	// Step 2 -> authenticated + updated runtime_session.
	res3, err := sup.SubmitAuth(ctx, "demo-exec", "chg-step-2", map[string]string{"otp": "123456"})
	if err != nil || res3.Status != AuthStatusAuthenticated {
		t.Fatalf("SubmitAuth step 2 = (%+v, %v)", res3, err)
	}
	snapDone, _ := sup.Snapshot("demo-exec")
	if snapDone.ActiveChallenge != nil || snapDone.AuthState != AuthStateAuthenticated {
		t.Fatalf("after reauth snap = %+v", snapDone)
	}
	sessAfterAuth, _ := credStore.ExtensionPluginRuntimeSession("demo-exec")
	if sessAfterAuth["otp_verified"] != true {
		t.Fatalf("runtime_session after reauth = %#v, want otp_verified=true", sessAfterAuth)
	}

	// auth/session_clear clears only runtime_session, keeping config_secrets.
	if err := sup.Call(ctx, "demo-exec", "test/session_clear", nil, nil); err != nil {
		t.Fatalf("test/session_clear: %v", err)
	}
	sessCleared, _ := credStore.ExtensionPluginRuntimeSession("demo-exec")
	if len(sessCleared) != 0 {
		t.Fatalf("expected cleared runtime_session, got %#v", sessCleared)
	}
	storedSecrets2, _ := credStore.ExtensionPluginConfigSecrets("demo-exec")
	if storedSecrets2["api_token"].Reveal() != "user-static-secret-1234" {
		t.Fatal("config_secrets lost after auth/session_clear")
	}

	// 5. On-demand idle stop (even while ext/ping ticks!) and transparent lazy restart.
	if _, err := sup.SetRunMode(ctx, "demo-exec", RunModeOnDemand); err != nil {
		t.Fatalf("SetRunMode(on-demand): %v", err)
	}
	waitCondition(t, 3*time.Second, "on-demand idle stop", func() bool {
		s, _ := sup.Snapshot("demo-exec")
		return !s.Running
	})
	// Next call lazily restarts the on-demand adapter with the same instance_id.
	var inspected2 map[string]any
	if err := sup.Call(ctx, "demo-exec", "test/inspect", nil, &inspected2); err != nil {
		t.Fatalf("lazy restart test/inspect: %v", err)
	}
	if inspected2["instance_id"] != instanceID {
		t.Fatalf("instance_id drifted across lazy restart: %v != %s", inspected2["instance_id"], instanceID)
	}

	// 6. OnUpgrade keeps instance_id; OnUninstall drops state and wscred.
	if _, err := sup.OnUpgrade(ctx, execSpec("demo-exec", pluginDir, RunModeBackground)); err != nil {
		t.Fatalf("OnUpgrade: %v", err)
	}
	snapUp, _ := sup.Snapshot("demo-exec")
	if snapUp.InstanceID != instanceID {
		t.Fatalf("instance_id changed on upgrade: %s != %s", snapUp.InstanceID, instanceID)
	}
	if err := sup.OnUninstall(ctx, "demo-exec"); err != nil {
		t.Fatalf("OnUninstall: %v", err)
	}
	if _, ok, _ := stateStore.Get("demo-exec"); ok {
		t.Fatal("extensions-state.json entry remained after OnUninstall")
	}
	secAfterUninstall, _ := credStore.ExtensionPluginConfigSecrets("demo-exec")
	if len(secAfterUninstall) != 0 {
		t.Fatalf("wscred secrets remained after OnUninstall: %v", len(secAfterUninstall))
	}
}

func TestSupervisorReauthChallengeTimeoutAndCancel(t *testing.T) {
	timing := TimingConfig{
		InitializeTimeout:      5 * time.Second,
		ShutdownDrainWindow:    300 * time.Millisecond,
		ReauthChallengeTimeout: 120 * time.Millisecond,
	}
	sup, _, _, pluginDir, _, _ := makeExecHelperSupervisor(t, "", timing)
	cancelReceived := make(chan struct{}, 1)
	sup.opts.OnNotification = func(pluginID, method string, params json.RawMessage) {
		if pluginID == "demo-exec" && method == "test/auth_cancelled" {
			select {
			case cancelReceived <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()

	if _, err := sup.Register(execSpec("demo-exec", pluginDir, RunModeBackground), true); err != nil {
		t.Fatal(err)
	}
	if err := sup.WaitRunning(ctx, "demo-exec"); err != nil {
		t.Fatal(err)
	}
	if err := sup.Call(ctx, "demo-exec", "test/start_reauth", nil, nil); err != nil {
		t.Fatal(err)
	}
	// Timeout clears the local challenge before its asynchronous auth/submit
	// reaches the adapter. Observe receipt there before inspecting either side.
	wstestutil.WaitSignal(t, "adapter received timed-out challenge cancellation", cancelReceived)
	if s, _ := sup.Snapshot("demo-exec"); s.ActiveChallenge != nil {
		t.Fatalf("challenge remained active after cancellation: %#v", s.ActiveChallenge)
	}
	var inspected map[string]any
	if err := sup.Call(ctx, "demo-exec", "test/inspect", nil, &inspected); err != nil {
		t.Fatal(err)
	}
	cancelled, _ := inspected["cancelled_challenges"].([]any)
	if len(cancelled) != 1 || cancelled[0] != "chg-step-1" {
		t.Fatalf("expected adapter to receive cancel for chg-step-1, got %#v", cancelled)
	}
}

func TestSupervisorPingMissRestartAndForcedDrainKill(t *testing.T) {
	// 1. Ping misses trigger automatic restart with a new PID.
	timing := TimingConfig{
		InitializeTimeout:   5 * time.Second,
		PingInterval:        60 * time.Millisecond,
		PingTimeout:         40 * time.Millisecond,
		PingMissLimit:       3,
		ShutdownDrainWindow: 200 * time.Millisecond,
		CrashBackoffInitial: 30 * time.Millisecond,
		CrashBackoffMax:     100 * time.Millisecond,
	}
	sup, _, _, pluginDir, _, _ := makeExecHelperSupervisor(t, "drop_pings", timing)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if _, err := sup.Register(execSpec("demo-exec", pluginDir, RunModeBackground), true); err != nil {
		t.Fatal(err)
	}
	if err := sup.WaitRunning(ctx, "demo-exec"); err != nil {
		t.Fatal(err)
	}
	firstSnap, _ := sup.Snapshot("demo-exec")
	firstPID := firstSnap.PID
	if firstPID <= 0 {
		t.Fatalf("expected valid PID, got %d", firstPID)
	}
	waitCondition(t, 4*time.Second, "ping miss restart", func() bool {
		s, _ := sup.Snapshot("demo-exec")
		return s.Running && s.PID > 0 && s.PID != firstPID
	})

	// 2. Hung adapter ignoring ext/shutdown and stdin EOF is force-killed after drain window.
	sup2, _, _, pluginDir2, _, _ := makeExecHelperSupervisor(t, "ignore_eof", TimingConfig{
		InitializeTimeout:   5 * time.Second,
		ShutdownDrainWindow: 150 * time.Millisecond,
	})
	if _, err := sup2.Register(execSpec("demo-exec", pluginDir2, RunModeBackground), true); err != nil {
		t.Fatal(err)
	}
	if err := sup2.WaitRunning(ctx, "demo-exec"); err != nil {
		t.Fatal(err)
	}
	hungSnap, _ := sup2.Snapshot("demo-exec")
	stopDone := make(chan struct{})
	var stopErr error
	go func() { _, stopErr = sup2.SetEnabled(ctx, "demo-exec", false); close(stopDone) }()
	wstestutil.WaitSignal(t, "forced shutdown completed", stopDone)
	if stopErr != nil {
		t.Fatal(stopErr)
	}
	waitCondition(t, 2*time.Second, "hung process dead", func() bool {
		return !isPIDAlive(hungSnap.PID)
	})
}

func TestSupervisorCrashGiveUpAndManualRestart(t *testing.T) {
	timing := TimingConfig{
		PingInterval:        50 * time.Millisecond,
		InitializeTimeout:   3 * time.Second,
		ShutdownDrainWindow: 100 * time.Millisecond,
		CrashBackoffInitial: 15 * time.Millisecond,
		CrashBackoffMax:     30 * time.Millisecond,
		CrashGiveUpCount:    5,
		CrashGiveUpWindow:   1 * time.Minute,
	}
	sup, _, _, pluginDir, _, _ := makeExecHelperSupervisor(t, "", timing)
	behaviorFile := filepath.Join(t.TempDir(), "behavior")
	if err := os.WriteFile(behaviorFile, []byte("crash_after_init"), 0o600); err != nil {
		t.Fatal(err)
	}
	sup.opts.BaseEnv = append(sup.opts.BaseEnv, "WS_EXT_ADAPTER_BEHAVIOR_FILE="+behaviorFile)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := sup.Register(execSpec("demo-exec", pluginDir, RunModeBackground), true); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 8*time.Second, "give up after 5 crashes", func() bool {
		s, _ := sup.Snapshot("demo-exec")
		return s.ManualRestartRequired && s.Status == StateError && !s.Running && s.CrashCount >= 5
	})
	if err := sup.Call(ctx, "demo-exec", "test/inspect", nil, nil); !errors.Is(err, ErrManualRestartRequired) {
		t.Fatalf("Call while given up = %v, want ErrManualRestartRequired", err)
	}
	if err := os.WriteFile(behaviorFile, []byte("exit_on_eof_only"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := sup.Restart(ctx, "demo-exec")
	if err != nil {
		t.Fatalf("manual restart: %v", err)
	}
	if !snap.Running || snap.ManualRestartRequired || snap.CrashCount != 0 {
		t.Fatalf("restart did not clear give-up state: %+v", snap)
	}
	runner, err := sup.runner("demo-exec")
	if err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	crashTimes, consecutive := len(runner.crashTimes), runner.consecutiveCrashes
	runner.mu.Unlock()
	if crashTimes != 0 || consecutive != 0 {
		t.Fatalf("crash state = %d/%d", crashTimes, consecutive)
	}
	var result map[string]any
	if err := sup.Call(ctx, "demo-exec", "test/inspect", nil, &result); err != nil {
		t.Fatalf("RPC after manual restart: %v", err)
	}
	if len(result) == 0 {
		t.Fatal("healthy fixture returned no inspection result")
	}
}

func TestSupervisorPythonRuntimeAdapterLaunchAndEnv(t *testing.T) {
	if _, _, err := ResolvePython(runtime.GOOS, os.Getenv, nil); err != nil {
		t.Skipf("python3 unavailable in test environment: %v", err)
	}
	root := t.TempDir()
	pluginDir := filepath.Join(root, "extensions", "demo-py")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `import json, os, sys

for raw in sys.stdin:
    line = raw.strip()
    if not line:
        continue
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "ext/initialize":
        sys.stderr.write("python stderr ready\n")
        sys.stderr.flush()
        sys.stdout.write(json.dumps({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "protocol": "ws-ext/v1",
                "capabilities": ["chat"],
                "limits": {"max_text_bytes": 4096},
                "auth_state": "authenticated",
            },
        }) + "\n")
        sys.stdout.flush()
    elif method == "test/env":
        sys.stdout.write(json.dumps({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "PYTHONUTF8": os.environ.get("PYTHONUTF8"),
                "PYTHONUNBUFFERED": os.environ.get("PYTHONUNBUFFERED"),
                "HTTP_PROXY": os.environ.get("HTTP_PROXY"),
                "SSL_CERT_FILE": os.environ.get("SSL_CERT_FILE"),
            },
        }) + "\n")
        sys.stdout.flush()
    elif method == "ext/shutdown":
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {}}) + "\n")
        sys.stdout.flush()
`
	if err := os.WriteFile(filepath.Join(pluginDir, "adapter.py"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	// Leaving TLSVerify nil must still pass tls_verify=true to the adapter.
	netOpts := NetworkOptions{
		HTTPProxy:    "http://proxy.example.invalid:8080",
		CABundlePath: "/etc/ssl/test-ca.pem",
	}
	sup, err := NewSupervisor(SupervisorOptions{
		StateStore: NewStateStore(filepath.Join(root, StateFileName)),
		CredStore:  wscred.NewStore(filepath.Join(root, "auth", wscred.FileName)),
		Network:    &netOpts,
		Timing:     TimingConfig{InitializeTimeout: 5 * time.Second, ShutdownDrainWindow: 1 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close(context.Background())

	if _, err := sup.Register(PluginSpec{
		ID:                "demo-py",
		Dir:               pluginDir,
		Runtime:           RuntimePython,
		Entrypoint:        "adapter.py",
		RunMode:           RunModeOnDemand,
		TrustConsentValid: true,
	}, true); err != nil {
		t.Fatal(err)
	}
	// On-demand python plugin starts with 0 processes.
	if s, _ := sup.Snapshot("demo-py"); s.Running {
		t.Fatal("on-demand python plugin should not spawn before first call")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var envOut map[string]string
	if err := sup.Call(ctx, "demo-py", "test/env", nil, &envOut); err != nil {
		t.Fatalf("python test/env: %v", err)
	}
	if envOut["PYTHONUTF8"] != "1" || envOut["PYTHONUNBUFFERED"] != "1" ||
		envOut["HTTP_PROXY"] != netOpts.HTTPProxy || envOut["SSL_CERT_FILE"] != netOpts.CABundlePath {
		t.Fatalf("python env = %#v", envOut)
	}
	if !sup.netCfg.TLSVerify {
		t.Fatal("partial NetworkOptions with nil TLSVerify must default TLSVerify=true")
	}
}

func TestSupervisorUninstallDuringInFlightInitializeCancelsAndCleansUp(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "init.pid")
	root := t.TempDir()
	stateStore := NewStateStore(filepath.Join(root, StateFileName))
	credStore := wscred.NewStore(filepath.Join(root, "auth", wscred.FileName))
	pluginDir := filepath.Join(root, "extensions", "demo-hang")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(SupervisorOptions{
		StateStore: stateStore,
		CredStore:  credStore,
		Timing: TimingConfig{
			InitializeTimeout:   15 * time.Second,
			ShutdownDrainWindow: 200 * time.Millisecond,
		},
		BaseEnv: append(os.Environ(),
			"WS_EXT_TEST_HELPER=adapter",
			"WS_EXT_ADAPTER_BEHAVIOR=hang_initialize",
			"WS_EXT_INIT_PID_FILE="+pidFile,
		),
		LookPath: func(name string) (string, error) {
			if name == "test-adapter" {
				return exe, nil
			}
			return exec.LookPath(name)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close(context.Background())

	if _, err := sup.Register(execSpec("demo-hang", pluginDir, RunModeBackground), true); err != nil {
		t.Fatal(err)
	}
	// Wait until the adapter subprocess has started and is blocked inside ext/initialize.
	var childPID int
	waitCondition(t, 5*time.Second, "adapter entered hanging ext/initialize", func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || pid <= 0 {
			return false
		}
		childPID = pid
		return isPIDAlive(childPID)
	})

	// Uninstall while ext/initialize is still in flight must cancel it immediately and leave no process alive.
	uninstallDone := make(chan struct{})
	var uninstallErr error
	go func() { uninstallErr = sup.OnUninstall(context.Background(), "demo-hang"); close(uninstallDone) }()
	wstestutil.WaitSignal(t, "uninstall canceled in-flight initialize", uninstallDone)
	if uninstallErr != nil {
		t.Fatal(uninstallErr)
	}
	waitCondition(t, 2*time.Second, "in-flight adapter process killed on uninstall", func() bool {
		return !isPIDAlive(childPID)
	})
	if _, ok := sup.Snapshot("demo-hang"); ok {
		t.Fatal("uninstalled plugin still present in Supervisor")
	}
}

func TestKillHostProcessLeavesNoOrphanAdapter(t *testing.T) {
	runCase := func(t *testing.T, childMode string) {
		t.Helper()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		pidFile := filepath.Join(t.TempDir(), "orphan.pid")
		hostCmd := exec.Command(exe, "-test.run=^TestHelperExtProcesses$")
		hostCmd.Env = append(os.Environ(),
			"WS_EXT_TEST_HELPER=host",
			"WS_EXT_HOST_CHILD_MODE="+childMode,
			"WS_EXT_ORPHAN_PID_FILE="+pidFile,
		)
		stdout, err := hostCmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := hostCmd.Start(); err != nil {
			t.Fatalf("start helper host: %v", err)
		}
		defer func() {
			_ = hostCmd.Process.Kill()
			_ = hostCmd.Wait()
		}()

		readyCh := make(chan int, 1)
		go func() {
			sc := bufio.NewScanner(stdout)
			for sc.Scan() {
				line := sc.Text()
				if rest, ok := strings.CutPrefix(line, "READY "); ok {
					if pid, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
						readyCh <- pid
						return
					}
				}
			}
		}()

		var adapterPID int
		select {
		case adapterPID = <-readyCh:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for helper host READY")
		}
		if adapterPID <= 0 || !isPIDAlive(adapterPID) {
			t.Fatalf("expected live adapter PID, got %d", adapterPID)
		}

		// Abruptly kill the host process (SIGKILL / TerminateProcess, NOT clean stop).
		if err := hostCmd.Process.Kill(); err != nil {
			t.Fatalf("kill helper host: %v", err)
		}
		_ = hostCmd.Wait()

		waitCondition(t, 4*time.Second, "adapter terminated on abrupt host death", func() bool {
			return !isPIDAlive(adapterPID)
		})
	}

	// Conforming stdin-EOF adapter must exit on abrupt host death on every OS.
	t.Run("conforming_stdin_eof", func(t *testing.T) {
		runCase(t, "eof_probe")
	})

	// Non-conforming adapter ignoring stdin EOF must still be killed by the OS
	// kill-on-close binding on Windows (Job Object) and Linux (Pdeathsig).
	t.Run("nonconforming_kill_on_close", func(t *testing.T) {
		if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
			t.Skip("OS-enforced kill-on-close for non-conforming adapters requires Windows Job Object or Linux Pdeathsig")
		}
		runCase(t, "orphan_probe")
	})
}

func waitCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	wstestutil.WaitFor(t, timeout, desc, func() (bool, string) {
		ready := cond()
		return ready, fmt.Sprintf("condition satisfied: %t", ready)
	})
}

// Register holds s.mu while updating an existing runner. Runner-side closed
// checks must complete even while that registration waits for runner.mu.
func TestSupervisorRegisterClosedCheckLockOrder(t *testing.T) {
	sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "", TimingConfig{})
	spec := execSpec("demo-exec", dir, RunModeOnDemand)
	if _, err := sup.Register(spec, false); err != nil {
		t.Fatal(err)
	}
	runner, err := sup.runner(spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	locked := true
	defer func() {
		if locked {
			runner.mu.Unlock()
		}
	}()
	registered := make(chan struct{})
	var registerErr error
	go func() { _, registerErr = sup.Register(spec, false); close(registered) }()
	wstestutil.Wait(t, "Register holds supervisor lock while waiting for runner", func() (bool, string) {
		if sup.mu.TryLock() {
			sup.mu.Unlock()
			return false, "not yet locked"
		}
		return true, "Register acquired supervisor lock"
	})
	checked := make(chan struct{})
	go func() { _ = runner.sup.isClosed(); close(checked) }()
	wstestutil.WaitSignal(t, "runner closed check independent of Register", checked)
	runner.mu.Unlock()
	locked = false
	wstestutil.WaitSignal(t, "Register completed", registered)
	if registerErr != nil {
		t.Fatal(registerErr)
	}
}

func TestSupervisorGracefulShutdownKillsBlockedStdin(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestHelperExtProcesses$")
	cmd.Env = append(os.Environ(), "WS_EXT_TEST_HELPER=orphan_probe")
	mp, err := startManagedProcess(cmd)
	if err != nil {
		t.Fatal(err)
	}
	input := &stalledTransportInput{entered: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
	outR, outW := io.Pipe()
	tr := NewTransport(input, outR, TransportOptions{})
	released := make(chan struct{})
	go func() { <-mp.Done(); close(input.release); close(released) }()
	defer func() {
		_ = mp.Kill()
		wstestutil.WaitSignal(t, "fixture process reaped", released)
		_ = tr.Close()
		_ = outW.Close()
		_ = outR.Close()
		wstestutil.WaitSignal(t, "transport reader stopped", tr.Done())
	}()
	sup := &Supervisor{timing: TimingConfig{ShutdownDrainWindow: 100 * time.Millisecond}}
	runner := &pluginRunner{sup: sup}
	done := make(chan struct{})
	go func() { runner.gracefulShutdown(mp, tr); close(done) }()
	wstestutil.WaitSignal(t, "shutdown write entered", input.entered)
	wstestutil.WaitSignal(t, "shutdown closed stdin despite blocked Write", input.closed)
	wstestutil.WaitSignal(t, "shutdown killed and reaped non-reading child", done)
	select {
	case <-mp.Done():
	default:
		t.Fatal("shutdown returned with child alive")
	}
}

// The on-demand fixture starts through Call/ensureRunning while another caller
// repeatedly refreshes its registration. Keep the loop bounded for race runs.
func TestSupervisorConcurrentRegisterAndCallStartsHealthyAdapter(t *testing.T) {
	sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "exit_on_eof_only", TimingConfig{})
	spec := execSpec("demo-exec", dir, RunModeOnDemand)
	if _, err := sup.Register(spec, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	start := make(chan struct{})
	registered := make(chan struct{})
	called := make(chan struct{})
	var registerErr, callErr error
	go func() {
		defer close(registered)
		<-start
		for i := 0; i < 32; i++ {
			if _, err := sup.Register(spec, true); err != nil {
				registerErr = err
				return
			}
		}
	}()
	go func() {
		defer close(called)
		<-start
		for i := 0; i < 32; i++ {
			var result map[string]any
			if err := sup.Call(ctx, spec.ID, "test/inspect", nil, &result); err != nil {
				callErr = err
				return
			}
			if len(result) == 0 {
				callErr = errors.New("healthy fixture returned empty inspection")
				return
			}
		}
	}()
	close(start)
	wstestutil.WaitSignal(t, "concurrent registrations completed", registered)
	wstestutil.WaitSignal(t, "concurrent Calls started healthy adapter and completed", called)
	if registerErr != nil {
		t.Fatalf("concurrent Register: %v", registerErr)
	}
	if callErr != nil {
		t.Fatalf("concurrent Call: %v", callErr)
	}
	snap, ok := sup.Snapshot(spec.ID)
	if !ok || !snap.Running || snap.ManualRestartRequired {
		t.Fatalf("healthy adapter after concurrent calls: %+v", snap)
	}
}

func TestSupervisorBeforeStartRefreshAndNil(t *testing.T) {
	for _, hook := range []bool{false, true} {
		t.Run(strconv.FormatBool(hook), func(t *testing.T) {
			sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "exit_on_eof_only", TimingConfig{})
			if hook {
				sup.opts.BeforeStart = func(spec PluginSpec) (PluginSpec, error) {
					spec.RunMode = RunModeBackground
					spec.WebhookIngress = true
					spec.SecretConfigKeys = []string{"new_secret"}
					return spec, nil
				}
			}
			spec := execSpec("demo-exec", dir, RunModeOnDemand)
			if _, err := sup.Register(spec, true); err != nil {
				t.Fatal(err)
			}
			if _, err := sup.Restart(context.Background(), spec.ID); err != nil {
				t.Fatal(err)
			}
			r, _ := sup.runner(spec.ID)
			r.mu.Lock()
			defer r.mu.Unlock()
			if hook && (r.spec.RunMode != RunModeBackground || !r.spec.WebhookIngress || len(r.spec.SecretConfigKeys) != 1 || r.spec.SecretConfigKeys[0] != "new_secret") {
				t.Fatalf("refresh lost: %+v", r.spec)
			}
			if !hook && (r.spec.RunMode != spec.RunMode || r.spec.WebhookIngress) {
				t.Fatalf("nil hook changed spec: %+v", r.spec)
			}
		})
	}
}

func TestSupervisorBeforeStartValidationFailures(t *testing.T) {
	for _, background := range []bool{false, true} {
		for _, invalid := range []bool{false, true} {
			t.Run(fmt.Sprintf("background=%v/invalid=%v", background, invalid), func(t *testing.T) {
				sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "exit_on_eof_only", TimingConfig{})
				var fixed atomic.Bool
				sup.opts.BeforeStart = func(spec PluginSpec) (PluginSpec, error) {
					if fixed.Load() {
						return spec, nil
					}
					if invalid {
						return spec, fmt.Errorf("missing entrypoint: %w", ErrPluginSpecInvalid)
					}
					spec.TrustConsentValid = false
					return spec, nil
				}
				mode := RunModeOnDemand
				if background {
					mode = RunModeBackground
				}
				spec := execSpec("demo-exec", dir, mode)
				if _, err := sup.Register(spec, true); err != nil {
					t.Fatal(err)
				}
				want := ErrTrustConsentRequired
				if invalid {
					want = ErrPluginSpecInvalid
				}
				if !background {
					snap, err := sup.Restart(context.Background(), spec.ID)
					if !errors.Is(err, want) || snap.Status != StateError {
						t.Fatalf("restart: %+v %v", snap, err)
					}
					var out any
					if err := sup.Call(context.Background(), spec.ID, "test/inspect", nil, &out); !errors.Is(err, want) {
						t.Fatalf("call: %v", err)
					}
				}
				wstestutil.Wait(t, "validation failure published", func() (bool, string) {
					snap, _ := sup.Snapshot(spec.ID)
					return snap.Status == StateError, fmt.Sprintf("%+v", snap)
				})
				r, _ := sup.runner(spec.ID)
				r.mu.Lock()
				if len(r.crashTimes) != 0 || r.consecutiveCrashes != 0 || r.backoffTimer != nil || r.manualRestartRequired || r.proc != nil || r.message == "" {
					t.Errorf("validation failure entered crash lifecycle: %+v", r.snapshotLocked())
				}
				if invalid && r.message != "missing entrypoint: "+ErrPluginSpecInvalid.Error() {
					t.Errorf("message: %s", r.message)
				}
				r.mu.Unlock()
				if _, err := sup.TestConnection(context.Background(), spec.ID); !errors.Is(err, want) {
					t.Fatalf("test connection: %v", err)
				}
				upgraded := spec
				upgraded.RunMode = RunModeBackground
				if snap, err := sup.OnUpgrade(context.Background(), upgraded); !errors.Is(err, want) || snap.Status != StateError {
					t.Fatalf("upgrade validation: %+v %v", snap, err)
				}
				fixed.Store(true)
				// A rejected consent refresh is cached; emulate the owner's fresh grant.
				if !invalid {
					r.mu.Lock()
					r.spec.TrustConsentValid = true
					r.mu.Unlock()
				}
				if snap, err := sup.Restart(context.Background(), spec.ID); err != nil || !snap.Running {
					t.Fatalf("recovery: %+v %v", snap, err)
				}
			})
		}
	}
}

func TestSupervisorBeforeStartUpgradeEpoch(t *testing.T) {
	for _, hookError := range []bool{false, true} {
		t.Run(strconv.FormatBool(hookError), func(t *testing.T) {
			sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, "exit_on_eof_only", TimingConfig{})
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			sup.opts.BeforeStart = func(spec PluginSpec) (PluginSpec, error) {
				close(entered)
				<-release
				spec.SecretConfigKeys = []string{"stale"}
				if hookError {
					return spec, ErrPluginSpecInvalid
				}
				return spec, nil
			}
			spec := execSpec("demo-exec", dir, RunModeOnDemand)
			if _, err := sup.Register(spec, true); err != nil {
				t.Fatal(err)
			}
			r, _ := sup.runner(spec.ID)
			r.mu.Lock()
			epoch, state := r.stopEpoch, r.state
			r.mu.Unlock()
			var startErr error
			go func() { defer close(done); startErr = r.startAndInitialize(context.Background(), epoch, spec, state) }()
			wstestutil.WaitSignal(t, "refresh paused outside runner lock", entered)
			upgraded := spec
			upgraded.SecretConfigKeys = []string{"upgraded"}
			if _, err := sup.OnUpgrade(context.Background(), upgraded); err != nil {
				t.Fatal(err)
			}
			unblock()
			wstestutil.WaitSignal(t, "stale start returned", done)
			if !errors.Is(startErr, ErrPluginDisabled) {
				t.Fatalf("stale result: %v", startErr)
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.spec.SecretConfigKeys[0] != "upgraded" {
				t.Fatalf("upgrade clobbered: %+v", r.spec)
			}
		})
	}
}
