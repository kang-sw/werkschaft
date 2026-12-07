package wsdashboard

import (
	"net/http"
	"sort"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const companionRigStudioAuthorModule = "companion-rig-studio-author.mjs"

func hashCompanionRigStudioAuthor(data []byte, err error) (string, []byte) {
	return hashFrontendModule("companion-rig-studio-author", data, err)
}

var companionRigStudioAuthorOnce = sync.OnceValues(func() (string, []byte) {
	return hashCompanionRigStudioAuthor(generatedAssetFrom(nil, companionRigStudioAuthorModule))
})

func companionRigStudioAuthorAsset() (string, []byte) {
	name, data, _ := companionRigStudioAuthorAssetFor(wsdevassets.Current())
	return name, data
}
func companionRigStudioAuthorAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, companionRigStudioAuthorModule)
		return liveFrontendModule("companion-rig-studio-author", body, err)
	}
	name, data := companionRigStudioAuthorOnce()
	return name, data, nil
}

// The alias is revalidated; hashed modules are immutable and remain behind accessGuard.
func serveCompanionRigStudioAuthorModule(w http.ResponseWriter, r *http.Request, rest string) {
	name, data := companionRigStudioAuthorAsset()
	switch {
	case rest == name && name != "":
		serveCompanionModule(w, data)
	case rest == companionRigStudioAuthorModule && name != "":
		w.Header().Set("Cache-Control", "private, no-cache")
		http.Redirect(w, r, "/s/"+name, http.StatusTemporaryRedirect)
	default:
		http.NotFound(w, r)
	}
}

// Studio boot consumes the existing embedded inventory, including every group.
func companionRigStudioStdRefs() []string {
	std := companionClipV2Std()
	refs := make([]string, 0, len(std))
	for ref := range std {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	return refs
}
