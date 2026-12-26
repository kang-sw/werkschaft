//go:build timing

package main

// Offline cold-start recycle evidence, aligned with ticket 261225's
// pre-launch version probe (decision 7960):
//
//   - Failed-probe discovery (decision 7945,
//     TestAgyWorkerRecycleColdDiscoveryRotation): the fake agy's
//     `--version` fails, so on an empty runner the first process of a
//     worker starts with the harness version unknown and the exec cutover
//     off; the runner learns AGY >=1.5.14 from that process's ACP
//     initialize, and the next fresh start turns the cutover on. That is a
//     static policy change, so the retained bearer must rotate per (6659),
//     and the versioned fake shows the resulting double hash instead of
//     normalizing it away. Once the cutover is on, a further idle recycle
//     retains the bearer.
//   - Verified cold launch (TestAgyWorkerRecycleVerifiedColdRetention):
//     the fake answers `--version`, so the first process already starts
//     with the cutover on and its idle recycle retains the bearer
//     (ON -> ON, zero rotation).

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// recycleInboundServerNames lists sid's physical inbound ServerNames.
func recycleInboundServerNames(events []recycleWireEvent, sid string) []string {
	var out []string
	for _, ev := range events {
		if ev.sessionID != sid {
			continue
		}
		out = append(out, ev.serverNames...)
		for _, call := range ev.mcpCalls {
			if call.serverName != "" {
				out = append(out, call.serverName)
			}
		}
	}
	return out
}

// recycleAssertInboundServer requires every sid ServerName in events to
// be want, and at least one.
func recycleAssertInboundServer(t *testing.T, events []recycleWireEvent, sid, want, where string) {
	t.Helper()
	names := recycleInboundServerNames(events, sid)
	if len(names) == 0 {
		t.Fatalf("%s: no physical inbound ServerName for the session", where)
	}
	for _, name := range names {
		if name != want {
			t.Fatalf("%s: physical inbound ServerName (%s), want %s", where, recycleShape(name), recycleShape(want))
		}
	}
}

// recycleColdTurn is one delivered turn's settled record, its live
// capability, and the counter deltas and wire offsets it started from.
type recycleColdTurn struct {
	rec                 wsagent.Record
	capability          string
	initD, listD        int
	serversD            int
	outBefore, inBefore int
}

// recycleDeliverTurn delivers a write prompt to the parked worker and
// waits for its own completion, write and reply text, returning the
// turn's settled record and counter deltas.
func recycleDeliverTurn(t *testing.T, fx *recycleFixture, replyID, sid, wsKey, file, val, label string, after uint64) recycleColdTurn {
	t.Helper()
	outBefore, inBefore := fx.physObs.offsets()
	initB, listB, callB, _, _ := fx.counter.snapshot()
	serversB := fx.proxyGen.creations()
	if _, err := fx.runner.Deliver(replyID, wsagent.Delivery{Text: recyclePrompt(file, val, wsKey)}); err != nil {
		t.Fatalf("Deliver %s failed (%s)", label, recycleErrClass(err))
	}
	recycleWaitTurn(t, fx, replyID, label+" completion", &after)
	recycleWaitFile(t, fx, file, val, label+" written file")
	recycleWaitProbe(t, fx, inBefore, sid, val, label+" physical inbound text")
	rec := recycleRecord(t, fx, replyID)
	if !recycleCutoverOn(rec) || rec.MCPToken == "" || rec.Capability == "" {
		t.Fatalf("%s settled cutover=%t token_present=%t association_present=%t, want all true", label, recycleCutoverOn(rec), rec.MCPToken != "", rec.Capability != "")
	}
	capability := recycleLiveCapability(t, fx, replyID, rec.MCPToken, label)
	initN, listN, callN, statuses, _ := fx.counter.snapshot()
	for _, st := range statuses[callB:] {
		if st != http.StatusOK {
			t.Fatalf("%s model tools/call HTTP status = %d, want 200", label, st)
		}
	}
	if callN-callB < 1 {
		t.Fatalf("%s model tools/call delta = %d, want >=1", label, callN-callB)
	}
	return recycleColdTurn{
		rec: rec, capability: capability, initD: initN - initB, listD: listN - listB,
		serversD:  fx.proxyGen.creations() - serversB,
		outBefore: outBefore, inBefore: inBefore,
	}
}

// recycleFakeEffectiveName is the fake's suffixed registration name for
// alias reoffered with bearer tok (sha256 of the Authorization value).
func recycleFakeEffectiveName(alias, tok string) string {
	sum := sha256.Sum256([]byte("Bearer " + tok))
	return alias + "_" + hex.EncodeToString(sum[:])[:8]
}

