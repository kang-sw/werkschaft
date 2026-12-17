//go:build windows

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

func init() {
	if len(os.Args) == 2 && os.Args[1] == "guard-self-helper" {
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
}

func TestRemoteGuardRealJobSnapshot(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	name := "guard-" + id + ".exe"
	glob := "GUARD-" + id + "*"
	target := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	start := func(inside bool) wslock.Domain {
		cmd := exec.Command(target, "guard-self-helper")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var domain wslock.Domain
		if inside {
			domain, err = wslock.StartDomain(cmd, uuid.NewString())
		} else {
			err = cmd.Start()
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = stdin.Close()
			if domain != nil {
				_ = domain.Close()
			}
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" && line != "ready\r\n" {
			t.Fatalf("readiness %q: %v", line, err)
		}
		return domain
	}
	domain := start(true)
	deps := guardDomainDeps(remoteGuardDeps{}, domain)
	if deps.SelfPIDs == nil {
		t.Fatal("missing membership query")
	}
	check := func(label string, own bool) {
		t.Helper()
		literalWant, globWant := name, glob
		if own {
			literalWant, globWant = "", ""
		}
		for _, tc := range []struct {
			name            string
			literals, globs []string
			want            string
		}{
			{"literal", []string{name}, nil, literalWant},
			{"glob", nil, []string{glob}, globWant},
		} {
			matched, _, err := checkRemoteGuard("", tc.literals, tc.globs, "", deps)
			if err != nil || matched != tc.want {
				t.Fatalf("%s %s: matched=%q want=%q err=%v", label, tc.name, matched, tc.want, err)
			}
		}
	}
	check("own job", true)
	start(false)
	check("external", false)
	if err := domain.Close(); err != nil {
		t.Fatal(err)
	}
	check("closed job", true)
}
