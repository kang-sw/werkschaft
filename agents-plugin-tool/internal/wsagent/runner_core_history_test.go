package wsagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// coreHistoryClock pins the harness clock near the historical fixture stamps
// so pre-deadline history stays open and wakeable regardless of wall time.
func coreHistoryClock() func() time.Time {
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	return func() time.Time { return at }
}

func fakeParkedWatchCount(m *fakeMail, key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.parked[key])
}

// TestCoreHistoryHistoricalSettledAssociations covers frozen historical
// associations whose record has no closed_at but whose durable registration
// records a stopped host with a recorded exit and no host PID. Startup must
// keep them historical instead of reattaching, registering their token, or
// clearing identity, credentials, or position: non-Pi conversations stay open
// and usable in memory, Pi keeps its retired closed semantics, and real later
// work wakes an open historical conversation under a fresh holder without the
// stale bearer.
func TestCoreHistoryHistoricalSettledAssociations(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"
	proxyURL := endpoint + wsdashboard.ProxyHTTPPath
	stamp := "2026-12-01T12:00:00Z"
	stoppedAt := "2026-12-01T12:01:00Z"
	exitZero, exitSeven, exitThree := 0, 7, 3
	signalFifteen := 15

	type fixtureCase struct {
		id, backend, holder string
		seq                 uint64
		lead                bool
		exitCode            *int
		exitSignal          *int
		reason              string
		sharedHolder        string
		mcpEnv              map[string]string
		mcpURL              string
		unknown             map[string]json.RawMessage
	}
	cases := []fixtureCase{
		{"histcorelead", BackendClaude, "gc-102030405060708090a0b0c0d0e0f001-1", 11, true, &exitZero, nil, "exit", "", map[string]string{"WS_MCP_HARNESS": BackendClaude}, proxyURL, map[string]json.RawMessage{
			"custom_keep":             json.RawMessage(`"core-keep"`),
			legacyKeyReportID:         json.RawMessage(`"core-report"`),
			legacyKeyLastReportedTurn: json.RawMessage(`"core-report"`),
		}},
		{"histcoreworker", BackendClaude, "gc-102030405060708090a0b0c0d0e0f001-2", 21, false, &exitSeven, nil, "exit", "", nil, "", nil},
		{"histsharedlead", BackendClaude, "gs-102030405060708090a0b0c0d0e0f004-1", 31, true, nil, &signalFifteen, "signal", "gs-102030405060708090a0b0c0d0e0f004-1", nil, "", nil},
		{"histsharedworker", BackendClaude, "gs-102030405060708090a0b0c0d0e0f004-2", 41, false, &exitThree, nil, "exit", "", nil, "", nil},
		{"histpilead", BackendPi, "gs-102030405060708090a0b0c0d0e0f005-1", 51, true, &exitZero, nil, "exit", "", nil, "", nil},
	}
	type saved struct {
		id       string
		record   []byte
		reg      []byte
		regValue wsdashboard.Registration
	}
	var savedCases []saved
	for _, c := range cases {
		rec := Record{
			SchemaVersion: 1, ReplyID: c.id, Profile: "fixture", Backend: c.backend,
			Root: h.root, Cwd: h.root, SessionID: "session-" + c.id,
			WSKey: "key-" + c.id, Capability: "cap-" + c.id, MCPToken: "tok-" + c.id,
			MCPHolder: c.holder, MCPEnv: c.mcpEnv, MCPURL: c.mcpURL,
			HolderID: c.holder, HolderSeq: c.seq, Lead: c.lead,
			CreatedAt: stamp, Label: c.id, Listed: true, unknown: c.unknown,
		}
		session := wsdashboard.SessionDir(h.dir, c.id)
		if err := writeRecord(session, rec); err != nil {
			t.Fatal(err)
		}
		reg := wsdashboard.Registration{
			ReplyID: c.id, Project: h.root, Harness: c.backend,
			Agent: !c.lead, Hosted: c.lead, RegisteredAt: stamp, HeartbeatAt: stamp,
			SharedHolderID: c.sharedHolder, HostStopped: true,
			HostExitCode: c.exitCode, HostExitSignal: c.exitSignal,
			HostExitReason: c.reason, HostStoppedAt: stoppedAt,
		}
		if err := wsdashboard.WriteRegistration(h.dir, reg); err != nil {
			t.Fatal(err)
		}
		recordRaw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, c.id), recordFileName))
		if err != nil {
			t.Fatal(err)
		}
		regRaw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, c.id))
		if err != nil {
			t.Fatal(err)
		}
		readReg, err := wsdashboard.ReadRegistrationFresh(h.dir, c.id)
		if err != nil {
			t.Fatal(err)
		}
		savedCases = append(savedCases, saved{c.id, recordRaw, regRaw, readReg})
	}

	// A normal open conversation whose process exited between turns has no
	// holder association left; it must stay open for its later wake/fresh
	// launch instead of being treated as historical.
	const openID = "histopenidle"
	openRec := Record{
		SchemaVersion: 1, ReplyID: openID, Profile: "fixture", Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + openID,
		WSKey: "key-" + openID, CreatedAt: stamp, Label: openID, Listed: true,
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, openID), openRec); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(h.dir, wsdashboard.Registration{
		ReplyID: openID, Project: h.root, Harness: BackendClaude,
		Hosted: true, RegisteredAt: stamp, HeartbeatAt: stamp,
		HostStopped: true, HostExitCode: &exitZero, HostExitReason: "exit", HostStoppedAt: stoppedAt,
	}); err != nil {
		t.Fatal(err)
	}

	// An unresolved association without a durable exit must remain on the
	// genuine recovery path.
	const unresolvedID = "histunresolved"
	unresolvedRec := Record{
		SchemaVersion: 1, ReplyID: unresolvedID, Profile: "fixture", Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + unresolvedID,
		WSKey: "key-" + unresolvedID, Capability: "cap-" + unresolvedID, MCPToken: "tok-" + unresolvedID,
		MCPHolder: "gs-102030405060708090a0b0c0d0e0f003-2",
		HolderID:  "gs-102030405060708090a0b0c0d0e0f003-2", HolderSeq: 61, Lead: true,
		CreatedAt: stamp, Label: unresolvedID, Listed: true, TurnOpen: true,
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, unresolvedID), unresolvedRec); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(h.dir, wsdashboard.Registration{
		ReplyID: unresolvedID, Project: h.root, Harness: BackendClaude,
		Hosted: true, RegisteredAt: stamp, HeartbeatAt: stamp,
	}); err != nil {
		t.Fatal(err)
	}

	// The holder inventory is a production-style complete empty listing.
	h.startAt(endpoint)
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	for i := range cases {
		s := savedCases[i]
		if h.runner.convKnown(s.id) != nil {
			t.Fatalf("historical %s has a resident conversation", s.id)
		}
		st, err := h.runner.Get(s.id)
		if err != nil {
			t.Fatalf("historical %s state err=%v", s.id, err)
		}
		if cases[i].backend == BackendPi {
			if st.Status != StatusClosed {
				t.Fatalf("retired Pi historical %s state = %+v, want closed history", s.id, st)
			}
		} else if st.Status != StatusIdle || st.Process {
			t.Fatalf("historical %s state = %+v, want open processless history", s.id, st)
		}
		rec, ok := h.runner.RecordByReplyID(s.id)
		if !ok {
			t.Fatalf("historical %s record missing", s.id)
		}
		if got, want := rec.historicalAssociation, cases[i].backend != BackendPi; got != want {
			t.Fatalf("historical %s marker = %v, want %v", s.id, got, want)
		}
		wantHolder := cases[i].holder
		if rec.HolderID != wantHolder || rec.HolderSeq != cases[i].seq || rec.HostPID != 0 ||
			rec.SessionID != "session-"+s.id || rec.WSKey != "key-"+s.id ||
			rec.Capability != "cap-"+s.id || rec.MCPToken != "tok-"+s.id ||
			rec.MCPHolder != wantHolder || rec.ClosedAt != "" {
			t.Fatalf("historical %s identity/credentials/position changed: %+v", s.id, rec)
		}
		recordRaw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, s.id), recordFileName))
		if err != nil || !bytes.Equal(recordRaw, s.record) {
			t.Fatalf("historical %s record file changed: err=%v", s.id, err)
		}
		regRaw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, s.id))
		if err != nil || !bytes.Equal(regRaw, s.reg) {
			t.Fatalf("historical %s registration file changed: err=%v", s.id, err)
		}
		reg, err := wsdashboard.ReadRegistrationFresh(h.dir, s.id)
		if err != nil || !reflect.DeepEqual(reg, s.regValue) {
			t.Fatalf("historical %s registration changed: got %+v want %+v err=%v", s.id, reg, s.regValue, err)
		}
		h.runner.mu.Lock()
		_, pending := h.runner.mcpPendingByID[s.id]
		active := h.runner.mcpTokenOf[s.id] != ""
		h.runner.mu.Unlock()
		if pending || active {
			t.Fatalf("historical %s secret is active: pending=%v active=%v", s.id, pending, active)
		}
		if _, _, ok := h.runner.ResolveMCPToken("tok-" + s.id); ok {
			t.Fatalf("historical %s token resolves", s.id)
		}
		if cases[i].backend != BackendPi {
			wstestutil.Wait(t, "historical parked mail watch installed", func() (bool, string) {
				return fakeParkedWatchCount(h.mail, "key-"+s.id) > 0, fmt.Sprintf("parked watches for %s absent", s.id)
			})
		}
		if s.id == "histcorelead" {
			if _, ok := rec.unknown[legacyKeyReportID]; !ok {
				t.Fatal("settled historical lead lost retained legacy bookkeeping key")
			}
			if _, ok := rec.unknown[legacyKeyLastReportedTurn]; !ok {
				t.Fatal("settled historical lead lost retained legacy turn key")
			}
			if string(rec.unknown["custom_keep"]) != `"core-keep"` {
				t.Fatalf("settled historical lead unknown key = %s", rec.unknown["custom_keep"])
			}
		}
	}
	if h.holders.opCount("launch") != 0 || h.holders.opCount("spawn") != 0 {
		t.Fatalf("historical associations started processes: %v", h.holders.opList())
	}

	if c := h.runner.resident(openID); c == nil {
		t.Fatal("normal idle open conversation was not resident")
	}
	if st, err := h.runner.Get(openID); err != nil || st.Status == StatusClosed {
		t.Fatalf("normal idle open conversation state = %+v, err=%v", st, err)
	}
	if h.runner.convKnown(unresolvedID) == nil {
		t.Fatal("unresolved association did not enter recovery")
	}
	if st, err := h.runner.Get(unresolvedID); err != nil || st.Status == StatusClosed {
		t.Fatalf("unresolved association state = %+v, err=%v, want open recovery", st, err)
	}

	// Real later work wakes a historical open conversation fresh: no stale
	// holder attach, no startup launch, a fresh holder ID, and the old bearer
	// is never activated or passed to the new process.
	wakeHistorical := func(id string, launchIndex int) {
		t.Helper()
		oldToken := "tok-" + id
		var oldHolder string
		for i := range cases {
			if cases[i].id == id {
				oldHolder = cases[i].holder
			}
		}
		if oldHolder == "" {
			t.Fatalf("no fixture case %s", id)
		}
		if _, err := h.runner.Send(id, "wake historical"); err != nil {
			t.Fatalf("wake %s: %v", id, err)
		}
		var freshHolder string
		wstestutil.Wait(t, "historical fresh holder", func() (bool, string) {
			rec, err := h.readRecord(id)
			if err != nil {
				return false, err.Error()
			}
			freshHolder = rec.HolderID
			return rec.HolderID != "" && rec.HolderID != oldHolder && rec.HostPID != 0 && h.holders.opCount("launch") == launchIndex,
				"record=" + rec.HolderID + " pid=" + strconv.Itoa(rec.HostPID) + " ops=" + strings.Join(h.holders.opList(), ",")
		})
		if slices.Contains(h.holders.opList(), "stop "+oldHolder) || slices.Contains(h.holders.opList(), "spawn "+oldHolder) {
			t.Fatalf("historical %s stale holder touched: %v", id, h.holders.opList())
		}
		if !slices.Contains(h.holders.opList(), "launch "+freshHolder) {
			t.Fatalf("historical %s fresh holder not launched: %v", id, h.holders.opList())
		}
		h.quiesce(id)
		wstestutil.Wait(t, "historical fresh turn", func() (bool, string) {
			got := h.userInputs(freshHolder)
			return slices.Equal(got, h.envelopes("wake historical")), strings.Join(got, " | ")
		})
		rec, ok := h.runner.RecordByReplyID(id)
		if !ok || rec.HolderID != freshHolder || rec.MCPToken == oldToken {
			t.Fatalf("historical %s fresh record = %+v, ok=%v", id, rec, ok)
		}
		if _, _, ok := h.runner.ResolveMCPToken(oldToken); ok {
			t.Fatalf("historical %s stale bearer is active", id)
		}
		spec := h.holders.spawned(freshHolder)
		for k, v := range spec.Env {
			if strings.Contains(k, oldToken) || strings.Contains(v, oldToken) {
				t.Fatalf("historical %s passed stale bearer in %s=%s", id, k, v)
			}
		}
		for _, arg := range spec.Argv {
			if strings.Contains(arg, oldToken) {
				t.Fatalf("historical %s passed stale bearer in %q", id, arg)
			}
		}
		if st := h.state(id); st.Status == StatusClosed || !st.Process {
			t.Fatalf("historical %s fresh state = %+v", id, st)
		}
	}
	wakeHistorical("histcorelead", 1)
	wakeHistorical("histsharedlead", 2)
}

