//go:build heavy

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/pythonresolve"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wstrackerhook"
	_ "modernc.org/sqlite"
)

// TestMetaCutoverPinnedOldBinaryAgainstFencedState exercises the real pinned
// b118102ab binary (both daemon and ws-mcp call) against cutover-fenced state
// and re-upgrade back to the new daemon (2125, 2136).
func TestMetaCutoverPinnedOldBinaryAgainstFencedState(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	oldBin, newBin := cutoverTestBins(t)
	env, dir := envWithManifest(t, true)
	pyBin, pyPrefix, env := withCutoverPython(t, env)
	env = writeFakeClaudeOnPath(t, env)
	repo := initCutoverGitRepo(t, filepath.Join(t.TempDir(), "repo"))

	// Configure custom profiles before cutover:
	// - tracker-child-writer: grants tracker.update (child at store root at cutover)
	// - plain-child: read-only at cutover (will be overridden post-cutover!)
	// - worker-noperm: ordinary worker profile
	writeConfigJSON(t, env, map[string]any{
		"schema_version": 1,
		"structured_overrides": map[string]any{
			wsagent.ProfilePrefix + "tracker-child-writer": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"tracker.query", "tracker.update"},
			},
			wsagent.ProfilePrefix + "plain-child": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"playbook.read"},
			},
			wsagent.ProfilePrefix + "worker-noperm": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"playbook.read"},
			},
		},
	})

	// Register tracker store "me" and create one item via a top-level lead key.
	topLeadKey := mintKeyWithEnv(t, env, repo, true)
	registerCmd := `<tk:register store="me" member="ada" given="Ada"/>`
	regArgs, _ := json.Marshal(map[string]any{"session_key": topLeadKey, "commands": registerCmd})
	if out, errOut, err := runWSMCP(t, oldBin, env, repo, "call", "tracker.update", string(regArgs)); err != nil {
		t.Fatalf("register store me: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	createCmd := `<tk:store name="me"><tk:item.create kind="task" title="Cutover test item"/></tk:store>`
	createArgs, _ := json.Marshal(map[string]any{"session_key": topLeadKey, "commands": createCmd})
	createOut, errOut, err := runWSMCP(t, oldBin, env, repo, "call", "tracker.update", string(createArgs))
	if err != nil {
		t.Fatalf("create item in store me: %v\nstdout=%s\nstderr=%s", err, createOut, errOut)
	}
	// Query store "me" in JSON to deterministically get the created item ID.
	qArgs, _ := json.Marshal(map[string]any{"session_key": topLeadKey, "payload": map[string]any{"store": "me"}, "format": "json"})
	qOut, qErr, err := runWSMCP(t, oldBin, env, repo, "call", "tracker.query", string(qArgs))
	if err != nil {
		t.Fatalf("tracker.query me: %v\nstdout=%s\nstderr=%s", err, qOut, qErr)
	}
	var qResp struct {
		Items map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(qOut), &qResp); err != nil || len(qResp.Items) == 0 {
		t.Fatalf("parse tracker.query json for item ID: err=%v out=%s", err, qOut)
	}
	var meItemID string
	for id := range qResp.Items {
		meItemID = id
		break
	}
	// Locate store "me" dir from tracker stores.json. Create an existing
	// directory laterStoreDir that is NOT registered as a tracker store until
	// AFTER cutover (so wsagent keeps childLaterStore open during cutover).
	meDir := findTrackerStoreDir(t, env, "me")
	laterStoreDir := filepath.Join(t.TempDir(), "later-store")
	if err := os.MkdirAll(laterStoreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(laterStoreDir); err == nil {
		laterStoreDir = real
	}

	// Give the pinned daemon a hook so it can persist the legacy cursor.
	hookLog := filepath.Join(t.TempDir(), "hook-events.log")
	hookScript := filepath.Join(t.TempDir(), "log-hook.py")
	writeLegacyFile(t, hookScript, []byte(fmt.Sprintf(
		"import sys\ndata = sys.stdin.read()\nwith open(%q, 'a', encoding='utf-8') as f:\n    f.write(data.strip() + '\\n')\n",
		hookLog,
	)))
	hookCmd := make([]string, 0, 2+len(pyPrefix))
	hookCmd = append(hookCmd, pyBin)
	hookCmd = append(hookCmd, pyPrefix...)
	hookCmd = append(hookCmd, hookScript)
	hooksDoc := map[string]any{
		"hooks": []map[string]any{{
			"command": hookCmd,
			"scope":   wstrackerhook.ScopeAll,
		}},
	}
	hooksBytes, _ := json.Marshal(hooksDoc)
	writeLegacyFile(t, filepath.Join(dir, wsmeta.LegacyTrackerHooksConfigName), append(hooksBytes, '\n'))

	// Start pinned old daemon first to spawn TWO REAL held processes (one lead,
	// one child worker at meDir) that will survive cutover into the downgrade test!
	// Use one constant loopback port across restarts (matching real daemon
	// replacement) so MCP URLs stay valid and holders are rejoined rather than
	// restarted for a stale port.
	daemonPort := strconv.Itoa(freeLoopbackPort(t))
	oldPre := startCutoverDaemon(t, oldBin, env, dir, pinnedPreCutoverVersion, "--port", daemonPort)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("=== oldPre log ===\n%s", oldPre.out.String())
		}
	})
	preCookie := daemonCookie(t, oldPre.ep)

	// 1. Spawn a real held Claude lead (heldLead) and complete one turn so its
	// holder process stays alive across restarts.
	stCode, body := daemonJSON(t, oldPre.ep, preCookie, http.MethodPost, "/agents/leads/permission", map[string]any{
		"root":             repo,
		"harness":          wsagent.BackendClaude,
		"permission_level": "workdir-write",
	})
	if stCode != http.StatusCreated {
		t.Fatalf("create heldLead on oldPre: status=%d body=%s", stCode, body)
	}
	var heldLeadSt wsagent.State
	if err := json.Unmarshal(body, &heldLeadSt); err != nil {
		t.Fatal(err)
	}
	heldLeadID := heldLeadSt.ID
	stCode, body = daemonJSON(t, oldPre.ep, preCookie, http.MethodPost, "/agents/"+heldLeadID+"/send", map[string]any{"text": "hello held lead"})
	if stCode != http.StatusOK {
		t.Fatalf("send heldLead on oldPre: status=%d body=%s", stCode, body)
	}
	waitHeldTurnDone(t, oldPre.ep, preCookie, dir, heldLeadID, 15*time.Second)

	// 2. Spawn a real held Claude child worker at meDir with tracker-child-writer!
	// Keep its turn active across oldPre -> newD1 -> oldPost using a gate file
	// so daemon shutdown lets go of its live holder instead of sleeping a
	// finished child.
	childGate := filepath.Join(t.TempDir(), "release-child-turn")
	t.Cleanup(func() { _ = os.WriteFile(childGate, []byte("done\n"), 0o600) })
	stCode, body = daemonJSON(t, oldPre.ep, preCookie, http.MethodPost, "/agents", map[string]any{
		"profile": "tracker-child-writer",
		"root":    meDir,
	})
	if stCode != http.StatusCreated {
		t.Fatalf("create childHeld on oldPre: status=%d body=%s", stCode, body)
	}
	var childHeldSt wsagent.State
	if err := json.Unmarshal(body, &childHeldSt); err != nil {
		t.Fatal(err)
	}
	childHeldID := childHeldSt.ID
	oldPre.stop(t)

	// Attach the parent before sending: only a parented worker persists an
	// open child turn. Adding Parent after shutdown would leave TurnOpen
	// false, so rejoin could mistake the gated process for a finished child.
	childHeldRec, err := wsagent.ReadRecord(dir, childHeldID)
	if err != nil {
		t.Fatal(err)
	}
	childHeldRec.Parent = &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: heldLeadID}
	writeLegacyAgentRecord(t, dir, childHeldRec)
	writeLegacyFile(t, filepath.Join(wsdashboard.SessionDir(dir, childHeldID), "permission.json"), []byte(`{"permission_level":"workdir-write"}`+"\n"))
	childHeldKey := childHeldRec.WSKey
	oldPre = startCutoverDaemon(t, oldBin, env, dir, pinnedPreCutoverVersion, "--port", daemonPort)
	preCookie = daemonCookie(t, oldPre.ep)
	stCode, body = daemonJSON(t, oldPre.ep, preCookie, http.MethodPost, "/agents/"+childHeldID+"/send", map[string]any{"text": "WAIT_UNTIL_FILE:" + childGate})
	if stCode != http.StatusOK {
		t.Fatalf("send childHeld on oldPre: status=%d body=%s", stCode, body)
	}
	waitAgentState(t, oldPre.ep, preCookie, childHeldID, 15*time.Second, func(s wsagent.State) bool {
		rec, err := wsagent.ReadRecord(dir, childHeldID)
		return s.Process && s.Status == wsagent.StatusRunning && err == nil && rec.TurnOpen
	})
	// The cutover must import a cursor created by the historical daemon.
	// Without it the re-upgraded daemon's first scan can absorb the comment
	// under test into its startup baseline.
	waitUntil(t, 15*time.Second, "legacy tracker hook cursor", func() bool {
		_, err := os.Stat(filepath.Join(dir, "tracker-hooks", "me.json"))
		return err == nil
	})
	oldPre.stop(t)

	nowStr := time.Now().UTC().Format(time.RFC3339)
	oldStamp := time.Now().Add(-wsdashboard.RegistryRetention - 48*time.Hour).UTC().Format(time.RFC3339)

	// 3. Seed leadWithPerm (explicit permission.json + hiring enabled & hired identity).
	leadWithPermKey := mintKeyWithEnv(t, env, repo, true)
	leadWithPermID := wsmailbox.ReplyID(leadWithPermKey)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: leadWithPermID, Project: repo, Harness: wsagent.BackendClaude,
		Hosted: true, RegisteredAt: nowStr, HeartbeatAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: leadWithPermID, Profile: wsagent.LeadProfileClaude, Backend: wsagent.BackendClaude,
		Root: repo, WSKey: leadWithPermKey, Lead: true, CreatedAt: nowStr,
	})
	writeLegacyFile(t, filepath.Join(wsdashboard.SessionDir(dir, leadWithPermID), "permission.json"), []byte(`{"permission_level":"workdir-write"}`+"\n"))
	writeLegacyFile(t, filepath.Join(wsdashboard.SessionDir(dir, leadWithPermID), "hiring.json"), []byte(`{"enabled":true,"hired":true,"request_id":"req-keep-1"}`+"\n"))

	// 4. Seed leadNoPerm (NO permission.json on disk at import).
	leadNoPermKey := mintKeyWithEnv(t, env, repo, true)
	leadNoPermID := wsmailbox.ReplyID(leadNoPermKey)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: leadNoPermID, Project: repo, Harness: wsagent.BackendClaude,
		Hosted: true, RegisteredAt: nowStr, HeartbeatAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: leadNoPermID, Profile: wsagent.LeadProfileClaude, Backend: wsagent.BackendClaude,
		Root: repo, WSKey: leadNoPermKey, Lead: true, CreatedAt: nowStr,
	})

	// 5. Seed workerNoPerm (NO permission.json on disk at import).
	workerNoPermKey := mintKeyWithEnv(t, env, repo, false)
	workerNoPermID := wsmailbox.ReplyID(workerNoPermKey)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: workerNoPermID, Project: repo, Harness: wsagent.BackendClaude,
		Hosted: true, Agent: true, RegisteredAt: nowStr, HeartbeatAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: workerNoPermID, Profile: "worker-noperm", Backend: wsagent.BackendClaude,
		Root: repo, WSKey: workerNoPermKey, Parent: &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: leadWithPermID}, CreatedAt: nowStr,
	})

	// 6. Seed supportConv (parentless non-lead open record at meDir).
	supportKey := mintKeyWithEnv(t, env, meDir, false)
	supportID := wsmailbox.ReplyID(supportKey)
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: supportID, Profile: wsagent.SupportProfileClaude, Backend: wsagent.BackendClaude,
		Root: meDir, WSKey: supportKey, CreatedAt: nowStr,
	})

	// 7. Seed childAtStore (open parented child at meDir with tracker-child-writer,
	// aged registration > retention so we verify old prune keeps it!).
	childAtStoreKey := mintKeyWithEnv(t, env, meDir, false)
	childAtStoreID := wsmailbox.ReplyID(childAtStoreKey)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: childAtStoreID, Project: meDir, Harness: wsagent.BackendClaude,
		Hosted: true, Agent: true, RegisteredAt: oldStamp, HeartbeatAt: oldStamp, EndedAt: oldStamp,
	}); err != nil {
		t.Fatal(err)
	}
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: childAtStoreID, Profile: "tracker-child-writer", Backend: wsagent.BackendClaude,
		Root: meDir, WSKey: childAtStoreKey, Parent: &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: leadWithPermID}, CreatedAt: oldStamp, LastActiveAt: nowStr,
	})

	// 8. Seed childLaterProfile (open parented child at meDir with plain-child,
	// qualifies for tracker.update only after post-cutover profile override).
	childLaterProfKey := mintKeyWithEnv(t, env, meDir, false)
	childLaterProfID := wsmailbox.ReplyID(childLaterProfKey)
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: childLaterProfID, Profile: "plain-child", Backend: wsagent.BackendClaude,
		Root: meDir, WSKey: childLaterProfKey, Parent: &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: leadWithPermID}, CreatedAt: nowStr,
	})

	// 9. Seed childLaterStore (open parented child at laterStoreDir, which is NOT
	// registered as a tracker store until AFTER cutover).
	childLaterStoreKey := mintKeyWithEnv(t, env, laterStoreDir, false)
	childLaterStoreID := wsmailbox.ReplyID(childLaterStoreKey)
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: childLaterStoreID, Profile: "tracker-child-writer", Backend: wsagent.BackendClaude,
		Root: laterStoreDir, WSKey: childLaterStoreKey, Parent: &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: leadWithPermID}, CreatedAt: nowStr,
	})

	// Pre-cutover sanity check: verify pinned oldBin DOES accept tracker.update
	// from supportKey and childAtStoreKey BEFORE cutover!
	preUpdate := func(key, text string) error {
		cmdStr := fmt.Sprintf(`<tk:store name="me"><tk:item.create kind="task" title="%s"/></tk:store>`, text)
		a, _ := json.Marshal(map[string]any{"session_key": key, "commands": cmdStr})
		_, _, err := runWSMCP(t, oldBin, env, repo, "call", "tracker.update", string(a))
		return err
	}
	if err := preUpdate(supportKey, "pre-cutover support write"); err != nil {
		t.Fatalf("pre-cutover supportKey should pass old gate: %v", err)
	}
	if err := preUpdate(childAtStoreKey, "pre-cutover child write"); err != nil {
		t.Fatalf("pre-cutover childAtStoreKey should pass old gate: %v", err)
	}

	// === STEP 1: CUTOVER WITH NEW DAEMON ===
	newD1 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion, "--port", daemonPort)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("=== newD1 log ===\n%s", newD1.out.String())
		}
	})
	newCookie1 := daemonCookie(t, newD1.ep)
	waitAgentState(t, newD1.ep, newCookie1, heldLeadID, 10*time.Second, func(s wsagent.State) bool {
		return s.Process
	})
	waitAgentState(t, newD1.ep, newCookie1, childHeldID, 10*time.Second, func(s wsagent.State) bool {
		return s.Process && s.Status == wsagent.StatusRunning
	})

	// Confirm new daemon imported values cleanly.
	waitAgentState(t, newD1.ep, newCookie1, leadWithPermID, 5*time.Second, func(s wsagent.State) bool {
		return s.PermissionLevel == wsagent.PermissionWorkdirWrite
	})
	stCode, body = daemonJSON(t, newD1.ep, newCookie1, http.MethodGet, "/s/"+leadWithPermID+"/hiring", nil)
	if stCode != http.StatusOK || !strings.Contains(string(body), `"enabled":true`) || !strings.Contains(string(body), `"hired":true`) || !strings.Contains(string(body), `"req-keep-1"`) {
		t.Fatalf("new daemon imported hiring = (%d, %s)", stCode, body)
	}
	// Verify fences landed on disk.
	for _, id := range []string{leadWithPermID, leadNoPermID, workerNoPermID, heldLeadID} {
		raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, id), "permission.json"))
		if err != nil || !strings.Contains(string(raw), wsmeta.PermissionCutoverFencedLevel) {
			t.Fatalf("session %s missing permission fence: %q (%v)", id, raw, err)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, leadWithPermID), "hiring.json")); err != nil || !strings.Contains(string(raw), `"enabled":false`) || !strings.Contains(string(raw), `"hired":true`) || !strings.Contains(string(raw), `"req-keep-1"`) {
		t.Fatalf("hiring fence malformed: %q (%v)", raw, err)
	}
	if raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, supportID), wsdashboard.AgentRecordFileName)); err != nil || !strings.Contains(string(raw), `"closed_at"`) {
		t.Fatalf("support record missing closed_at fence: %q (%v)", raw, err)
	}
	for _, tc := range []struct{ id, orig string }{
		{childAtStoreID, "tracker-child-writer"},
		{childLaterProfID, "plain-child"},
		{childLaterStoreID, "tracker-child-writer"},
		{childHeldID, "tracker-child-writer"},
	} {
		raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, tc.id), wsdashboard.AgentRecordFileName))
		if err != nil {
			t.Fatalf("read fenced child %s: %v", tc.id, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if doc["profile"] != wsmeta.ChildCutoverFencedProfile || doc["cutover_profile"] != tc.orig {
			t.Fatalf("child %s fence = %v", tc.id, doc)
		}
		if ca, _ := doc["closed_at"].(string); ca != "" {
			t.Fatalf("child %s fence must keep closed_at empty, got %q", tc.id, ca)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, wsmeta.LegacyTrackerHooksConfigName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy tracker-hooks.json should be removed after cutover: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, wsmeta.TrackerHooksWitnessName)); err != nil {
		t.Fatalf("tracker-hooks-v2.json missing after cutover: %v", err)
	}
	// Stop newD1 while its live holders stay running.
	newD1.stop(t)

	// === STEP 2: POST-CUTOVER PROFILE OVERRIDE + SENTINEL-NAMED PROFILE + NEW STORE ===
	writeConfigJSON(t, env, map[string]any{
		"schema_version": 1,
		"structured_overrides": map[string]any{
			wsagent.ProfilePrefix + "tracker-child-writer": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"tracker.query", "tracker.update"},
			},
			// Override plain-child to grant tracker.update post-cutover!
			wsagent.ProfilePrefix + "plain-child": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"tracker.query", "tracker.update"},
			},
			// Configure a profile literally named "!cutover-fenced" granting tracker.update!
			wsagent.ProfilePrefix + wsmeta.ChildCutoverFencedProfile: map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"tracker.query", "tracker.update"},
			},
			wsagent.ProfilePrefix + "worker-noperm": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"playbook.read"},
			},
		},
	})
	// Register a brand-new tracker store "later" AFTER cutover and point its
	// store dir at the pre-existing laterStoreDir so childLaterStore now sits at
	// a real registered store root!
	regLaterArgs, _ := json.Marshal(map[string]any{
		"session_key": topLeadKey,
		"commands":    `<tk:register store="later" member="ada" given="Ada"/>`,
	})
	if out, errOut, err := runWSMCP(t, newBin, env, repo, "call", "tracker.update", string(regLaterArgs)); err != nil {
		t.Fatalf("register post-cutover store later: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	relocateRegisteredStoreDir(t, env, "later", laterStoreDir)
	if gotLaterDir := findTrackerStoreDir(t, env, "later"); gotLaterDir != laterStoreDir {
		t.Fatalf("post-cutover store later dir = %q, want %q", gotLaterDir, laterStoreDir)
	}

	// === STEP 3: RUN PINNED OLD BINARY AGAINST FENCED STATE ===
	oldPost := startCutoverDaemon(t, oldBin, env, dir, pinnedPreCutoverVersion, "--port", daemonPort)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("=== oldPost log ===\n%s", oldPost.out.String())
			if dlog, err := os.ReadFile(filepath.Join(dir, "dashboard.log")); err == nil {
				t.Logf("=== dashboard.log ===\n%s", string(dlog))
			}
		}
	})
	oldCookie := daemonCookie(t, oldPost.ep)

	// 3a. Old daemon started cleanly with fenced children present AND rejoined live holders!
	waitAgentState(t, oldPost.ep, oldCookie, heldLeadID, 15*time.Second, func(s wsagent.State) bool {
		return s.Process
	})
	waitAgentState(t, oldPost.ep, oldCookie, childHeldID, 15*time.Second, func(s wsagent.State) bool {
		return s.Process && s.Status == wsagent.StatusRunning
	})
	// Sending a turn to the ALREADY-HELD lead still works despite fenced permission.json!
	if code, resp := daemonJSON(t, oldPost.ep, oldCookie, http.MethodPost, "/agents/"+heldLeadID+"/send", map[string]any{"text": "turn on held lead"}); code != http.StatusOK {
		t.Fatalf("held lead rejoin send under old daemon failed: status=%d body=%s", code, resp)
	}

	// 3b. Fresh lead & worker launch refusal from fenced permission.json
	// (including originally absent permission.json on leadNoPerm and workerNoPerm!).
	// Confirm workerNoPerm ALREADY surfaces invalid permission_level from its
	// newly-fenced permission.json on load, and refuses fresh launch on /send.
	waitAgentState(t, oldPost.ep, oldCookie, workerNoPermID, 5*time.Second, func(s wsagent.State) bool {
		return !s.Process && strings.Contains(strings.ToLower(s.Error), "permission")
	})
	for _, tc := range []struct{ name, id string }{
		{"lead-with-perm", leadWithPermID},
		{"lead-absent-perm", leadNoPermID},
		{"worker-absent-perm", workerNoPermID},
	} {
		// Trigger launch attempt via /send; old daemon refuses launch with permission/profile fence error.
		code, resp := daemonJSON(t, oldPost.ep, oldCookie, http.MethodPost, "/agents/"+tc.id+"/send", map[string]any{"text": "try fresh launch"})
		if code == http.StatusOK {
			st := waitAgentState(t, oldPost.ep, oldCookie, tc.id, 10*time.Second, func(s wsagent.State) bool {
				return s.Error != "" && !s.Process
			})
			lowerErr := strings.ToLower(st.Error)
			if !strings.Contains(lowerErr, "permission") && !strings.Contains(st.Error, wsmeta.ChildCutoverFencedProfile) {
				t.Fatalf("%s: expected permission/fence refusal error, got %+v", tc.name, st)
			}
		} else {
			lowerResp := strings.ToLower(string(resp))
			if !strings.Contains(lowerResp, "permission") && !strings.Contains(string(resp), wsmeta.ChildCutoverFencedProfile) {
				t.Fatalf("%s: unexpected HTTP %d response %s", tc.name, code, resp)
			}
		}
	}

	// 3c. Hiring disabled on old daemon with hired identity & request_id preserved!
	stCode, body = daemonJSON(t, oldPost.ep, oldCookie, http.MethodGet, "/s/"+leadWithPermID+"/hiring", nil)
	if stCode != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) || !strings.Contains(string(body), `"hired":true`) || !strings.Contains(string(body), `"req-keep-1"`) {
		t.Fatalf("old daemon hiring view = (%d, %s), want enabled=false hired=true req-keep-1", stCode, body)
	}

	// 3d. Tracker writes REFUSED through pinned oldBin `ws-mcp call` for EVERY (2136) key!
	for _, tc := range []struct {
		name, key, store string
	}{
		{"retained-support-open-at-cutover", supportKey, "me"},
		{"child-open-at-cutover-at-store-root", childAtStoreKey, "me"},
		{"child-qualifying-via-profile-override-and-sentinel-profile", childLaterProfKey, "me"},
		{"child-qualifying-via-new-store-registration", childLaterStoreKey, "later"},
		{"fenced-child-after-holder-rejoin", childHeldKey, "me"},
	} {
		cmdStr := fmt.Sprintf(`<tk:store name="%s"><tk:item.create kind="task" title="smuggled-%s"/></tk:store>`, tc.store, tc.name)
		a, _ := json.Marshal(map[string]any{"session_key": tc.key, "commands": cmdStr})
		out, errOut, err := runWSMCP(t, oldBin, env, repo, "call", "tracker.update", string(a))
		if err == nil {
			t.Fatalf("%s: pinned oldBin MUST refuse tracker.update after cutover, succeeded with: %s", tc.name, out)
		}
		combined := out + "\n" + errOut
		if !strings.Contains(combined, "not available to a spawned session") && !strings.Contains(combined, "refused") {
			t.Fatalf("%s: unexpected error text: %s", tc.name, combined)
		}
	}

	// 3e. Hooks disabled on old daemon while legacy tracker-hooks.json is absent.
	hookLogBefore, _ := os.ReadFile(hookLog)
	writeWhileOldArgs, _ := json.Marshal(map[string]any{
		"session_key": topLeadKey,
		"commands":    fmt.Sprintf(`<tk:store name="me"><tk:comment.add item="%s">during-old-daemon</tk:comment.add></tk:store>`, meItemID),
	})
	if out, errOut, err := runWSMCP(t, oldBin, env, repo, "call", "tracker.update", string(writeWhileOldArgs)); err != nil {
		t.Fatalf("top-level lead tracker write during old daemon: %v\n%s\n%s", err, out, errOut)
	}
	time.Sleep(600 * time.Millisecond)
	if hookLogAfter, _ := os.ReadFile(hookLog); !bytes.Equal(hookLogAfter, hookLogBefore) {
		t.Fatalf("old daemon ran tracker hooks while legacy tracker-hooks.json was absent: %q", hookLogAfter)
	}

	// 3f. Old prune keeps fenced child directories after retention!
	triggerOldPrune(t, oldBin, env, repo)
	if _, err := os.Stat(wsdashboard.SessionDir(dir, childAtStoreID)); err != nil {
		t.Fatalf("old prune deleted fenced open child directory %s: %v", childAtStoreID, err)
	}

	oldPost.stop(t)

	// === STEP 4: RE-UPGRADE TO NEW DAEMON ===
	newD2 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion, "--port", daemonPort)
	newCookie2 := daemonCookie(t, newD2.ep)

	// Original profiles, open state, hiring, and permissions restored strictly from SQLite!
	for _, tc := range []struct{ id, wantProfile string }{
		{childAtStoreID, "tracker-child-writer"},
		{childLaterProfID, "plain-child"},
		{childLaterStoreID, "tracker-child-writer"},
		{childHeldID, "tracker-child-writer"},
		{supportID, wsagent.SupportProfileClaude},
	} {
		st := waitAgentState(t, newD2.ep, newCookie2, tc.id, 5*time.Second, func(s wsagent.State) bool {
			return s.Profile == tc.wantProfile && s.Status != wsagent.StatusClosed && s.ClosedAt == ""
		})
		if st.Profile != tc.wantProfile || st.Status == wsagent.StatusClosed || st.ClosedAt != "" {
			t.Fatalf("re-upgrade %s: got profile=%q status=%q closed_at=%q", tc.id, st.Profile, st.Status, st.ClosedAt)
		}
	}
	stCode, body = daemonJSON(t, newD2.ep, newCookie2, http.MethodGet, "/s/"+leadWithPermID+"/hiring", nil)
	if stCode != http.StatusOK || !strings.Contains(string(body), `"enabled":true`) {
		t.Fatalf("re-upgrade hiring = (%d, %s), want enabled:true", stCode, body)
	}
	waitAgentState(t, newD2.ep, newCookie2, leadWithPermID, 5*time.Second, func(s wsagent.State) bool {
		return s.PermissionLevel == wsagent.PermissionWorkdirWrite
	})

	// Verify new daemon runs tracker hooks from tracker-hooks-v2.json and preserves
	// progress across a reload of tracker-hooks-v2.json!
	fireArgs, _ := json.Marshal(map[string]any{
		"session_key": topLeadKey,
		"commands":    fmt.Sprintf(`<tk:store name="me"><tk:comment.add item="%s">post-reupgrade-hook-fire</tk:comment.add></tk:store>`, meItemID),
	})
	if out, errOut, err := runWSMCP(t, newBin, env, repo, "call", "tracker.update", string(fireArgs)); err != nil {
		t.Fatalf("post-reupgrade tracker.update: %v\n%s\n%s", err, out, errOut)
	}
	waitForFileContains(t, hookLog, "post-reupgrade-hook-fire", 15*time.Second)

	// Edit tracker-hooks-v2.json (change due_soon_hours) and wait for the 10s
	// fileCheckInterval reload, then confirm reload fires only the NEW event
	// without replaying the already-delivered event!
	dlogPath := filepath.Join(dir, "dashboard.log")
	dlogBefore, _ := os.ReadFile(dlogPath)
	loadsBefore := strings.Count(string(dlogBefore), "tracker-hooks-v2.json loaded")
	hooksDoc2 := map[string]any{
		"due_soon_hours": 12,
		"hooks": []map[string]any{{
			"command": hookCmd,
			"scope":   wstrackerhook.ScopeAll,
		}},
	}
	hooksBytes2, _ := json.Marshal(hooksDoc2)
	writeLegacyFile(t, filepath.Join(dir, wsmeta.TrackerHooksWitnessName), append(hooksBytes2, '\n'))
	for end := wstestutil.Deadline(t, 15*time.Second); time.Now().Before(end); {
		if raw, err := os.ReadFile(dlogPath); err == nil && strings.Count(string(raw), "tracker-hooks-v2.json loaded") > loadsBefore {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if raw, _ := os.ReadFile(dlogPath); strings.Count(string(raw), "tracker-hooks-v2.json loaded") <= loadsBefore {
		t.Fatalf("timed out waiting for tracker-hooks-v2.json reload (loadsBefore=%d)", loadsBefore)
	}
	fireArgs2, _ := json.Marshal(map[string]any{
		"session_key": topLeadKey,
		"commands":    fmt.Sprintf(`<tk:store name="me"><tk:comment.add item="%s">post-reload-hook-fire</tk:comment.add></tk:store>`, meItemID),
	})
	if out, errOut, err := runWSMCP(t, newBin, env, repo, "call", "tracker.update", string(fireArgs2)); err != nil {
		t.Fatalf("post-reload tracker.update: %v\n%s\n%s", err, out, errOut)
	}
	waitForFileContains(t, hookLog, "post-reload-hook-fire", 15*time.Second)
	rawLog, _ := os.ReadFile(hookLog)
	if strings.Count(string(rawLog), "post-reupgrade-hook-fire") != 1 {
		t.Fatalf("hook reload replayed earlier event (progress not preserved):\n%s", rawLog)
	}
	newD2.stop(t)
}

// TestMetaCutoverZeroLegacyWritesAndReupgradeFromSQLite verifies that after
// cutover, mutations across bundled stores and daemon shutdown produce ZERO
// writes to legacy bundled files, and that subsequent edits/deletions/additions
// of legacy bundled files are completely ignored on re-upgrade while shared
// contracts remain preserved.
func TestMetaCutoverZeroLegacyWritesAndReupgradeFromSQLite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	_, newBin := cutoverTestBins(t)
	env, dir := envWithManifest(t, true)
	_, _, env = withCutoverPython(t, env)
	env = writeFakeClaudeOnPath(t, env)
	repo := initCutoverGitRepo(t, filepath.Join(t.TempDir(), "repo"))
	leadKey := mintKeyWithEnv(t, env, repo, true)
	leadID := wsmailbox.ReplyID(leadKey)
	nowStr := time.Now().UTC().Format(time.RFC3339)

	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: leadID, Project: repo, Harness: wsagent.BackendClaude,
		Hosted: true, RegisteredAt: nowStr, HeartbeatAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	leadDir := wsdashboard.SessionDir(dir, leadID)
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: leadID, Profile: wsagent.LeadProfileClaude, Backend: wsagent.BackendClaude,
		Root: repo, WSKey: leadKey, Lead: true, CreatedAt: nowStr,
	})
	writeLegacyFile(t, filepath.Join(leadDir, "permission.json"), []byte(`{"permission_level":"workdir-write"}`+"\n"))
	writeLegacyFile(t, filepath.Join(leadDir, "label.json"), []byte(`{"label":"Before Cutover"}`+"\n"))
	writeLegacyFile(t, filepath.Join(leadDir, "hiring.json"), []byte(`{"enabled":true}`+"\n"))
	writeLegacyFile(t, filepath.Join(dir, "rail-layout.json"), []byte(`{"schema_version":1,"workspace_order":[],"workspaces":{}}`+"\n"))
	writeLegacyFile(t, filepath.Join(dir, "support.json"), []byte(`{"schema_version":1,"selection":{"harness":"claude","model":"sonnet","effort":"medium"},"stores":{}}`+"\n"))
	// Shared contracts that must survive untouched (snapshot/ring on a terminal
	// session whose live writer isn't owned by the runner, plus root/session sidecars).
	const termID = "sharedcontractterm01"
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: termID, Project: repo, Harness: wsagent.BackendClaude,
		RegisteredAt: nowStr, HeartbeatAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	termDir := wsdashboard.SessionDir(dir, termID)
	sharedContracts := map[string][]byte{
		filepath.Join(termDir, "snapshot.json"):        []byte(`{"schema":1,"shared":"snap"}` + "\n"),
		filepath.Join(termDir, "ring", "000001.jsonl"): []byte(`{"k":"shared-ring"}` + "\n"),
		filepath.Join(dir, "hire-proposals.json"):      []byte(`[]` + "\n"),
		filepath.Join(leadDir, "visibility.json"):      []byte(`{"hidden":false}` + "\n"),
	}
	for p, b := range sharedContracts {
		writeLegacyFile(t, p, b)
	}

	// Start new daemon -> completes cutover.
	d1 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion)
	cookie := daemonCookie(t, d1.ep)

	// Record exact state of every bundled legacy file right AFTER cutover!
	type fileSnap struct {
		exists bool
		mtime  time.Time
		data   []byte
	}
	snapPath := func(p string) fileSnap {
		info, err := os.Stat(p)
		if errors.Is(err, os.ErrNotExist) {
			return fileSnap{}
		}
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return fileSnap{exists: true, mtime: info.ModTime(), data: data}
	}
	legacyPaths := []string{
		filepath.Join(leadDir, wsdashboard.AgentRecordFileName),
		filepath.Join(leadDir, "permission.json"),
		filepath.Join(leadDir, "label.json"),
		filepath.Join(leadDir, "hiring.json"),
		filepath.Join(leadDir, "ack-check.json"),
		filepath.Join(dir, "rail-layout.json"),
		filepath.Join(dir, "support.json"),
		filepath.Join(dir, "plan-usage.json"),
		filepath.Join(dir, "plan-usage-history.json"),
		filepath.Join(dir, wsmeta.LegacyTrackerHooksConfigName),
	}
	before := map[string]fileSnap{}
	for _, p := range legacyPaths {
		before[p] = snapPath(p)
	}

	// Wait for the daemon's async initial index refresh to load leadID before
	// calling session-indexed routes (/s/<id>/label).
	wstestutil.WaitFor(t, 15*time.Second, "lead session indexed after cutover", func() (bool, string) {
		code, body := daemonJSON(t, d1.ep, cookie, http.MethodGet, "/s/"+leadID+"/manuals", nil)
		return code == http.StatusOK, fmt.Sprintf("%d %s", code, strings.TrimSpace(string(body)))
	})

	// Exercise post-cutover mutations across bundled stores!
	if code, body := daemonJSON(t, d1.ep, cookie, http.MethodPost, "/s/"+leadID+"/label", map[string]any{"label": "SQLite Label"}); code != http.StatusOK {
		t.Fatalf("POST label: %d %s", code, body)
	}
	if code, body := daemonJSON(t, d1.ep, cookie, http.MethodPost, "/s/"+leadID+"/hiring", map[string]any{"enabled": false}); code != http.StatusOK {
		t.Fatalf("POST hiring: %d %s", code, body)
	}
	if code, body := daemonJSON(t, d1.ep, cookie, http.MethodPost, "/rail/layout", map[string]any{"op": "star", "rid": leadID}); code != http.StatusOK {
		t.Fatalf("POST rail/layout star: %d %s", code, body)
	}
	if code, body := daemonJSON(t, d1.ep, cookie, http.MethodPost, "/rail/memos", map[string]any{"workspace": repo, "action": "add", "text": "SQLite memo"}); code != http.StatusOK {
		t.Fatalf("POST rail/memos: %d %s", code, body)
	}
	if code, body := daemonJSON(t, d1.ep, cookie, http.MethodPost, "/agents/"+leadID+"/settings/permission", map[string]any{"permission_level": "read-only"}); code != http.StatusOK {
		t.Fatalf("POST permission: %d %s", code, body)
	}
	// Send a real turn on leadID so its holder runs & advances holder cursor without touching agent.json!
	if code, body := daemonJSON(t, d1.ep, cookie, http.MethodPost, "/agents/"+leadID+"/send", map[string]any{"text": "advance holder cursor"}); code != http.StatusOK {
		t.Fatalf("POST send: %d %s", code, body)
	}
	waitHeldTurnDone(t, d1.ep, cookie, dir, leadID, 15*time.Second)
	d1.stop(t)

	// Assert ZERO legacy bundled publications during mutations or shutdown!
	for _, p := range legacyPaths {
		after := snapPath(p)
		if after.exists != before[p].exists || !bytes.Equal(after.data, before[p].data) || !after.mtime.Equal(before[p].mtime) {
			t.Fatalf("legacy bundled file %s changed post-cutover: before=%+v after=%+v", p, before[p], after)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "memos")); err == nil && len(entries) > 0 {
		t.Fatalf("post-cutover memo wrote legacy files under memos/: %v", entries)
	}

	// Mutate legacy bundled files externally: edit existing, delete existing, add new bundled file!
	writeLegacyFile(t, filepath.Join(leadDir, "label.json"), []byte(`{"label":"Rogue Legacy Edit"}`+"\n"))
	_ = os.Remove(filepath.Join(dir, "rail-layout.json"))
	writeLegacyFile(t, filepath.Join(dir, "support.json"), []byte(`{"schema_version":1,"selection":{"harness":"codex","model":"bad","effort":"low"},"stores":{}}`+"\n"))
	const rogueID = "roguelegacy01"
	writeLegacyFile(t, filepath.Join(wsdashboard.SessionDir(dir, rogueID), "label.json"), []byte(`{"label":"Rogue Added"}`+"\n"))

	// Re-upgrade (restart new daemon): must restore strictly from SQLite alone!
	d2 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion)
	cookie2 := daemonCookie(t, d2.ep)
	waitAgentState(t, d2.ep, cookie2, leadID, 10*time.Second, func(s wsagent.State) bool {
		return s.PermissionLevel == wsagent.PermissionReadOnly && s.Process
	})
	if code, body := daemonJSON(t, d2.ep, cookie2, http.MethodGet, "/rail/memos?workspace="+url.QueryEscape(repo), nil); code != http.StatusOK || !strings.Contains(string(body), "SQLite memo") {
		t.Fatalf("re-upgrade memos = (%d, %s), want SQLite memo", code, body)
	}
	if code, body := daemonJSON(t, d2.ep, cookie2, http.MethodGet, "/s/"+leadID+"/hiring", nil); code != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) {
		t.Fatalf("re-upgrade hiring = (%d, %s), want enabled:false", code, body)
	}
	d2.stop(t)

	// Verify SQLite snapshot has SQLite Label (not Rogue Legacy Edit) and no rogueID.
	verifyStore, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer verifyStore.Close()
	snap, err := verifyStore.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Labels[leadID] != "SQLite Label" {
		t.Fatalf("SQLite label = %q, want SQLite Label", snap.Labels[leadID])
	}
	if _, ok := snap.Labels[rogueID]; ok {
		t.Fatalf("rogue legacy file %s was re-imported after cutover", rogueID)
	}
	// Shared contracts must remain preserved.
	for p, want := range sharedContracts {
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("shared contract %s modified: got=%q want=%q err=%v", p, got, want, err)
		}
	}
}

