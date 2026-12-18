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
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	coreExpiryStamp      = "2026-12-01T12:00:00Z"
	coreExpiryLastActive = "2026-12-01T12:02:00Z"
	coreExpiryStoppedAt  = "2026-12-01T12:01:00Z"
)

func coreExpiryParent(id string) *ParentRef {
	return &ParentRef{Kind: ParentConversation, ReplyID: id}
}

func coreExpiryWorker(t *testing.T, h *leadHarness, seq int, id, holder, parentID string, lastActive string, unknown map[string]json.RawMessage) settledHistoryFixture {
	t.Helper()
	return writeSettledHistoryFixture(t, h, seq, id, BackendClaude, holder, false,
		coreExpiryParent(parentID), coreExpiryStamp, lastActive, coreExpiryStoppedAt, unknown)
}

func coreExpiryLead(t *testing.T, h *leadHarness, seq int, id, holder string, unknown map[string]json.RawMessage) settledHistoryFixture {
	t.Helper()
	return writeSettledHistoryFixture(t, h, seq, id, BackendClaude, holder, true, nil,
		coreExpiryStamp, coreExpiryLastActive, coreExpiryStoppedAt, unknown)
}

func writeCoreExpiryTranscript(t *testing.T, h *leadHarness, id, body string) string {
	t.Helper()
	path := filepath.Join(wsdashboard.SessionDir(h.dir, id), "transcript-raw.jsonl")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return body
}

func assertCoreExpiryTranscript(t *testing.T, h *leadHarness, id, want string) {
	t.Helper()
	path := filepath.Join(wsdashboard.SessionDir(h.dir, id), "transcript-raw.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != want {
		t.Fatalf("historical %s raw transcript changed: got %q want %q (err=%v)", id, string(raw), want, err)
	}
}

func coreExpirySameUnknown(a, b map[string]json.RawMessage) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		var parsedA, parsedB any
		if json.Unmarshal(va, &parsedA) != nil || json.Unmarshal(vb, &parsedB) != nil {
			if !bytes.Equal(va, vb) {
				return false
			}
			continue
		}
		if !reflect.DeepEqual(parsedA, parsedB) {
			return false
		}
	}
	return true
}

func assertCoreExpiryRegistrationUnchanged(t *testing.T, h *leadHarness, f settledHistoryFixture) {
	t.Helper()
	raw, err := os.ReadFile(wsdashboard.RegistrationPath(h.dir, f.id))
	if err != nil || !bytes.Equal(raw, f.regRaw) {
		t.Fatalf("historical %s registration bytes changed: err=%v", f.id, err)
	}
	reg, err := wsdashboard.ReadRegistrationFresh(h.dir, f.id)
	if err != nil || !reflect.DeepEqual(reg, f.regValue) {
		t.Fatalf("historical %s registration changed: got %+v want %+v err=%v", f.id, reg, f.regValue, err)
	}
}