// TestCoreHistoryHistoricalParentProtectsHeldChildOrphansAtStart covers an
// open historical non-Pi parent that still owns a genuine held child. Startup
// must see the historical parent as reachable and staying when it drains legacy
// child mail, checks expiry, and selects orphans, while never mutating or
// persisting the historical parent itself. The held child keeps its holder
// ownership, its legacy report reaches the parent's mailbox, and real fresh
// work later wakes the idle historical parent under a fresh holder.
func TestCoreHistoryHistoricalParentProtectsHeldChildOrphansAtStart(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	const endpoint = "http://127.0.0.1:1"
	proxyURL := endpoint + wsdashboard.ProxyHTTPPath
	stamp := "2026-12-01T12:00:00Z"
	stoppedAt := "2026-12-01T12:01:00Z"
	exitZero := 0

	const parentID = "histparent"
	const childID = "histheldchild"
	const oldHolder = "gc-102030405060708090a0b0c0d0e0f010-1"
	holderID := h.holders.add(holderSession{
		Kind: holderKindAgentWorker, Backend: BackendClaude,
		ReplyID: childID, ParentReplyID: parentID, Cwd: h.root,
		Capability: capabilityHash("cap-" + childID),
	})
	h.holders.mu.Lock()
	pid := h.holders.holders[holderID].pid
	h.holders.mu.Unlock()

	parentRec := Record{
		SchemaVersion: 1, ReplyID: parentID, Profile: "fixture", Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + parentID,
		WSKey: "key-" + parentID, Capability: "cap-" + parentID, MCPToken: "tok-" + parentID,
		MCPHolder: oldHolder, MCPEnv: map[string]string{"WS_MCP_HARNESS": BackendClaude}, MCPURL: proxyURL,
		HolderID: oldHolder, HolderSeq: 11, Lead: true,
		CreatedAt: stamp, Label: parentID, Listed: true,
		unknown: map[string]json.RawMessage{
			"custom_keep":             json.RawMessage(`"parent-keep"`),
			legacyKeyReportID:         json.RawMessage(`"parent-report"`),
			legacyKeyLastReportedTurn: json.RawMessage(`"parent-report"`),
		},
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, parentID), parentRec); err != nil {
		t.Fatal(err)
	}
	parentReg := wsdashboard.Registration{
		ReplyID: parentID, Project: h.root, Harness: BackendClaude,
		Hosted: true, RegisteredAt: stamp, HeartbeatAt: stamp,
		HostStopped: true, HostExitCode: &exitZero, HostExitReason: "exit", HostStoppedAt: stoppedAt,
	}
	if err := wsdashboard.WriteRegistration(h.dir, parentReg); err != nil {
		t.Fatal(err)
	}

	childRec := Record{
		SchemaVersion: 1, ReplyID: childID, Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + childID,
		WSKey: "key-" + childID, Capability: "cap-" + childID,
		HolderID: holderID, HostPID: pid, HolderSeq: 7, Lead: false,
		// The report belongs to the prior turn. Keep the next send in flight
		// so replay cannot put a finished, idle child to sleep.
		TurnOpen: true, Sends: 1,
		Parent:    &ParentRef{Kind: ParentConversation, ReplyID: parentID},
		CreatedAt: stamp, Label: childID, Listed: true,
		unknown: map[string]json.RawMessage{
			legacyKeyPendingReports:   json.RawMessage(`[{"id":"r-child","result":{"status":"done","message":"child legacy report"}}]`),
			legacyKeyReportID:         json.RawMessage(`"r-child"`),
			legacyKeyLastReportedTurn: json.RawMessage(`"previous"`),
			"custom_keep":             json.RawMessage(`"child-keep"`),
		},
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, childID), childRec); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(h.dir, wsdashboard.Registration{
		ReplyID: childID, Project: h.root, Harness: BackendClaude,
		Agent: true, ParentReplyID: parentID, RegisteredAt: stamp, HeartbeatAt: stamp,
	}); err != nil {
		t.Fatal(err)
	}

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	// The drained child report is real mailbox work: it wakes the idle
	// historical parent automatically, with no explicit Send to the parent.
	// The parent record's retained legacy bookkeeping keys are covered by the
	// settled-idle byte-preservation case above.

	// The genuine held child was not closed as an orphan and kept ownership.
	var childNow Record
	wstestutil.Wait(t, "held child keeps ownership", func() (bool, string) {
		if h.runner.resident(childID) == nil {
			return false, "child not resident"
		}
		var err error
		childNow, err = h.readRecord(childID)
		if err != nil {
			return false, err.Error()
		}
		return childNow.ClosedAt == "" && childNow.HolderID == holderID && childNow.HostPID == pid, fmt.Sprintf("rec=%+v", childNow)
	})
	if _, ok := childNow.unknown[legacyKeyPendingReports]; ok {
		t.Fatalf("held child retained legacy pending report: %v", childNow.unknown)
	}
	if string(childNow.unknown["custom_keep"]) != `"child-keep"` {
		t.Fatalf("held child unknown key = %s", childNow.unknown["custom_keep"])
	}
	h.quiesce(childID)
	if slices.Contains(h.holders.opList(), "stop "+holderID) || slices.Contains(h.holders.opList(), "spawn "+holderID) {
		t.Fatalf("held child's holder touched: %v", h.holders.opList())
	}

	// The child's legacy report was published once to the historical parent.
	mails := got.list()
	foundReport := false
	for _, m := range mails {
		if m.recipient == parentID && strings.Contains(m.env.Content, "child legacy report") {
			foundReport = true
		}
	}
	if !foundReport {
		t.Fatalf("drained child mail missing: %+v", mails)
	}

	// The pending child report alone wakes the historical parent fresh under
	// a new holder without touching the stale one or activating its bearer.
	var freshHolder string
	wstestutil.Wait(t, "historical parent fresh holder", func() (bool, string) {
		rec, err := h.readRecord(parentID)
		if err != nil {
			return false, err.Error()
		}
		freshHolder = rec.HolderID
		return rec.HolderID != "" && rec.HolderID != oldHolder && rec.HostPID != 0, fmt.Sprintf("rec=%+v", rec)
	})
	if slices.Contains(h.holders.opList(), "stop "+oldHolder) || slices.Contains(h.holders.opList(), "spawn "+oldHolder) {
		t.Fatalf("stale historical holder touched: %v", h.holders.opList())
	}
	if !slices.Contains(h.holders.opList(), "launch "+freshHolder) {
		t.Fatalf("historical parent fresh holder not launched: %v", h.holders.opList())
	}
	wstestutil.Wait(t, "historical parent receives legacy child mail", func() (bool, string) {
		inputs := h.userInputs(freshHolder)
		return strings.Contains(strings.Join(inputs, "\n"), "child legacy report"), strings.Join(inputs, " | ")
	})
	if _, _, ok := h.runner.ResolveMCPToken("tok-" + parentID); ok {
		t.Fatal("historical parent stale bearer is active")
	}
	spawn := h.holders.spawned(freshHolder)
	for k, v := range spawn.Env {
		if strings.Contains(k, "tok-"+parentID) || strings.Contains(v, "tok-"+parentID) {
			t.Fatalf("historical parent passed stale bearer in %s=%s", k, v)
		}
	}
	for _, arg := range spawn.Argv {
		if strings.Contains(arg, "tok-"+parentID) {
			t.Fatalf("historical parent passed stale bearer in %q", arg)
		}
	}
	h.quiesce(parentID)
}

