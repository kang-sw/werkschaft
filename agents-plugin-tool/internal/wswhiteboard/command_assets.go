package wswhiteboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

var generatedCommandScript atomic.Pointer[func() ([]byte, error)]

// RegisterGeneratedCommandScript supplies the dashboard's compiled shortcut matcher.
func RegisterGeneratedCommandScript(fn func() ([]byte, error)) {
	generatedCommandScript.Store(&fn)
}

func commandScript() (string, error) { return commandScriptFor(wsdevassets.Current()) }
func commandScriptFor(snap *wsdevassets.Snapshot) (string, error) {
	var raw []byte
	var err error
	if snap.Root != nil {
		raw, err = readLiveGenerated(snap, "internal/wsdashboard/assets/generated/command-shortcut-classic.mjs", generatedCommandScript.Load())
	} else if provider := generatedCommandScript.Load(); provider != nil {
		raw, err = (*provider)()
	} else {
		raw, err = os.ReadFile(filepath.Join("..", "wsdashboard", "assets", "generated", "command-shortcut-classic.mjs"))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil // Source checkouts without a frontend build retain native keyboard behavior.
	}
	return string(raw), err
}
