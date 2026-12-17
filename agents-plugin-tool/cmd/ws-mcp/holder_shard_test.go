package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHolderShardFakeACPChild(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "--holder-shard-fake-acp" {
		return
	}
	hostCwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "fake-acp-diag: getwd error: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "fake-acp-diag: ready")

	writeLine := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fake-acp-diag: marshal error: %v\n", err)
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	initCount := 0
	nextSession := 0
	sessions := map[string]string{}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			initCount++
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]any{"name": "fake-acp", "version": "1.0"},
					"initCount":       initCount,
					"hostCwd":         hostCwd,
				},
			})
		case "session/new":
			var params struct {
				Cwd string `json:"cwd"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			nextSession++
			sid := fmt.Sprintf("sess-%d", nextSession)
			sessions[sid] = params.Cwd
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"sessionId": sid,
				},
			})
		case "session/prompt":
			var params struct {
				SessionID string `json:"sessionId"`
				Prompt    string `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content": map[string]any{
							"type": "text",
							"text": "chunk:" + params.SessionID + ":" + params.Prompt,
						},
					},
				},
			})
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"sessionId":  params.SessionID,
					"sessionCwd": sessions[params.SessionID],
					"hostCwd":    hostCwd,
					"initCount":  initCount,
					"prompt":     params.Prompt,
				},
			})
		case "session/close":
			var params struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			delete(sessions, params.SessionID)
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"closed": params.SessionID},
			})
		}
	}
	os.Exit(0)
}

func buildHolderShardTestBin(t *testing.T) string {
	t.Helper()
	if !holderCLIRace {
		return sharedWsMCPTestBin(t)
	}
	bin := wsMCPTestBin(t)
	build := exec.Command("go", "build", "-race", "-o", bin, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build actual CLI: %v\n%s", err, output)
	}
	return bin
}

func TestHolderShardParsing(t *testing.T) {
	validID := "0123456789abcdef0123456789abcdef"
	root := t.TempDir()
	absentCache := filepath.Join(root, "absent")

	var stderr bytes.Buffer
	o, code, err := parseHolder([]string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=" + validID}, &stderr)
	if err != nil || code != 0 || o.kind != "shard" || o.instanceID != validID || o.cacheDir != absentCache || o.idle != wsholdergo.DefaultIdleGrace || o.unconsumed != wsholdergo.DefaultUnconsumedGrace {
		t.Fatalf("parse=%+v code=%d err=%v stderr=%q", o, code, err, stderr.String())
	}
	if _, statErr := os.Stat(absentCache); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("parser created cache dir: %v", statErr)
	}

	o, code, err = parseHolder([]string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=" + validID, "--idle-grace=5m", "--unconsumed-grace=15m"}, &stderr)
	if err != nil || code != 0 || o.idle != 5*time.Minute || o.unconsumed != 15*time.Minute || o.instanceID != validID {
		t.Fatalf("custom grace parse=%+v code=%d err=%v", o, code, err)
	}

	for _, argv := range [][]string{{"--help"}, {"serve", "--help"}} {
		var helpStderr bytes.Buffer
		_, helpCode, helpErr := parseHolder(argv, &helpStderr)
		if !errors.Is(helpErr, flag.ErrHelp) || helpCode != 0 || !strings.Contains(helpStderr.String(), "--kind=core|pty|shard") || !strings.Contains(helpStderr.String(), "--instance-id") {
			t.Fatalf("help %v: code=%d err=%v stderr=%q", argv, helpCode, helpErr, helpStderr.String())
		}
	}

	invalidCases := []struct {
		name string
		args []string
		want string
	}{
		{"shard-missing-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache}, "--instance-id"},
		{"shard-empty-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id="}, "--instance-id"},
		{"shard-short-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=0123456789abcdef0123456789abcde"}, "--instance-id"},
		{"shard-long-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=" + validID + "0"}, "--instance-id"},
		{"shard-uppercase-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=" + strings.ToUpper(validID)}, "--instance-id"},
		{"shard-mixedcase-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=0123456789ABCDEF0123456789abcdef"}, "--instance-id"},
		{"shard-nonhex-instance-id", []string{"serve", "--kind=shard", "--cache-dir=" + absentCache, "--instance-id=" + strings.Repeat("g", 32)}, "--instance-id"},
		{"core-rejects-instance-id", []string{"serve", "--kind=core", "--cache-dir=" + absentCache, "--instance-id=" + validID}, "--instance-id"},
		{"pty-rejects-instance-id", []string{"serve", "--kind=pty", "--cache-dir=" + absentCache, "--instance-id=" + validID}, "--instance-id"},
		{"core-rejects-empty-instance-id", []string{"serve", "--kind=core", "--cache-dir=" + absentCache, "--instance-id="}, "--instance-id"},
		{"pty-rejects-empty-instance-id", []string{"serve", "--kind=pty", "--cache-dir=" + absentCache, "--instance-id="}, "--instance-id"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			var errBuf bytes.Buffer
			_, gotCode, gotErr := parseHolder(tc.args, &errBuf)
			if gotCode != 2 || gotErr == nil || !strings.Contains(gotErr.Error(), tc.want) {
				t.Fatalf("parseHolder(%v) = code=%d err=%v, want code=2 containing %q", tc.args, gotCode, gotErr, tc.want)
			}
			if _, statErr := os.Stat(absentCache); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("invalid parse created cache dir: %v", statErr)
			}
		})
	}

	bin := buildHolderShardTestBin(t)
	for _, tc := range invalidCases[:4] {
		t.Run("cli-"+tc.name, func(t *testing.T) {
			cache := filepath.Join(t.TempDir(), "no-effects")
			cliArgs := []string{"holder", "serve", "--cache-dir=" + cache}
			for _, a := range tc.args[1:] {
				if !strings.HasPrefix(a, "--cache-dir=") {
					cliArgs = append(cliArgs, a)
				}
			}
			cmd := exec.Command(bin, cliArgs...)
			var stdout, cliStderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &cliStderr
			err := cmd.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(cliStderr.String(), tc.want) {
				t.Fatalf("cli err=%v stdout=%q stderr=%q", err, stdout.String(), cliStderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("diagnostic leaked to stdout: %q", stdout.String())
			}
			if _, statErr := os.Stat(cache); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("CLI usage error created cache: %v", statErr)
			}
		})
	}
}

