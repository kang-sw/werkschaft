package wsagent

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func TestPrepareLaunchCatalogLeadFacts(t *testing.T) {
	for _, native := range []bool{false, true} {
		name, permissionMode := "manual", "default"
		if native {
			name, permissionMode = "native", "auto"
		}
		t.Run(name, func(t *testing.T) {
			h := nativeAutoLeadHarness(t)
			h.endpoint = "http://127.0.0.1:1"
			manuals := make(chan WorkerToolExposure, 1)
			projections := make(chan WorkerToolExposure, 1)
			h.opts.LeadManualWithMode = func(string, string, string, wsflowmode.ModeID) (string, error) {
				return "legacy manual", nil
			}
			h.opts.LeadManualWithExposure = func(_, _, _ string, mode wsflowmode.ModeID, exposure WorkerToolExposure) (string, error) {
				manuals <- exposure
				return "projected manual", nil
			}
			h.opts.WorkerToolProjection = func(_, _, _ string, _ []string, _ PermissionLevel, _ bool, exposure WorkerToolExposure) (WorkerToolProjection, error) {
				projections <- exposure
				return WorkerToolProjection{PrepareMode: "enforce", Narrowed: true, DirectTools: []string{"do", "prepare"}}, nil
			}
			h.start()
			id := h.lead(BackendClaude, LeadOptions{PermissionMode: permissionMode}).ID
			h.send(id, "start")
			var manual, projection WorkerToolExposure
			// Send's actor barrier proves both launch callbacks have completed.
			select {
			case manual = <-manuals:
			default:
				t.Fatal("manual callback was not invoked")
			}
			select {
			case projection = <-projections:
			default:
				t.Fatal("projection callback was not invoked")
			}
			if !reflect.DeepEqual(manual, projection) || manual.Conversation != id || manual.FileWrites == nil {
				t.Fatalf("manual and projection did not share current launch facts: manual=%+v projection=%+v", manual, projection)
			}
			want := ApprovalStrategyManual
			if native {
				want = ApprovalStrategyNativeAuto
			}
			if manual.ApprovalStrategy != want {
				t.Fatalf("planned strategy=%s want=%s", manual.ApprovalStrategy, want)
			}
			c := h.runner.conv(id)
			c.doT(t, func(failf func(string, ...any)) {
				// Mid-life legacy callers still use the mode-aware callback.
				text, err := c.renderLeadManual(c.record(), wsflowmode.ModeWSFlow)
				if err != nil || text != "legacy manual" {
					failf("legacy callback changed: %q %v", text, err)
				}
			})
		})
	}
}

func TestPrepareLaunchCatalogMidlifeManual(t *testing.T) {
	h := nativeAutoLeadHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog.Compaction.PromptPersists = false
	h.opts.Backends[BackendClaude] = reg
	h.opts.LeadManualWithMode = func(string, string, string, wsflowmode.ModeID) (string, error) {
		return "legacy midlife manual", nil
	}
	var exposure WorkerToolExposure
	h.opts.LeadManualWithExposure = func(_, _, _ string, _ wsflowmode.ModeID, facts WorkerToolExposure) (string, error) {
		exposure = facts
		return "bound midlife manual", nil
	}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"}).ID
	h.send(id, "start")
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		text := c.restoreInstructionsText()
		if text != "bound midlife manual" || exposure.Conversation != id || exposure.FileWrites == nil || exposure.ApprovalStrategy != ApprovalStrategyNativeAuto {
			failf("non-persistent prompt restore lost binding: %q %+v", text, exposure)
		}
		holder := c.record().MCPHolder
		c.setStatus(func() { c.rec.MCPHolder = "previous-holder" })
		if text := c.restoreInstructionsText(); text != "legacy midlife manual" {
			failf("unbound midlife render did not retain mode callback: %q", text)
		}
		c.setStatus(func() { c.rec.MCPHolder = holder })
	})
}

func TestPrepareLaunchCatalogRestoreBinding(t *testing.T) {
	h := nativeAutoLeadHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.opts.RestoreBundle = func(string, string, string, RestoreCause, []AgentChild) (string, error) {
		return "legacy restore", nil
	}
	var got WorkerToolExposure
	var worker bool
	h.opts.RestoreBundleWithExposure = func(_, _, _ string, _ RestoreCause, _ []AgentChild, exposure WorkerToolExposure) (string, error) {
		got, worker = exposure, false
		return "lead restore", nil
	}
	h.opts.WorkerRestoreBundle = func(string, string, string, RestoreCause, []AgentChild, []string, PermissionLevel, bool) (string, error) {
		return "legacy worker", nil
	}
	h.opts.WorkerRestoreBundleWithExposure = func(_, _, _ string, _ RestoreCause, _ []AgentChild, _ []string, _ PermissionLevel, _ bool, exposure WorkerToolExposure) (string, error) {
		got, worker = exposure, true
		return "worker restore", nil
	}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"}).ID
	h.send(id, "start")
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		exposure := c.restoreToolExposure()
		if exposure.Conversation != id || exposure.FileWrites == nil || exposure.ApprovalStrategy != ApprovalStrategyNativeAuto {
			failf("live restore facts missing: %+v", exposure)
			return
		}
		for _, marker := range []string{compactionRestoreMarker, restartRestoreMarker} {
			text := c.renderPendingNote(marker + "carried")
			if worker || !strings.Contains(text, "lead restore") || !reflect.DeepEqual(got, exposure) {
				failf("lead restore callback lost binding: %q %+v", text, got)
			}
		}
		// The active token wins over an unready staged replacement.
		h.runner.mu.Lock()
		token := h.runner.mcpTokens[h.runner.mcpTokenOf[id]]
		token.staged = &mcpToken{fileWrites: nil, cutover: "wrong"}
		h.runner.mu.Unlock()
		if actual := c.restoreToolExposure(); !reflect.DeepEqual(actual, exposure) {
			failf("restore adopted staged launch facts: %+v", actual)
		}
		h.runner.mu.Lock()
		token.staged = nil
		h.runner.mu.Unlock()

		// A worker restore must select the worker callback and its profile.
		c.live.owner, c.live.ownerRAM = nil, nil
		c.setStatus(func() { c.rec.Lead = false; c.reattachedNativeAuto = true })
		for _, marker := range []string{compactionRestoreMarker, restartRestoreMarker} {
			text := c.renderPendingNote(marker + "carried")
			if !worker || !strings.Contains(text, "worker restore") || got.Conversation != id || got.ApprovalStrategy != ApprovalStrategyNativeAuto {
				failf("worker restore callback lost binding: %q %+v", text, got)
			}
		}
		// A record naming a prior holder is not authority for this restore.
		c.setStatus(func() { c.rec.MCPHolder = "previous-holder" })
		if actual := c.restoreToolExposure(); actual.Conversation != "" {
			failf("stale holder supplied restore facts: %+v", actual)
		}
	})
}
