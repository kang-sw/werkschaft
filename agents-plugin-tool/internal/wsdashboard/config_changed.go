package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// ConfigChangedPath is the additive T0 loopback authenticated route that
// cross-process config writers call after atomic publication to invalidate
// the daemon's cached wsconfig snapshot for a path synchronously.
const ConfigChangedPath = "/config/changed"

const configChangedBodyLimit = 64 << 10

type configChangedRequest struct {
	Path string `json:"path"`
}

func (d *Daemon) registerConfigNotify() {
	if d == nil || d.dir == "" {
		return
	}
	unreg := wsconfig.RegisterInProcessNotify(d.dir, nil)
	d.configChangedMu.Lock()
	prev := d.unregisterConfigNotify
	d.unregisterConfigNotify = unreg
	d.configChangedMu.Unlock()
	if prev != nil {
		prev()
	}
}

func (d *Daemon) enterConfigChanged() bool {
	d.configChangedMu.RLock()
	if d.configChangedClosed {
		d.configChangedMu.RUnlock()
		return false
	}
	d.configChangedWG.Add(1)
	d.configChangedMu.RUnlock()
	return true
}

func (d *Daemon) leaveConfigChanged() {
	d.configChangedWG.Done()
}

func (d *Daemon) closeConfigChanged() {
	d.configChangedMu.Lock()
	d.configChangedClosed = true
	d.configChangedMu.Unlock()
	d.configChangedWG.Wait()
}

func (d *Daemon) closeConfigWatchers() {
	if d != nil {
		d.configChangedMu.Lock()
		unreg := d.unregisterConfigNotify
		d.unregisterConfigNotify = nil
		d.configChangedMu.Unlock()
		if unreg != nil {
			unreg()
		}
	}
	wsconfig.CloseWatchers()
}

func (d *Daemon) handleConfigChanged(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) || len(r.Header.Values("Origin")) > 0 || crossSiteFetch(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !d.machineAuth(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !d.enterConfigChanged() {
		http.Error(w, "daemon shutting down", http.StatusServiceUnavailable)
		return
	}
	defer d.leaveConfigChanged()

	var req configChangedRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, configChangedBodyLimit))
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "malformed config change JSON", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "malformed config change JSON", http.StatusBadRequest)
		return
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		http.Error(w, "non-empty path required", http.StatusBadRequest)
		return
	}
	if d.onConfigChanged != nil {
		d.onConfigChanged(path)
	}
	wsconfig.InvalidatePath(path)
	w.WriteHeader(http.StatusNoContent)
}