func assertCoreExpiryClosedPreserved(t *testing.T, h *leadHarness, f settledHistoryFixture, now time.Time) {
	t.Helper()
	rec, err := ReadRecord(h.dir, f.id)
	if err != nil {
		t.Fatalf("historical %s record missing after expiry: %v", f.id, err)
	}
	if rec.ClosedAt != now.UTC().Format(time.RFC3339) || rec.OpenGen != f.record.OpenGen+1 || rec.TurnOpen {
		t.Fatalf("historical %s closure = closed_at %q open_gen %d turn_open %v, want %q/%d/false",
			f.id, rec.ClosedAt, rec.OpenGen, rec.TurnOpen, now.UTC().Format(time.RFC3339), f.record.OpenGen+1)
	}
	orig := f.record
	if rec.ReplyID != orig.ReplyID || rec.Profile != orig.Profile || rec.Backend != orig.Backend ||
		rec.Root != orig.Root || rec.Cwd != orig.Cwd || rec.SessionID != orig.SessionID ||
		rec.WSKey != orig.WSKey || rec.Capability != orig.Capability || rec.MCPToken != orig.MCPToken ||
		rec.MCPHolder != orig.MCPHolder || rec.HolderID != orig.HolderID || rec.HolderSeq != orig.HolderSeq ||
		rec.Lead != orig.Lead || !reflect.DeepEqual(rec.Parent, orig.Parent) ||
		rec.CreatedAt != orig.CreatedAt || rec.LastActiveAt != orig.LastActiveAt ||
		!reflect.DeepEqual(rec.MCPEnv, orig.MCPEnv) || rec.MCPURL != orig.MCPURL ||
		!coreExpirySameUnknown(rec.unknown, orig.unknown) {
		t.Fatalf("historical %s expiry erased retained identity/credentials/unknown: %+v", f.id, rec)
	}
	assertCoreExpiryRegistrationUnchanged(t, h, f)
	if st, err := h.runner.Get(f.id); err != nil || st.Status != StatusClosed || st.Process {
		t.Fatalf("historical %s state = %+v, err=%v, want closed processless", f.id, st, err)
	}
	if h.runner.convKnown(f.id) != nil || h.runner.resident(f.id) != nil {
		t.Fatalf("historical %s stayed resident after expiry", f.id)
	}
	h.runner.mu.Lock()
	s, ok := h.runner.closedIndex[f.id]
	h.runner.mu.Unlock()
	if !ok || s.historical || !s.holderStopped || s.state.ClosedAt != rec.ClosedAt || !s.archiveFacts.Closed || s.archiveFacts.Busy || s.archiveFacts.TurnOpen {
		t.Fatalf("historical %s expired summary = %+v (ok=%v)", f.id, s, ok)
	}
	if _, _, ok := h.runner.ResolveMCPToken("tok-" + f.id); ok {
		t.Fatalf("historical %s retained bearer resolved", f.id)
	}
}

func assertCoreExpiryOpenHistorical(t *testing.T, h *leadHarness, f settledHistoryFixture, wantMailPending bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, f.id), recordFileName))
	if err != nil || !bytes.Equal(raw, f.recordRaw) {
		t.Fatalf("historical %s open record bytes changed: err=%v", f.id, err)
	}
	assertCoreExpiryRegistrationUnchanged(t, h, f)
	rec, ok := h.runner.RecordByReplyID(f.id)
	if !ok || !rec.historicalAssociation || rec.ClosedAt != "" || rec.HolderID != f.holder ||
		rec.HolderSeq != f.record.HolderSeq || rec.SessionID != "session-"+f.id ||
		rec.Capability != "cap-"+f.id || rec.MCPToken != "tok-"+f.id ||
		rec.MCPHolder != f.record.MCPHolder || !coreExpirySameUnknown(rec.unknown, f.record.unknown) {
		t.Fatalf("historical %s open record changed: %+v (ok=%v)", f.id, rec, ok)
	}
	if st, err := h.runner.Get(f.id); err != nil || st.Status != StatusIdle || st.Process {
		t.Fatalf("historical %s state = %+v, err=%v, want open processless history", f.id, st, err)
	}
	if h.runner.convKnown(f.id) != nil {
		t.Fatalf("historical %s became resident", f.id)
	}
	h.runner.mu.Lock()
	s, ok := h.runner.closedIndex[f.id]
	h.runner.mu.Unlock()
	if !ok || !s.historical || s.retiredHistory || s.state.ClosedAt != "" || s.historicalMailPending != wantMailPending {
		t.Fatalf("historical %s open summary = %+v (ok=%v) want mailPending=%v", f.id, s, ok, wantMailPending)
	}
	if _, _, ok := h.runner.ResolveMCPToken("tok-" + f.id); ok {
		t.Fatalf("historical %s retained bearer resolved", f.id)
	}
}

func assertCoreExpiryNoHolderOps(t *testing.T, h *leadHarness) {
	t.Helper()
	if h.holders.opCount("launch") != 0 || h.holders.opCount("spawn") != 0 || h.holders.opCount("stop") != 0 {
		t.Fatalf("historical expiry touched holders: %v", h.holders.opList())
	}
}