// TestCoreHistoryHistoricalParentChildMailOnlyWake covers a settled historical
// parent with no legacy payload: idle startup leaves its durable bytes and
// registration untouched and starts no process, while later mail-only child
// work wakes it fresh under a new holder without an explicit Send and without
// activating the stale bearer.
func TestCoreHistoryHistoricalParentChildMailOnlyWake(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	const endpoint = "http://127.0.0.1:1"
	proxyURL := endpoint + wsdashboard.ProxyHTTPPath
	stamp := "2026-12-01T12:00:00Z"
	stoppedAt := "2026-12-01T12:01:00Z"
	exitZero := 0

	const parentID = "histmailparent"
	const oldHolder = "gc-102030405060708090a0b0c0d0e0f020-1"
	parentRec := Record{
		SchemaVersion: 1, ReplyID: parentID, Profile: "fixture", Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + parentID,
		WSKey: "key-" + parentID, Capability: "cap-" + parentID, MCPToken: "tok-" + parentID,
		MCPHolder: oldHolder, MCPEnv: map[string]string{"WS_MCP_HARNESS": BackendClaude}, MCPURL: proxyURL,
		HolderID: oldHolder, HolderSeq: 9, Lead: true,
		CreatedAt: stamp, Label: parentID, Listed: true,
		unknown: map[string]json.RawMessage{"custom_keep": json.RawMessage(`"mail-keep"`)},
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, parentID), parentRec); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(h.dir, wsdashboard.Registration{
		ReplyID: parentID, Project: h.root, Harness: BackendClaude,
		Hosted: true, RegisteredAt: stamp, HeartbeatAt: stamp,
		HostStopped: true, HostExitCode: &exitZero, HostExitReason: "exit", HostStoppedAt: stoppedAt,
	}); err != nil {
		t.Fatal(err)
	}
	parentRecordRaw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, parentID), recordFileName))
	if err != nil {
		t.Fatal(err)
	}
	parentRegRaw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, parentID))
	if err != nil {
		t.Fatal(err)
	}

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	wstestutil.Wait(t, "historical parked mail watch installed", func() (bool, string) {
		return fakeParkedWatchCount(h.mail, "key-"+parentID) > 0, "parked watch absent"
	})
	if h.runner.resident(parentID) != nil {
		t.Fatal("idle historical parent became resident")
	}
	if st, err := h.runner.Get(parentID); err != nil || st.Status != StatusIdle || st.Process {
		t.Fatalf("idle historical parent state = %+v, err=%v", st, err)
	}
	if raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, parentID), recordFileName)); err != nil || !bytes.Equal(raw, parentRecordRaw) {
		t.Fatalf("idle historical parent record changed: err=%v", err)
	}
	if raw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, parentID)); err != nil || !bytes.Equal(raw, parentRegRaw) {
		t.Fatalf("idle historical parent registration changed: err=%v", err)
	}
	if h.holders.opCount("launch") != 0 || h.holders.opCount("spawn") != 0 {
		t.Fatalf("idle historical parent started processes: %v", h.holders.opList())
	}

	// Publish later child mail through the production child-mail route with no
	// explicit Send to the historical parent.
	childRec := Record{
		SchemaVersion: 1, ReplyID: "histlaterchild", Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude,
		Root: h.root, Cwd: h.root, WSKey: "key-histlaterchild",
	}
	if err := h.runner.postChildMail(childRec, ParentRef{Kind: ParentConversation, ReplyID: parentID}, "later child mail"); err != nil {
		t.Fatalf("post later child mail: %v", err)
	}
	var freshHolder string
	wstestutil.Wait(t, "historical parent fresh holder after later mail", func() (bool, string) {
		rec, err := h.readRecord(parentID)
		if err != nil {
			return false, err.Error()
		}
		freshHolder = rec.HolderID
		return rec.HolderID != "" && rec.HolderID != oldHolder && rec.HostPID != 0, fmt.Sprintf("rec=%+v", rec)
	})
	if slices.Contains(h.holders.opList(), "stop "+oldHolder) || slices.Contains(h.holders.opList(), "spawn "+oldHolder) {
		t.Fatalf("stale historical holder touched: %v", h.holders.opList())
	}
	if !slices.Contains(h.holders.opList(), "launch "+freshHolder) {
		t.Fatalf("historical parent fresh holder not launched: %v", h.holders.opList())
	}
	wstestutil.Wait(t, "historical parent receives later child mail", func() (bool, string) {
		inputs := h.userInputs(freshHolder)
		return strings.Contains(strings.Join(inputs, "\n"), "later child mail"), strings.Join(inputs, " | ")
	})
	if _, _, ok := h.runner.ResolveMCPToken("tok-" + parentID); ok {
		t.Fatal("historical parent stale bearer is active")
	}
	spawn := h.holders.spawned(freshHolder)
	for k, v := range spawn.Env {
		if strings.Contains(k, "tok-"+parentID) || strings.Contains(v, "tok-"+parentID) {
			t.Fatalf("historical parent passed stale bearer in %s=%s", k, v)
		}
	}
	for _, arg := range spawn.Argv {
		if strings.Contains(arg, "tok-"+parentID) {
			t.Fatalf("historical parent passed stale bearer in %q", arg)
		}
	}
	h.quiesce(parentID)
}

