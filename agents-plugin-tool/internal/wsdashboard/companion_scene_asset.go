package wsdashboard

import (
	"net/http"
	"strings"
	"sync"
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
	cached := companionSceneAssets[id]
	if cached == nil {
		return "", nil
	}
	stem := "companion-scene-" + id
	if devAssets.Load() != nil {
		data, err := generatedAsset(stem + ".mjs")
		return hashFrontendModule(stem, data, err)
	}
	return cached()
}

func companionSceneFiles() map[string]string {
	var files map[string]string
	for id := range companionSceneAssets {
		if name, _ := companionSceneAsset(id); name != "" {
			if files == nil {
				files = make(map[string]string)
			}
			files[id] = name
		}
	}
	return files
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
