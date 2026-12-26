package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// httpAuthRequestSecretTool proposes a non-secret HTTP auth recipe to the
// owner. The daemon records it as a durable pending request and mails the
// decision to the requester later; no secret ever travels through it.
const httpAuthRequestSecretTool = "http_auth.request_secret"

type httpAuthRequestHost interface {
	RequestHTTPAuthSecret(string, wsdashboard.HTTPAuthRecipe) (wsdashboard.HTTPAuthPending, error)
}

// httpAuthRequestRecipeFields are the recipe arguments, in schema order. The
// allowlist is exactly session_key plus these: client_id, scopes, and every
// secret-bearing field are owner-only and never accepted from a lead.
var httpAuthRequestRecipeFields = []string{
	"target_url", "slot", "alias", "target_slot_id", "auth_method",
	"field", "prefix", "token_endpoint", "visibility", "reason",
}

var httpAuthRequestRequiredFields = []string{"target_url", "slot", "auth_method", "reason"}

const httpAuthRequestNotice = "The owner decides in the dashboard; the outcome arrives by mail. A pending request does not mean a credential exists."

const httpAuthRequestLeadOnly = httpAuthRequestSecretTool + " requires a top-level lead session key"

// httpAuthRequestCallerRefusal is the identity gate: only a top-level,
// non-companion lead may propose, and only through its own connection. A
// child, companion, worker-forwarding, or router connection is refused even
// when it supplies a top-level lead's key. It never echoes the supplied key.
func (s *Server) httpAuthRequestCallerRefusal(key string) (sessionEntry, string) {
	if s.routerExplore || s.workerForwards() {
		return sessionEntry{}, httpAuthRequestLeadOnly
	}
	entry, ok := s.lookupSession(key)
	if !ok || !entry.isTopLevelLead() || entry.companionRole != "" {
		return sessionEntry{}, httpAuthRequestLeadOnly
	}
	if hosted := s.hostedSessionKey(); hosted != "" && hosted != key {
		return sessionEntry{}, httpAuthRequestLeadOnly
	}
	if s.conversation != "" && s.recordReader != nil {
		rec, ok := s.recordReader.RecordByReplyID(s.conversation)
		if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" || rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.WebResearchOnly {
			return sessionEntry{}, httpAuthRequestLeadOnly
		}
	}
	return entry, ""
}

// httpAuthRequestPreview stands in for the input wherever a recipe call is
// previewed. The arguments are untrusted until the handler and daemon have
// admitted them, so they are never marshaled into an audit or live preview.
const httpAuthRequestPreview = httpAuthRequestSecretTool + ": recipe withheld"

// httpAuthRequestArgumentName is how a refusal or diagnostic names an
// unsupported argument of the recipe tool. A name can itself be a pasted
// token, so only the known owner-only names are repeated back.
func httpAuthRequestArgumentName(k string) string {
	switch k {
	case "client_id", "scopes", "secret", "token", "interactive":
		return k
	}
	return "(unnamed)"
}

// targetsHTTPAuthRequest reports whether a call of the canonical tool name is
// the recipe tool, either itself or wrapped in a call envelope.
func (s *Server) targetsHTTPAuthRequest(name string, args map[string]any) bool {
	if name == "call" {
		target, _ := args["tool"].(string)
		name = s.canonicalInnerToolName(s.connectionDescriptor().aliases.canonical(target))
	}
	return name == httpAuthRequestSecretTool
}

// decodeHTTPAuthRecipe reads the recipe strictly: any argument outside the
// allowlist is refused by name only, a non-string value by field name, and
// no refusal ever carries a supplied value.
func decodeHTTPAuthRecipe(args map[string]any) (wsdashboard.HTTPAuthRecipe, error) {
	allowed := map[string]bool{"session_key": true}
	for _, f := range httpAuthRequestRecipeFields {
		allowed[f] = true
	}
	var unknown []string
	for k := range args {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		if len(unknown) > 8 {
			return wsdashboard.HTTPAuthRecipe{}, fmt.Errorf("%s: %d unsupported arguments; send only session_key and the non-secret recipe fields", httpAuthRequestSecretTool, len(unknown))
		}
		for i, k := range unknown {
			unknown[i] = httpAuthRequestArgumentName(k)
		}
		sort.Strings(unknown)
		return wsdashboard.HTTPAuthRecipe{}, fmt.Errorf("%s: unsupported arguments: %s; send only session_key and the non-secret recipe fields", httpAuthRequestSecretTool, strings.Join(unknown, ", "))
	}
	values := make(map[string]string, len(httpAuthRequestRecipeFields))
	for _, f := range httpAuthRequestRecipeFields {
		raw, present := args[f]
		if !present || raw == nil {
			continue
		}
		v, ok := raw.(string)
		if !ok {
			return wsdashboard.HTTPAuthRecipe{}, fmt.Errorf("%s: %s must be a string", httpAuthRequestSecretTool, f)
		}
		values[f] = v
	}
	for _, f := range httpAuthRequestRequiredFields {
		if strings.TrimSpace(values[f]) == "" {
			return wsdashboard.HTTPAuthRecipe{}, fmt.Errorf("%s: %s is required", httpAuthRequestSecretTool, f)
		}
	}
	return wsdashboard.HTTPAuthRecipe{
		TargetURL: values["target_url"], Slot: values["slot"], Alias: values["alias"],
		TargetSlotID: values["target_slot_id"], AuthMethod: values["auth_method"], Field: values["field"],
		Prefix: values["prefix"], TokenEndpoint: values["token_endpoint"], Visibility: values["visibility"],
		Reason: values["reason"],
	}, nil
}

func (s *Server) handleHTTPAuthRequestSecret(id json.RawMessage, args map[string]any) response {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	entry, why := s.httpAuthRequestCallerRefusal(key)
	if why != "" {
		return toolTextResponse(id, "", errors.New(why))
	}
	recipe, err := decodeHTTPAuthRecipe(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	host, ok := s.live.host.(httpAuthRequestHost)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s requires the dashboard daemon", httpAuthRequestSecretTool))
	}
	// Open the env-less reply channel before accepting a request, as
	// session.request_hire does: the outcome mail must have a published,
	// opened return address.
	if _, err := s.publishReplyID(key, entry.root, ""); err != nil {
		return toolTextResponse(id, "", err)
	}
	s.markMailboxReplyOpened(key)
	p, err := host.RequestHTTPAuthSecret(wsmailbox.ReplyID(key), recipe)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", httpAuthRequestSecretTool, err))
	}
	return toolJSONResponse(id, map[string]any{"request_id": p.RequestID, "status": p.Status, "notice": httpAuthRequestNotice}, nil)
}