// TestCoreHistoryStoppedWorkerLegacyReportDeliveredOnceAcrossRestart covers a
// stopped worker with a durable exit registration, a real typed parent edge,
// and undelivered legacy pending_reports/held_turn payload. Startup must
// deliver the payload exactly once to the reachable historical parent, let the
// parent wake automatically from the mailbox work, then keep the now-settled
// worker as historical without stale recovery or redelivery across restart.
func TestCoreHistoryStoppedWorkerLegacyReportDeliveredOnceAcrossRestart(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	const endpoint = "http://127.0.0.1:1"
	proxyURL := endpoint + wsdashboard.ProxyHTTPPath
	stamp := "2026-12-01T12:00:00Z"
	stoppedAt := "2026-12-01T12:01:00Z"
	exitZero := 0

	const parentID = "histstoppedparent"
	const oldParentHolder = "gc-102030405060708090a0b0c0d0e0f030-1"
	const workerID = "histstoppedworker"
	const oldWorkerHolder = "gc-102030405060708090a0b0c0d0e0f030-2"
	parentRec := Record{
		SchemaVersion: 1, ReplyID: parentID, Profile: "fixture", Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + parentID,
		WSKey: "key-" + parentID, Capability: "cap-" + parentID, MCPToken: "tok-" + parentID,
		MCPHolder: oldParentHolder, MCPEnv: map[string]string{"WS_MCP_HARNESS": BackendClaude}, MCPURL: proxyURL,
		HolderID: oldParentHolder, HolderSeq: 11, Lead: true,
		CreatedAt: stamp, Label: parentID, Listed: true,
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, parentID), parentRec); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(h.dir, wsdashboard.Registration{
		ReplyID: parentID, Project: h.root, Harness: BackendClaude,
		Hosted: true, RegisteredAt: stamp, HeartbeatAt: stamp,
		HostStopped: true, HostExitCode: &exitZero, HostExitReason: "exit", HostStoppedAt: stoppedAt,
	}); err != nil {
		t.Fatal(err)
	}

	workerRec := Record{
		SchemaVersion: 1, ReplyID: workerID, Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude,
		Root: h.root, Cwd: h.root, SessionID: "session-" + workerID,
		WSKey: "key-" + workerID, Capability: "cap-" + workerID,
		HolderID: oldWorkerHolder, HostPID: 0, HolderSeq: 7, Lead: false,
		Parent:    &ParentRef{Kind: ParentConversation, ReplyID: parentID},
		CreatedAt: stamp, Label: workerID, Listed: true,
		unknown: map[string]json.RawMessage{
			legacyKeyPendingReports:   json.RawMessage(`[{"id":"r-stopped","result":{"status":"done","message":"stopped legacy report"}}]`),
			legacyKeyHeldTurn:         json.RawMessage(`{"status":"done","message":"stopped held report"}`),
			legacyKeyReportID:         json.RawMessage(`"r-stopped"`),
			legacyKeyLastReportedTurn: json.RawMessage(`"previous"`),
			"custom_keep":             json.RawMessage(`"worker-keep"`),
		},
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, workerID), workerRec); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(h.dir, wsdashboard.Registration{
		ReplyID: workerID, Project: h.root, Harness: BackendClaude,
		Agent: true, ParentReplyID: parentID, RegisteredAt: stamp, HeartbeatAt: stamp,
		HostStopped: true, HostExitCode: &exitZero, HostExitReason: "exit", HostStoppedAt: stoppedAt,
	}); err != nil {
		t.Fatal(err)
	}

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	mails := got.forRecipient(parentID)
	if len(mails) != 2 {
		t.Fatalf("legacy deliveries = %d, want 2: %+v", len(mails), mails)
	}
	var contents []string
	for _, m := range mails {
		contents = append(contents, m.env.Content)
	}
	joined := strings.Join(contents, "\n")
	if !strings.Contains(joined, "stopped legacy report") || !strings.Contains(joined, "stopped held report") {
		t.Fatalf("legacy deliveries = %q, want pending and held reports", joined)
	}

	var freshParentHolder string
	wstestutil.Wait(t, "historical parent fresh holder after stopped worker report", func() (bool, string) {
		rec, err := h.readRecord(parentID)
		if err != nil {
			return false, err.Error()
		}
		freshParentHolder = rec.HolderID
		return rec.HolderID != "" && rec.HolderID != oldParentHolder && rec.HostPID != 0, fmt.Sprintf("rec=%+v", rec)
	})
	wstestutil.Wait(t, "historical parent consumes stopped worker reports", func() (bool, string) {
		inputs := strings.Join(h.userInputs(freshParentHolder), "\n")
		ok := strings.Contains(inputs, "stopped legacy report") && strings.Contains(inputs, "stopped held report")
		return ok, inputs
	})
	if slices.Contains(h.holders.opList(), "stop "+oldParentHolder) || slices.Contains(h.holders.opList(), "spawn "+oldParentHolder) {
		t.Fatalf("stale parent holder touched: %v", h.holders.opList())
	}
	if slices.Contains(h.holders.opList(), "stop "+oldWorkerHolder) || slices.Contains(h.holders.opList(), "spawn "+oldWorkerHolder) || slices.Contains(h.holders.opList(), "launch "+oldWorkerHolder) {
		t.Fatalf("stale stopped worker holder touched: %v", h.holders.opList())
	}

	// The drained worker is now settled historical: payload migrated once,
	// unrelated unknown preserved, and no loop or stale recovery started.
	if h.runner.resident(workerID) != nil {
		t.Fatal("stopped worker became resident after legacy delivery")
	}
	if st, err := h.runner.Get(workerID); err != nil || st.Status != StatusIdle || st.Process {
		t.Fatalf("stopped worker state = %+v, err=%v", st, err)
	}
	workerNow, ok := h.runner.RecordByReplyID(workerID)
	if !ok || !workerNow.historicalAssociation || workerNow.HolderID != oldWorkerHolder || workerNow.ClosedAt != "" {
		t.Fatalf("stopped worker record = %+v (ok=%v), want settled historical", workerNow, ok)
	}
	if hasLegacyChildMailKeys(workerNow.unknown) {
		t.Fatalf("stopped worker retained legacy payload keys: %v", workerNow.unknown)
	}
	if string(workerNow.unknown["custom_keep"]) != `"worker-keep"` {
		t.Fatalf("stopped worker unknown key = %s", workerNow.unknown["custom_keep"])
	}
	workerRawAfterFirst, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, workerID), recordFileName))
	if err != nil {
		t.Fatal(err)
	}

	// Restart: the migrated worker must not redeliver, rewrite, or recover.
	h.restart()
	wstestutil.WaitSignal(t, "restart rejoin", h.runner.rejoined)
	if again := got.forRecipient(parentID); len(again) != 2 {
		t.Fatalf("restart redelivered legacy mail: %d deliveries %+v", len(again), again)
	}
	if raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, workerID), recordFileName)); err != nil || !bytes.Equal(raw, workerRawAfterFirst) {
		t.Fatalf("stopped worker record changed across restart: err=%v", err)
	}
	if h.runner.resident(workerID) != nil {
		t.Fatal("stopped worker became resident after restart")
	}
	if st, err := h.runner.Get(workerID); err != nil || st.Status != StatusIdle || st.Process {
		t.Fatalf("stopped worker restart state = %+v, err=%v", st, err)
	}
	workerAgain, ok := h.runner.RecordByReplyID(workerID)
	if !ok || !workerAgain.historicalAssociation || workerAgain.HolderID != oldWorkerHolder || workerAgain.ClosedAt != "" {
		t.Fatalf("stopped worker restart record = %+v (ok=%v), want settled historical", workerAgain, ok)
	}
	if slices.Contains(h.holders.opList(), "stop "+oldWorkerHolder) || slices.Contains(h.holders.opList(), "spawn "+oldWorkerHolder) || slices.Contains(h.holders.opList(), "launch "+oldWorkerHolder) {
		t.Fatalf("stale stopped worker holder touched after restart: %v", h.holders.opList())
	}
	h.quiesce(parentID)
}

