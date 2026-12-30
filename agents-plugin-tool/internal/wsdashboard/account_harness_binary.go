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
	if !loopbackPeer(r.RemoteAddr) && action != "harness-binary/rescan" {
		accountError(w, http.StatusForbidden, "loopback_required")
		return
	}
	var refreshed []string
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
		refreshed = append(refreshed, body.Harness)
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
			binary := d.harnessBinary(name)
			if binary == nil || binary.Rescan == nil {
				continue
			}
			if binary.Status == nil {
				binary.Rescan(r.Context())
				refreshed = append(refreshed, name)
				continue
			}
			before := binary.Status()
			binary.Rescan(r.Context())
			after := binary.Status()
			if harnessBinaryStatusChanged(before, after) {
				refreshed = append(refreshed, name)
			}
		}
	}
	if len(refreshed) > 0 {
		// Schedule warm after all rescan invalidations complete so later
		// per-harness cache clears cannot erase an earlier warm, and before
		// broadcasting accountChanged so background warming begins at once.
		d.refreshSupportChoices(refreshed...)
	}
	d.accountChanged()
	if !localViewer(r) {
		d.writeHarnessAuthStatus(w, r)
		return
	}
	store, _ := d.credentials.(browserCredentialStore)
	d.handleAccountStatus(w, r, store)
}

func harnessBinaryStatusChanged(before, after HarnessBinaryStatus) bool {
	if before.ConfiguredOverride != after.ConfiguredOverride ||
		before.BinaryPath != after.BinaryPath ||
		before.BinarySource != after.BinarySource ||
		before.Version != after.Version ||
		before.BinaryError != after.BinaryError ||
		len(before.DiscoveredBinaries) != len(after.DiscoveredBinaries) {
		return true
	}
	for i := range before.DiscoveredBinaries {
		if before.DiscoveredBinaries[i] != after.DiscoveredBinaries[i] {
			return true
		}
	}
	return false
}

func (d *Daemon) binaryEnvironment(harness string, env []string) []string {
	if binary := d.harnessBinary(harness); binary != nil && binary.Environment != nil {
		return binary.Environment(env)
	}
	return env
}
