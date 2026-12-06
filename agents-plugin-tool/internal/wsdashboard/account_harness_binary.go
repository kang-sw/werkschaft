package wsdashboard

import (
	"net/http"
	"sort"
)

func (d *Daemon) withHarnessBinaryStatus(out []harnessAuthSnapshot) []harnessAuthSnapshot {
	var names []string
	for name, traits := range d.harnesses {
		if traits.Binary != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		binary := d.harnessBinary(name)
		if binary.Status == nil {
			continue
		}
		status := binary.Status()
		index := -1
		for i := range out {
			if out[i].Harness == name {
				index = i
				break
			}
		}
		if index < 0 {
			out = append(out, harnessAuthSnapshot{Harness: name, Label: name, SignIn: d.harnessAuth.statusFor(name)})
			index = len(out) - 1
		}
		out[index].HarnessBinaryStatus = status
		out[index].Available = status.BinaryPath != "" && status.BinarySource != "missing_override" && status.BinaryError == ""
	}
	return out
}

func (d *Daemon) handleAccountHarnessBinary(w http.ResponseWriter, r *http.Request, action string) {
	if !loopbackPeer(r.RemoteAddr) {
		accountError(w, http.StatusForbidden, "loopback_required")
		return
	}
	switch action {
	case "harness-binary/select":
		var body struct {
			Harness string `json:"harness"`
			Path    string `json:"path"`
		}
		if !accountBody(w, r, &body) {
			return
		}
		binary := d.harnessBinary(body.Harness)
		if binary == nil || binary.Select == nil || binary.Validate == nil {
			accountError(w, http.StatusBadRequest, "harness_binary_unsupported")
			return
		}
		if err := binary.Validate(body.Path); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}{"binary_path_invalid", err.Error()})
			return
		}
		if err := binary.Select(body.Path); err != nil {
			accountError(w, http.StatusInternalServerError, "binary_config_failed")
			return
		}
	case "harness-binary/rescan":
		var body struct{}
		if !accountBody(w, r, &body) {
			return
		}
		var names []string
		for name, traits := range d.harnesses {
			if traits.Binary != nil {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			if rescan := d.harnessBinary(name).Rescan; rescan != nil {
				rescan(r.Context())
			}
		}
	}
	d.accountChanged()
	store, _ := d.credentials.(browserCredentialStore)
	d.handleAccountStatus(w, r, store)
}

func (d *Daemon) binaryEnvironment(harness string, env []string) []string {
	if binary := d.harnessBinary(harness); binary != nil && binary.Environment != nil {
		return binary.Environment(env)
	}
	return env
}