type settledHistoryFixture struct {
	id, backend, holder string
	lead                bool
	record              Record
	recordRaw, regRaw   []byte
	regValue            wsdashboard.Registration
}

func writeSettledHistoryFixture(t *testing.T, h *leadHarness, seq int, id, backend, holder string, lead bool, parent *ParentRef, createdAt, lastActive, stoppedAt string, unknown map[string]json.RawMessage) settledHistoryFixture {
	t.Helper()
	rec := Record{
		SchemaVersion: 1, ReplyID: id, Profile: "fixture", Backend: backend,
		Root: h.root, Cwd: h.root, SessionID: "session-" + id,
		WSKey: "key-" + id, Capability: "cap-" + id, MCPToken: "tok-" + id,
		MCPHolder: holder, MCPEnv: map[string]string{"WS_MCP_HARNESS": backend},
		MCPURL:   "http://127.0.0.1:1" + wsdashboard.ProxyHTTPPath,
		HolderID: holder, HolderSeq: uint64(seq), Lead: lead, Parent: parent,
		CreatedAt: createdAt, LastActiveAt: lastActive, Label: id, Listed: true,
		unknown: unknown,
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
		t.Fatal(err)
	}
	exitZero := 0
	reg := wsdashboard.Registration{
		ReplyID: id, Project: h.root, Harness: backend,
		Agent: !lead, Hosted: lead, RegisteredAt: createdAt, HeartbeatAt: createdAt,
		HostStopped: true, HostExitCode: &exitZero, HostExitReason: "exit", HostStoppedAt: stoppedAt,
	}
	if err := wsdashboard.WriteRegistration(h.dir, reg); err != nil {
		t.Fatal(err)
	}
	recordRaw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, id), recordFileName))
	if err != nil {
		t.Fatal(err)
	}
	regRaw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, id))
	if err != nil {
		t.Fatal(err)
	}
	readReg, err := wsdashboard.ReadRegistrationFresh(h.dir, id)
	if err != nil {
		t.Fatal(err)
	}
	return settledHistoryFixture{id: id, backend: backend, holder: holder, lead: lead, record: rec, recordRaw: recordRaw, regRaw: regRaw, regValue: readReg}
}

func assertSettledHistoryUnchanged(t *testing.T, h *leadHarness, fixtures []settledHistoryFixture) {
	t.Helper()
	for _, f := range fixtures {
		raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, f.id), recordFileName))
		if err != nil || !bytes.Equal(raw, f.recordRaw) {
			t.Fatalf("historical %s record bytes changed: err=%v", f.id, err)
		}
		regRaw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, f.id))
		if err != nil || !bytes.Equal(regRaw, f.regRaw) {
			t.Fatalf("historical %s registration bytes changed: err=%v", f.id, err)
		}
		reg, err := wsdashboard.ReadRegistrationFresh(h.dir, f.id)
		if err != nil || !reflect.DeepEqual(reg, f.regValue) {
			t.Fatalf("historical %s registration changed: got %+v want %+v err=%v", f.id, reg, f.regValue, err)
		}
	}
}

