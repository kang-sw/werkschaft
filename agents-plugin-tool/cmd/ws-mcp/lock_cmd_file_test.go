package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockRemoteCommandFile(t *testing.T) {
	for _, probe := range []bool{false, true} {
		t.Run(map[bool]string{false: "run", true: "probe"}[probe], func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Shell, opts.Remote.Probe = true, probe
			opts.Payload = nil
			stdin := strings.NewReader("payload stdin")
			opts.Stdin = stdin
			cmd := "printf '%s' '\"literal\"'; #" + strings.Repeat("x", 46<<10)
			path := filepath.Join(t.TempDir(), "cmd.sh")
			if err := os.WriteFile(path, []byte(cmd), 0600); err != nil {
				t.Fatal(err)
			}
			if err := loadLockCommandFile(&opts, path); err != nil {
				t.Fatal(err)
			}
			_, start, err := prepareLockRemote(&opts)
			if err != nil {
				t.Fatal(err)
			}
			if start.Shell != cmd || !start.StdinOpen {
				t.Fatalf("payload mismatch: shell bytes=%d stdin=%v", len(start.Shell), start.StdinOpen)
			}
			raw, err := io.ReadAll(opts.Stdin)
			if err != nil || string(raw) != "payload stdin" {
				t.Fatalf("stdin consumed: %q %v", raw, err)
			}
		})
	}
}

func TestLockRemoteCommandFileValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmd.sh")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 65<<10)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []lockControllerOptions{
		{Remote: lockRemoteOptions{Profile: "builder", Shell: true}},
		{Remote: lockRemoteOptions{Shell: true}},
		{Remote: lockRemoteOptions{Profile: "builder"}},
		{Remote: lockRemoteOptions{Profile: "builder", Shell: true, Hold: true}},
		{Remote: lockRemoteOptions{Profile: "builder", Shell: true}, Payload: []string{"already supplied"}},
	} {
		if err := loadLockCommandFile(&opts, path); err == nil {
			t.Fatal("invalid command file options accepted")
		}
	}
	var opts lockControllerOptions
	if err := loadLockCommandFile(&opts, ""); err != nil {
		t.Fatal(err)
	}
	opts.Remote = lockRemoteOptions{Profile: "builder", Shell: true}
	if err := loadLockCommandFile(&opts, path+".missing"); err == nil {
		t.Fatal("missing command file accepted")
	}
}
