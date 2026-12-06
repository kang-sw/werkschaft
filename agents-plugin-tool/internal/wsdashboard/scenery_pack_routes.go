package wsdashboard

import (
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

const sceneryPacksRoute = "/api/scenery/packs"

// All routes join the dashboard mux before its outer access guard.
func (d *Daemon) registerSceneryPackRoutes(mux *http.ServeMux) {
	mux.HandleFunc(sceneryPacksRoute, d.handleSceneryPackCatalog)
	mux.HandleFunc(sceneryPacksRoute+"/dev", d.handleSceneryPackDev)
	mux.HandleFunc(sceneryPacksRoute+"/events", d.handleSceneryPackEvents)
	mux.HandleFunc(sceneryPacksRoute+"/reload", d.handleSceneryPackReload)
	mux.HandleFunc(sceneryPacksRoute+"/{id}/shader-pack.json", d.handleSceneryPackManifest)
	mux.HandleFunc(sceneryPacksRoute+"/{id}/files/{file}", d.handleSceneryPackFile)
}

func sceneryWriteError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, status, map[string]string{"error": message})
}

func sceneryReadMethod(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	sceneryWriteError(w, http.StatusMethodNotAllowed, "method not allowed")
	return false
}

func (d *Daemon) handleSceneryPackCatalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !sceneryReadMethod(w, r) {
		return
	}
	catalog := d.sceneryPacks.snapshot(d.companionOptions()).catalog
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, http.StatusOK, catalog)
}

func (d *Daemon) handleSceneryPackReload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		sceneryWriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		sceneryWriteError(w, http.StatusNotFound, "shader pack route not found")
		return
	}
	if !own {
		sceneryWriteError(w, http.StatusForbidden, "same-origin request required")
		return
	}
	writeJSON(w, http.StatusOK, d.sceneryPacks.reload(d.companionOptions()).catalog)
}

func (d *Daemon) handleSceneryPackManifest(w http.ResponseWriter, r *http.Request) {
	d.serveSceneryPackFile(w, r, sceneryPackManifestName)
}

func (d *Daemon) handleSceneryPackFile(w http.ResponseWriter, r *http.Request) {
	d.serveSceneryPackFile(w, r, r.PathValue("file"))
}

func (d *Daemon) serveSceneryPackFile(w http.ResponseWriter, r *http.Request, file string) {
	header := w.Header()
	header.Set("Cache-Control", "private, no-store")
	if !sceneryReadMethod(w, r) {
		return
	}
	id := r.PathValue("id")
	if !sceneryPackIDPattern.MatchString(id) || !sceneryFilePattern.MatchString(file) {
		sceneryWriteError(w, http.StatusNotFound, "shader pack file not found")
		return
	}
	// One snapshot fixes both content and revision across a concurrent reload.
	pack := d.sceneryPacks.snapshot(d.companionOptions()).byID[id]
	if pack == nil {
		sceneryWriteError(w, http.StatusNotFound, "shader pack not found")
		return
	}
	data, found := pack.files[file]
	if !found {
		sceneryWriteError(w, http.StatusNotFound, "shader pack file not found")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		sceneryWriteError(w, http.StatusBadRequest, "invalid shader pack query")
		return
	}
	if wanted, tagged := query["rev"]; tagged {
		if len(wanted) != 1 || wanted[0] != pack.entry.Rev {
			header.Set("X-Scenery-Pack-Rev", pack.entry.Rev)
			sceneryWriteError(w, http.StatusConflict, "shader pack revision changed")
			return
		}
		header.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		header.Set("Cache-Control", "private, no-cache")
	}
	contentType := "text/plain; charset=utf-8"
	switch path.Ext(file) {
	case ".json":
		contentType = "application/json"
	case ".png":
		contentType = "image/png"
	case ".webp":
		contentType = "image/webp"
	}
	etag := `"` + pack.entry.Rev + `"`
	header.Set("ETag", etag)
	header.Set("Content-Type", contentType)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if etagMatches(strings.Join(r.Header.Values("If-None-Match"), ","), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	header.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