// TestCoreHistoryHistoricalCacheSweepRecall verifies settled historical rows
// keep only lightweight summaries at startup, stay bounded under the closed
// cold cap across sweeps, preserve Parent/LastActiveAt/CreatedAt summary facts,
// hydrate only on explicit single-record recall, and leave retired Pi history
// un-wakeable with durable bytes and registrations unchanged.
func TestCoreHistoryHistoricalCacheSweepRecall(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.opts.closedColdCap = 3
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"
	const stamp = "2026-12-01T12:00:00Z"
	const lastActive = "2026-12-01T12:02:00Z"
	const stoppedAt = "2026-12-01T12:01:00Z"
	parent := ParentRef{Kind: ParentConversation, ReplyID: "histcachelead00"}
	var fixtures []settledHistoryFixture
	for i := 0; i < 8; i++ {
		lead := i < 2
		id := fmt.Sprintf("histcachelead%02d", i)
		var p *ParentRef
		var unknown map[string]json.RawMessage
		if !lead {
			id = fmt.Sprintf("histcacheworker%02d", i-2)
			p = &parent
			unknown = map[string]json.RawMessage{"custom_keep": json.RawMessage(fmt.Sprintf("%q", "keep-"+id))}
		}
		fixtures = append(fixtures, writeSettledHistoryFixture(t, h, i, id, BackendClaude,
			fmt.Sprintf("gc-102030405060708090a0b0c0d0e0f%03d-1", i), lead, p, stamp, lastActive, stoppedAt, unknown))
	}
	var retired []settledHistoryFixture
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("histcacheretired%02d", i)
		retired = append(retired, writeSettledHistoryFixture(t, h, 100+i, id, BackendPi,
			fmt.Sprintf("gs-102030405060708090a0b0c0d0e0f%03d-1", 100+i), true, nil, stamp, lastActive, stoppedAt, nil))
	}
	all := append(slices.Clone(fixtures), retired...)

	h.startAt(endpoint)
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)
	for _, f := range fixtures {
		wstestutil.Wait(t, "historical parked mail watch", func() (bool, string) {
			return fakeParkedWatchCount(h.mail, "key-"+f.id) > 0, "parked watch absent for " + f.id
		})
	}
	if fakeParkedWatchCount(h.mail, "key-"+retired[0].id) != 0 {
		t.Fatal("retired Pi historical association installed a mail watcher")
	}

	h.runner.mu.Lock()
	fullCount, indexCount, coldCount := len(h.runner.closed), len(h.runner.closedIndex), h.runner.closedCold.Len()
	summaries := make(map[string]closedSummary, len(all))
	summaryRecords := make(map[string]Record, len(all))
	for _, f := range all {
		s, ok := h.runner.closedIndex[f.id]
		if !ok {
			h.runner.mu.Unlock()
			t.Fatalf("historical %s missing from closed index", f.id)
		}
		summaries[f.id] = s
		summaryRecords[f.id] = s.record()
	}
	h.runner.mu.Unlock()
	if fullCount != 0 || indexCount != len(all) || coldCount != 0 {
		t.Fatalf("startup history full=%d index=%d cold=%d, want 0/%d/0", fullCount, indexCount, coldCount, len(all))
	}
	for _, f := range fixtures {
		s := summaries[f.id]
		if !s.historical || s.retiredHistory || s.state.Status != StatusIdle {
			t.Fatalf("wakeable historical %s summary = %+v", f.id, s)
		}
	}
	for _, f := range retired {
		s := summaries[f.id]
		if s.historical || !s.retiredHistory || s.state.Status != StatusClosed {
			t.Fatalf("retired Pi historical %s summary = %+v", f.id, s)
		}
	}
	wantCreated, _ := time.Parse(time.RFC3339, stamp)
	wantActive, _ := time.Parse(time.RFC3339, lastActive)
	worker := fixtures[2]
	workerSummary := summaries[worker.id]
	workerRecord := summaryRecords[worker.id]
	if workerSummary.archiveFacts.Parent != parent.ReplyID || !workerSummary.archiveFacts.CreatedAt.Equal(wantCreated) || !workerSummary.archiveFacts.LastActiveAt.Equal(wantActive) ||
		workerRecord.Parent == nil || workerRecord.Parent.ReplyID != parent.ReplyID || workerRecord.CreatedAt != stamp || workerRecord.LastActiveAt != lastActive {
		t.Fatalf("historical worker summary lost expiry identity: facts=%+v record=%+v", workerSummary.archiveFacts, workerRecord)
	}
	if c := h.runner.wakeHistorical(retired[0].id); c != nil {
		t.Fatal("retired Pi historical association woke")
	}
	if _, err := h.runner.Send(retired[0].id, "must refuse"); !errors.Is(err, errPiRetired) {
		t.Fatalf("retired Pi historical Send err=%v, want errPiRetired", err)
	}
	assertSettledHistoryUnchanged(t, h, all)

	for _, f := range fixtures[:6] {
		rec, ok := h.runner.RecordByReplyID(f.id)
		if !ok || rec.ReplyID != f.id || !rec.historicalAssociation || rec.retiredHistory || rec.HolderID != f.holder || rec.ClosedAt != "" {
			t.Fatalf("targeted read %s = %+v, ok=%v", f.id, rec, ok)
		}
		if f.record.unknown != nil && !bytes.Equal(rec.unknown["custom_keep"], f.record.unknown["custom_keep"]) {
			t.Fatalf("targeted read %s unknown=%v want %v", f.id, rec.unknown, f.record.unknown)
		}
		if st, err := h.runner.Get(f.id); err != nil || st.Status != StatusIdle || st.Process {
			t.Fatalf("targeted Get %s state=%+v err=%v", f.id, st, err)
		}
	}
	h.runner.sweepParkedExpiry()
	h.runner.mu.Lock()
	fullAfter, coldAfter := len(h.runner.closed), h.runner.closedCold.Len()
	evictedIdx := -1
	for i, f := range fixtures {
		if _, resident := h.runner.closed[f.id]; resident {
			continue
		}
		if evictedIdx < 0 || (f.lead && !fixtures[evictedIdx].lead) {
			evictedIdx = i
		}
	}
	workerSummaryAfter := h.runner.closedIndex[worker.id]
	h.runner.mu.Unlock()
	if fullAfter > 3 || coldAfter > 3 {
		t.Fatalf("historical cache cap exceeded after sweep: full=%d cold=%d cap=3", fullAfter, coldAfter)
	}
	if evictedIdx < 0 {
		t.Fatal("targeted reads did not leave an evicted historical body to recall")
	}
	if workerSummaryAfter.archiveFacts.Parent != parent.ReplyID || !workerSummaryAfter.archiveFacts.CreatedAt.Equal(wantCreated) || !workerSummaryAfter.archiveFacts.LastActiveAt.Equal(wantActive) {
		t.Fatalf("evicted historical worker summary lost expiry identity: %+v", workerSummaryAfter.archiveFacts)
	}
	evicted := fixtures[evictedIdx]
	if st, err := h.runner.Get(evicted.id); err != nil || st.Status != StatusIdle || st.Process {
		t.Fatalf("recalled historical %s state=%+v err=%v", evicted.id, st, err)
	}
	rec, ok := h.runner.RecordByReplyID(evicted.id)
	if !ok || !rec.historicalAssociation || rec.ReplyID != evicted.id || rec.HolderID != evicted.holder || rec.SessionID != "session-"+evicted.id || rec.ClosedAt != "" {
		t.Fatalf("recalled historical %s record=%+v ok=%v", evicted.id, rec, ok)
	}
	if evicted.record.unknown != nil && !bytes.Equal(rec.unknown["custom_keep"], evicted.record.unknown["custom_keep"]) {
		t.Fatalf("recalled historical %s lost unknown payload: %v", evicted.id, rec.unknown)
	}
	h.runner.sweepParkedExpiry()
	h.runner.mu.Lock()
	if full, cold := len(h.runner.closed), h.runner.closedCold.Len(); full > 3 || cold > 3 {
		h.runner.mu.Unlock()
		t.Fatalf("historical cache cap exceeded after recall sweep: full=%d cold=%d", full, cold)
	}
	h.runner.mu.Unlock()
	if st, err := h.runner.Get(retired[0].id); err != nil || st.Status != StatusClosed || st.Process {
		t.Fatalf("retired Pi historical recall state=%+v err=%v", st, err)
	}
	assertSettledHistoryUnchanged(t, h, all)
}

