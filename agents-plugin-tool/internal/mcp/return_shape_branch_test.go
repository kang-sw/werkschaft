package mcp

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wstrackerhost"
)

func returnShapeWikiTrackerHandlers(t *testing.T, samples *returnShapeSamples) {
	f := newTrackerLeadFixture(t)
	f.trackerUpdate(t, trackerPersonal)
	f.trackerUpdate(t, "<tk:store name=\"me\"><tk:item.create kind=\"task\" title=\"Contract fixture\">body</tk:item.create><tk:item.assign item=\"$1\" people=\"ada\"/><tk:item.status item=\"$1\" status=\"doing\"/><tk:comment.add item=\"$1\">sample</tk:comment.add></tk:store>")
	for branch, payload := range []map[string]any{{}, {"store": "me"}} {
		raw := f.wikiCall(t, "tracker.query", map[string]any{"payload": payload, "format": "json"})
		samples.raw("tracker.query", raw, branch)
	}
	// Exercise optional nested members on the same production serialization type
	// as handleTrackerQuery in addition to its populated ledger-backed view.
	samples.value("tracker.query", populatedReturnShapeValue(wstrackerhost.StoreView{}), 1)
	update := func(args map[string]any) map[string]any {
		args["store"] = "me"
		args["wiki"] = "docs"
		args["op"] = "write"
		args["path"] = "home"
		args["format"] = "json"
		raw := f.wikiCall(t, wikiUpdateTool, args)
		return samples.raw("wiki.update", raw).(map[string]any)
	}
	first := update(map[string]any{"new_wiki": true, "content": "first line\nsecond line\n", "images": []any{map[string]any{
		"name": "shot.png", "data": base64.StdEncoding.EncodeToString(studioTestPNG(t)),
	}}})
	base := first["commit"].(string)
	second := update(map[string]any{"base": base, "content": "first revised\nsecond line\n"})
	tip := second["commit"].(string)
	for branch, op := range []string{"list", "pages", "read", "search", "history", "diff", "recovery"} {
		args := map[string]any{"store": "me", "wiki": "docs", "op": op, "path": "home", "query": "revised", "from": base, "to": tip, "format": "json"}
		samples.raw("wiki.query", f.wikiCall(t, wikiQueryTool, args), branch)
	}
}
func returnShapeTicketHandlers(t *testing.T, samples *returnShapeSamples) {
	env := newIxEnv(t)
	x := env.clone("shapes", "shapes@example.com")
	t.Cleanup(x.server.Close)
	call := func(name string, args map[string]any, branch int) any {
		if args == nil {
			args = map[string]any{}
		}
		args["format"] = "json"
		return samples.raw(name, x.mustCall(name, args), branch)
	}
	// Legacy no-index result and initialized index result are separate branches.
	for _, name := range []string{"tickets.acquire", "tickets.release"} {
		call(name, map[string]any{"ticket_stem": stemAlpha}, 0)
	}
	call("tickets.index_init", map[string]any{"check": true}, 0)
	call("tickets.index_init", nil, 1)
	call("tickets.index_init", map[string]any{"check": true}, 0)
	call("tickets.acquire", map[string]any{"ticket_stem": stemAlpha}, 1)
	call("tickets.query", map[string]any{"ticket_stem": stemAlpha}, 1)
	call("tickets.query", map[string]any{"statuses": []any{"ready", "todo", "idea"}}, 0)
	call("tickets.release", map[string]any{"ticket_stem": stemAlpha}, 1)
	// Result builder has conditional owner/impl/warning/report members independent
	// of the index state. Serialize all of them so optional-key drift is caught.
	for _, name := range []string{"tickets.acquire", "tickets.release"} {
		samples.response(name, indexVerbResponse(json.RawMessage("1"), map[string]any{"format": "json"}, indexVerbResult{
			Status: "pending", TicketStem: stemAlpha, Owner: "sample", ImplBranch: "impl/develop/example",
			Warnings: []string{"offline"}, Reports: []string{"report"},
		}), 1)
	}
	statuses := map[string][]string{
		"tickets.acquire": {"acquired", "takeover", "refreshed", "impl_recorded", "no_change", "pending"},
		"tickets.release": {"released", "not_leased", "no_change", "pending"},
	}
	for name, values := range statuses {
		for _, status := range values {
			samples.response(name, indexVerbResponse(json.RawMessage("1"), map[string]any{"format": "json"}, indexVerbResult{Status: status, TicketStem: stemAlpha}), 1)
		}
	}
}