type shardChildCollector struct {
	mu     sync.Mutex
	stdout map[string][]string
	stderr map[string][]byte
	exits  map[string]wsholdergo.ExitStatus
	exited map[string]bool
}

func newShardChildCollector() *shardChildCollector {
	return &shardChildCollector{
		stdout: make(map[string][]string),
		stderr: make(map[string][]byte),
		exits:  make(map[string]wsholdergo.ExitStatus),
		exited: make(map[string]bool),
	}
}

func (c *shardChildCollector) handle(ev wsholdergo.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch ev.Op {
	case "output":
		switch ev.Stream {
		case "stdout":
			lines := strings.Split(strings.TrimRight(string(ev.Data), "\r\n"), "\n")
			for _, line := range lines {
				if line != "" {
					c.stdout[ev.ChildID] = append(c.stdout[ev.ChildID], line)
				}
			}
		case "stderr":
			c.stderr[ev.ChildID] = append(c.stderr[ev.ChildID], ev.Data...)
		}
	case "exit":
		c.exited[ev.ChildID] = true
		if ev.Exit != nil {
			c.exits[ev.ChildID] = *ev.Exit
		}
	}
}

func (c *shardChildCollector) stdoutLines(childID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.stdout[childID]...)
}

func (c *shardChildCollector) stderrBytes(childID string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.stderr[childID]...)
}

func (c *shardChildCollector) hasExited(childID string) (bool, wsholdergo.ExitStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.exited[childID], c.exits[childID]
}

func fakeACPChildEnv() []string {
	return []string{
		"TEMP=" + os.TempDir(),
		"TMP=" + os.TempDir(),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"GOCACHE=" + os.Getenv("GOCACHE"),
		"GOMODCACHE=" + os.Getenv("GOMODCACHE"),
	}
}

