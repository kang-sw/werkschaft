package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestDaemonSetCompanionPersonaChangedTriggers(t *testing.T) {
	// Nil daemon safety.
	var nilDaemon *Daemon
	nilDaemon.SetCompanionPersonaChanged(func() {})
	nilDaemon.notifyCompanionPersonaChanged()

	soulRoot := t.TempDir()
	cfg := agentCompanion()
	cfg.Soul = "default"
	cfg.SoulDir = soulRoot
	var loadCfg atomic.Pointer[CompanionConfig]
	loadCfg.Store(&cfg)

	d := &Daemon{
		dir:  t.TempDir(),
		home: t.TempDir(),
		config: &ConfigBackend{
			LoadCompanion: func() (CompanionConfig, error) {
				return *loadCfg.Load(), nil
			},
		},
	}
	defer d.closeCompanionMemory()
	// Seed initial snapshot (simulating daemon startup refreshCompanion).
	if err := d.refreshCompanion(); err != nil {
		t.Fatalf("initial refreshCompanion: %v", err)
	}

	var calls atomic.Int32
	d.SetCompanionPersonaChanged(func() { calls.Add(1) })

	mux := http.NewServeMux()
	d.registerCompanionMemoryRoutes(mux)

	postJSON := func(path string, payload any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Preset pick fires the hook.
	presets := companionPersonaPresets()
	if len(presets) < 2 {
		t.Fatalf("expected at least 2 official presets, got %d", len(presets))
	}
	if rec := postJSON(companionSoulRoute, map[string]any{"action": "preset", "presetId": presets[1].ID}); rec.Code != http.StatusOK {
		t.Fatalf("preset POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls after preset pick = %d, want 1", got)
	}

	// 2. Saving persona.md fires the hook; saving profile.md does NOT.
	if rec := postJSON(companionSoulRoute, map[string]any{"action": "save", "target": "persona.md", "content": "# Aria\n\n## Voice\nWarm and direct.\n"}); rec.Code != http.StatusOK {
		t.Fatalf("save persona POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after persona.md save = %d, want 2", got)
	}
	if rec := postJSON(companionSoulRoute, map[string]any{"action": "save", "target": "profile.md", "content": "User likes dark mode.\n"}); rec.Code != http.StatusOK {
		t.Fatalf("save profile POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("profile.md save must not fire persona hook, got %d", got)
	}

	// 3. Resetting persona.md fires the hook.
	if rec := postJSON(companionSoulRoute, map[string]any{"action": "reset", "target": "persona.md"}); rec.Code != http.StatusOK {
		t.Fatalf("reset POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("calls after persona reset = %d, want 3", got)
	}

	// 4. Pending approval fires ONLY when target == persona.md, not profile.md.
	ep, err := d.companionMemoryStore().Episodes()
	if err != nil {
		t.Fatal(err)
	}
	pendingPersona, err := ep.AddPending(context.Background(), SoulPendingInput{
		SoulID:  "default",
		Target:  SoulPendingTargetPersona,
		Content: "# ApprovedAria\n\n## Voice\nSteady.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	pendingProfile, err := ep.AddPending(context.Background(), SoulPendingInput{
		SoulID:  "default",
		Target:  SoulPendingTargetProfile,
		Content: "Approved profile note.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := postJSON(fmt.Sprintf("%s/%d/approve", companionMemoryPendingRoute, pendingProfile.ID), map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("approve profile status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("approving profile.md must not fire persona hook, got %d", got)
	}
	if rec := postJSON(fmt.Sprintf("%s/%d/approve", companionMemoryPendingRoute, pendingPersona.ID), map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("approve persona status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("approving persona.md must fire persona hook, got %d", got)
	}

	// 5. refreshCompanion fires when Pack/Soul/Lang changes, NOT on unrelated config edits.
	next := cfg
	next.AgentCooldownSeconds = 99
	loadCfg.Store(&next)
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("unrelated companion config change must not fire persona hook, got %d", got)
	}
	next.Lang = "Korean"
	loadCfg.Store(&next)
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 5 {
		t.Fatalf("workflow.lang change must fire persona hook, got %d", got)
	}

	// Clearing the hook stops notifications.
	d.SetCompanionPersonaChanged(nil)
	next.Pack = "studio-vrm"
	loadCfg.Store(&next)
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 5 {
		t.Fatalf("cleared hook still fired: %d", got)
	}
}
