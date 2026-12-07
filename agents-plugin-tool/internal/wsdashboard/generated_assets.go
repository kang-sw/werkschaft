package wsdashboard

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"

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

func init() {
	wswhiteboard.RegisterGeneratedCommandScript(commandShortcutScript)
	wswhiteboard.RegisterGeneratedOverlayScript(func() ([]byte, error) {
		return generatedAssetFrom(nil, "ws-overlay-broker-classic.mjs")
	})
	wswhiteboard.RegisterGeneratedViewScript(func() ([]byte, error) {
		return generatedAssetFrom(nil, wsViewClassicModule)
	})
}

// generatedModuleName is the allow-list for module names: a bare *.mjs file
// name. It rejects separators, drive and stream syntax (Windows "x.mjs:s"),
// PLACEHOLDER and anything else the build does not emit.
var generatedModuleName = regexp.MustCompile(`^[A-Za-z0-9._-]+\.mjs$`)

// generatedAsset returns the compiled module name (a bare file name such as
// "format-bytes.mjs"). With dev assets on it reads only the dev source root, so
// a `node build.mjs --watch` rebuild shows on the next request and a module
// missing there is an error, with no fallback to the embedded copy; otherwise
// it reads the embedded copy. A missing module reports fs.ErrNotExist. Each
// call returns a fresh copy of the bytes: consumers cache them.
func generatedAsset(name string) ([]byte, error) {
	return generatedAssetFrom(devAssets.Load(), name)
}

func generatedAssetFrom(root *wsdevassets.Root, name string) ([]byte, error) {
	if !generatedModuleName.MatchString(name) {
		return nil, fmt.Errorf("generated asset %q: %w", name, fs.ErrInvalid)
	}
	if root != nil {
		return root.ReadFile(devAssetDir + "/" + generatedAssetDir + "/" + name)
	}
	return generatedFS.ReadFile("assets/" + generatedAssetDir + "/" + name)
}
