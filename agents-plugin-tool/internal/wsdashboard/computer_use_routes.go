package wsdashboard

import (
	"context"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
)

type computerUseSettingsHost interface {
	ComputerUseStatus(context.Context) wscomputeruse.Status
	InstallComputerUse(context.Context) (wscomputeruse.Status, error)
}

func (d *Daemon) registerComputerUseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/computer-use", d.handleComputerUseStatus)
	mux.HandleFunc("/api/computer-use/install", d.handleComputerUseInstall)
	mux.HandleFunc("/computer-use.mjs", func(w http.ResponseWriter, r *http.Request) {
		if !readMethod(w, r) {
			return
		}
		body, err := generatedAsset("computer-use.mjs")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(body)
	})
}

func (d *Daemon) handleComputerUseStatus(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	if !localBrowseViewer(r) {
		http.Error(w, "local viewer required", http.StatusForbidden)
		return
	}
	host, ok := d.agents.(computerUseSettingsHost)
	if !ok {
		http.Error(w, "Computer Use host unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, host.ComputerUseStatus(r.Context()))
}

func (d *Daemon) handleComputerUseInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	local, own := TrustedWrite(r)
	if !local || !own {
		http.Error(w, "local same-origin viewer required", http.StatusForbidden)
		return
	}
	host, ok := d.agents.(computerUseSettingsHost)
	if !ok {
		http.Error(w, "Computer Use host unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	status, err := host.InstallComputerUse(ctx)
	if err != nil {
		status.Error = err.Error()
		writeJSON(w, http.StatusBadGateway, status)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
