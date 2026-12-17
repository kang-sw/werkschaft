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
	name := "guard-" + uuid.NewString() + ".exe"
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
	matched, _, err := checkRemoteGuard("", []string{name}, nil, "", deps)
	if err != nil || matched != "" {
		t.Fatalf("own job: matched=%q err=%v", matched, err)
	}
	start(false)
	matched, _, err = checkRemoteGuard("", []string{name}, nil, "", deps)
	if err != nil || matched != name {
		t.Fatalf("external: matched=%q err=%v", matched, err)
	}
	if err := domain.Close(); err != nil {
		t.Fatal(err)
	}
	matched, _, err = checkRemoteGuard("", []string{name}, nil, "", deps)
	if err != nil || matched != "" {
		t.Fatalf("closed job: matched=%q err=%v", matched, err)
	}
}
