package wswhiteboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
)

var generatedOverlayScript atomic.Pointer[func() ([]byte, error)]

// RegisterGeneratedOverlayScript supplies the dashboard's compiled browser broker.
func RegisterGeneratedOverlayScript(fn func() ([]byte, error)) {
	generatedOverlayScript.Store(&fn)
}

func overlayScript() (string, error) {
	var raw []byte
	var err error
	if root := devAssets.Load(); root != nil {
		raw, err = root.ReadFile("internal/wsdashboard/assets/generated/ws-overlay-broker-classic.mjs")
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