func TestCoreHistoryHistoricalExpiryAtStartPreservesRecordsAndUnblocksAncestor(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	clk := &testClock{now: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	h.opts.Now = clk.Now
	h.opts.closedColdCap = 1
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"

	root := coreExpiryLead(t, h, 0, "histexpiredroot", "gc-102030405060708090a0b0c0d0e0f501-1", nil)
	parent := coreExpiryWorker(t, h, 1, "histexpiredparent", "gc-102030405060708090a0b0c0d0e0f502-2", root.id, coreExpiryLastActive,
		map[string]json.RawMessage{"custom_keep": json.RawMessage(`"parent-keep"`)})
	child := coreExpiryWorker(t, h, 2, "histexpiredchild", "gc-102030405060708090a0b0c0d0e0f503-2", parent.id, coreExpiryLastActive,
		map[string]json.RawMessage{"custom_keep": json.RawMessage(`"child-keep"`)})
	unparented := writeSettledHistoryFixture(t, h, 3, "histexpiredunparented", BackendClaude,
		"gc-102030405060708090a0b0c0d0e0f504-2", false, nil,
		coreExpiryStamp, coreExpiryLastActive, coreExpiryStoppedAt, nil)

	parentTranscript := writeCoreExpiryTranscript(t, h, parent.id, `{"turn":"parent-raw"}`+"\n")
	childTranscript := writeCoreExpiryTranscript(t, h, child.id, `{"turn":"child-raw"}`+"\n")

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	assertCoreExpiryClosedPreserved(t, h, child, clk.Now())
	assertCoreExpiryClosedPreserved(t, h, parent, clk.Now())
	assertCoreExpiryTranscript(t, h, child.id, childTranscript)
	assertCoreExpiryTranscript(t, h, parent.id, parentTranscript)
	assertCoreExpiryOpenHistorical(t, h, root, false)
	assertCoreExpiryOpenHistorical(t, h, unparented, false)
	assertCoreExpiryNoHolderOps(t, h)

	// Normal closed indexing lets the retired bodies cool and evict under the
	// cold cap after the warm window while disk history remains readable.
	clk.advance(25 * time.Hour)
	h.runner.sweepParkedExpiry()
	h.runner.mu.Lock()
	resident := len(h.runner.closed)
	pinnedChild := h.runner.closedPinnedLocked(child.id, h.runner.closedIndex[child.id])
	pinnedParent := h.runner.closedPinnedLocked(parent.id, h.runner.closedIndex[parent.id])
	_, indexedChild := h.runner.closedIndex[child.id]
	_, indexedParent := h.runner.closedIndex[parent.id]
	h.runner.mu.Unlock()
	if pinnedChild || pinnedParent {
		t.Fatalf("expired historical records stayed pinned after warm window: child=%v parent=%v", pinnedChild, pinnedParent)
	}
	if !indexedChild || !indexedParent || resident > 1 {
		t.Fatalf("expired historical cache cooling failed: resident=%d indexedChild=%v indexedParent=%v", resident, indexedChild, indexedParent)
	}
	for _, f := range []settledHistoryFixture{child, parent} {
		if st, err := h.runner.Get(f.id); err != nil || st.Status != StatusClosed {
			t.Fatalf("recalled expired %s state=%+v err=%v", f.id, st, err)
		}
		rec, err := ReadRecord(h.dir, f.id)
		if err != nil || rec.HolderID != f.holder || rec.MCPToken != "tok-"+f.id {
			t.Fatalf("evicted expired %s lost retained data: rec=%+v err=%v", f.id, rec, err)
		}
	}
	assertCoreExpiryTranscript(t, h, child.id, childTranscript)
	assertCoreExpiryTranscript(t, h, parent.id, parentTranscript)
}

func TestCoreHistoryHistoricalExpiryRuntimeSweepRetiresAfterDeadline(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	clk := &testClock{now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	h.opts.Now = clk.Now
	h.opts.closedColdCap = 1
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"

	root := coreExpiryLead(t, h, 0, "histruntimelead", "gc-102030405060708090a0b0c0d0e0f601-1", nil)
	parent := coreExpiryWorker(t, h, 1, "histruntimeparent", "gc-102030405060708090a0b0c0d0e0f602-2", root.id, coreExpiryLastActive,
		map[string]json.RawMessage{"custom_keep": json.RawMessage(`"runtime-parent"`)})
	child := coreExpiryWorker(t, h, 2, "histruntimechild", "gc-102030405060708090a0b0c0d0e0f603-2", parent.id, coreExpiryLastActive,
		map[string]json.RawMessage{"custom_keep": json.RawMessage(`"runtime-child"`)})
	childTranscript := writeCoreExpiryTranscript(t, h, child.id, `{"turn":"runtime-child-raw"}`+"\n")

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	// Before the configured child_waiting_days deadline an explicit sweep
	// leaves the historical tree open, byte-preserved, and processless.
	h.runner.sweepParkedExpiry()
	assertCoreExpiryOpenHistorical(t, h, child, false)
	assertCoreExpiryOpenHistorical(t, h, parent, false)
	assertCoreExpiryOpenHistorical(t, h, root, false)
	assertCoreExpiryNoHolderOps(t, h)

	// Once the configured waiting period has elapsed, the runtime sweep
	// retires the due leaf and then its now-unblocked historical ancestor.
	clk.advance(18 * 24 * time.Hour)
	h.runner.sweepParkedExpiry()
	assertCoreExpiryClosedPreserved(t, h, child, clk.Now())
	assertCoreExpiryClosedPreserved(t, h, parent, clk.Now())
	assertCoreExpiryOpenHistorical(t, h, root, false)
	assertCoreExpiryTranscript(t, h, child.id, childTranscript)
	assertCoreExpiryNoHolderOps(t, h)

	clk.advance(25 * time.Hour)
	h.runner.sweepParkedExpiry()
	h.runner.mu.Lock()
	resident := len(h.runner.closed)
	h.runner.mu.Unlock()
	if resident > 1 {
		t.Fatalf("expired historical runtime bodies did not cool: resident=%d", resident)
	}
	childAfter, ok := h.runner.RecordByReplyID(child.id)
	parentAfter, ok2 := h.runner.RecordByReplyID(parent.id)
	if !ok || !ok2 || childAfter.ClosedAt == "" || parentAfter.ClosedAt == "" ||
		childAfter.HolderID != child.holder || parentAfter.HolderID != parent.holder {
		t.Fatalf("expired runtime history recall failed: child=%+v/%v parent=%+v/%v", childAfter, ok, parentAfter, ok2)
	}
}

type coreExpiryPeekMail struct {
	*fakeMail
	mu      sync.Mutex
	pending map[string]bool
	peeks   int
}

func newCoreExpiryPeekMail(mail *fakeMail) *coreExpiryPeekMail {
	return &coreExpiryPeekMail{fakeMail: mail, pending: map[string]bool{}}
}

func (m *coreExpiryPeekMail) PeekMailSenders(_, key string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.peeks++
	if m.pending[key] {
		return []string{"mail-sender"}, nil
	}
	return nil, nil
}

func (m *coreExpiryPeekMail) setPending(key string, pending bool) {
	m.mu.Lock()
	if pending {
		m.pending[key] = true
	} else {
		delete(m.pending, key)
	}
	m.mu.Unlock()
}

func TestCoreHistoryHistoricalExpiryRespectsSubtreeAndMailboxProtection(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	clk := &testClock{now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	h.opts.Now = clk.Now
	h.opts.closedColdCap = 1
	pm := newCoreExpiryPeekMail(h.mail)
	h.opts.Mail = pm
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"

	root := coreExpiryLead(t, h, 0, "histprotectlead", "gc-102030405060708090a0b0c0d0e0f701-1", nil)
	parent := coreExpiryWorker(t, h, 1, "histprotectparent", "gc-102030405060708090a0b0c0d0e0f702-2", root.id, coreExpiryLastActive,
		map[string]json.RawMessage{"custom_keep": json.RawMessage(`"protect-parent"`)})
	youngChild := coreExpiryWorker(t, h, 2, "histprotectyoung", "gc-102030405060708090a0b0c0d0e0f703-2", parent.id,
		"2026-12-18T00:00:00Z", map[string]json.RawMessage{"custom_keep": json.RawMessage(`"protect-young"`)})
	mailWorker := coreExpiryWorker(t, h, 3, "histprotectmail", "gc-102030405060708090a0b0c0d0e0f704-2", root.id, coreExpiryLastActive,
		map[string]json.RawMessage{"custom_keep": json.RawMessage(`"protect-mail"`)})
	pm.setPending("key-"+mailWorker.id, true)

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	clk.advance(18 * 24 * time.Hour) // parent and mailWorker due; young child 2 days old
	h.runner.sweepParkedExpiry()
	pm.mu.Lock()
	peeks := pm.peeks
	pm.mu.Unlock()
	if peeks == 0 {
		t.Fatal("historical expiry did not peek the pending mailbox")
	}
	assertCoreExpiryOpenHistorical(t, h, parent, false)
	assertCoreExpiryOpenHistorical(t, h, youngChild, false)
	assertCoreExpiryOpenHistorical(t, h, mailWorker, false)
	assertCoreExpiryNoHolderOps(t, h)

	// Releasing mailbox protection retires only that due leaf; the still-open
	// young historical child continues to block its due ancestor.
	pm.setPending("key-"+mailWorker.id, false)
	h.runner.sweepParkedExpiry()
	assertCoreExpiryClosedPreserved(t, h, mailWorker, clk.Now())
	assertCoreExpiryOpenHistorical(t, h, parent, false)
	assertCoreExpiryOpenHistorical(t, h, youngChild, false)

	// Once the young child passes its own deadline the sweep retires it and
	// then the ancestor it had protected.
	clk.advance(16 * 24 * time.Hour)
	h.runner.sweepParkedExpiry()
	assertCoreExpiryClosedPreserved(t, h, youngChild, clk.Now())
	assertCoreExpiryClosedPreserved(t, h, parent, clk.Now())
	assertCoreExpiryOpenHistorical(t, h, root, false)
	assertCoreExpiryNoHolderOps(t, h)
}

func TestCoreHistoryHistoricalExpiryProtectedParentsStayCold(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	clk := &testClock{now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	h.opts.Now = clk.Now
	h.opts.closedColdCap = 2
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	const endpoint = "http://127.0.0.1:1"

	root := coreExpiryLead(t, h, 0, "histcoldlead", "gc-102030405060708090a0b0c0d0e0f9a01-1", nil)
	var parents, children []settledHistoryFixture
	for i := 0; i < 6; i++ {
		parent := coreExpiryWorker(t, h, i+1, fmt.Sprintf("histcoldparent%02d", i),
			fmt.Sprintf("gc-102030405060708090a0b0c0d0e0f9b%02d-2", i), root.id, coreExpiryLastActive, nil)
		child := coreExpiryWorker(t, h, i+20, fmt.Sprintf("histcoldchild%02d", i),
			fmt.Sprintf("gc-102030405060708090a0b0c0d0e0f9c%02d-2", i), parent.id, "2026-12-19T00:00:00Z", nil)
		parents = append(parents, parent)
		children = append(children, child)
	}

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	// Parent workers are overdue (>closedColdCap count) but each is protected
	// by a young open historical child; bodies are cold after startup.
	clk.advance(18 * 24 * time.Hour)
	h.runner.mu.Lock()
	resident, cold, eligible := len(h.runner.closed), h.runner.closedCold.Len(), len(h.runner.historicalExpiry)
	h.runner.mu.Unlock()
	if resident != 0 || cold != 0 || eligible < len(parents) {
		t.Fatalf("pre-sweep history resident=%d cold=%d eligible=%d, want 0/0/>=%d", resident, cold, eligible, len(parents))
	}
	for sweep := 0; sweep < 2; sweep++ {
		before := wsstate.FileIOCounters()["file_io_total"]
		h.runner.sweepParkedExpiry()
		after := wsstate.FileIOCounters()["file_io_total"]
		if after != before {
			t.Fatalf("protected-history sweep %d performed %d file operations", sweep, after-before)
		}
		h.runner.mu.Lock()
		resident, cold = len(h.runner.closed), h.runner.closedCold.Len()
		h.runner.mu.Unlock()
		if resident != 0 || cold != 0 {
			t.Fatalf("protected-history sweep %d hydrated bodies: resident=%d cold=%d", sweep, resident, cold)
		}
	}
	for i := range parents {
		assertCoreExpiryOpenHistorical(t, h, parents[i], false)
		assertCoreExpiryOpenHistorical(t, h, children[i], false)
	}

	// Once the young children pass their own deadline, a sweep retires the
	// due leaves first and then their newly unblocked historical ancestors.
	clk.advance(16 * 24 * time.Hour)
	h.runner.sweepParkedExpiry()
	for i := range parents {
		assertCoreExpiryClosedPreserved(t, h, children[i], clk.Now())
		assertCoreExpiryClosedPreserved(t, h, parents[i], clk.Now())
	}
	assertCoreExpiryNoHolderOps(t, h)
}

func TestCoreHistoryHistoricalExpiryProtectsOwedLegacyMailAcrossRestart(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	clk := &testClock{now: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	h.opts.Now = clk.Now
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	h.opts.ChildMail = func(string, wsmailbox.Envelope, *CollectionMailHold) error {
		return errors.New("child mail unavailable")
	}
	const endpoint = "http://127.0.0.1:1"

	root := coreExpiryLead(t, h, 0, "histowedlead", "gc-102030405060708090a0b0c0d0e0f801-1", nil)
	malformed := coreExpiryWorker(t, h, 1, "histowedmalformed", "gc-102030405060708090a0b0c0d0e0f802-2", root.id, coreExpiryLastActive,
		map[string]json.RawMessage{
			legacyKeyPendingReports: json.RawMessage(`"not-a-list"`),
			legacyKeyReportID:       json.RawMessage(`"broken-report"`),
			"custom_keep":           json.RawMessage(`"malformed-keep"`),
		})
	owed := coreExpiryWorker(t, h, 2, "histowedfailed", "gc-102030405060708090a0b0c0d0e0f803-2", root.id, coreExpiryLastActive,
		map[string]json.RawMessage{
			legacyKeyPendingReports:   json.RawMessage(`[{"id":"r-owed","result":{"status":"done","message":"still owed report"}}]`),
			legacyKeyLastReportedTurn: json.RawMessage(`"previous"`),
			"custom_keep":             json.RawMessage(`"owed-keep"`),
		})

	h.endpoint = endpoint
	h.start()
	wstestutil.WaitSignal(t, "startup rejoin", h.runner.rejoined)

	assertCoreExpiryOpenHistorical(t, h, root, false)
	assertCoreExpiryOpenHistorical(t, h, malformed, true)
	assertCoreExpiryOpenHistorical(t, h, owed, true)
	assertCoreExpiryNoHolderOps(t, h)

	// A restart retries drain without stale reattach, credential clearing,
	// legacy payload mutation, or expiry leaking through the parent's due age.
	h.restart()
	wstestutil.WaitSignal(t, "restart rejoin", h.runner.rejoined)
	assertCoreExpiryOpenHistorical(t, h, root, false)
	assertCoreExpiryOpenHistorical(t, h, malformed, true)
	assertCoreExpiryOpenHistorical(t, h, owed, true)
	assertCoreExpiryNoHolderOps(t, h)

	if h.runner.wakeHistorical(root.id) == nil {
		t.Fatal("historical lead wake returned no conversation")
	}
	if slices.Contains(h.holders.opList(), "stop gc-102030405060708090a0b0c0d0e0f801-1") {
		t.Fatalf("historical root stale holder stopped: %v", h.holders.opList())
	}
}