// TestCoreHistoryHistoricalWatcherWakeEvicted verifies the historical mail
// watcher is installed from lightweight summary identity without pinning full
// records, survives cache eviction of the targeted historical body, and wakes
// it fresh from the durable record under a new holder.
func TestCoreHistoryHistoricalWatcherWakeEvicted(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.opts.closedColdCap = 1
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"
	const stamp = "2026-12-01T12:00:00Z"
	const lastActive = "2026-12-01T12:02:00Z"
	const stoppedAt = "2026-12-01T12:01:00Z"
	target := writeSettledHistoryFixture(t, h, 0, "histwakelead00", BackendClaude,
		"gc-102030405060708090a0b0c0d0e0f900-1", true, nil, stamp, lastActive, stoppedAt, nil)
	var fillers []settledHistoryFixture
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("histwakefill%02d", i)
		fillers = append(fillers, writeSettledHistoryFixture(t, h, i+1, id, BackendClaude,
			fmt.Sprintf("gc-102030405060708090a0b0c0d0e0f%03d-1", 901+i), true, nil, stamp, lastActive, stoppedAt, nil))
	}
	all := append([]settledHistoryFixture{target}, fillers...)

	h.startAt(endpoint)
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)
	wstestutil.Wait(t, "historical watcher installed", func() (bool, string) {
		return fakeParkedWatchCount(h.mail, "key-"+target.id) > 0, "historical watcher absent"
	})
	h.runner.mu.Lock()
	fullAtStart := len(h.runner.closed)
	h.runner.mu.Unlock()
	if fullAtStart != 0 {
		t.Fatalf("historical watchers pinned %d full records at startup", fullAtStart)
	}
	if _, ok := h.runner.RecordByReplyID(target.id); !ok {
		t.Fatal("target historical record could not be read")
	}
	for _, f := range fillers {
		if _, ok := h.runner.RecordByReplyID(f.id); !ok {
			t.Fatalf("filler historical %s could not be read", f.id)
		}
	}
	h.runner.sweepParkedExpiry()
	h.runner.mu.Lock()
	_, resident := h.runner.closed[target.id]
	summary, indexed := h.runner.closedIndex[target.id]
	cold := h.runner.closedCold.Len()
	h.runner.mu.Unlock()
	if resident || !indexed || !summary.historical || cold > 1 {
		t.Fatalf("target historical body not evicted under cap: resident=%v indexed=%v summary=%+v cold=%d", resident, indexed, summary, cold)
	}
	if fakeParkedWatchCount(h.mail, "key-"+target.id) == 0 {
		t.Fatal("historical watcher lost when its body was evicted")
	}
	wantCreated, _ := time.Parse(time.RFC3339, stamp)
	wantActive, _ := time.Parse(time.RFC3339, lastActive)
	if !summary.archiveFacts.CreatedAt.Equal(wantCreated) || !summary.archiveFacts.LastActiveAt.Equal(wantActive) {
		t.Fatalf("evicted historical summary lost expiry identity: %+v", summary.archiveFacts)
	}
	assertSettledHistoryUnchanged(t, h, all)
	starts := h.holders.opCount("launch")
	h.mail.deliverFrom("key-"+target.id, "wake-sender", "wake evicted historical")
	var freshHolder string
	wstestutil.Wait(t, "evicted historical fresh holder", func() (bool, string) {
		rec, err := h.readRecord(target.id)
		if err != nil {
			return false, err.Error()
		}
		freshHolder = rec.HolderID
		return rec.HolderID != "" && rec.HolderID != target.holder && rec.HostPID != 0, fmt.Sprintf("rec=%+v", rec)
	})
	if slices.Contains(h.holders.opList(), "stop "+target.holder) || slices.Contains(h.holders.opList(), "spawn "+target.holder) {
		t.Fatalf("stale historical holder touched on wake: %v", h.holders.opList())
	}
	if !slices.Contains(h.holders.opList(), "launch "+freshHolder) || h.holders.opCount("launch") != starts+1 {
		t.Fatalf("evicted historical wake launches=%v want one fresh launch %s (base %d)", h.holders.opList(), freshHolder, starts)
	}
	wstestutil.Wait(t, "evicted historical mail input", func() (bool, string) {
		inputs := h.userInputs(freshHolder)
		return strings.Contains(strings.Join(inputs, "\n"), "wake evicted historical"), strings.Join(inputs, " | ")
	})
	if _, _, ok := h.runner.ResolveMCPToken("tok-" + target.id); ok {
		t.Fatal("evicted historical stale bearer became active")
	}
	h.quiesce(target.id)
}

