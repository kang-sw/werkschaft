package wsdashboard

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// daemonCurlOwnerGrantCode is the stable ws/daemon.curl error code for a
// session settings or session create request that carries HTTP auth slot
// grants. Slot grants are owner-only: the agent may not grant itself (or
// another session) a credential through self-curl, even with a prior one-click
// approval for the same method and path.
const daemonCurlOwnerGrantCode = "slot_grant_owner_only"

// daemonCurlSlotGrantsKey is the folded form of the agent routes' slot-grant
// body field ("curl_slot_grants") with separators removed.
const daemonCurlSlotGrantsKey = "curlslotgrants"

var daemonCurlKeySeparators = strings.NewReplacer("_", "", "-", "")

// isDaemonCurlSlotGrantRoute reports whether p, after the same normalization
// the agent runner applies (prefix strip, surrounding slashes trimmed, first
// segment as the session id), names a route whose body decoder accepts slot
// grants: session create (/agents), lead spawn (/agents/leads,
// /agents/leads/permission), and session settings (/agents/<id>/settings,
// /agents/<id>/settings/permission). Matching ignores case so a casing variant
// the router would treat differently still fails closed.
func isDaemonCurlSlotGrantRoute(p string) bool {
	if p == "" {
		return false
	}
	lower := strings.ToLower(path.Clean("/" + p))
	prefix := strings.ToLower(AgentRoutePrefix)
	if lower != prefix && !strings.HasPrefix(lower, prefix+"/") {
		return false
	}
	rest := strings.Trim(strings.TrimPrefix(lower, prefix), "/")
	if rest == "" {
		return true
	}
	id, action, _ := strings.Cut(rest, "/")
	switch {
	case id == "leads" && (action == "" || action == "permission"):
		return true
	case id != "" && (action == "settings" || action == "settings/permission"):
		return true
	}
	return false
}

// daemonCurlBodyCarriesSlotGrants reports whether body sets slot grants under
// any key the agent routes' JSON decoder maps onto curl_slot_grants. The
// decoder matches field names case-insensitively with Unicode simple folding,
// so the check folds too and also ignores '_' and '-' separators (covering
// camelCase aliases such as curlSlotGrants). ok is false when the body is not
// an empty value or a JSON object; callers fail closed on it.
func daemonCurlBodyCarriesSlotGrants(body string) (carries, ok bool) {
	if strings.TrimSpace(body) == "" {
		return false, true
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &obj); err != nil {
		return false, false
	}
	for key := range obj {
		if strings.EqualFold(daemonCurlKeySeparators.Replace(key), daemonCurlSlotGrantsKey) {
			return true, true
		}
	}
	return false, true
}

// daemonCurlSlotGrantRefusal returns the owner-only refusal for a request to a
// slot-grant route whose body sets slot grants or cannot be decoded, for every
// method. Other routes and bodies return nil. The error never echoes the body.
func daemonCurlSlotGrantRefusal(method, cleanPath, body string) error {
	if !isDaemonCurlSlotGrantRoute(cleanPath) {
		return nil
	}
	carries, ok := daemonCurlBodyCarriesSlotGrants(body)
	switch {
	case !ok:
		return &DaemonControlError{
			Code:    daemonCurlOwnerGrantCode,
			Message: fmt.Sprintf("%s %s body is not a JSON object; session settings bodies must decode before daemon.curl can rule out owner-only slot grants", method, cleanPath),
		}
	case carries:
		return &DaemonControlError{
			Code:    daemonCurlOwnerGrantCode,
			Message: fmt.Sprintf("%s %s sets curl_slot_grants; HTTP auth slot grants are owner-only and must be changed in the dashboard", method, cleanPath),
		}
	}
	return nil
}
