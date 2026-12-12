package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestCompanionChoiceActivePairReadback(t *testing.T) {
	rt, opts := companionTierRuntime(t, "claude", "codex")
	choice := wsconfig.CompanionModelChoice{Harness: "codex", Model: "direct-model"}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	read := rt.AgentsReadback().(companionAgentsReadback)
	if !read.Work.Direct || read.Work.Model != choice.Model || read.Work.Configured != "" || read.Body.Direct {
		t.Fatalf("readback = %+v", read)
	}
	raw, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "companion.d-") || strings.Contains(string(raw), "pair_id") {
		t.Fatalf("local pair escaped readback: %s", raw)
	}
	if read.Options[0].Harness != "claude" || read.Options[0].Model != "claude-medium" {
		t.Fatalf("auto confirmation target absent: %+v", read.Options[0])
	}
	if read.Body.Model != "claude-small" {
		t.Fatalf("body changed: %+v", read.Body)
	}
	// Editing the old scalar disables the private binding without deleting it.
	setCompanionTier(t, opts, wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkTier, "claude.large")
	res := rt.resolveRole(mcp.CompanionRoleWork)
	if res.Direct || res.Harness != "claude" || res.Model != "claude-large" {
		t.Fatalf("legacy change ignored: %+v", res)
	}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "auto", nil); err != nil {
		t.Fatal(err)
	}
	if rt.resolveRole(mcp.CompanionRoleWork).Direct {
		t.Fatal("preset did not clear direct selection")
	}
}

func TestCompanionChoiceInactivePairWarns(t *testing.T) {
	for _, kind := range []string{"bare", "absent", "mismatch", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			rt, opts := companionTierRuntime(t, "claude")
			path, err := wsconfig.GlobalPath(opts)
			if err != nil {
				t.Fatal(err)
			}
			var cfg map[string]any
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			marker := "companion.d-aaaaaaaaaaaaaa"
			if kind == "bare" {
				marker = "companion.d"
			}
			cfg["overrides"] = map[string]any{wsconfig.ItemCompanionWorkTier: marker}
			switch kind {
			case "mismatch":
				cfg["structured_overrides"] = map[string]any{wsconfig.ItemCompanionWorkBinding: map[string]any{
					"pair_id": "bbbbbbbbbbbbbb", "harness": "claude", "model": "direct"}}
			case "invalid":
				cfg["structured_overrides"] = map[string]any{wsconfig.ItemCompanionWorkBinding: map[string]any{
					"pair_id": "aaaaaaaaaaaaaa", "harness": "claude", "model": "bad model"}}
			}
			raw, err = json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			got := rt.resolveRole(mcp.CompanionRoleWork)
			if got.Direct || got.FallbackReason == "" || got.Model != "claude-medium" {
				t.Fatalf("invalid pair activated: %+v", got)
			}
		})
	}
}

func TestCompanionChoiceDirectMatchingDoesNotTreatOmissionAsWildcard(t *testing.T) {
	rec := wsagent.Record{Backend: "claude", Model: "direct", Effort: "high", Provider: "old"}
	direct := companionLaunchSpec{Backend: "claude", Model: "direct", Direct: true}
	if companionSpecMatches(rec, direct) {
		t.Fatal("direct omission retained old effort/provider")
	}
	direct.Direct = false
	if !companionSpecMatches(rec, direct) {
		t.Fatal("legacy defaults lost wildcard semantics")
	}
}

func TestCompanionChoiceRuntimeRejectsStaleTarget(t *testing.T) {
	rt, opts := companionTierRuntime(t, "claude")
	rt.workReplyID = "active"
	choice := wsconfig.CompanionModelChoice{Harness: "claude", Model: "direct"}
	called := false
	_, err := rt.WithCompanionWorkChoice("stale", func(func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error) {
		called = true
		return wsagent.State{}, nil
	})
	if err == nil || called {
		t.Fatalf("stale target accepted: %v %v", called, err)
	}
	_, err = rt.WithCompanionWorkChoice("active", func(save func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error) {
		return wsagent.State{}, save("", &choice)
	})
	if err != nil {
		t.Fatal(err)
	}
	_, got, active, err := wsconfig.CompanionWorkSelection(opts)
	if err != nil || !active || got != choice {
		t.Fatalf("choice = %+v %v %v", got, active, err)
	}
}
