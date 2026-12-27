package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestDevAssetsDaemonCloseReleasesWatcher(t *testing.T) {
	dash, _ := devSource(t)
	first := startTestDaemon(t, t.TempDir(), "1.0.0-dev")
	second := startTestDaemon(t, t.TempDir(), "1.0.0-dev")
	snap := wsdevassets.Current()
	first.Close()
	if wsdevassets.Current() != snap {
		t.Fatal("predecessor unmounted the successor's source")
	}
	if _, running := first.swapDevAssets(nil); running || wsdevassets.Current() != snap {
		t.Fatal("stopped predecessor changed the successor's source")
	}
	// A real publication proves the successor retained a working watcher.
	editFile(t, dash("dashboard.css"), "{", "{/*successor-watcher*/")
	second.Close()
	if wsdevassets.Current().Active() {
		t.Fatal("daemon Close left the live mount and watcher active")
	}
	// Close is idempotent and never rearms the source.
	inactive := wsdevassets.Current()
	if _, running := second.swapDevAssets(wsdevassets.Probe(snap.Root)); running || wsdevassets.Current() != inactive {
		t.Fatal("late swap rearmed the watcher after Close")
	}
	second.Close()
	if wsdevassets.Current() != inactive {
		t.Fatal("repeated Close republished the mount")
	}
}
