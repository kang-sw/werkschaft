package wswhiteboard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

var generatedOverlayScript atomic.Pointer[func() ([]byte, error)]

// RegisterGeneratedOverlayScript supplies the dashboard's compiled browser broker.
func RegisterGeneratedOverlayScript(fn func() ([]byte, error)) {
	generatedOverlayScript.Store(&fn)
}

func overlayScript() (string, error) { return overlayScriptFor(wsdevassets.Current()) }
func overlayScriptFor(snap *wsdevassets.Snapshot) (string, error) {
	var raw []byte
	var err error
	if snap.Root != nil {
		raw, err = readLiveGenerated(snap, "internal/wsdashboard/assets/generated/ws-overlay-broker-classic.mjs", generatedOverlayScript.Load())
	} else if provider := generatedOverlayScript.Load(); provider != nil {
		raw, err = (*provider)()
	} else {
		raw, err = os.ReadFile(filepath.Join("..", "wsdashboard", "assets", "generated", "ws-overlay-broker-classic.mjs"))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil // Source checkouts without a frontend build retain local previews.
	}
	return string(raw), err
}

// readLiveGenerated treats a module this binary carries as required in a live tree.
func readLiveGenerated(snap *wsdevassets.Snapshot, rel string, provider *func() ([]byte, error)) ([]byte, error) {
	raw, err := snap.Root.ReadFile(rel)
	if errors.Is(err, fs.ErrNotExist) && provider != nil {
		if _, embeddedErr := (*provider)(); embeddedErr == nil {
			// Optional-module callers must not swallow this live-build failure.
			return nil, fmt.Errorf("live generated module %q is missing: %v", filepath.Base(rel), err)
		}
	}
	return raw, err
}
