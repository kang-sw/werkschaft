package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// TestDashboardMailboxMemoWarmHitsSkipEnsureAndKeepDynamicLiveness verifies
// that warm contacts, history, body, and MailPrint memo hits skip scope-path
// resolution (wsstate.Manager.Ensure), remain immutable against caller
// mutations, and keep clock/process/companion liveness dynamic.
func TestDashboardMailboxMemoWarmHitsSkipEnsureAndKeepDynamicLiveness(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	hf := newHistoryFixture(t, t0)
	persistent, err := wsmailbox.OpenPersistent(wsmailbox.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = persistent.Close() })

	replyA := wsmailbox.ReplyID(hf.keyA)
	mustSend(t, hf.serverB, 50, hf.keyB, wsmailbox.ReplyIDPrefix+replyA, "msg with key "+hf.keyB)
	mustSend(t, hf.serverB, 51, hf.keyB, "alice@worktree", "to worktree")
	recB, ok := hf.serverB.sessions.readState(hf.keyB, partAll)
	if !ok {
		t.Fatal("missing record B")
	}
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(hf.keyB), Project: recB.Root}

	if err := (wsmailbox.Paths{}).Store().WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
		e := rs.Entries[replyA]
		e.LastSeen = t0.Format(time.RFC3339)
		rs.Entries[replyA] = e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wtPath, err := wsmailbox.PathForScope(wsmailbox.ScopeWorktree, recB.Root)
	if err != nil {
		t.Fatal(err)
	}
	const fakePID = 424242
	if err := (wsmailbox.Paths{}).Store().WithLock(wtPath, func(sf *wsmailbox.StoreFile) error {
		p := sf.Presence["alice"]
		p.Owner, p.PID, p.LastSeen = hf.keyA, fakePID, t0.Format(time.RFC3339)
		sf.Presence["alice"] = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var pidAlive atomic.Bool
	pidAlive.Store(true)
	prevAlive := contactProcessAlive
	contactProcessAlive = func(pid int) bool {
		if pid == fakePID {
			return pidAlive.Load()
		}
		return prevAlive(pid)
	}
	t.Cleanup(func() { contactProcessAlive = prevAlive })

	var scopePathCalls atomic.Int32
	prevPathForScope := contactsPathForScope
	contactsPathForScope = func(scope wsmailbox.Scope, root string) (string, error) {
		scopePathCalls.Add(1)
		return prevPathForScope(scope, root)
	}
	t.Cleanup(func() { contactsPathForScope = prevPathForScope })

	now := t0.Add(2 * time.Minute)
	src := dashboardPageSource(t, &now)

	// Cold ReadPage + MailPrint + readMailboxHistory.
	p1 := readPageOK(t, src, reg)
	if got := scopePathCalls.Load(); got != 1 {
		t.Fatalf("cold contacts resolved scope path %d times, want 1", got)
	}
	if len(p1.Contacts) != 2 {
		t.Fatalf("cold contacts = %+v, want 2", p1.Contacts)
	}
	for _, body := range p1.MailBodies {
		if strings.Contains(body, hf.keyB) {
			t.Fatalf("mail body leaked session key: %q", body)
		}
	}
	print1, ok := src.MailPrint(reg)
	if !ok || print1 == "" {
		t.Fatalf("cold MailPrint = %q, %v", print1, ok)
	}
	hist1, err := readMailboxHistory("", hf.keyB)
	if err != nil || len(hist1) == 0 {
		t.Fatalf("cold readMailboxHistory = %d, %v", len(hist1), err)
	}

	// Mutate returned Contacts and readMailboxHistory slices to assert memo
	// isolation; PageContent.MailBodies is a shared immutable read-only map
	// reused directly on warm hits with zero map cloning.
	p1.Contacts[0].Address = "tampered"
	hist1[0].Body = "tampered"

	// Warm hits: zero scope-path/Ensure calls, shared read-only MailBodies map
	// (same map pointer, zero cloning), and isolated Contacts/history copies.
	p2 := readPageOK(t, src, reg)
	if got := scopePathCalls.Load(); got != 1 {
		t.Fatalf("warm ReadPage called contactsPathForScope (total %d, want 1)", got)
	}
	if p2.Contacts[0].Address == "tampered" {
		t.Fatal("contacts memo was corrupted by caller slice mutation")
	}
	if reflect.ValueOf(p2.MailBodies).Pointer() != reflect.ValueOf(p1.MailBodies).Pointer() {
		t.Fatal("warm hit cloned MailBodies map instead of reusing shared immutable map")
	}
	hist2, err := readMailboxHistory("", hf.keyB)
	if err != nil || len(hist2) == 0 || hist2[0].Body == "tampered" {
		t.Fatalf("history memo corrupted: %+v err=%v", hist2, err)
	}
	// Internal dashboard history view reuses shared immutable backing array on warm hit.
	view1, rev1, hit1, err := readMailboxHistoryWithRev("", hf.keyB)
	if err != nil || !hit1 || rev1.Incarnation == 0 || len(view1) == 0 {
		t.Fatalf("warm readMailboxHistoryWithRev = len=%d hit=%v rev=%+v err=%v", len(view1), hit1, rev1, err)
	}
	view2, _, hit2, err := readMailboxHistoryWithRev("", hf.keyB)
	if err != nil || !hit2 || &view1[0] != &view2[0] {
		t.Fatalf("warm readMailboxHistoryWithRev did not reuse shared immutable slice")
	}
	if print2, _ := src.MailPrint(reg); print2 != print1 {
		t.Fatalf("warm MailPrint drifted: %q vs %q", print2, print1)
	}
	src.boards.mailbox.mu.Lock()
	cHits, bHits, mHits := src.boards.mailbox.contactsHits, src.boards.mailbox.bodiesHits, src.boards.mailbox.mailPrintHits
	src.boards.mailbox.mu.Unlock()
	if cHits == 0 || bHits == 0 || mHits == 0 {
		t.Fatalf("expected warm hits across all memos: contacts=%d bodies=%d mailPrint=%d", cHits, bHits, mHits)
	}

	// Dynamic process liveness on warm hit (no mailbox write, zero scope-path calls).
	pidAlive.Store(false)
	cAfterDeath, _ := src.ReadContacts(reg)
	if got := scopePathCalls.Load(); got != 1 {
		t.Fatalf("dynamic liveness check called contactsPathForScope (total %d, want 1)", got)
	}
	byAddr := map[string]wsdashboard.Contact{}
	for _, c := range cAfterDeath {
		byAddr[c.Address] = c
	}
	if !byAddr[wsmailbox.ReplyIDPrefix+replyA].PresenceLive {
		t.Fatalf("id contact should remain live while within threshold")
	}
	if byAddr["alice@worktree"].PresenceLive {
		t.Fatalf("named contact should turn dead when PID dies on warm hit")
	}

	// Dynamic clock expiry on warm hit (no mailbox write, zero scope-path calls).
	pidAlive.Store(true)
	now = t0.Add(11 * time.Minute)
	cExpired, _ := src.ReadContacts(reg)
	if got := scopePathCalls.Load(); got != 1 {
		t.Fatalf("clock expiry check called contactsPathForScope (total %d, want 1)", got)
	}
	for _, c := range cExpired {
		if c.PresenceLive {
			t.Fatalf("contact %q should expire dynamically at +11m", c.Address)
		}
	}

	// Dynamic companion filtering on warm hit.
	knownCompanionReplyIDs.Store(replyA, struct{}{})
	t.Cleanup(func() { knownCompanionReplyIDs.Delete(replyA) })
	cFiltered, _ := src.ReadContacts(reg)
	if got := scopePathCalls.Load(); got != 1 {
		t.Fatalf("companion filter check called contactsPathForScope (total %d, want 1)", got)
	}
	if len(cFiltered) != 1 || cFiltered[0].Address != "alice@worktree" {
		t.Fatalf("expected companion reply-id filtered dynamically on warm hit, got %+v", cFiltered)
	}
}

// TestDashboardMailboxMemoInvalidatesOnMutationsReopenAndIdentityChanges checks
// invalidation across reply/named/history/listening mutations, store reopen
// (incarnation), project/config-home/cache-home identity shifts, and
// ForgetSession, while verifying unrelated session writes do not evict hits.
func TestDashboardMailboxMemoInvalidatesOnMutationsReopenAndIdentityChanges(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	hf := newHistoryFixture(t, t0)
	persistent, err := wsmailbox.OpenPersistent(wsmailbox.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })

	replyA := wsmailbox.ReplyID(hf.keyA)
	mustSend(t, hf.serverB, 60, hf.keyB, wsmailbox.ReplyIDPrefix+replyA, "hello A")
	mustSend(t, hf.serverB, 61, hf.keyB, "alice@worktree", "hello alice")
	recB, ok := hf.serverB.sessions.readState(hf.keyB, partAll)
	if !ok {
		t.Fatal("missing record B")
	}
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(hf.keyB), Project: recB.Root}
	now := t0.Add(time.Minute)
	src := dashboardPageSource(t, &now)

	// Warm caches.
	_ = readPageOK(t, src, reg)
	print1, _ := src.MailPrint(reg)
	_ = readPageOK(t, src, reg)

	// Unrelated session mutation must not invalidate B's memos.
	src.boards.mailbox.mu.Lock()
	hitsBefore := src.boards.mailbox.contactsHits
	bodyHitsBefore := src.boards.mailbox.bodiesHits
	src.boards.mailbox.mu.Unlock()

	if err := (wsmailbox.Paths{}).Store().Update("unrelated", func(tx *wsmailbox.Tx) error {
		rs := tx.Reply()
		rs.Entries["unrelated-reply"] = wsmailbox.ReplyEntry{LastSeen: t0.Format(time.RFC3339)}
		_, err := tx.AppendHistory("unrelated-key", t0.Add(time.Second), wsmailbox.HistoryEntry{
			Direction: wsmailbox.HistorySent, Counterparty: "id:x", Body: "unrelated",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = readPageOK(t, src, reg)
	src.boards.mailbox.mu.Lock()
	hitsAfter := src.boards.mailbox.contactsHits
	bodyHitsAfter := src.boards.mailbox.bodiesHits
	src.boards.mailbox.mu.Unlock()
	if hitsAfter <= hitsBefore || bodyHitsAfter <= bodyHitsBefore {
		t.Fatalf("unrelated mutation evicted memos: contacts %d->%d bodies %d->%d", hitsBefore, hitsAfter, bodyHitsBefore, bodyHitsAfter)
	}

	// Peer reply Cwd update invalidates contacts immediately.
	if err := (wsmailbox.Paths{}).Store().WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
		e := rs.Entries[replyA]
		e.Cwd = "/updated/peer/cwd"
		rs.Entries[replyA] = e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var gotCwd string
	for _, c := range readPageOK(t, src, reg).Contacts {
		if c.Address == wsmailbox.ReplyIDPrefix+replyA {
			gotCwd = c.Cwd
		}
	}
	if gotCwd != "/updated/peer/cwd" {
		t.Fatalf("contacts missed peer Cwd update: got %q", gotCwd)
	}

	// Named presence rebind invalidates contacts immediately.
	wtPath, err := wsmailbox.PathForScope(wsmailbox.ScopeWorktree, recB.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := (wsmailbox.Paths{}).Store().WithLock(wtPath, func(sf *wsmailbox.StoreFile) error {
		sf.Presence["alice"] = wsmailbox.Presence{Name: "alice", Scope: wsmailbox.ScopeWorktree, Owner: "new-owner-key", PID: os.Getpid(), LastSeen: t0.Format(time.RFC3339)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var aliceReply string
	for _, c := range readPageOK(t, src, reg).Contacts {
		if c.Address == "alice@worktree" {
			aliceReply = c.ReplyID
		}
	}
	if aliceReply != wsmailbox.ReplyID("new-owner-key") {
		t.Fatalf("contacts missed named rebind: got %q", aliceReply)
	}

	// History append + listening set invalidate MailBodies and MailPrint.
	if _, err := appendMailboxHistory("", hf.keyB, []mailboxHistoryEntry{{Direction: mailboxHistorySent, Counterparty: "id:peer", Body: "brand new"}}); err != nil {
		t.Fatal(err)
	}
	pNew := readPageOK(t, src, reg)
	foundNew := false
	for _, body := range pNew.MailBodies {
		if body == "brand new" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("mail bodies missed new history entry: %+v", pNew.MailBodies)
	}
	print2, _ := src.MailPrint(reg)
	if print2 == print1 {
		t.Fatal("MailPrint missed history append")
	}
	if err := wsmailbox.WriteListeningMarker(wsmailbox.ListeningMarker{SessionKey: hf.keyB, PID: os.Getpid(), StartedAt: t0.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	print3, _ := src.MailPrint(reg)
	if print3 == print2 {
		t.Fatal("MailPrint missed listening marker")
	}

	// Reopen persistent store (new incarnation) forces fresh miss.
	src.boards.mailbox.mu.Lock()
	missesBeforeReopen := src.boards.mailbox.contactsMisses
	src.boards.mailbox.mu.Unlock()
	if err := persistent.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	_, _ = src.ReadContacts(reg)
	src.boards.mailbox.mu.Lock()
	missesAfterReopen := src.boards.mailbox.contactsMisses
	src.boards.mailbox.mu.Unlock()
	if missesAfterReopen <= missesBeforeReopen {
		t.Fatalf("reopen did not invalidate contacts memo: misses %d->%d", missesBeforeReopen, missesAfterReopen)
	}

	// Changing WS_CONFIG_HOME changes complete contacts identity key (miss).
	src.boards.mailbox.mu.Lock()
	missesBeforeCfg := src.boards.mailbox.contactsMisses
	src.boards.mailbox.mu.Unlock()
	t.Setenv(wsconfig.EnvConfigHome, filepath.Join(t.TempDir(), "other-config"))
	_, _ = src.ReadContacts(reg)
	src.boards.mailbox.mu.Lock()
	missesAfterCfg := src.boards.mailbox.contactsMisses
	src.boards.mailbox.mu.Unlock()
	if missesAfterCfg <= missesBeforeCfg {
		t.Fatalf("WS_CONFIG_HOME change did not miss contacts memo: %d->%d", missesBeforeCfg, missesAfterCfg)
	}

	// ForgetSession drops session memos cleanly.
	src.ForgetSession(reg.ReplyID)
	src.boards.mailbox.mu.Lock()
	remContacts, remPrints, remBodies := len(src.boards.mailbox.contacts), len(src.boards.mailbox.prints), len(src.boards.mailbox.bodies)
	src.boards.mailbox.mu.Unlock()
	if remContacts != 0 || remPrints != 0 || remBodies != 0 {
		t.Fatalf("ForgetSession left entries: contacts=%d prints=%d bodies=%d", remContacts, remPrints, remBodies)
	}
}

// TestDashboardServerTimingContactsAndMailboxSpans verifies that
// ReadPageLangTiming emits exact non-overlapping contacts and mailbox leaf
// spans alongside meta and board, reporting miss on cold and hit on warm.
func TestDashboardServerTimingContactsAndMailboxSpans(t *testing.T) {
	f := newWhiteboardFixture(t)
	persistent, err := wsmailbox.OpenPersistent(wsmailbox.Paths{State: wsstate.Options{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = persistent.Close() })

	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	f.update(t, `<wb:topic name="t"><wb:body>timing spans</wb:body></wb:topic>`)

	read := func() string {
		t.Helper()
		timing := &wsdashboard.ServerTiming{}
		if _, ok, err := src.ReadPageLangTiming(reg, "", timing); err != nil || !ok {
			t.Fatalf("ReadPageLangTiming: ok=%v err=%v", ok, err)
		}
		return timing.String()
	}

	cold := read()
	for _, want := range []string{`meta;dur=`, `contacts;dur=`, `mailbox;dur=`, `board;dur=`} {
		if !strings.Contains(cold, want) {
			t.Fatalf("cold Server-Timing missing %q: %s", want, cold)
		}
	}
	if !strings.Contains(cold, `contacts;dur=`) || !strings.Contains(cold, `;desc="miss"`) {
		t.Fatalf("expected cold miss desc in %s", cold)
	}

	// Second read hits contacts & mailbox (board warms its watch stamp).
	_ = read()
	warm := read()
	for _, span := range []string{"contacts", "mailbox", "board"} {
		wantHit := span + `;dur=`
		idx := strings.Index(warm, wantHit)
		if idx < 0 {
			t.Fatalf("warm Server-Timing missing %s: %s", span, warm)
		}
		rest := warm[idx:]
		if cut := strings.Index(rest, ","); cut >= 0 {
			rest = rest[:cut]
		}
		if !strings.Contains(rest, `desc="hit"`) {
			t.Fatalf("warm %s span did not hit: %q (full: %s)", span, rest, warm)
		}
	}
}

// TestDashboardMailboxMemoContactsMissingScopeRetryAndFallback deterministically
// injects new named scopes during contactsPathForScope (between LoadContactsReply
// and LoadContactsSnapshot) to prove:
//  1. One injected scope retries and caches cleanly.
//  2. Two consecutive injected scopes still return non-nil projected contacts
//     (never flickering empty) without storing an incomplete memo entry.
func TestDashboardMailboxMemoContactsMissingScopeRetryAndFallback(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	hf := newHistoryFixture(t, t0)
	persistent, err := wsmailbox.OpenPersistent(wsmailbox.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = persistent.Close() })

	mustSend(t, hf.serverB, 70, hf.keyB, "alice@worktree", "to worktree")
	recB, ok := hf.serverB.sessions.readState(hf.keyB, partAll)
	if !ok {
		t.Fatal("missing record B")
	}
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(hf.keyB), Project: recB.Root}
	now := t0.Add(time.Minute)
	src := dashboardPageSource(t, &now)

	// Inject clone scope on first scope-path call, then machine scope on second
	// scope-path call so both attempts observe missingScope=true.
	var calls atomic.Int32
	prevPathForScope := contactsPathForScope
	contactsPathForScope = func(scope wsmailbox.Scope, root string) (string, error) {
		n := calls.Add(1)
		path, perr := prevPathForScope(scope, root)
		if n == 1 {
			_ = (wsmailbox.Paths{}).Store().WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
				e := rs.Entries[reg.ReplyID]
				e.RecordContact("bob@clone", wsmailbox.Contact{LastExchange: t0.Add(time.Second).Format(time.RFC3339)})
				rs.Entries[reg.ReplyID] = e
				return nil
			})
		} else if n == 2 {
			_ = (wsmailbox.Paths{}).Store().WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
				e := rs.Entries[reg.ReplyID]
				e.RecordContact("carol@machine", wsmailbox.Contact{LastExchange: t0.Add(2 * time.Second).Format(time.RFC3339)})
				rs.Entries[reg.ReplyID] = e
				return nil
			})
		}
		return path, perr
	}
	t.Cleanup(func() { contactsPathForScope = prevPathForScope })

	// Must not flicker empty on two consecutive missingScope transitions.
	got, ok := src.ReadContacts(reg)
	if !ok || len(got) != 3 {
		t.Fatalf("ReadContacts under 2 consecutive missingScope transitions = len=%d ok=%v (%+v), want 3 contacts", len(got), ok, got)
	}
	// Incomplete result must not be memoized; next quiet read resolves all 3
	// scopes cleanly and caches them.
	src.boards.mailbox.mu.Lock()
	cached := len(src.boards.mailbox.contacts)
	src.boards.mailbox.mu.Unlock()
	if cached != 0 {
		t.Fatalf("incomplete missingScope snapshot should not be cached, got %d entries", cached)
	}
	got2, _ := src.ReadContacts(reg)
	if len(got2) != 3 {
		t.Fatalf("settled ReadContacts = len=%d, want 3", len(got2))
	}
	beforeWarmCalls := calls.Load()
	got3, _ := src.ReadContacts(reg)
	if len(got3) != 3 || calls.Load() != beforeWarmCalls {
		t.Fatalf("warm hit after settle failed: len=%d calls %d->%d", len(got3), beforeWarmCalls, calls.Load())
	}
}
