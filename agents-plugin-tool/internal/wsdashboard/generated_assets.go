package wsdashboard

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// generatedFS holds the compiled TypeScript frontend modules: agents-plugin-tool/
// frontend/build.mjs writes them to assets/generated/, a git-ignored directory
// whose tracked PLACEHOLDER keeps this embed valid on a checkout that has not
// run the frontend build (the directory then embeds no modules). A binary built
// without the frontend build therefore still compiles; it just carries no
// generated module, so every release path runs the build first.
//
//go:embed assets/generated
var generatedFS embed.FS

// generatedAssetDir is where compiled modules live, under the assets directory
// and under a dev source root alike.
const generatedAssetDir = "generated"

const wsViewModule = "ws-view.mjs"
const wsViewClassicModule = "ws-view-classic.mjs"
const wsViewVegaLiteClassicModule = "ws-view-vega-lite-classic.mjs"

func init() {
	wswhiteboard.RegisterGeneratedCommandScript(func() ([]byte, error) {
		return generatedAssetFrom(nil, "command-shortcut-classic.mjs")
	})
	wswhiteboard.RegisterGeneratedOverlayScript(func() ([]byte, error) {
		return generatedAssetFrom(nil, "ws-overlay-broker-classic.mjs")
	})
	wswhiteboard.RegisterGeneratedViewScript(func() ([]byte, error) {
		return generatedAssetFrom(nil, wsViewClassicModule)
	})
	wswhiteboard.RegisterGeneratedChartScript(func() ([]byte, error) {
		return generatedAssetFrom(nil, wsViewVegaLiteClassicModule)
	})
}

// generatedModuleName is the allow-list for module names: a bare *.mjs file
// name. It rejects separators, drive and stream syntax (Windows "x.mjs:s"),
// PLACEHOLDER and anything else the build does not emit.
var generatedModuleName = regexp.MustCompile(`^[A-Za-z0-9._-]+\.mjs$`)

// generatedAsset returns the compiled module name (a bare file name such as
// "format-bytes.mjs"). With dev assets on it reads only the dev source root, so
// a published `node build.mjs --watch` revision shows on the next request and a module
// missing there is an error, with no fallback to the embedded copy; otherwise
// it reads the embedded copy. A module absent from both sources reports fs.ErrNotExist. Each
// call returns a fresh copy of the bytes: consumers cache them.
func generatedAsset(name string) ([]byte, error) {
	return generatedAssetFor(wsdevassets.Current(), name)
}

type generatedModuleResult struct {
	raw []byte
	err error
}
type generatedModuleSet struct {
	mu      sync.Mutex
	modules map[string]generatedModuleResult
}

var liveGeneratedModules wsdevassets.Cache[*generatedModuleSet]

func generatedAssetFor(snap *wsdevassets.Snapshot, name string) ([]byte, error) {
	if snap.Root == nil {
		return generatedAssetFrom(nil, name)
	}
	if !generatedModuleName.MatchString(name) {
		return nil, fmt.Errorf("generated asset %q: %w", name, fs.ErrInvalid)
	}
	modules, err := liveGeneratedModules.Load(snap, func() (*generatedModuleSet, error) {
		return &generatedModuleSet{modules: make(map[string]generatedModuleResult)}, nil
	}, nil)
	if err != nil {
		return nil, err
	}
	modules.mu.Lock()
	defer modules.mu.Unlock()
	result, ok := modules.modules[name]
	if !ok {
		// This lazy read runs outside any Cache build, so it consults the
		// mount's in-memory hold itself: a held tree is never read, a read
		// that a hold overtook is discarded, and neither refusal is stored,
		// so the module loads once the hold clears.
		if err := snap.HoldErr(); err != nil {
			return nil, err
		}
		result.raw, result.err = generatedAssetFrom(snap.Root, name)
		if err := snap.HoldErr(); err != nil {
			return nil, err
		}
		modules.modules[name] = result
	}
	// Readers own their bytes; preserving this contract keeps module consumers
	// from mutating the shared revision or another request's response.
	return append([]byte(nil), result.raw...), result.err
}

func generatedAssetFrom(root *wsdevassets.Root, name string) ([]byte, error) {
	return readGeneratedAsset(root, name, func(name string) ([]byte, error) {
		return generatedFS.ReadFile("assets/" + generatedAssetDir + "/" + name)
	})
}

func readGeneratedAsset(root *wsdevassets.Root, name string, embedded func(string) ([]byte, error)) ([]byte, error) {
	if !generatedModuleName.MatchString(name) {
		return nil, fmt.Errorf("generated asset %q: %w", name, fs.ErrInvalid)
	}
	if root != nil {
		raw, err := root.ReadFile(devAssetDir + "/" + generatedAssetDir + "/" + name)
		if errors.Is(err, fs.ErrNotExist) {
			if _, embeddedErr := embedded(name); embeddedErr == nil {
				// Do not wrap ErrNotExist: optional-module callers must surface a broken live tree.
				return nil, fmt.Errorf("live generated module %q is missing: %v", name, err)
			}
		}
		return raw, err
	}
	return embedded(name)
}
