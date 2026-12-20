package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// harnessTiersRequest is the atomic four-slot built-in harness tier save. It
// embeds the shared selection (scope/target/context) and the spine pointer
// edits so a present-but-empty Werk provider stays distinct from an omitted
// one (6184).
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

// decodeHarnessTiersRequest strictly decodes one harness-tiers body. The
// stock DisallowUnknownFields decoder is not strict enough here: it matches
// keys case-insensitively, silently accepts duplicate members (last wins),
// and decodes a JSON null into a nil *string, which would erase the
// absent-vs-present distinction the pointer edits exist to preserve (and
// would let a reset smuggle a null model field). So the body is instead read
// with the same 1 MiB cap as decodeConfigRequest and parsed token by token:
// every key at every level must match the contract's spelling exactly,
// duplicates (including an escaped spelling of the same decoded name) and
// nulls are rejected, every value must be a string or a nested object of
// this shape, and exactly one JSON value may be present. Slot semantics
// (unknown/missing slots, reset payloads, backend locking, provider rules)
// stay with wsconfigservice.WriteHarnessTiers, which classifies them as
// wsconfig.ErrHarnessTierEdit.
func decodeHarnessTiersRequest(w http.ResponseWriter, r *http.Request) (harnessTiersRequest, bool) {
	var req harnessTiersRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || len(raw) > 1<<20 {
		return req, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if !harnessTiersDelim(dec, '{') {
		return req, false
	}
	seen := make(map[string]bool)
	for dec.More() {
		key, ok := harnessTiersTokenString(dec)
		if !ok || seen[key] {
			return req, false
		}
		seen[key] = true
		switch key {
		case "scope":
			value, ok := harnessTiersTokenString(dec)
			if !ok {
				return req, false
			}
			req.Scope = wsconfig.Scope(value)
		case "target":
			value, ok := harnessTiersTokenString(dec)
			if !ok {
				return req, false
			}
			req.Target = value
		case "context":
			context, ok := decodeHarnessTiersContext(dec)
			if !ok {
				return req, false
			}
			req.Context = context
		case "harness":
			value, ok := harnessTiersTokenString(dec)
			if !ok {
				return req, false
			}
			req.Harness = value
		case "slots":
			slots, ok := decodeHarnessTiersSlots(dec)
			if !ok {
				return req, false
			}
			req.Slots = slots
		default:
			return req, false
		}
	}
	if !harnessTiersDelim(dec, '}') {
		return req, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return req, false
	}
	return req, true
}

func decodeHarnessTiersContext(dec *json.Decoder) (configContext, bool) {
	var context configContext
	if !harnessTiersDelim(dec, '{') {
		return context, false
	}
	seen := make(map[string]bool)
	for dec.More() {
		key, ok := harnessTiersTokenString(dec)
		if !ok || seen[key] {
			return context, false
		}
		seen[key] = true
		value, ok := harnessTiersTokenString(dec)
		if !ok {
			return context, false
		}
		switch key {
		case "worktree":
			context.Worktree = value
		case "session":
			context.Session = value
		default:
			return context, false
		}
	}
	if !harnessTiersDelim(dec, '}') {
		return context, false
	}
	return context, true
}

func decodeHarnessTiersSlots(dec *json.Decoder) (map[string]wsconfig.HarnessTierEdit, bool) {
	if !harnessTiersDelim(dec, '{') {
		return nil, false
	}
	slots := make(map[string]wsconfig.HarnessTierEdit)
	for dec.More() {
		name, ok := harnessTiersTokenString(dec)
		if !ok {
			return nil, false
		}
		if _, dup := slots[name]; dup {
			return nil, false
		}
		edit, ok := decodeHarnessTierEdit(dec)
		if !ok {
			return nil, false
		}
		slots[name] = edit
	}
	if !harnessTiersDelim(dec, '}') {
		return nil, false
	}
	return slots, true
}

func decodeHarnessTierEdit(dec *json.Decoder) (wsconfig.HarnessTierEdit, bool) {
	var edit wsconfig.HarnessTierEdit
	if !harnessTiersDelim(dec, '{') {
		return edit, false
	}
	seen := make(map[string]bool)
	for dec.More() {
		key, ok := harnessTiersTokenString(dec)
		if !ok || seen[key] {
			return edit, false
		}
		seen[key] = true
		value, ok := harnessTiersTokenString(dec)
		if !ok {
			return edit, false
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
			return edit, false
		}
	}
	if !harnessTiersDelim(dec, '}') {
		return edit, false
	}
	return edit, true
}

func harnessTiersDelim(dec *json.Decoder, want json.Delim) bool {
	token, err := dec.Token()
	if err != nil {
		return false
	}
	delim, ok := token.(json.Delim)
	return ok && delim == want
}

// harnessTiersTokenString reads one string token. A JSON null decodes to a
// nil token and numbers/booleans/objects/arrays to non-string tokens, so all
// of those are rejected here.
func harnessTiersTokenString(dec *json.Decoder) (string, bool) {
	token, err := dec.Token()
	if err != nil {
		return "", false
	}
	value, ok := token.(string)
	return value, ok
}

// handleHarnessTiers serves POST /api/config/harness-tiers (6183, 6184): the
// additive atomic counterpart to the single-leaf /api/config/set and
// /api/config/reset routes, which stay untouched for legacy coexistence
// (6118). It applies the same POST guard, TrustedWrite authorization, strict
// decoding, resolveConfig target/context validation, and error envelope as
// handleConfigMutation; only Global and Project scopes may write, checked
// after resolveConfig so target/context errors keep their existing codes.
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
