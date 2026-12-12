package wsdashboard

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"net/http"
	"sort"
)

func (d *Daemon) handleHarnessInstructions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if d.config == nil {
		writeConfigError(w, configUnavailable)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		names := map[string]bool{}
		if d.config.HarnessInstructionHarnesses != nil {
			for _, name := range d.config.HarnessInstructionHarnesses() {
				names[name] = true
			}
		}
		stored, err := wsconfig.GlobalHarnessInstructionValues(d.config.Options)
		if err != nil {
			writeConfigError(w, configUnavailable)
			return
		}
		for name := range stored {
			names[name] = true
		}
		sorted := make([]string, 0, len(names))
		for name := range names {
			sorted = append(sorted, name)
		}
		sort.Strings(sorted)
		views := make([]any, 0, len(sorted))
		for _, name := range sorted {
			view, err := wsconfig.GlobalHarnessInstructions(d.config.Options, name)
			if err != nil {
				writeConfigError(w, configUnavailable)
				return
			}
			views = append(views, harnessInstructionsView(view))
		}
		writeJSON(w, http.StatusOK, map[string]any{"harnesses": views})
		return
	}
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	if local, own := TrustedWrite(r); !local || !own {
		writeConfigError(w, configForbidden)
		return
	}
	var request struct {
		Harness string                            `json:"harness"`
		Model   string                            `json:"model,omitempty"`
		Action  wsconfig.HarnessInstructionAction `json:"action"`
		Text    *string                           `json:"text,omitempty"`
	}
	if !decodeConfigRequest(w, r, &request) {
		writeConfigError(w, badConfigRequest)
		return
	}
	if request.Action == wsconfig.HarnessInstructionSet && request.Text == nil || request.Action != wsconfig.HarnessInstructionSet && request.Text != nil {
		writeConfigError(w, badConfigRequest)
		return
	}
	edit := wsconfig.HarnessInstructionEdit{Harness: request.Harness, Model: request.Model, Action: request.Action}
	if request.Text != nil {
		edit.Text = *request.Text
	}
	if _, err := wsconfig.ApplyHarnessInstructionEdit(nil, edit); err != nil {
		writeConfigError(w, badConfigRequest)
		return
	}
	if err := wsconfig.UpdateGlobalHarnessInstructions(d.config.Options, edit); err != nil {
		if errors.Is(err, wsconfig.ErrHarnessInstructionEdit) {
			writeConfigError(w, badConfigRequest)
		} else {
			writeConfigError(w, configUnavailable)
		}
		return
	}
	if d.config.HarnessInstructionsChanged != nil {
		d.config.HarnessInstructionsChanged()
	}
	view, err := wsconfig.GlobalHarnessInstructions(d.config.Options, request.Harness)
	if err != nil {
		writeConfigError(w, configUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, harnessInstructionsView(view))
}

func harnessInstructionsView(h wsconfig.HarnessInstructions) map[string]any {
	level := func(l wsconfig.HarnessInstructionLevel) map[string]any {
		return map[string]any{"effective": l.Effective, "shipped": l.Shipped, "text": l.Text, "has_text": l.HasText, "disabled": l.Disabled}
	}
	models := map[string]any{}
	for id, l := range h.Models {
		models[id] = level(l)
	}
	return map[string]any{"harness": h.Harness, "level": level(h.Level), "models": models}
}
