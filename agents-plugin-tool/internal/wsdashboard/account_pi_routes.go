package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

const piRPCHarnessName = "pi-rpc"

type piRuntimeStatusView = wspiruntime.RuntimeStatus

func (d *Daemon) notifyPiRuntimeChanged() {
	if d.onPiRuntimeChanged != nil {
		d.onPiRuntimeChanged()
	}
}

// Resolve once per launch, before staging credentials. The status used by
// dashboard polls can outlive a replaced host or a damaged SDK.
func (d *Daemon) piLoginRuntime(w http.ResponseWriter) (wspiruntime.RuntimeStatus, bool) {
	if d.piRuntime != nil {
		if st, err := d.piRuntime.Resolve(); err == nil {
			return st, true
		}
	}
	accountError(w, http.StatusConflict, "runtime_not_installed")
	return wspiruntime.RuntimeStatus{}, false
}

func (d *Daemon) populatePiAccountStatus(status *accountStatus) {
	if d.piRuntime != nil {
		st := d.piRuntime.Status()
		status.PiRuntime = &st
		if d.accountSlots != nil {
			if status.Slots == nil {
				status.Slots = map[string][]wscred.AccountSlotView{}
			}
			status.Slots[piRPCHarnessName] = d.piSlotsWithProviders()
		}
	}
	if login := d.piLogin.snapshot(); login != nil {
		status.PiLogin = login
	}
}

func (d *Daemon) handleAccountPi(w http.ResponseWriter, r *http.Request, action string) bool {
	if !strings.HasPrefix(action, "pi/") {
		return false
	}
	var wantMethod string
	switch action {
	case "pi/runtime/install", "pi/runtime/uninstall",
		"pi/login/start", "pi/login/complete", "pi/login/cancel",
		"pi/native-login/start", "pi/native-login/respond",
		"pi/native-login/cancel", "pi/native-login/logout",
		"pi/openrouter/recheck":
		wantMethod = http.MethodPost
	case "pi/login/status", "pi/login/ws", "pi/providers", "pi/native-login/events":
		wantMethod = http.MethodGet
	default:
		accountError(w, http.StatusNotFound, "not_found")
		return true
	}
	if r.Method != wantMethod {
		w.Header().Set("Allow", wantMethod)
		accountError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return true
	}
	origins := r.Header.Values("Origin")
	if crossSiteFetch(r) || len(origins) > 1 {
		accountError(w, http.StatusForbidden, "origin_required")
		return true
	}
	if action == "pi/login/ws" {
		if !sameOrigin(r) {
			accountError(w, http.StatusForbidden, "origin_required")
			return true
		}
		if !wsUpgrade(r) {
			accountError(w, http.StatusUpgradeRequired, "upgrade_required")
			return true
		}
		d.handleAccountPiLoginWS(w, r)
		return true
	}
	if (wantMethod == http.MethodPost || len(origins) == 1) && !sameOrigin(r) {
		accountError(w, http.StatusForbidden, "origin_required")
		return true
	}
	switch action {
	case "pi/providers", "pi/native-login/start", "pi/native-login/events",
		"pi/native-login/respond", "pi/native-login/cancel", "pi/native-login/logout":
		d.handleAccountPiNative(w, r, action)
	case "pi/openrouter/recheck":
		d.handleAccountPiOpenRouterRecheck(w, r)
	case "pi/runtime/install", "pi/runtime/uninstall":
		// Legacy clients still post these actions. Both read the same
		// automatic readiness as account status, even during a login.
		if d.piRuntime == nil {
			accountError(w, http.StatusServiceUnavailable, "runtime_unavailable")
		} else if piEmptyBody(w, r) {
			writeJSON(w, http.StatusOK, d.piRuntime.Status())
		}
	case "pi/login/start":
		d.handleAccountPiLoginStart(w, r)
	case "pi/login/status":
		d.handleAccountPiLoginStatus(w, r)
	case "pi/login/complete":
		d.handleAccountPiLoginComplete(w, r)
	case "pi/login/cancel":
		d.handleAccountPiLoginCancel(w, r)
	}
	return true
}

func piEmptyBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil {
		return true
	}
	var body struct{}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(&body)
	if errors.Is(err, io.EOF) {
		return true
	}
	if err != nil || dec.Decode(new(any)) != io.EOF {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}
