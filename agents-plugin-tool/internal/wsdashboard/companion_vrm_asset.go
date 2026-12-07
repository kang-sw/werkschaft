package wsdashboard

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// companionVrmRuntimeMJS is the lazy-loaded ES module bundling Three.js,
// @pixiv/three-vrm, and @pixiv/three-vrm-animation (assets/vrm-runtime/README.md).
// The outer shell imports it dynamically only when a VRM companion pack is active;
// it is never inlined into dashboard.tmpl and remains behind the dashboard auth gate.
//
//go:embed assets/companion-vrm-runtime.mjs
var companionVrmRuntimeMJS []byte

// companionRigStudioRuntimeMJS is the lazy-loaded ES module for the standalone
// Control-Rig Studio page (/companion/studio). It adds OrbitControls and
// TransformControls on top of the pure-VRM runtime and is never loaded by the
// main dashboard shell.
//
//go:embed assets/companion-rig-studio-runtime.mjs
var companionRigStudioRuntimeMJS []byte

// companionVrmLicense embeds the upstream MIT licenses beside the runtime bundle.
//
//go:embed assets/vrm-runtime/LICENSE.three assets/vrm-runtime/LICENSE.three-vrm assets/vrm-runtime/LICENSE.three-vrm-animation
var companionVrmLicense embed.FS

var companionVrmOnce = sync.OnceValues(func() (string, []byte) {
	sum := sha256.Sum256(companionVrmRuntimeMJS)
	return "companion-vrm-" + hex.EncodeToString(sum[:12]) + ".mjs", companionVrmRuntimeMJS
})

var companionRigStudioOnce = sync.OnceValues(func() (string, []byte) {
	sum := sha256.Sum256(companionRigStudioRuntimeMJS)
	return "companion-rig-studio-" + hex.EncodeToString(sum[:12]) + ".mjs", companionRigStudioRuntimeMJS
})

// CompanionVrmAsset returns the content-hashed filename and embedded bytes of
// the pure-VRM companion runtime ES module.
func CompanionVrmAsset() (name string, data []byte) { return companionVrmOnce() }

// CompanionRigStudioAsset returns the content-hashed filename and embedded bytes
// of the Control-Rig Studio ES module (Three.js + three-vrm + Orbit/TransformControls).
func CompanionRigStudioAsset() (name string, data []byte) { return companionRigStudioOnce() }

// serveCompanionVrm writes the immutable VRM runtime ES module. The route sits
// behind accessGuard (not publicAsset), matching the framed dashboard scripts.
func serveCompanionVrm(w http.ResponseWriter) {
	_, data := CompanionVrmAsset()
	serveCompanionModule(w, data)
}

func serveCompanionModule(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// serveCompanionRigStudioRuntime writes the immutable Control-Rig Studio runtime
// ES module behind accessGuard.
func serveCompanionRigStudioRuntime(w http.ResponseWriter) {
	_, data := CompanionRigStudioAsset()
	serveCompanionModule(w, data)
}

const companionStageModule = "companion-stage-window.mjs"

func hashCompanionStageWindow(data []byte, err error) (string, []byte) {
	return hashFrontendModule("companion-stage-window", data, err)
}

func hashFrontendModule(stem string, data []byte, err error) (string, []byte) {
	if err != nil || len(data) == 0 {
		return "", nil
	}
	sum := sha256.Sum256(data)
	return stem + "-" + hex.EncodeToString(sum[:12]) + ".mjs", data
}

var companionStageWindowOnce = sync.OnceValues(func() (string, []byte) {
	return hashCompanionStageWindow(generatedAssetFrom(nil, companionStageModule))
})

func companionStageWindowAsset() (string, []byte) {
	name, data, _ := companionStageWindowAssetFor(wsdevassets.Current())
	return name, data
}
func companionStageWindowAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, companionStageModule)
		return liveFrontendModule("companion-stage-window", body, err)
	}
	name, data := companionStageWindowOnce()
	return name, data, nil
}

const companionClipV2Module = "companion-clip-v2.mjs"

func hashCompanionClipV2(data []byte, err error) (string, []byte) {
	return hashFrontendModule("companion-clip-v2", data, err)
}

var companionClipV2Once = sync.OnceValues(func() (string, []byte) {
	return hashCompanionClipV2(generatedAssetFrom(nil, companionClipV2Module))
})

func companionClipV2Asset() (string, []byte) {
	name, data, _ := companionClipV2AssetFor(wsdevassets.Current())
	return name, data
}
func companionClipV2AssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, companionClipV2Module)
		return liveFrontendModule("companion-clip-v2", body, err)
	}
	name, data := companionClipV2Once()
	return name, data, nil
}

func serveCompanionClipV2Module(w http.ResponseWriter, r *http.Request, rest string) {
	name, data := companionClipV2Asset()
	switch {
	case rest == name && name != "":
		serveCompanionModule(w, data)
	case rest == companionClipV2Module && name != "":
		w.Header().Set("Cache-Control", "private, no-cache")
		http.Redirect(w, r, "/s/"+name, http.StatusTemporaryRedirect)
	default:
		http.NotFound(w, r)
	}
}

// liveFrontendModule preserves optional modules while surfacing broken live builds.
func liveFrontendModule(stem string, data []byte, err error) (string, []byte, error) {
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", nil, err
	}
	name, body := hashFrontendModule(stem, data, err)
	return name, body, nil
}
