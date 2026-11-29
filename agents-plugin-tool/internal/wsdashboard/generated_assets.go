package wsdashboard

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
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

// generatedAsset returns the compiled module name (a bare file name such as
// "format-bytes.mjs"): from the dev source root when dev assets are on, so a
// `node build.mjs --watch` rebuild shows on the next request, otherwise from
// the embedded copy. A missing module reports fs.ErrNotExist.
func generatedAsset(name string) ([]byte, error) {
	return generatedAssetFrom(devAssets.Load(), name)
}

func generatedAssetFrom(root *wsdevassets.Root, name string) ([]byte, error) {
	if name == "" || name == "PLACEHOLDER" || strings.ContainsAny(name, `/\`) || !fs.ValidPath(name) {
		return nil, fmt.Errorf("generated asset %q: %w", name, fs.ErrInvalid)
	}
	if root != nil {
		return root.ReadFile(devAssetDir + "/" + generatedAssetDir + "/" + name)
	}
	return generatedFS.ReadFile("assets/" + generatedAssetDir + "/" + name)
}
