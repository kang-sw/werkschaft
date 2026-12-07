package wsdashboard

import (
	"net/http"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// companionStateMachineModule mirrors HOST_MODULE in the frontend spine: the
// sandbox host the stage and Rig Studio import. The bridge module beside it
// is never served here; the sandbox page inlines it.
const companionStateMachineModule = "companion-state-machine.mjs"

func hashCompanionStateMachine(data []byte, err error) (string, []byte) {
	return hashFrontendModule("companion-state-machine", data, err)
}

var companionStateMachineOnce = sync.OnceValues(func() (string, []byte) {
	return hashCompanionStateMachine(generatedAssetFrom(nil, companionStateMachineModule))
})

func companionStateMachineAsset() (string, []byte) {
	name, data, _ := companionStateMachineAssetFor(wsdevassets.Current())
	return name, data
}
func companionStateMachineAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, companionStateMachineModule)
		return liveFrontendModule("companion-state-machine", body, err)
	}
	name, data := companionStateMachineOnce()
	return name, data, nil
}

// serveCompanionStateMachineModule serves the content-hashed host module
// immutably and redirects the plain name to it, like the clip-v2 engine.
func serveCompanionStateMachineModule(w http.ResponseWriter, r *http.Request, rest string) {
	name, data := companionStateMachineAsset()
	switch {
	case rest == name && name != "":
		serveCompanionModule(w, data)
	case rest == companionStateMachineModule && name != "":
		w.Header().Set("Cache-Control", "private, no-cache")
		http.Redirect(w, r, "/s/"+name, http.StatusTemporaryRedirect)
	default:
		http.NotFound(w, r)
	}
}
