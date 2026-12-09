package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func TestHostedCLIGitTransactionCancellation(t *testing.T) {
	hello := cliHello(t)
	mustPath := filepath.Join(hello.Cwd, "ai-docs", "tickets", "idea", "260101-feat-lock.md")
	original := []byte("---\ntitle: Lock\n---\n\n# Lock\n")
	if err := os.WriteFile(mustPath, original, 0644); err != nil {
		t.Fatal(err)
	}
	var env []string
	for key, value := range hello.Env {
		env = append(env, key+"="+value)
	}
	unlock, err := wsgit.LockGitTransaction(context.Background(), wsgit.ExecRunner{}, hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, args := range [][]string{
		{"commit", "--title", "test: canceled", "--expected-branch", "main", "--ai-context", "canceled mutation", "--path", "new.txt"},
		{"move", "--stem", "260101-feat-lock", "--to", "todo"},
		{"close", "--stem", "260101-feat-lock", "--status", "done"},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var out, stderr strings.Builder
		cli := hostedCLI{ctx: ctx, hello: hello, env: env, stdout: &out, stderr: &stderr}
		var code int
		if args[0] == "commit" {
			code = cli.gitCommand(args)
		} else {
			code = cli.ticketsCommand(args)
		}
		if code == 0 || !strings.Contains(out.String()+stderr.String(), "context canceled") {
			t.Fatalf("%s: code %d %s %s", args[0], code, out.String(), stderr.String())
		}
	}
	after, err := os.ReadFile(mustPath)
	if err != nil || string(after) != string(original) {
		t.Fatalf("ticket mutated: %v", err)
	}
}

func TestHostedCLIGitTransactionMetadata(t *testing.T) {
	for _, verb := range []string{"commit", "move", "close"} {
		t.Run(verb, func(t *testing.T) {
			hello := cliHello(t)
			root := hello.Cwd
			cmd := exec.Command("git", "-C", root, "symbolic-ref", "HEAD", "refs/heads/main")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("set branch: %v %s", err, out)
			}
			common := wsgit.WorktreeCommonDirNoSpawn(root)
			snapshot := filepath.Join(t.TempDir(), "holder.json")
			hook := "#!/bin/sh\ncp \"$WS_TEST_LOCK_META\" \"$WS_TEST_LOCK_SNAPSHOT\"\n"
			for _, name := range []string{"pre-commit", "post-index-change"} {
				if err := os.WriteFile(filepath.Join(common, "hooks", name), []byte(hook), 0755); err != nil {
					t.Fatal(err)
				}
			}
			var env []string
			for key, value := range hello.Env {
				env = append(env, key+"="+value)
			}
			env = append(env, "WS_TEST_LOCK_META="+wsgit.LockMetaPath(filepath.Join(common, "ws-repo-git-tx.lock")), "WS_TEST_LOCK_SNAPSHOT="+snapshot)
			stem := "260101-feat-lock-meta"
			ticket := filepath.Join(root, "ai-docs", "tickets", "idea", stem+".md")
			if err := os.WriteFile(ticket, []byte("---\ntitle: Lock\n---\n\n# Lock\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("new"), 0644); err != nil {
				t.Fatal(err)
			}
			var out, stderr strings.Builder
			cli := hostedCLI{ctx: context.Background(), hello: hello, env: env, stdout: &out, stderr: &stderr}
			var code int
			if verb == "commit" {
				code = cli.gitCommand([]string{"commit", "--title", "test: metadata", "--expected-branch", "main", "--ai-context", "observe lock", "--path", "new.txt"})
			} else if verb == "move" {
				code = cli.ticketsCommand([]string{"move", "--stem", stem, "--to", "todo"})
			} else {
				code = cli.ticketsCommand([]string{"close", "--stem", stem, "--status", "done"})
			}
			if code != 0 {
				t.Fatalf("code=%d out=%s stderr=%s", code, out.String(), stderr.String())
			}
			data, err := os.ReadFile(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			var meta wsgit.LockHolderMeta
			if err := json.Unmarshal(data, &meta); err != nil {
				t.Fatal(err)
			}
			want := "cli.tickets." + verb
			if verb == "commit" {
				want = "cli.git.commit"
			}
			if meta.Operation != want || meta.Worktree != root {
				t.Fatalf("metadata: %+v", meta)
			}
		})
	}
}
