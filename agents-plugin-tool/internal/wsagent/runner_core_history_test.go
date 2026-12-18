package wsagent

import (
	"bytes"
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
	}
	cases := []fixtureCase{
		{"histcorelead", BackendClaude, "gc-102030405060708090a0b0c0d0e0f001-1", 11, true, &exitZero, nil, "exit", "", map[string]string{"WS_MCP_HARNESS": BackendClaude}, proxyURL},
		{"histcoreworker", BackendClaude, "gc-102030405060708090a0b0c0d0e0f001-2", 21, false, &exitSeven, nil, "exit", "", nil, ""},
		{"histsharedlead", BackendClaude, "gs-102030405060708090a0b0c0d0e0f004-1", 31, true, nil, &signalFifteen, "signal", "gs-102030405060708090a0b0c0d0e0f004-1", nil, ""},
		{"histsharedworker", BackendClaude, "gs-102030405060708090a0b0c0d0e0f004-2", 41, false, &exitThree, nil, "exit", "", nil, ""},
		{"histpilead", BackendPi, "gs-102030405060708090a0b0c0d0e0f005-1", 51, true, &exitZero, nil, "exit", "", nil, ""},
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
			CreatedAt: stamp, Label: c.id, Listed: true,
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
