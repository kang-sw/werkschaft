package main

import (
	"context"
	"os"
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
