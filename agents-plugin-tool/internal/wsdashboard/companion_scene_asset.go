package wsdashboard

import (
	"net/http"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

var companionSceneAssets = map[string]func() (string, []byte){
	"engine":    cachedCompanionScene("engine"),
	"colosseum": cachedCompanionScene("colosseum"),
	"moraine":   cachedCompanionScene("moraine"),
}

func cachedCompanionScene(id string) func() (string, []byte) {
	stem := "companion-scene-" + id
	return sync.OnceValues(func() (string, []byte) {
		data, err := generatedAssetFrom(nil, stem+".mjs")
		return hashFrontendModule(stem, data, err)
	})
}

func companionSceneAsset(id string) (string, []byte) {
	name, data, _ := companionSceneAssetFor(wsdevassets.Current(), id)
	return name, data
}
func companionSceneAssetFor(snap *wsdevassets.Snapshot, id string) (string, []byte, error) {
	cached := companionSceneAssets[id]
	if cached == nil {
		return "", nil, nil
	}
	stem := "companion-scene-" + id
	if snap.Root != nil {
		data, err := generatedAssetFor(snap, stem+".mjs")
		return liveFrontendModule(stem, data, err)
	}
	name, data := cached()
	return name, data, nil
}

func companionSceneFiles() map[string]string {
	snap := wsdevassets.Current()
	var files map[string]string
	for id := range companionSceneAssets {
		if name, _, _ := companionSceneAssetFor(snap, id); name != "" {
			if files == nil {
				files = make(map[string]string)
			}
			files[id] = name
		}
	}
	return files
}
func companionSceneFilesFor(snap *wsdevassets.Snapshot) (map[string]string, error) {
	var files map[string]string
	for id := range companionSceneAssets {
		name, _, err := companionSceneAssetFor(snap, id)
		if err != nil {
			return nil, err
		}
		if name != "" {
			if files == nil {
				files = make(map[string]string)
			}
			files[id] = name
		}
	}
	return files, nil
}

func serveCompanionSceneModule(w http.ResponseWriter, r *http.Request, rest string) {
	for id := range companionSceneAssets {
		if strings.HasPrefix(rest, "companion-scene-"+id+"-") {
			if name, data := companionSceneAsset(id); name != "" && name == rest {
				serveCompanionModule(w, data)
				return
			}
			break
		}
	}
	http.NotFound(w, r)
}