func TestHolderShardBootstrapAndVirtualProcessIntegration(t *testing.T) {
	bin := buildHolderShardTestBin(t)
	identity, err := wsholdergo.HashExecutable(bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	root := wstestutil.CanonicalTempDir(t)
	workDir1 := filepath.Join(root, "work-1")
	workDir2 := filepath.Join(root, "work-2")
	for _, d := range []string{workDir1, workDir2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	instanceID := "a1b2c3d4e5f60718293a4b5c6d7e8f90"
	client, err := wsholdergo.EnsureHolder(ctx, wsholdergo.EnsureOptions{
		Kind:       "shard",
		CacheDir:   root,
		InstanceID: instanceID,
		Executable: identity,
	})
	if err != nil {
		t.Fatalf("EnsureHolder shard failed: %v", err)
	}
	t.Cleanup(func() {
		defer client.Close()
		cleanupCtx, cleanupCancel := context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))
		defer cleanupCancel()
		zero := int64(0)
		_, _ = client.Shutdown(cleanupCtx, wsholdergo.ShutdownOptions{GraceMS: &zero})
	})

	if !client.Supports("drain") {
		t.Fatal("shard holder hello missing drain feature")
	}

	// Verify T0 discovery isolation: shard lives under holders-go/shards/, invisible to core Discover.
	coreEntries, err := wsholdergo.Discover(ctx, wsholdergo.DiscoveryOptions{CacheDir: root})
	if err != nil || len(coreEntries) != 0 {
		t.Fatalf("core Discover saw shard entries: entries=%+v err=%v", coreEntries, err)
	}
	shardEntries, err := wsholdergo.Discover(ctx, wsholdergo.DiscoveryOptions{Kind: "shard", CacheDir: root})
	if err != nil || len(shardEntries) != 1 || !shardEntries[0].Authenticated || shardEntries[0].Record.ID != instanceID || shardEntries[0].Record.Kind != "shard" {
		t.Fatalf("shard Discover=%+v err=%v", shardEntries, err)
	}
	shardHolderPID := shardEntries[0].Record.PID

	collector := newShardChildCollector()
	client.SetEventHandler(collector.handle)

	fakeArgv := []string{testExe, "-test.run=^TestHolderShardFakeACPChild$", "--", "--holder-shard-fake-acp"}
	fakeEnv := fakeACPChildEnv()

	child1, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child2, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}

	st1, err := client.Spawn(ctx, wsholdergo.SpawnSpec{
		ChildID: child1,
		Kind:    "worker",
		Mode:    "pipe",
		Cwd:     workDir1,
		Argv:    fakeArgv,
		Env:     fakeEnv,
	})
	if err != nil {
		t.Fatalf("spawn child1: %v", err)
	}
	st2, err := client.Spawn(ctx, wsholdergo.SpawnSpec{
		ChildID: child2,
		Kind:    "worker",
		Mode:    "pipe",
		Cwd:     workDir2,
		Argv:    fakeArgv,
		Env:     fakeEnv,
	})
	if err != nil {
		t.Fatalf("spawn child2: %v", err)
	}
	if st1.PID <= 0 || st1.PID != st2.PID || st1.PID == shardHolderPID {
		t.Fatalf("unexpected virtual child host PIDs: child1=%d child2=%d shardHolder=%d", st1.PID, st2.PID, shardHolderPID)
	}

	// Verify independent shard Limits defaults (DefaultShardLiveEntries = 8).
	for i := 3; i <= wsholdergo.DefaultShardLiveEntries; i++ {
		if _, err := client.Reserve(ctx); err != nil {
			t.Fatalf("reserve %d/%d failed: %v", i, wsholdergo.DefaultShardLiveEntries, err)
		}
	}
	if _, err := client.Reserve(ctx); err == nil {
		t.Fatal("expected 9th Reserve to hit DefaultShardLiveEntries capacity limit")
	} else {
		var wireErr *wsholdergo.Error
		if !errors.As(err, &wireErr) || wireErr.Code != "capacity" || !wireErr.PreAdmission {
			t.Fatalf("9th Reserve err=%v, want pre_admission capacity refusal", err)
		}
	}

	fence1, err := client.Attach(ctx, child1, 0)
	if err != nil {
		t.Fatal(err)
	}
	fence2, err := client.Attach(ctx, child2, 0)
	if err != nil {
		t.Fatal(err)
	}

	sendJSON := func(childID string, epoch uint64, msg any) {
		t.Helper()
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, '\n')
		if _, err := client.Stdin(ctx, childID, epoch, b, false); err != nil {
			t.Fatalf("stdin %s: %v", childID, err)
		}
	}

	// 1. Both children initialize; acpshard caches/replays so fake ACP sees initialize once.
	sendJSON(child1, fence1.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
	sendJSON(child2, fence2.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": "init-2", "method": "initialize", "params": map[string]any{"protocolVersion": 1}})

	wstestutil.Wait(t, "both virtual children receive initialize reply", func() (bool, string) {
		l1 := collector.stdoutLines(child1)
		l2 := collector.stdoutLines(child2)
		return len(l1) >= 1 && len(l2) >= 1, fmt.Sprintf("c1=%d c2=%d", len(l1), len(l2))
	})

	decodeLine := func(raw string) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("unmarshal %q: %v", raw, err)
		}
		return m
	}

	initResp1 := decodeLine(collector.stdoutLines(child1)[0])
	initResp2 := decodeLine(collector.stdoutLines(child2)[0])
	if initResp1["id"] != float64(1) || initResp2["id"] != "init-2" {
		t.Fatalf("unexpected init ids: c1=%#v c2=%#v", initResp1["id"], initResp2["id"])
	}
	if initResp1["result"].(map[string]any)["initCount"] != float64(1) || initResp2["result"].(map[string]any)["initCount"] != float64(1) {
		t.Fatalf("initialize not coalesced/cached: c1=%+v c2=%+v", initResp1["result"], initResp2["result"])
	}

	// 2. Both children open sessions with their own Cwd while host OS cwd stays neutral.
	sendJSON(child1, fence1.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": workDir1}})
	sendJSON(child2, fence2.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": workDir2}})

	wstestutil.Wait(t, "both virtual children receive session/new reply", func() (bool, string) {
		l1 := collector.stdoutLines(child1)
		l2 := collector.stdoutLines(child2)
		return len(l1) >= 2 && len(l2) >= 2, fmt.Sprintf("c1=%d c2=%d", len(l1), len(l2))
	})

	sid1 := decodeLine(collector.stdoutLines(child1)[1])["result"].(map[string]any)["sessionId"].(string)
	sid2 := decodeLine(collector.stdoutLines(child2)[1])["result"].(map[string]any)["sessionId"].(string)
	if sid1 == "" || sid2 == "" || sid1 == sid2 {
		t.Fatalf("unexpected session IDs: sid1=%q sid2=%q", sid1, sid2)
	}

	// 3. Concurrent session/prompt turns demultiplex cleanly and verify neutral OS cwd.
	sendJSON(child1, fence1.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "session/prompt", "params": map[string]any{"sessionId": sid1, "prompt": "alpha"}})
	sendJSON(child2, fence2.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "session/prompt", "params": map[string]any{"sessionId": sid2, "prompt": "beta"}})

	wstestutil.Wait(t, "both virtual children receive update notification and prompt reply", func() (bool, string) {
		l1 := collector.stdoutLines(child1)
		l2 := collector.stdoutLines(child2)
		return len(l1) >= 4 && len(l2) >= 4, fmt.Sprintf("c1=%d c2=%d", len(l1), len(l2))
	})

	wantNeutralDir := filepath.Join(root, "holders-go", "shards")
	notif1 := decodeLine(collector.stdoutLines(child1)[2])
	resp1 := decodeLine(collector.stdoutLines(child1)[3])
	notif2 := decodeLine(collector.stdoutLines(child2)[2])
	resp2 := decodeLine(collector.stdoutLines(child2)[3])

	if text1 := notif1["params"].(map[string]any)["update"].(map[string]any)["content"].(map[string]any)["text"]; text1 != "chunk:"+sid1+":alpha" {
		t.Fatalf("child1 notification=%+v", notif1)
	}
	if text2 := notif2["params"].(map[string]any)["update"].(map[string]any)["content"].(map[string]any)["text"]; text2 != "chunk:"+sid2+":beta" {
		t.Fatalf("child2 notification=%+v", notif2)
	}
	res1 := resp1["result"].(map[string]any)
	res2 := resp2["result"].(map[string]any)
	if res1["sessionCwd"] != workDir1 || res1["hostCwd"] != wantNeutralDir {
		t.Fatalf("child1 cwd check=%+v, want sessionCwd=%q hostCwd=%q", res1, workDir1, wantNeutralDir)
	}
	if res2["sessionCwd"] != workDir2 || res2["hostCwd"] != wantNeutralDir {
		t.Fatalf("child2 cwd check=%+v, want sessionCwd=%q hostCwd=%q", res2, workDir2, wantNeutralDir)
	}
	if len(collector.stderrBytes(child1)) != 0 || len(collector.stderrBytes(child2)) != 0 {
		t.Fatalf("shared stderr leaked into virtual children: c1=%q c2=%q", collector.stderrBytes(child1), collector.stderrBytes(child2))
	}

	// Removing workDir1 while the shared ACP process is running must succeed because host OS cwd is neutral.
	if err := os.RemoveAll(workDir1); err != nil {
		t.Fatalf("remove workDir1 while shard host alive: %v", err)
	}

	// 4. Stopping child1 leaves sibling child2 alive on the shared ACP process.
	if err := client.Stop(ctx, child1, fence1.AttachmentEpoch); err != nil {
		t.Fatalf("stop child1: %v", err)
	}
	wstestutil.Wait(t, "child1 exits after Stop", func() (bool, string) {
		ok, _ := collector.hasExited(child1)
		return ok, "waiting for child1 exit"
	})

	sendJSON(child2, fence2.AttachmentEpoch, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "session/prompt", "params": map[string]any{"sessionId": sid2, "prompt": "gamma"}})
	wstestutil.Wait(t, "child2 completes turn after sibling stop", func() (bool, string) {
		l2 := collector.stdoutLines(child2)
		return len(l2) >= 6, fmt.Sprintf("c2=%d", len(l2))
	})
	if res2After := decodeLine(collector.stdoutLines(child2)[5])["result"].(map[string]any); res2After["prompt"] != "gamma" {
		t.Fatalf("child2 post-sibling-stop reply=%+v", res2After)
	}

	// 5. Graceful Drain refuses new reservations without killing child2, then retires when child2 exits.
	if err := client.Drain(ctx); err != nil {
		t.Fatalf("Drain shard: %v", err)
	}
	inv, err := client.List(ctx, wsholdergo.ListOptions{})
	if err != nil || inv.State != "draining" {
		t.Fatalf("List after Drain=%+v err=%v", inv, err)
	}
	if _, err := client.Reserve(ctx); err == nil {
		t.Fatal("expected Reserve after Drain to fail")
	} else {
		var wireErr *wsholdergo.Error
		if !errors.As(err, &wireErr) || wireErr.Code != "draining" || !wireErr.PreAdmission {
			t.Fatalf("Reserve after Drain err=%v, want pre_admission draining refusal", err)
		}
	}

	if err := client.Stop(ctx, child2, fence2.AttachmentEpoch); err != nil {
		t.Fatalf("stop child2: %v", err)
	}
	wstestutil.Wait(t, "drained shard holder retires after last active virtual child exits", func() (bool, string) {
		entries, err := wsholdergo.Discover(ctx, wsholdergo.DiscoveryOptions{Kind: "shard", CacheDir: root})
		if err != nil {
			return false, err.Error()
		}
		return len(entries) == 0, fmt.Sprintf("entries=%d", len(entries))
	})
}

