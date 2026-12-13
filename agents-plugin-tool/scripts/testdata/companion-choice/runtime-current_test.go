package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func compatChoice() wsconfig.CompanionModelChoice {
	if os.Getenv("COMPAT_MODEL") == "" {
		return wsconfig.CompanionModelChoice{Harness: "codex", Model: "", Effort: "high"}
	}
	return wsconfig.CompanionModelChoice{Harness: "werk", Model: os.Getenv("COMPAT_MODEL"), Provider: "local/compat", Effort: "high"}
}

func compatVersionAction(t *testing.T, opts wsconfig.Options, action string) {
	rt, logs := compatRuntime(t, opts)
	switch action {
	case "legacy":
		before := compatRaw(t, opts)
		res := rt.resolveRole(mcp.CompanionRoleWork)
		if res.Direct || res.Configured != "codex.small" || res.Harness != "codex" || res.Model != "synthetic-legacy" || res.FallbackReason != "" {
			t.Fatalf("legacy read changed: %+v", res)
		}
		rawBefore, _ := json.Marshal(before)
		rawAfter, _ := json.Marshal(compatRaw(t, opts))
		if string(rawBefore) != string(rawAfter) {
			t.Fatal("new legacy read mutated populated old file")
		}
		compatJSON(t, "new-legacy-read.json", res)
	case "save":
		choice := compatChoice()
		if err := rt.agents.ValidateCompanionModelChoice(choice); err != nil {
			t.Fatal(err)
		}
		if err := wsconfig.SaveCompanionWorkChoice(opts, "", &choice); err != nil {
			t.Fatal(err)
		}
		compatEnsure(t, rt, "", nil)
		if err := wslive.AppendRing(wslive.RingDir(wsdashboard.SessionDir(rt.dir, rt.workReplyID)), []wslive.RingEntry{
			{Kind: wslive.RingUser, Text: compatUser}, {Kind: wslive.RingReply, Text: compatReply},
		}); err != nil {
			t.Fatal(err)
		}
		got := compatMeasure(t, rt, rt.workReplyID)
		if got.Model != choice.Model || got.Provider != choice.Provider || got.Effort != choice.Effort || got.Backend != choice.Harness {
			t.Fatal("new Ensure substituted profile fields")
		}
		compatJSON(t, "new-observed.json", got)
	case "reopen", "active":
		selector, got, active, err := wsconfig.CompanionWorkSelection(opts)
		if err != nil || !active || got != compatChoice() {
			t.Fatalf("new reader did not reopen exact active pair: %+v %v %v", got, active, err)
		}
		var pair struct {
			Marker string `json:"marker"`
		}
		compatReadJSON(t, "pair.json", &pair)
		if selector != pair.Marker {
			t.Fatal("retained pair identifier changed")
		}
		res := rt.resolveRole(mcp.CompanionRoleWork)
		if !res.Direct || res.Model != got.Model || res.Provider != got.Provider || res.Effort != got.Effort || res.FallbackReason != "" {
			t.Fatalf("reopened runtime did not apply retained binding: %+v", res)
		}
		if action == "reopen" {
			var prior compatMeasured
			compatReadJSON(t, "old-observed.json", &prior)
			predecessor := compatPredecessor(t, rt, prior)
			restored := compatEnsure(t, rt, predecessor, &prior)
			if restored.Model != got.Model || restored.Provider != got.Provider || restored.Effort != got.Effort || restored.Backend != got.Harness {
				t.Fatal("upgrade Ensure lost exact direct choice")
			}
			compatJSON(t, "new-reopened.json", restored)
		}
		if logs.Len() != 0 && strings.Contains(logs.String(), "using auto") {
			t.Fatal("valid direct choice emitted fallback warning")
		}
	case "disabled-change", "disabled-reset":
		_, _, active, err := wsconfig.CompanionWorkSelection(opts)
		res := rt.resolveRole(mcp.CompanionRoleWork)
		if err != nil || active || res.Direct {
			t.Fatal("legacy scalar action did not disable binding")
		}
		if action == "disabled-change" && (res.Configured != "legacy" || res.Model != "synthetic-legacy") {
			t.Fatalf("legacy alias ignored: %+v", res)
		}
		if action == "disabled-reset" && (res.Configured != "" || res.Model != "synthetic-auto") {
			t.Fatalf("legacy reset ignored: %+v", res)
		}
	default:
		t.Fatalf("unknown current action %q", action)
	}
}