func cutoverEnvLookup(env []string) func(string) string {
	return func(key string) string {
		for i := len(env) - 1; i >= 0; i-- {
			k, v, ok := strings.Cut(env[i], "=")
			if !ok {
				continue
			}
			if k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
				return v
			}
		}
		return ""
	}
}

func prependCutoverEnvPath(env []string, dir string) []string {
	if dir == "" || dir == "." {
		return env
	}
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if ok && (k == "PATH" || (runtime.GOOS == "windows" && strings.EqualFold(k, "PATH"))) {
			if v != "" {
				out = append(out, k+"="+dir+string(os.PathListSeparator)+v)
			} else {
				out = append(out, k+"="+dir)
			}
			replaced = true
		} else {
			out = append(out, entry)
		}
	}
	if !replaced {
		out = append(out, "PATH="+dir)
	}
	return out
}

// withCutoverPython resolves a Python >= 3.10 interpreter via pythonresolve
// and configures env so both WS_MCP_HOLDER_PYTHON and PATH (ahead of system
// directories like /usr/bin) select it, before writeFakeClaudeOnPath prepends
// the fake claude binDir.
func withCutoverPython(t *testing.T, env []string) (string, []string, []string) {
	t.Helper()
	pyBin, pyPrefix, err := pythonresolve.Resolve(runtime.GOOS, cutoverEnvLookup(env), nil, nil)
	if err != nil {
		t.Skipf("no Python >= 3.10 interpreter available: %v", err)
	}
	if !filepath.IsAbs(pyBin) {
		if abs, err := exec.LookPath(pyBin); err == nil {
			pyBin = abs
		}
	}
	env = setEnvKey(env, pythonresolve.Env, pyBin)
	env = prependCutoverEnvPath(env, filepath.Dir(pyBin))
	return pyBin, pyPrefix, env
}