// TestCoreHistoryHistoricalWatcherWakeFailedReadRecovers covers the one-shot
// subscription being removed before its callback: a temporarily unreadable cold
// record records a generation-checked retry, the next explicit sweep re-arms
// the watcher, and the still-pending mail then wakes exactly once.
func TestCoreHistoryHistoricalWatcherWakeFailedReadRecovers(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.opts.closedColdCap = 1
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"
	const stamp = "2026-12-01T12:00:00Z"
	const lastActive = "2026-12-01T12:02:00Z"
	const stoppedAt = "2026-12-01T12:01:00Z"
	target := writeSettledHistoryFixture(t, h, 0, "histrecover00", BackendClaude,
		"gc-102030405060708090a0b0c0d0e0f940-1", true, nil, stamp, lastActive, stoppedAt, nil)

	h.startAt(endpoint)
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)
	key := "key-" + target.id
	wstestutil.Wait(t, "historical watcher installed", func() (bool, string) {
		return fakeParkedWatchCount(h.mail, key) > 0, "historical watcher absent"
	})
	h.runner.mu.Lock()
	resident := len(h.runner.closed)
	h.runner.mu.Unlock()
	if resident != 0 {
		t.Fatalf("target body started resident: %d", resident)
	}

	recordFile := recordPath(wsdashboard.SessionDir(h.dir, target.id))
	if err := os.WriteFile(recordFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.mail.deliverFrom(key, "wake-sender", "wake after read failure")
	wstestutil.Wait(t, "failed wake scheduled retry", func() (bool, string) {
		h.runner.mu.Lock()
		defer h.runner.mu.Unlock()
		entry, ok := h.runner.historicalWatchRetry[target.id]
		return ok && entry.failures == 1, fmt.Sprintf("entry=%+v ok=%v", entry, ok)
	})
	if fakeParkedWatchCount(h.mail, key) != 0 {
		t.Fatal("one-shot watcher still present after firing")
	}

	if err := os.WriteFile(recordFile, target.recordRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	starts := h.holders.opCount("launch")
	h.runner.sweepParkedExpiry()
	var freshHolder string
	wstestutil.Wait(t, "recovered historical fresh holder", func() (bool, string) {
		rec, err := h.readRecord(target.id)
		if err != nil {
			return false, err.Error()
		}
		freshHolder = rec.HolderID
		return rec.HolderID != "" && rec.HolderID != target.holder && rec.HostPID != 0, fmt.Sprintf("rec=%+v", rec)
	})
	if slices.Contains(h.holders.opList(), "stop "+target.holder) || slices.Contains(h.holders.opList(), "spawn "+target.holder) {
		t.Fatalf("stale historical holder touched on recovery: %v", h.holders.opList())
	}
	if !slices.Contains(h.holders.opList(), "launch "+freshHolder) || h.holders.opCount("launch") != starts+1 {
		t.Fatalf("recovered historical launches=%v want one fresh launch %s (base %d)", h.holders.opList(), freshHolder, starts)
	}
	wstestutil.Wait(t, "recovered historical mail input", func() (bool, string) {
		inputs := h.userInputs(freshHolder)
		return strings.Contains(strings.Join(inputs, "\n"), "wake after read failure"), strings.Join(inputs, " | ")
	})
	h.runner.sweepParkedExpiry()
	if h.holders.opCount("launch") != starts+1 {
		t.Fatalf("extra sweep duplicated wake launches: %v", h.holders.opList())
	}
	h.runner.mu.Lock()
	pending := len(h.runner.historicalWatchRetry)
	h.runner.mu.Unlock()
	if pending != 0 {
		t.Fatalf("recovered watcher left pending retries: %d", pending)
	}
	h.quiesce(target.id)
}

// TestCoreHistoryHistoricalWatcherRetryBoundedAndClosedIgnored verifies the
// bounded retry budget for permanently failing IO and cleanup when a history
// row is dropped before its pending retry can be re-armed.
func TestCoreHistoryHistoricalWatcherRetryBoundedAndClosedIgnored(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.opts.closedColdCap = 1
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"
	const stamp = "2026-12-01T12:00:00Z"
	const lastActive = "2026-12-01T12:02:00Z"
	const stoppedAt = "2026-12-01T12:01:00Z"
	bounded := writeSettledHistoryFixture(t, h, 0, "histbounded00", BackendClaude,
		"gc-102030405060708090a0b0c0d0e0f941-1", true, nil, stamp, lastActive, stoppedAt, nil)
	dropped := writeSettledHistoryFixture(t, h, 1, "histdropped00", BackendClaude,
		"gc-102030405060708090a0b0c0d0e0f942-1", true, nil, stamp, lastActive, stoppedAt, nil)

	h.startAt(endpoint)
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)
	for _, f := range []settledHistoryFixture{bounded, dropped} {
		key := "key-" + f.id
		wstestutil.Wait(t, "historical watcher installed", func() (bool, string) {
			return fakeParkedWatchCount(h.mail, key) > 0, "historical watcher absent for " + f.id
		})
	}

	for _, f := range []settledHistoryFixture{bounded, dropped} {
		recordFile := recordPath(wsdashboard.SessionDir(h.dir, f.id))
		if err := os.WriteFile(recordFile, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.mail.deliverFrom("key-"+f.id, "wake-sender", "failing mail "+f.id)
		wstestutil.Wait(t, "failed wake scheduled retry", func() (bool, string) {
			h.runner.mu.Lock()
			defer h.runner.mu.Unlock()
			entry, ok := h.runner.historicalWatchRetry[f.id]
			return ok && entry.failures == 1, fmt.Sprintf("entry=%+v ok=%v", entry, ok)
		})
	}
	if !h.runner.ForgetClosed(dropped.id) {
		t.Fatal("dropped historical row refused forget")
	}
	h.runner.mu.Lock()
	_, droppedPresent := h.runner.historicalWatchRetry[dropped.id]
	h.runner.mu.Unlock()
	if droppedPresent {
		t.Fatal("forget left a pending historical watcher retry")
	}

	for failures := 2; failures <= 3; failures++ {
		h.runner.sweepParkedExpiry()
		expected := failures
		wstestutil.Wait(t, "bounded retry failure recorded", func() (bool, string) {
			h.runner.mu.Lock()
			defer h.runner.mu.Unlock()
			entry, ok := h.runner.historicalWatchRetry[bounded.id]
			return ok && entry.failures == expected, fmt.Sprintf("entry=%+v ok=%v", entry, ok)
		})
	}
	h.runner.sweepParkedExpiry()
	wstestutil.Wait(t, "retry budget exhausted", func() (bool, string) {
		h.runner.mu.Lock()
		_, boundedPresent := h.runner.historicalWatchRetry[bounded.id]
		_, droppedStill := h.runner.historicalWatchRetry[dropped.id]
		h.runner.mu.Unlock()
		return !boundedPresent && !droppedStill && fakeParkedWatchCount(h.mail, "key-"+bounded.id) == 0,
			fmt.Sprintf("bounded=%v dropped=%v", boundedPresent, droppedStill)
	})
	h.runner.sweepParkedExpiry()
	if fakeParkedWatchCount(h.mail, "key-"+bounded.id) != 0 {
		t.Fatal("permanently failing retry kept re-arming")
	}
	if fakeParkedWatchCount(h.mail, "key-"+dropped.id) != 0 {
		t.Fatal("dropped historical row re-armed a watcher")
	}
}

func TestCoreHistoryPreRouterLead(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const id = "histprerouter"
	f := writeSettledHistoryFixture(t, h, 1, id, BackendClaude, "gc-102030405060708090a0b0c0d0e0f001-1", true, nil,
		"2026-12-01T12:00:00Z", "2026-12-01T12:02:00Z", "2026-12-01T12:01:00Z", nil)
	f.record.UserMessagePreRouter = true
	if err := writeRecord(wsdashboard.SessionDir(h.dir, id), f.record); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	r := h.runner
	wstestutil.WaitSignal(t, "historical startup", r.rejoined)
	meta, ok := r.SessionMeta(id)
	if facts := r.ArchiveFacts([]string{id})[id]; !facts.UserMessagePreRouter || facts.Retired || facts.Closed {
		t.Fatalf("historical lead misclassified for GC: %+v", facts)
	}
	r.mu.Lock()
	_, hot := r.closed[id]
	rec := r.closedIndex[id].record()
	st := r.memoryClosedState(rec)
	r.mu.Unlock()
	if hot || !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != 0 ||
		!rec.historicalAssociation || rec.retiredHistory || !rec.UserMessagePreRouter ||
		st.Status != StatusIdle || !st.UserMessagePreRouter || st.UserMessagePreRouterRev != 0 {
		t.Fatalf("cold lead: hot=%v meta=%+v state=%+v", hot, meta, st)
	}
	rec, ok = r.loadClosedRecord(id)
	if !ok || !rec.historicalAssociation || !rec.UserMessagePreRouter {
		t.Fatal("historical pre-router mode lost on hydration")
	}
	// A cached revision from a previous incarnation cannot follow an
	// otherwise identical record into the next one.
	st.UserMessagePreRouterRev = 17
	r.mu.Lock()
	r.storeHydratedClosedLocked(rec, st)
	rec.OpenGen++
	r.storeClosedLocked(rec, st)
	next := r.memoryClosedState(rec)
	r.mu.Unlock()
	if !next.UserMessagePreRouter || next.UserMessagePreRouterRev != 0 {
		t.Fatalf("stale mode revision after invalidation: %+v", next)
	}
}
