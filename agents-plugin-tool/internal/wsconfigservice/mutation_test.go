package wsconfigservice

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestMutationAfterWriteClonesMapsAndBytesWithoutMutatingOldFileLayers(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	initialJSON := `{"schema_version":1,"overrides":{"workflow.lang":"en"},"structured_overrides":{"agent.tier_routing":{"nodes":{"review":{"*":"codex.small"}}}}}`
	if err := os.WriteFile(globalPath, []byte(initialJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	origFiles, err := wsconfig.FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	origRoutingBytes := origFiles[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting]
	origSessionOwn := map[string]string{"workflow.lang": "en"}
	origSessionEffective := map[string]string{"workflow.lang": "en"}
	origLayers := Layers{
		Files: origFiles,
		Session: SessionLayer{
			Own:       origSessionOwn,
			Effective: origSessionEffective,
		},
		SessionAvailable: true,
	}

	// 1. Global scalar set + reset must not mutate origFiles[ScopeGlobal].Overrides or origFiles map.
	setScalar := Mutation{
		Operation: Operation{Key: wsconfig.ItemWorkflowLang, Action: "set"},
		StoredKey: wsconfig.ItemWorkflowLang,
		Scalar:    "ko",
	}
	afterScalar := setScalar.AfterWrite(wsconfig.ScopeGlobal, origLayers)
	if got := afterScalar.Files[wsconfig.ScopeGlobal].Overrides[wsconfig.ItemWorkflowLang]; got != "ko" {
		t.Fatalf("afterScalar override = %q, want ko", got)
	}
	if got := origFiles[wsconfig.ScopeGlobal].Overrides[wsconfig.ItemWorkflowLang]; got != "en" {
		t.Fatalf("origFiles scalar override mutated to %q", got)
	}

	// Filling an empty project scope in AfterWrite must leave the original layer empty.
	afterProject := setScalar.AfterWrite(wsconfig.ScopeProject, origLayers)
	if got := afterProject.Files[wsconfig.ScopeProject].Overrides[wsconfig.ItemWorkflowLang]; got != "ko" {
		t.Fatalf("afterProject override = %q, want ko", got)
	}
	if got := origFiles[wsconfig.ScopeProject].Overrides[wsconfig.ItemWorkflowLang]; got != "" {
		t.Fatalf("origFiles project scope mutated to %q", got)
	}

	// 2. Global structured set + reset must not mutate origFiles[ScopeGlobal].StructuredOverrides or retained bytes.
	newPayload := json.RawMessage(`{"nodes":{"review":{"*":"codex.large"}}}`)
	setStructured := Mutation{
		Operation:    Operation{Key: wsconfig.ItemAgentTierRouting, Action: "set"},
		StoredKey:    wsconfig.ItemAgentTierRouting,
		Structured:   newPayload,
		IsStructured: true,
	}
	afterStructured := setStructured.AfterWrite(wsconfig.ScopeGlobal, origLayers)
	// Mutating caller's newPayload or returned StructuredOverrides bytes must not affect origRoutingBytes or vice versa.
	newPayload[0] = '!'
	if got := string(afterStructured.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting]); got != `{"nodes":{"review":{"*":"codex.large"}}}` {
		t.Fatalf("afterStructured aliased caller payload: %q", got)
	}
	afterStructured.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting][0] = '?'
	if got := string(origRoutingBytes); got != `{"nodes":{"review":{"*":"codex.small"}}}` {
		t.Fatalf("origRoutingBytes mutated to %q", got)
	}

	resetStructured := Mutation{
		Operation:    Operation{Key: wsconfig.ItemAgentTierRouting, Action: "reset"},
		StoredKey:    wsconfig.ItemAgentTierRouting,
		IsStructured: true,
	}
	afterResetStructured := resetStructured.AfterWrite(wsconfig.ScopeGlobal, origLayers)
	if _, exists := afterResetStructured.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting]; exists {
		t.Fatal("resetStructured did not remove key from returned StructuredOverrides")
	}
	if _, exists := origFiles[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting]; !exists {
		t.Fatal("resetStructured deleted key from origFiles StructuredOverrides")
	}

	// 3. Session scalar set + reset must not mutate origSessionOwn or origSessionEffective.
	setSession := Mutation{
		Operation: Operation{Key: wsconfig.ItemWorkflowLang, Action: "set"},
		StoredKey: wsconfig.ItemWorkflowLang,
		Scalar:    "ja",
	}
	afterSession := setSession.AfterWrite(wsconfig.ScopeSession, origLayers)
	if afterSession.Session.Own[wsconfig.ItemWorkflowLang] != "ja" || afterSession.Session.Effective[wsconfig.ItemWorkflowLang] != "ja" {
		t.Fatalf("afterSession = %+v", afterSession.Session)
	}
	if origSessionOwn[wsconfig.ItemWorkflowLang] != "en" || origSessionEffective[wsconfig.ItemWorkflowLang] != "en" {
		t.Fatalf("origSession mutated: own=%+v effective=%+v", origSessionOwn, origSessionEffective)
	}

	resetSession := Mutation{
		Operation: Operation{Key: wsconfig.ItemWorkflowLang, Action: "reset"},
		StoredKey: wsconfig.ItemWorkflowLang,
	}
	afterSessionReset := resetSession.AfterWrite(wsconfig.ScopeSession, origLayers)
	if _, exists := afterSessionReset.Session.Own[wsconfig.ItemWorkflowLang]; exists {
		t.Fatal("resetSession left key in returned Session.Own")
	}
	if origSessionOwn[wsconfig.ItemWorkflowLang] != "en" {
		t.Fatalf("resetSession mutated origSessionOwn: %+v", origSessionOwn)
	}

	// 4. Subsequent FileLayers read confirms wsconfig RAM snapshot stayed uncorrupted too.
	reread, err := wsconfig.FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	if reread[wsconfig.ScopeGlobal].Overrides[wsconfig.ItemWorkflowLang] != "en" {
		t.Fatalf("FileLayers reread scalar = %q, want en", reread[wsconfig.ScopeGlobal].Overrides[wsconfig.ItemWorkflowLang])
	}
	if string(reread[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting]) != `{"nodes":{"review":{"*":"codex.small"}}}` {
		t.Fatalf("FileLayers reread structured = %q", string(reread[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRouting]))
	}
}
