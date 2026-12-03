package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHolderGraceDefaultsAndPureParsing(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		args             []string
		idle, unconsumed time.Duration
	}{
		{nil, 10 * time.Minute, 24 * time.Hour},
		{[]string{"--idle-grace=48h"}, 48 * time.Hour, 48 * time.Hour},
		{[]string{"--idle-grace=1h", "--unconsumed-grace=2h"}, time.Hour, 2 * time.Hour},
	} {
		args := append([]string{"serve", "--kind=core", "--cache-dir=" + filepath.Join(root, "absent")}, tc.args...)
		var stderr bytes.Buffer
		o, code, err := parseHolder(args, &stderr)
		if err != nil || code != 0 || o.idle != tc.idle || o.unconsumed != tc.unconsumed {
			t.Fatalf("parse=%+v code=%d error=%v", o, code, err)
		}
		if _, err = os.Stat(o.cacheDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("parser created cache")
		}
	}
}
func TestHolderCLIGrammarBeforeEffectsAndStandaloneService(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ws-mcp")
	if os.PathSeparator == '\\' {
		bin += ".exe"
	}
	args := []string{"build", "-o", bin}
	if holderCLIRace {
		args = append(args, "-race")
	}
	args = append(args, ".")
	build := exec.Command("go", args...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build actual CLI: %v\n%s", err, output)
	}
	cases := []struct {
		name       string
		flags      []string
		diagnostic string
	}{
		{"missing-kind", nil, "--kind"}, {"unknown-kind", []string{"--kind=other"}, "--kind"},
		{"missing-cache", []string{"--kind=core", "--cache-dir="}, "--cache-dir"},
		{"relative-cache", []string{"--kind=core", "--cache-dir=relative"}, "--cache-dir"},
		{"unknown-flag", []string{"--kind=core", "--unknown"}, "flag provided"},
		{"positional", []string{"--kind=core", "extra"}, "positional"},
		{"idle-zero", []string{"--kind=core", "--idle-grace=0"}, "positive"},
		{"idle-negative", []string{"--kind=core", "--idle-grace=-1s"}, "positive"},
		{"invalid-idle", []string{"--kind=core", "--idle-grace=nope"}, "invalid value"},
		{"unconsumed-zero", []string{"--kind=core", "--unconsumed-grace=0"}, "positive"},
		{"unconsumed-short", []string{"--kind=core", "--idle-grace=2h", "--unconsumed-grace=1h"}, "at least"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := filepath.Join(t.TempDir(), "no-effects")
			argv := append([]string{"holder", "serve", "--cache-dir=" + cache}, tc.flags...)
			cmd := exec.Command(bin, argv...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Fatalf("usage err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatal("diagnostic leaked to stdout")
			}
			if _, err = os.Stat(cache); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("usage created cache: %v", err)
			}
		})
	}
	for _, argv := range [][]string{{"holder", "--help"}, {"holder", "serve", "--help"}} {
		cmd := exec.Command(bin, argv...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "--kind=core|pty") {
			t.Fatalf("help=%v %q", err, stderr.String())
		}
	}
	root := t.TempDir()
	cmd := exec.Command(bin, "holder", "serve", "--kind=core", "--cache-dir="+root)
	var stdout bytes.Buffer
	var stderr lockedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(ended) }()
	var client *wsholdergo.Client
	t.Cleanup(func() {
		defer func() {
			if client != nil {
				client.Close()
			}
		}()
		select {
		case <-ended:
			return
		default:
		}
		shutdownCtx, stop := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 10*time.Second))
		defer stop()
		if client != nil {
			_, _ = client.Shutdown(shutdownCtx, wsholdergo.ShutdownOptions{})
		}
		select {
		case <-ended:
			return
		default:
			_ = cmd.Process.Kill()
		}
		wstestutil.WaitSignal(t, "standalone CLI reaped", ended)
	})
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	wstestutil.Wait(t, "standalone CLI publishes authenticated Core", func() (bool, string) {
		select {
		case <-ended:
			t.Fatalf("standalone CLI exited before readiness: %v; stderr=%q", waitErr, stderr.String())
		default:
		}
		entries, err := wsholdergo.Discover(ctx, wsholdergo.DiscoveryOptions{CacheDir: root})
		if err != nil || len(entries) != 1 || !entries[0].Authenticated {
			return false, "record not authenticated"
		}
		client, err = wsholdergo.Attach(ctx, entries[0].Record)
		return err == nil, "attach pending"
	})
	result, err := client.Shutdown(ctx, wsholdergo.ShutdownOptions{})
	if err != nil || !result.ShuttingDown {
		t.Fatalf("shutdown=%+v %v", result, err)
	}
	wstestutil.WaitSignal(t, "standalone CLI exits after guarded shutdown", ended)
	if waitErr != nil || stdout.Len() != 0 || stderr.String() != "" {
		t.Fatalf("service=%v stdout=%q stderr=%q", waitErr, stdout.String(), stderr.String())
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "holders-go" {
		t.Fatalf("standalone started unrelated machinery: entries=%d %v", len(entries), err)
	}
}

func TestHolderPTYParsing(t *testing.T) {
	root := t.TempDir()
	o, code, err := parseHolder([]string{"serve", "--kind=pty", "--cache-dir=" + root}, &bytes.Buffer{})
	if err != nil || code != 0 || o.kind != "pty" {
		t.Fatalf("parse=%+v code=%d error=%v", o, code, err)
	}
}