func TestHolderShardDirectStderrDiagnosticsRouting(t *testing.T) {
	bin := buildHolderShardTestBin(t)
	identity, err := wsholdergo.HashExecutable(bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	root := wstestutil.CanonicalTempDir(t)
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	controlR, controlW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		controlR.Close()
		controlW.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		controlR.Close()
		controlW.Close()
		readyR.Close()
		readyW.Close()
	})

	instanceID := "fedcba9876543210fedcba9876543210"
	cmd := exec.Command(bin, "holder", "serve", "--kind=shard", "--cache-dir="+root, "--instance-id="+instanceID)
	cmd.Stdin = controlR
	cmd.Stdout = readyW
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(),
		"WS_HOLDER_GO_BOOTSTRAP=stdio-v1",
		"WS_HOLDER_GO_EXPECTED_HASH="+identity.Hash,
	)

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = controlR.Close()
	_ = readyW.Close()

	ended := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(ended)
	}()

	var client *wsholdergo.Client
	t.Cleanup(func() {
		if client != nil {
			cleanupCtx, cleanupCancel := context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))
			zero := int64(0)
			_, _ = client.Shutdown(cleanupCtx, wsholdergo.ShutdownOptions{GraceMS: &zero})
			cleanupCancel()
			client.Close()
		}
		select {
		case <-ended:
		default:
			_ = cmd.Process.Kill()
			wstestutil.WaitSignal(t, "direct shard process reaped", ended)
		}
	})

	var rec wsholdergo.Record
	if err := json.NewDecoder(io.LimitReader(readyR, 64<<10)).Decode(&rec); err != nil {
		t.Fatalf("decode shard bootstrap record: %v (stderr=%q)", err, stderr.String())
	}
	_ = controlW.Close()
	_ = readyR.Close()

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	client, err = wsholdergo.Attach(ctx, rec)
	if err != nil {
		t.Fatalf("attach direct shard: %v", err)
	}
	collector := newShardChildCollector()
	client.SetEventHandler(collector.handle)

	childID, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Spawn(ctx, wsholdergo.SpawnSpec{
		ChildID: childID,
		Kind:    "worker",
		Mode:    "pipe",
		Cwd:     workDir,
		Argv:    []string{testExe, "-test.run=^TestHolderShardFakeACPChild$", "--", "--holder-shard-fake-acp"},
		Env:     fakeACPChildEnv(),
	}); err != nil {
		t.Fatal(err)
	}
	fence, err := client.Attach(ctx, childID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Stdin(ctx, childID, fence.AttachmentEpoch, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`+"\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "direct shard child receives initialize and stderr reaches holder diagnostics", func() (bool, string) {
		return len(collector.stdoutLines(childID)) >= 1 && strings.Contains(stderr.String(), "fake-acp-diag: ready"),
			fmt.Sprintf("stdout=%d stderr=%q", len(collector.stdoutLines(childID)), stderr.String())
	})
	if len(collector.stderrBytes(childID)) != 0 {
		t.Fatalf("virtual child stderr should remain empty, got %q", collector.stderrBytes(childID))
	}

	zero := int64(0)
	res, err := client.Shutdown(ctx, wsholdergo.ShutdownOptions{GraceMS: &zero})
	if err != nil || !res.ShuttingDown {
		t.Fatalf("shutdown=%+v err=%v", res, err)
	}
	wstestutil.WaitSignal(t, "direct shard CLI exits after shutdown", ended)
	if waitErr != nil {
		t.Fatalf("direct shard waitErr=%v stderr=%q", waitErr, stderr.String())
	}
}

func TestParseHolderShardAdapter(t *testing.T) {
	for _, adapter := range []string{"agy", "codex", "", "unknown"} {
		t.Run(adapter, func(t *testing.T) {
			args := []string{"serve", "--kind=shard", "--cache-dir=" + t.TempDir(), "--instance-id=" + strings.Repeat("a", 32), "--shard-adapter=" + adapter}
			got, code, err := parseHolder(args, io.Discard)
			valid := adapter == "agy" || adapter == "codex"
			if valid && (err != nil || code != 0 || got.shardAdapter != adapter) {
				t.Fatalf("parse: %+v %d %v", got, code, err)
			}
			if !valid && (err == nil || code != 2) {
				t.Fatalf("accepted invalid adapter: %d %v", code, err)
			}
		})
	}
	for _, kind := range []string{"core", "pty"} {
		_, code, err := parseHolder([]string{"serve", "--kind=" + kind, "--cache-dir=" + t.TempDir(), "--shard-adapter="}, io.Discard)
		if err == nil || code != 2 {
			t.Fatal("accepted non-shard adapter")
		}
	}
	got, _, err := parseHolder([]string{"serve", "--kind=shard", "--cache-dir=" + t.TempDir(), "--instance-id=" + strings.Repeat("a", 32)}, io.Discard)
	if err != nil || got.shardAdapter != "agy" {
		t.Fatalf("legacy adapter: %+v %v", got, err)
	}
	for _, key := range []string{"agy", "codex"} {
		if shardAdapterFactories[key](wsholdergo.NativeStarter(), t.TempDir(), io.Discard) == nil {
			t.Fatalf("nil factory: %s", key)
		}
	}
}
