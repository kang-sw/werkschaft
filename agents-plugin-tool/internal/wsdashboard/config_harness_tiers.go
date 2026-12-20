package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// harnessTiersRequest is the atomic four-slot harness tier save. Pointer
// edits keep a present-but-empty Werk provider distinct from an omitted one.
type harnessTiersRequest struct {
	configSelection
	Harness string                              `json:"harness"`
	Slots   map[string]wsconfig.HarnessTierEdit `json:"slots"`
}

type harnessTiersResponse struct {
	configSelection
	Harness string                              `json:"harness"`
	Slots   map[string]wsconfig.HarnessTierSlot `json:"slots"`
}

// harnessTiersObject reads one JSON object, invoking value for each member.
// Keys are matched exactly and must be unique after decoding, so an escaped
// spelling of a key collides with the plain spelling.
func harnessTiersObject(dec *json.Decoder, value func(key string) bool) bool {
	token, err := dec.Token()
	if err != nil {
		return false
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return false
	}
	seen := make(map[string]bool)
	for dec.More() {
		key, ok := harnessTiersTokenString(dec)
		if !ok || seen[key] {
			return false
		}
		seen[key] = true
		if !value(key) {
			return false
		}
	}
	token, err = dec.Token()
	if err != nil {
		return false
	}
	delim, ok := token.(json.Delim)
	return ok && delim == '}'
}

// decodeHarnessTiersRequest streams one 1 MiB-capped body and rejects
// unknown or duplicate keys, non-string values (including null), and any
// trailing token. Slot semantics stay with the service layer.
func decodeHarnessTiersRequest(w http.ResponseWriter, r *http.Request) (harnessTiersRequest, bool) {
	var req harnessTiersRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	ok := harnessTiersObject(dec, func(key string) bool {
		switch key {
		case "scope":
			value, ok := harnessTiersTokenString(dec)
			if !ok {
				return false
			}
			req.Scope = wsconfig.Scope(value)
		case "target":
			value, ok := harnessTiersTokenString(dec)
			if !ok {
				return false
			}
			req.Target = value
		case "context":
			ctx, ok := decodeHarnessTiersContext(dec)
			if !ok {
				return false
			}
			req.Context = ctx
		case "harness":
			value, ok := harnessTiersTokenString(dec)
			if !ok {
				return false
			}
			req.Harness = value
		case "slots":
			slots, ok := decodeHarnessTiersSlots(dec)
			if !ok {
				return false
			}
			req.Slots = slots
		default:
			return false
		}
		return true
	})
	if !ok {
		return req, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return req, false
	}
	return req, true
}

func decodeHarnessTiersContext(dec *json.Decoder) (configContext, bool) {
	var ctx configContext
	ok := harnessTiersObject(dec, func(key string) bool {
		value, ok := harnessTiersTokenString(dec)
		if !ok {
			return false
		}
		switch key {
		case "worktree":
			ctx.Worktree = value
		case "session":
			ctx.Session = value
		default:
			return false
		}
		return true
	})
	return ctx, ok
}

func decodeHarnessTiersSlots(dec *json.Decoder) (map[string]wsconfig.HarnessTierEdit, bool) {
	slots := make(map[string]wsconfig.HarnessTierEdit, 4)
	ok := harnessTiersObject(dec, func(name string) bool {
		if len(slots) >= 4 {
			return false
		}
		edit, ok := decodeHarnessTierEdit(dec)
		if !ok {
			return false
		}
		slots[name] = edit
		return true
	})
	if !ok {
		return nil, false
	}
	return slots, true
}

func decodeHarnessTierEdit(dec *json.Decoder) (wsconfig.HarnessTierEdit, bool) {
	var edit wsconfig.HarnessTierEdit
	ok := harnessTiersObject(dec, func(key string) bool {
		value, ok := harnessTiersTokenString(dec)
		if !ok {
			return false
		}
		switch key {
		case "action":
			edit.Action = value
		case "backend":
			edit.Backend = &value
		case "model":
			edit.Model = &value
		case "effort":
			edit.Effort = &value
		case "provider":
			edit.Provider = &value
		default:
			return false
		}
		return true
	})
	return edit, ok
}

// harnessTiersTokenString reads one string token; null, numbers, booleans,
// objects and arrays are rejected.
func harnessTiersTokenString(dec *json.Decoder) (string, bool) {
	token, err := dec.Token()
	if err != nil {
		return "", false
	}
	value, ok := token.(string)
	return value, ok
}

// handleHarnessTiers serves POST /api/config/harness-tiers. Only global and
// project scopes may write.
func (d *Daemon) handleHarnessTiers(w http.ResponseWriter, r *http.Request) {
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	if local, own := TrustedWrite(r); !local || !own {
		writeConfigError(w, configForbidden)
		return
	}
	request, ok := decodeHarnessTiersRequest(w, r)
	if !ok {
		writeConfigError(w, badConfigRequest)
		return
	}
	resolved, failure := d.resolveConfig(request.configSelection)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	if request.Scope != wsconfig.ScopeGlobal && request.Scope != wsconfig.ScopeProject {
		writeConfigError(w, configUnsupported)
		return
	}
	harness, ok := wsconfig.NormalizeBuiltinHarness(request.Harness)
	if !ok {
		writeConfigError(w, badConfigRequest)
		return
	}
	slots, err := wsconfigservice.WriteHarnessTiers(resolved.opts, request.Scope, harness, request.Slots)
	if err != nil {
		if errors.Is(err, wsconfig.ErrHarnessTierEdit) {
			writeConfigError(w, badConfigRequest)
		} else {
			writeConfigError(w, configUnavailable)
		}
		return
	}
	if d.config.Changed != nil {
		d.config.Changed("agents.tier")
	}
	writeJSON(w, http.StatusOK, harnessTiersResponse{
		configSelection: request.configSelection,
		Harness:         harness,
		Slots:           slots,
	})
}
