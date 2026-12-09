//go:build !windows

package wslockremote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRsyncProtectedArgsCapability(t *testing.T) {
	for _, supported := range []bool{true, false} {
		name := "openrsync"
		if supported {
			name = "gnu"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			program := filepath.Join(dir, "rsync")
			log := filepath.Join(dir, "calls")
			status := "1"
			if supported {
				status = "0"
			}
			script := "#!/bin/sh\nprintf '%s\\n' probe >> '" + log + "'\n[ \"$#\" = 2 ] && [ \"$1\" = -s ] && [ \"$2\" = --version ] || exit 99\nexit " + status + "\n"
			if err := os.WriteFile(program, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			got := LookRsync()
			if (got != "") != supported {
				t.Fatalf("LookRsync=%q supported=%v", got, supported)
			}
			if LookRsync() != got {
				t.Fatal("cached capability changed")
			}
			raw, err := os.ReadFile(log)
			if err != nil || string(raw) != "probe\n" {
				t.Fatalf("probe calls=%q err=%v", raw, err)
			}
			for _, hello := range []Control{
				{HasRsync: true},
				{HasRsync: true, Features: []string{FeatureSyncV2, FeatureSyncSftp}},
			} {
				drivers, err := SelectSyncDriver(SyncDriverAuto, hello, got)
				if err != nil {
					t.Fatal(err)
				}
				if (drivers[0].Name() == SyncDriverRsync) != supported {
					t.Fatalf("auto drivers=%v", drivers)
				}
				_, err = SelectSyncDriver(SyncDriverRsync, hello, got)
				if supported && err != nil {
					t.Fatal(err)
				}
				if !supported && (err == nil || !strings.Contains(err.Error(), "--protect-args")) {
					t.Fatalf("explicit error=%v", err)
				}
			}
			if RemoteHasRsync("darwin", LookRsync) != supported {
				t.Fatal("worker advertisement differs")
			}
		})
	}
}
