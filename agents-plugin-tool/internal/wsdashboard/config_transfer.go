package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// The JSON transport keeps the bounded ZIP in browser memory; []byte is base64.
// Apply re-submits these bytes, never a server token or client-parsed values.
type configTransferRequest struct {
	configSelection
	Bundle    []byte   `json:"bundle,omitempty"`
	Selection []string `json:"selection,omitempty"`
	Revision  string   `json:"revision,omitempty"`
}

func (d *Daemon) handleConfigTransfer(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, "/api/config/transfer/")
	method := http.MethodPost
	if action == "catalog" {
		method = http.MethodGet
	}
	if !configRouteMethod(w, r, method) {
		return
	}
	if local, own := TrustedWrite(r); !local || (method == http.MethodPost && !own) {
		writeConfigError(w, configForbidden)
		return
	}
	var request configTransferRequest
	if action == "catalog" {
		selection, ok := queryConfigSelection(r)
		if !ok {
			writeConfigError(w, badConfigRequest)
			return
		}
		request.configSelection = selection
	} else {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, (4<<20)+(64<<10)))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
			writeConfigError(w, badConfigRequest)
			return
		}
	}
	if request.Scope != wsconfig.ScopeGlobal && request.Scope != wsconfig.ScopeProject {
		writeConfigError(w, configUnsupported)
		return
	}
	resolved, failure := d.resolveConfig(request.configSelection)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	switch action {
	case "catalog":
		bundle, err := d.config.Catalog.StoredTransfer(resolved.opts)
		if err != nil {
			writeConfigError(w, configUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, d.config.Catalog.TransferSourceRows(bundle))
	case "export":
		data, err := d.config.Catalog.ExportTransfer(resolved.opts, request.Selection)
		if err != nil {
			writeConfigError(w, badConfigRequest)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="ws-settings.zip"`)
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	case "preview", "apply":
		if len(request.Bundle) == 0 || len(request.Bundle) > 3<<20 {
			writeConfigError(w, badConfigRequest)
			return
		}
		bundle, err := wsconfigservice.DecodeTransferBundle(request.Bundle)
		if err != nil {
			writeConfigError(w, badConfigRequest)
			return
		}
		if action == "preview" {
			preview, err := d.config.Catalog.PreviewTransfer(resolved.opts, request.Scope, bundle)
			if err != nil {
				writeConfigError(w, configUnavailable)
				return
			}
			writeJSON(w, http.StatusOK, preview)
			return
		}
		revision, err := d.config.Catalog.ApplyTransfer(resolved.opts, request.Scope, bundle, request.Selection, request.Revision)
		if errors.Is(err, wsconfig.ErrConfigStale) {
			writeConfigError(w, configError{409, "stale_revision", "Settings changed since preview. Preview again before applying."})
			return
		}
		if err != nil {
			writeConfigError(w, badConfigRequest)
			return
		}
		if revision != request.Revision {
			selected := map[string]bool{}
			for _, id := range request.Selection {
				selected[id] = true
			}
			companionChanged, agentChanged, bootstrapChanged := false, false, false
			for _, record := range bundle.Records {
				if !selected[record.ID] {
					continue
				}
				_, disposition := wsconfigservice.TransferClassification(record.Key)
				if disposition != "portable" {
					continue
				}
				if strings.HasPrefix(record.Key, wsconfig.HarnessInstructionsPrefix) && d.config.HarnessInstructionsChanged != nil {
					d.config.HarnessInstructionsChanged()
				}
				if d.config.Changed != nil {
					d.config.Changed(record.Key)
				}
				agentChanged = agentChanged || isAgentGlobalConfigKey(record.Key)
				bootstrapChanged = bootstrapChanged || record.Key == wsconfig.ItemBootstrapAlarm
				companionChanged = companionChanged || IsCompanionConfigKey(record.Key) || record.Key == wsconfig.ItemWorkflowLang
			}
			if bootstrapChanged {
				d.loadBootstrapAlarm()
			}
			if agentChanged {
				d.reloadAgentGlobalConfig()
			}
			if companionChanged {
				_ = d.refreshCompanion()
				d.notifyCompanionPersonaChanged()
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"revision": revision})
	default:
		http.NotFound(w, r)
	}
}