func TestAgyWorkerRecycleColdDiscoveryRotation(t *testing.T) {
	fx := newRecycleFakeFixture(t, recycleFakeProbeFails)
	val1 := "RECYCLE-ROT-1-" + randRecycleHex(t, 4)
	val2 := "RECYCLE-ROT-2-" + randRecycleHex(t, 4)
	val3 := "RECYCLE-ROT-3-" + randRecycleHex(t, 4)
	fx.probes = []string{val1, val2, val3}
	fx.stages.mark("spawn")

	// Turn 1: cold runner, failed pre-launch probe, cutover off.
	replyID := recycleSpawn(t, fx, recyclePrompt("rotate1.txt", val1, ""))
	fx.replyID = replyID
	alias := expectedRecycleAlias(replyID)
	rec1 := recycleWaitLaunched(t, fx, replyID, "turn 1 launch record")
	tok1, pid1, wsKey := rec1.MCPToken, rec1.HostPID, rec1.WSKey
	if wsKey == "" {
		t.Fatal("worker record has no session key")
	}
	if n := recycleFakeVersionCalls(t, fx); n < 1 {
		t.Fatalf("fake agy --version calls before turn 1 launch = %d, want >=1 (the failed pre-launch probe)", n)
	}
	done1 := recycleWaitTurn(t, fx, replyID, "turn 1 completion", nil)
	cap1 := recycleLiveCapability(t, fx, replyID, tok1, "turn 1")
	if recycleCutoverOn(rec1) || done1.ExecCutoverHolder != "" {
		t.Fatal("cold turn 1 started under the exec cutover; want native tools after a failed pre-launch probe and before any reported harness version")
	}
	sid := done1.SessionID
	if sid == "" {
		t.Fatal("turn 1 settled without a session id")
	}
	fx.sid = sid
	recycleWaitFile(t, fx, "rotate1.txt", val1, "turn 1 written file")
	recycleWaitProbe(t, fx, 0, sid, val1, "turn 1 physical inbound text")
	init1, list1, _, statuses1, _ := fx.counter.snapshot()
	if init1 != 1 || list1 != 1 || len(statuses1) < 1 {
		t.Fatalf("turn 1 proxy initialize=%d tools/list=%d tools/call=%d, want 1/1/>=1", init1, list1, len(statuses1))
	}
	recycleAssertServerCreations(t, fx, "turn 1", 1)
	_, void1 := recycleBindingVoid(t, fx, tok1)

	// Idle park retains the cold bearer.
	recycleWaitParked(t, fx, replyID, tok1, "turn 1 idle park")
	recycleWaitSessionClose(t, fx, 0, sid, "turn 1 physical session/close")
	if _, voidPark := recycleBindingVoid(t, fx, tok1); voidPark != void1 {
		t.Fatal("parked MCP entry is not the turn 1 live entry")
	}
	fx.stages.mark("parked1")

	// Turn 2: the reported version turns the cutover on, a static policy
	// change: a fresh bearer, one new server and handshake, and a call
	// through the fake's latest (double-hash) registration.
	_, fx.turn2In = fx.physObs.offsets()
	fx.turn2Set = true
	turn2 := recycleDeliverTurn(t, fx, replyID, sid, wsKey, "rotate2.txt", val2, "turn 2", done1.LastTurn.Mark)
	fx.stages.mark("turn2_done")
	tok2 := turn2.rec.MCPToken
	if tok2 == tok1 {
		t.Fatal("turn 2 MCP token retained; want a fresh bearer after the cutover policy change")
	}
	if turn2.rec.HostPID != pid1 || turn2.rec.SessionID != sid || turn2.capability == cap1 || turn2.rec.HolderID == rec1.HolderID {
		t.Fatalf("turn 2 same_pid=%t same_session=%t fresh_capability=%t new_holder=%t, want all true", turn2.rec.HostPID == pid1, turn2.rec.SessionID == sid, turn2.capability != cap1, turn2.rec.HolderID != rec1.HolderID)
	}
	if starts := fx.starter.starts(); len(starts) != 1 || starts[0] != pid1 {
		t.Fatalf("physical starts after turn 2 = %s, want exactly [%d]", recycleFormatInts(starts), pid1)
	}
	if _, _, ok := fx.runner.ResolveMCPToken(tok1); ok {
		t.Fatal("old bearer still resolves after rotation; want it void")
	}
	select {
	case <-void1:
	default:
		t.Fatal("old bearer's void channel is still open after rotation")
	}
	if code, _ := newExternalWorkerMCPClient(t, fx.mcpURL(), tok1).post(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`); code != http.StatusUnauthorized {
		t.Fatalf("old bearer /mcp request = %d, want 401", code)
	}
	if turn2.serversD != 1 || turn2.initD != 1 || turn2.listD != 1 {
		t.Fatalf("turn 2 server_creations=%d initialize=%d tools/list=%d, want exactly one extra each", turn2.serversD, turn2.initD, turn2.listD)
	}
	recycleAssertServerCreations(t, fx, "turn 2 old-bearer probe", 2)
	effective := recycleFakeEffectiveName(alias, tok2)
	physOut, physIn := fx.physObs.snapshot()
	assertRecycleOutboundAlias(t, physOut[turn2.outBefore:], "session/resume", fx.proxyMCPURL(), alias)
	recycleAssertInboundServer(t, physIn[turn2.inBefore:], sid, effective, "turn 2")
	_, void2 := recycleBindingVoid(t, fx, tok2)

	// Idle park again retains the cutover bearer.
	recycleWaitParked(t, fx, replyID, tok2, "turn 2 idle park")
	recycleWaitSessionClose(t, fx, turn2.outBefore, sid, "turn 2 physical session/close")
	fx.stages.mark("parked2")

	// Turn 3: cutover stays on, the same bearer, no new server/handshake.
	turn3 := recycleDeliverTurn(t, fx, replyID, sid, wsKey, "rotate3.txt", val3, "turn 3", turn2.rec.LastTurn.Mark)
	fx.stages.mark("turn3_done")
	if turn3.rec.MCPToken != tok2 {
		t.Fatal("turn 3 MCP token rotated; want the retained cutover bearer")
	}
	if turn3.rec.HostPID != pid1 || turn3.rec.SessionID != sid || turn3.capability == turn2.capability || turn3.rec.HolderID == turn2.rec.HolderID {
		t.Fatalf("turn 3 same_pid=%t same_session=%t fresh_capability=%t new_holder=%t, want all true", turn3.rec.HostPID == pid1, turn3.rec.SessionID == sid, turn3.capability != turn2.capability, turn3.rec.HolderID != turn2.rec.HolderID)
	}
	if starts := fx.starter.starts(); len(starts) != 1 || starts[0] != pid1 {
		t.Fatalf("physical starts after turn 3 = %s, want exactly [%d]", recycleFormatInts(starts), pid1)
	}
	if turn3.serversD != 0 || turn3.initD != 0 || turn3.listD != 0 {
		t.Fatalf("turn 3 server_creations=%d initialize=%d tools/list=%d, want zero", turn3.serversD, turn3.initD, turn3.listD)
	}
	if _, void3 := recycleBindingVoid(t, fx, tok2); void3 != void2 {
		t.Fatal("turn 3 MCP entry is not the turn 2 live entry")
	}
	physOut, physIn = fx.physObs.snapshot()
	assertRecycleOutboundAlias(t, physOut[turn3.outBefore:], "session/resume", fx.proxyMCPURL(), alias)
	recycleAssertInboundServer(t, physIn[turn3.inBefore:], sid, effective, "turn 3")

	t.Logf("recycle cold rotation probe=failed turn1 cutover=false turn2 cutover=true token_rotated=true old_void=true server_delta=%d handshake=%d/%d turn3 cutover=true token_same=true server_delta=%d handshake=%d/%d pid_same=true",
		turn2.serversD, turn2.initD, turn2.listD, turn3.serversD, turn3.initD, turn3.listD)

	// No credential material in wire evidence or shard diagnostics.
	secretText := fmt.Sprintf("%+v %+v", physOut, physIn) + fx.diag.String()
	for i, secret := range []string{tok1, tok2, cap1, turn2.capability, turn3.capability, wsKey, rec1.Capability, turn2.rec.Capability, turn3.rec.Capability} {
		if secret != "" && strings.Contains(secretText, secret) {
			t.Fatalf("wire/diagnostic evidence leaked credential #%d", i)
		}
	}
}

func TestAgyWorkerRecycleVerifiedColdRetention(t *testing.T) {
	fx := newRecycleFakeFixture(t, recycleFakeProbeVerified)
	val1 := "RECYCLE-VER-1-" + randRecycleHex(t, 4)
	val2 := "RECYCLE-VER-2-" + randRecycleHex(t, 4)
	fx.probes = []string{val1, val2}
	fx.stages.mark("spawn")

	// Turn 1: cold runner, verified pre-launch probe, cutover on at once.
	replyID := recycleSpawn(t, fx, recyclePrompt("verified1.txt", val1, ""))
	fx.replyID = replyID
	alias := expectedRecycleAlias(replyID)
	rec1 := recycleWaitLaunched(t, fx, replyID, "turn 1 launch record")
	tok1, pid1, wsKey := rec1.MCPToken, rec1.HostPID, rec1.WSKey
	if wsKey == "" {
		t.Fatal("worker record has no session key")
	}
	if n := recycleFakeVersionCalls(t, fx); n < 1 {
		t.Fatalf("fake agy --version calls before turn 1 launch = %d, want >=1 (the verified pre-launch probe)", n)
	}
	done1 := recycleWaitTurn(t, fx, replyID, "turn 1 completion", nil)
	cap1 := recycleLiveCapability(t, fx, replyID, tok1, "turn 1")
	if !recycleCutoverOn(rec1) || !recycleCutoverOn(done1) {
		t.Fatalf("cold turn 1 exec cutover launch=%t settled=%t, want on from the verified pre-launch probe", recycleCutoverOn(rec1), recycleCutoverOn(done1))
	}
	if done1.LastTurn == nil {
		t.Fatal("turn 1 finished without a settled turn")
	}
	sid := done1.SessionID
	if sid == "" {
		t.Fatal("turn 1 settled without a session id")
	}
	fx.sid = sid
	recycleWaitFile(t, fx, "verified1.txt", val1, "turn 1 written file")
	recycleWaitProbe(t, fx, 0, sid, val1, "turn 1 physical inbound text")
	init1, list1, _, statuses1, _ := fx.counter.snapshot()
	if init1 != 1 || list1 != 1 || len(statuses1) < 1 {
		t.Fatalf("turn 1 proxy initialize=%d tools/list=%d tools/call=%d, want 1/1/>=1", init1, list1, len(statuses1))
	}
	recycleAssertServerCreations(t, fx, "turn 1", 1)
	_, void1 := recycleBindingVoid(t, fx, tok1)

	// Idle park retains the cutover bearer.
	recycleWaitParked(t, fx, replyID, tok1, "turn 1 idle park")
	recycleWaitSessionClose(t, fx, 0, sid, "turn 1 physical session/close")
	if _, voidPark := recycleBindingVoid(t, fx, tok1); voidPark != void1 {
		t.Fatal("parked MCP entry is not the turn 1 live entry")
	}
	if code := recycleCapProbe(t, fx, cap1); code != http.StatusUnauthorized {
		t.Fatalf("parked old capability probe = %d, want 401", code)
	}
	fx.stages.mark("parked1")

	// Turn 2: cutover stays on, the same bearer, no new server/handshake,
	// and the fake keeps the exact single-hash registration.
	_, fx.turn2In = fx.physObs.offsets()
	fx.turn2Set = true
	turn2 := recycleDeliverTurn(t, fx, replyID, sid, wsKey, "verified2.txt", val2, "turn 2", done1.LastTurn.Mark)
	fx.stages.mark("turn2_done")
	if turn2.rec.MCPToken != tok1 {
		t.Fatal("turn 2 MCP token rotated; want the retained verified-cold bearer")
	}
	if turn2.rec.HostPID != pid1 || turn2.rec.SessionID != sid || turn2.capability == cap1 || turn2.rec.HolderID == rec1.HolderID {
		t.Fatalf("turn 2 same_pid=%t same_session=%t fresh_capability=%t new_holder=%t, want all true", turn2.rec.HostPID == pid1, turn2.rec.SessionID == sid, turn2.capability != cap1, turn2.rec.HolderID != rec1.HolderID)
	}
	if starts := fx.starter.starts(); len(starts) != 1 || starts[0] != pid1 {
		t.Fatalf("physical starts after turn 2 = %s, want exactly [%d]", recycleFormatInts(starts), pid1)
	}
	if turn2.serversD != 0 || turn2.initD != 0 || turn2.listD != 0 {
		t.Fatalf("turn 2 server_creations=%d initialize=%d tools/list=%d, want zero", turn2.serversD, turn2.initD, turn2.listD)
	}
	recycleAssertServerCreations(t, fx, "turn 2", 1)
	if _, void2 := recycleBindingVoid(t, fx, tok1); void2 != void1 {
		t.Fatal("turn 2 MCP entry is not the turn 1 live entry")
	}
	physOut, physIn := fx.physObs.snapshot()
	assertRecycleOutboundAlias(t, physOut[:turn2.outBefore], "session/new", fx.proxyMCPURL(), alias)
	assertRecycleOutboundAlias(t, physOut[turn2.outBefore:], "session/resume", fx.proxyMCPURL(), alias)
	recycleAssertInboundServer(t, physIn[:turn2.inBefore], sid, alias, "turn 1")
	recycleAssertInboundServer(t, physIn[turn2.inBefore:], sid, alias, "turn 2")

	t.Logf("recycle verified cold probe=verified turn1 cutover=true turn2 cutover=true token_same=true server_delta=%d handshake=%d/%d pid_same=true",
		turn2.serversD, turn2.initD, turn2.listD)

	// No credential material in wire evidence or shard diagnostics.
	secretText := fmt.Sprintf("%+v %+v", physOut, physIn) + fx.diag.String()
	for i, secret := range []string{tok1, cap1, turn2.capability, wsKey, rec1.Capability, turn2.rec.Capability} {
		if secret != "" && strings.Contains(secretText, secret) {
			t.Fatalf("wire/diagnostic evidence leaked credential #%d", i)
		}
	}
}
