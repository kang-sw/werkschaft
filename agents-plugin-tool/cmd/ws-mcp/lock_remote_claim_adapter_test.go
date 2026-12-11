package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func claimTestAdapter(t *testing.T, root, cwd string, env []string, payload ...string) (int, string, string) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 15*time.Second))
	defer cancel()
	args := append([]string{"lock-remote-payload", root, cwd, "--"}, payload...)
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = env
	var out, diagnostic bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &diagnostic
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("adapter blocked before lock release: %v; %s", ctx.Err(), diagnostic.String())
	}
	code := 0
	if err != nil {
		e, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = e.ExitCode()
	}
	return code, out.String(), diagnostic.String()
}

func TestRemoteClaimAdapterContentionOverridesAndPrivateEnv(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	syncTestPut(t, root, "tree/input", "x")
	lockPath := filepath.Join(root, "payload.lock")
	t.Run("contention-fails-without-running", func(t *testing.T) {
		held := claimTestLock(t, lockPath)
		defer held.Close()
		env := append(remoteWithoutPayloadPrivateEnv(os.Environ()), remotePayloadLockEnv+"="+lockPath)
		// held remains locked until after Run returns: a blocking adapter would hit
		// the bounded watchdog rather than make this assertion pass after unlock.
		code, out, diagnostic := claimTestAdapter(t, root, root, env, os.Args[0], "claim-fixture")
		if code != 126 || out != "" || !strings.Contains(diagnostic, "busy") {
			t.Fatalf("code=%d out=%q diagnostic=%q", code, out, diagnostic)
		}
	})
	for _, key := range []string{remotePayloadRootEnv, remotePayloadCwdEnv} {
		t.Run("incomplete-"+key, func(t *testing.T) {
			env := append(remoteWithoutPayloadPrivateEnv(os.Environ()), key+"="+root)
			code, out, _ := claimTestAdapter(t, root, root, env, os.Args[0], "claim-fixture")
			if code != 126 || out != "" {
				t.Fatalf("code=%d out=%q", code, out)
			}
		})
	}
	t.Run("override-and-strip", func(t *testing.T) {
		override := wstestutil.CanonicalTempDir(t)
		syncTestPut(t, override, "tree/input", "x")
		cwd := filepath.Join(override, "tree")
		env := append(remoteWithoutPayloadPrivateEnv(os.Environ()),
			remotePayloadRootEnv+"="+override, remotePayloadCwdEnv+"="+cwd, remotePayloadLockEnv+"="+lockPath,
			"WS_SYS_LOCK_WORK_DIR="+override)
		code, out, diagnostic := claimTestAdapter(t, root, root, env, os.Args[0], "claim-fixture")
		if code != 0 {
			t.Fatalf("code=%d out=%s diagnostic=%s", code, out, diagnostic)
		}
		var got map[string]string
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(out, err)
		}
		if got["cwd"] != cwd {
			t.Fatalf("cwd=%q want=%q", got["cwd"], cwd)
		}
		for _, key := range remotePayloadPrivateEnv {
			if _, ok := got[key]; ok {
				t.Fatalf("private env leaked: %s", key)
			}
		}
		f := claimTestLock(t, lockPath)
		_ = f.Close()
	})
}

func TestRemoteClaimPrivateEnvCallerKeysStripped(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	override := map[string]string{}
	inherited := []string{"KEEP=value"}
	for _, key := range remotePayloadPrivateEnv {
		override[strings.ToLower(key)] = "caller override"
		inherited = append(inherited, key+"=inherited", strings.ToLower(key)+"=inherited")
	}
	env := remoteEnv(inherited, override, root, root, root)
	for _, pair := range env {
		key, _, _ := strings.Cut(pair, "=")
		if remotePayloadPrivateKey(key) {
			t.Fatalf("caller injected private env: %s", pair)
		}
	}
}
