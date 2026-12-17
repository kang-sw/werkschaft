//go:build darwin || linux

package wslock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAnchorExecutableFormatRelativeDirectory(t *testing.T) {
	// Chdir is process-wide: keep this test sequential and restore before cleanup.
	holder := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(holder); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldDir); err != nil {
			t.Error(err)
		}
	})
	for _, tc := range []struct {
		name, holderBody, payloadBody string
		code                          int
	}{
		{"missing-holder-invalid-payload", "", "exit 0\n", 126},
		{"invalid-holder-valid-payload", "exit 0\n", "#!/bin/sh\nexit 0\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.holderBody != "" {
				if err := os.WriteFile("payload", []byte(tc.holderBody), 0700); err != nil {
					t.Fatal(err)
				}
				defer os.Remove("payload")
			}
			s := anchorTestSpec(t, "./payload")
			if err := os.WriteFile(filepath.Join(s.Dir, "payload"), []byte(tc.payloadBody), 0700); err != nil {
				t.Fatal(err)
			}
			a := newTestAnchor(t, s)
			err := a.Admit(context.Background(), StartGatePayload{})
			var start *PayloadStartError
			if tc.code == 126 {
				if !errors.As(err, &start) {
					t.Fatalf("Admit=%v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			anchorCode(t, a, tc.code)
		})
	}
}

func TestAnchorBinfmtRuleMatches(t *testing.T) {
	magic := "enabled\ninterpreter /usr/bin/qemu\nflags: PF\noffset 2\nmagic 7f454c46\n"
	for _, tc := range []struct {
		name, rule, path, body string
		want                   bool
	}{
		{"offset-match", magic, "payload", "xx\x7fELF", true},
		{"unrelated-text", magic, "payload", "exit 0\n", false},
		{"empty", magic, "payload", "", false},
		{"disabled", strings.Replace(magic, "enabled", "disabled", 1), "payload", "xx\x7fELF", false},
		{"short", magic, "payload", "xx\x7fEL", false},
		{"masked", magic + "mask ffffff00\n", "payload", "xx\x7fELx", true},
		{"mask-mismatch", magic + "mask ffffff00\n", "payload", "xx\x7fExx", false},
		{"bad-mask", magic + "mask ff\n", "payload", "xx\x7fELF", false},
		{"bad-offset", strings.Replace(magic, "offset 2", "offset -1", 1), "payload", "xx\x7fELF", false},
		{"overflow-offset", strings.Replace(magic, "offset 2", "offset 99999999999999999999", 1), "payload", "xx\x7fELF", false},
		{"extension", "enabled\ninterpreter /bin/sh\nextension .demo\n", "/tmp/payload.demo", "", true},
		{"extension-multiple-dots", "enabled\nextension .demo.txt\n", "payload.demo.txt", "", false},
		{"extension-other", "enabled\nextension .demo\n", "/tmp/payload.txt", "", false},
		{"extension-disabled", "disabled\nextension .demo\n", "payload.demo", "", false},
		{"bad-magic", "enabled\nmagic zz\n", "payload", "zz", false},
		{"no-rule", "enabled\ninterpreter /bin/sh\n", "payload", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := anchorBinfmtRuleMatches(tc.rule, tc.path, strings.NewReader(tc.body)); got != tc.want {
				t.Fatalf("match=%v want %v", got, tc.want)
			}
		})
	}
}

func TestAnchorBinfmtRegistrations(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux binfmt_misc")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("status", "enabled\n")
	write("register", "")
	write("qemu", "enabled\ninterpreter /usr/bin/qemu\noffset 0\nmagic 7f454c46\n")
	write("disabled", "disabled\nextension .txt\n")
	for _, body := range []string{"", "exit 0\n"} {
		if anchorBinfmtMatches(dir, "payload.txt", strings.NewReader(body)) {
			t.Fatal("unrelated handler matched text")
		}
	}
	write("script", "enabled\ninterpreter /bin/sh\nflags:\nextension .demo\n")
	if !anchorBinfmtMatches(dir, "payload.demo", strings.NewReader("exit 0\n")) {
		t.Fatal("matching handler rejected")
	}
	write("status", "disabled\n")
	if anchorBinfmtMatches(dir, "payload.demo", strings.NewReader("exit 0\n")) {
		t.Fatal("disabled registry matched")
	}
}

// Real execution coverage has no host-wide skip: unrelated QEMU/WSL handlers
// cannot exempt text/empty payloads. The native executable still runs.
func TestAnchorExecutableFormatNativeRelative(t *testing.T) {
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true(1)")
	}
	body, err := os.ReadFile(truePath)
	if err != nil {
		t.Fatal(err)
	}
	s := anchorTestSpec(t, "./native")
	if err := os.WriteFile(filepath.Join(s.Dir, "native"), body, 0700); err != nil {
		t.Fatal(err)
	}
	a := newTestAnchor(t, s)
	if err := a.Admit(context.Background(), StartGatePayload{}); err != nil {
		t.Fatal(err)
	}
	anchorCode(t, a, 0)
}
