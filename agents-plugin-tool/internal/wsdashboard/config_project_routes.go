package wsdashboard

import (
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// Project actions retain the clone file as the migration sentinel. They use
// the same request selection and trusted write gate as individual settings.
func (d *Daemon) handleConfigProject(w http.ResponseWriter, r *http.Request) {
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	if local, own := TrustedWrite(r); !local || !own {
		writeConfigError(w, configForbidden)
		return
	}
	var selection configSelection
	if !decodeConfigRequest(w, r, &selection) {
		writeConfigError(w, badConfigRequest)
		return
	}
	if selection.Scope != wsconfig.ScopeProject {
		writeConfigError(w, configUnsupported)
		return
	}
	resolved, failure := d.resolveConfig(selection)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	before, _, err := wsconfig.ReadStoredConfig(resolved.opts, wsconfig.ScopeProject)
	if err != nil {
		writeConfigError(w, configUnavailable)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/api/config/project/") {
	case "clear":
		err = wsconfig.ClearProjectOverrides(resolved.opts)
	case "keep":
		err = wsconfig.KeepProjectLegacyCopy(resolved.opts)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeConfigError(w, configUnavailable)
		return
	}
	d.projectConfigChanged(before)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": resolved.path})
}

func (d *Daemon) projectConfigChanged(before wsconfig.Config) {
	// Invalidate each stored key through the ordinary mutation callback. A
	// marker-only action still notifies observers of the metadata change.
	if d.config.Changed != nil {
		d.config.Changed("legacy_copy")
	}
	layers := wsconfigservice.Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeProject: before}}
	seen := map[string]bool{}
	for _, entry := range d.config.Catalog.Entries(wsconfig.ScopeProject, layers) {
		for _, layer := range entry.Layers {
			if layer.Scope != wsconfig.ScopeProject || layer.Selected == nil || seen[entry.Key] {
				continue
			}
			seen[entry.Key] = true
			if d.config.Changed != nil {
				d.config.Changed(entry.Key)
			}
			if entry.Key == wsconfig.ItemWorkflowLang {
				_ = d.refreshCompanion()
				d.notifyCompanionPersonaChanged()
			}
		}
	}
}
