package wsmailarchive

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// runThreadMembership resolves membership for targets in a fresh
// resolver inside one transaction and returns the instrumentation
// (SQL point lookups issued) alongside the membership result.
func runThreadMembership(t *testing.T, s *Store, targets []string) (*threadMembership, int) {
	t.Helper()
	var membership *threadMembership
	var lookups int
	err := s.withTx(context.Background(), func(shielded context.Context, tx *sql.Tx) error {
		resolver := newThreadResolver(shielded, tx, "p1", "w1")
		mem, err := resolveThreadMembership(shielded, tx, "p1", "w1", targets, resolver)
		if err != nil {
			return err
		}
		membership = mem
		lookups = resolver.nodeLookups
		return nil
	})
	if err != nil {
		t.Fatalf("resolveThreadMembership(%v): %v", targets, err)
	}
	return membership, lookups
}

// An explicit thread with fallback descendants must resolve without
// touching unrelated linked history: no workspace TEMP mapping, no
// per-row point lookups for noise rows, and only the matching
// mention candidates ever return to Go. The denied/vault folders of
// the fallback descendants must still surface in the source lookup
// (the authorization consumer checks every returned folder).
func TestThreadMembershipExplicitThreadIgnoresUnrelatedLinkedHistory(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	exp1 := threadTestMessage("exp-1", "inbox", 1000)
	exp1.ThreadRootID = "exp-thread"
	putThreadMessage(t, s, exp1)
	exp2 := threadTestMessage("exp-2", "sent", 2000)
	exp2.ThreadRootID = "exp-thread"
	putThreadMessage(t, s, exp2)
	fb1 := threadTestMessage("fb-1", "denied", 3000)
	fb1.InReplyTo = "exp-2"
	putThreadMessage(t, s, fb1)
	fb2 := threadTestMessage("fb-2", "vault", 4000)
	fb2.InReplyTo = "fb-1"
	putThreadMessage(t, s, fb2)
	// References-only fallback child of an explicit member.
	fb3 := threadTestMessage("fb-3", "archive", 4500)
	fb3.MailMetaJSON = refsJSON("exp-2")
	putThreadMessage(t, s, fb3)

	// 400 unrelated linked rows in missing-parent groups.
	noiseFolders := []string{"inbox", "denied", "sent", "archive"}
	for i := 0; i < 400; i++ {
		noise := threadTestMessage(fmt.Sprintf("noise-%04d", i), noiseFolders[i%len(noiseFolders)], int64(100000+i*1000))
		noise.InReplyTo = fmt.Sprintf("noise-root-%02d", i%10)
		putThreadMessage(t, s, noise)
	}

	membership, lookups := runThreadMembership(t, s, []string{"exp-thread"})
	wantIDs := []string{"exp-1", "exp-2", "fb-1", "fb-2", "fb-3"}
	if got := membership.memberIDs(); !equalStrings(got, wantIDs) {
		t.Fatalf("membership ids = %v, want %v", got, wantIDs)
	}
	// The bound: a workspace-wide fallback population would issue
	// hundreds of resolver lookups and retain hundreds of mappings.
	// Membership here pays one explicit probe, target probes, and
	// validations for the two real fallback descendants only.
	if membership.explicitQueries != 1 {
		t.Fatalf("explicitQueries = %d, want 1 indexed probe", membership.explicitQueries)
	}
	if membership.candidateRows > 4 {
		t.Fatalf("candidateRows = %d, want <= 4 (only thread mentioners)", membership.candidateRows)
	}
	if membership.mentionQueries > 5 {
		t.Fatalf("mentionQueries = %d, want <= 5 frontier batches", membership.mentionQueries)
	}
	if lookups > 8 {
		t.Fatalf("node point lookups = %d, want <= 8 (no per-unrelated-row SQL)", lookups)
	}

	// The explicit probe seeks the thread-root index (no schema scan
	// to find members, and no per-member query).
	assertExplicitPlanUsesIndex := func() {
		var plan strings.Builder
		query, args := explicitThreadMembersQuery("p1", "w1", []string{"exp-thread"})
		rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN explicit probe: %v", err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, parent int
			var notUsed int
			var detail string
			if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
				t.Fatalf("scan plan: %v", err)
			}
			plan.WriteString(detail)
			plan.WriteByte('\n')
		}
		if !strings.Contains(plan.String(), "idx_mail_arch_thread") {
			t.Fatalf("explicit probe plan = %q, want idx_mail_arch_thread seek", plan.String())
		}
	}
	assertExplicitPlanUsesIndex()

	// Public surface stays exact and scoped.
	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	msgs, err := s.GetThreadMessages(ctx, q, "exp-thread")
	if err != nil {
		t.Fatalf("GetThreadMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].ExtMsgID != "exp-1" {
		t.Fatalf("inbox detail = %+v, want only exp-1", msgs)
	}
	wantFolders := []string{"archive", "denied", "inbox", "sent", "vault"}
	wantSourceFolders(t, s, "", "exp-thread", wantFolders)
	wantSourceFolders(t, s, "fb-2", "", wantFolders)

	// Neither scoped path builds the TEMP fallback map on the sole
	// archive connection.
	var tempCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_temp_master WHERE name = 'mail_thread_fallback_map'`).Scan(&tempCount); err != nil {
		t.Fatalf("temp master: %v", err)
	}
	if tempCount != 0 {
		t.Fatalf("temp fallback map exists after scoped lookups (count=%d), want none", tempCount)
	}
}

// Missing-parent and cycle roots resolve through the same targeted
// traversal, the non-minimum cycle ID has no members, and opaque IDs
// match byte-exactly (a "root-2" reference never joins thread "root"
// despite any substring prefilter hit).
func TestThreadMembershipMissingCycleAndOpaqueTargets(t *testing.T) {
	s := openTestStore(t)

	op1 := threadTestMessage("op-1", "alpha", 1000)
	op1.InReplyTo = "ghost-miss"
	putThreadMessage(t, s, op1)
	op2 := threadTestMessage("op-2", "beta", 2000)
	op2.InReplyTo = "op-1"
	putThreadMessage(t, s, op2)

	cyA := threadTestMessage("cy-a", "inbox", 3000)
	cyA.InReplyTo = "cy-b"
	putThreadMessage(t, s, cyA)
	cyB := threadTestMessage("cy-b", "denied", 4000)
	cyB.InReplyTo = "cy-a"
	putThreadMessage(t, s, cyB)
	cyC := threadTestMessage("cy-c", "sent", 5000)
	cyC.InReplyTo = "cy-a"
	putThreadMessage(t, s, cyC)

	putThreadMessage(t, s, threadTestMessage("root", "inbox", 6000))
	kid := threadTestMessage("kid", "inbox", 7000)
	kid.InReplyTo = "root"
	putThreadMessage(t, s, kid)
	trap1 := threadTestMessage("trap-1", "inbox", 8000)
	trap1.InReplyTo = "root-2"
	putThreadMessage(t, s, trap1)
	trap2 := threadTestMessage("trap-2", "inbox", 9000)
	trap2.MailMetaJSON = refsJSON("root-2")
	putThreadMessage(t, s, trap2)
	putThreadMessage(t, s, threadTestMessage(" spaced ", " inbox", 10000))

	// Bare-string References (whitespace-split by the parser): kid2
	// reaches the root through kid, and mentions the root directly.
	putThreadMessage(t, s, threadTestMessage("br-root", "inbox", 11000))
	brKid := threadTestMessage("br-kid", "inbox", 12000)
	brKid.MailMetaJSON = `{"references":"br-root"}`
	putThreadMessage(t, s, brKid)
	brKid2 := threadTestMessage("br-kid2", "inbox", 13000)
	brKid2.MailMetaJSON = `{"references":"br-root br-kid"}`
	putThreadMessage(t, s, brKid2)

	// Missing explicit parent falls through to the earlier References
	// entry that exists.
	putThreadMessage(t, s, threadTestMessage("ex-a", "inbox", 14000))
	exC := threadTestMessage("ex-c", "denied", 15000)
	exC.InReplyTo = "ex-a"
	putThreadMessage(t, s, exC)
	exE := threadTestMessage("ex-e", "inbox", 16000)
	exE.InReplyTo = "ghost-last"
	exE.MailMetaJSON = refsJSON("ex-c", "ghost-last")
	putThreadMessage(t, s, exE)

	// Priority rejection: false-kid mentions "root" in References but
	// its first existing parent is other-root, so it belongs there.
	putThreadMessage(t, s, threadTestMessage("other-root", "inbox", 17000))
	falseKid := threadTestMessage("false-kid", "inbox", 18000)
	falseKid.InReplyTo = "other-root"
	falseKid.MailMetaJSON = refsJSON("root", "other-root")
	putThreadMessage(t, s, falseKid)

	// Self-parent row resolves to itself.
	selfy := threadTestMessage("selfy", "inbox", 19000)
	selfy.InReplyTo = "selfy"
	putThreadMessage(t, s, selfy)

	// Explicit root ID with surrounding spaces is its own exact key.
	exps1 := threadTestMessage("exps-1", "inbox", 20000)
	exps1.ThreadRootID = " exps-root "
	putThreadMessage(t, s, exps1)
	exps2 := threadTestMessage("exps-2", "sent", 21000)
	exps2.ThreadRootID = " exps-root "
	putThreadMessage(t, s, exps2)

	for i := 0; i < 200; i++ {
		noise := threadTestMessage(fmt.Sprintf("noise2-%03d", i), "inbox", int64(100000+i*1000))
		noise.InReplyTo = "noise2-root"
		putThreadMessage(t, s, noise)
	}

	membership, lookups := runThreadMembership(t, s, []string{"ghost-miss"})
	if got := membership.memberIDs(); !equalStrings(got, []string{"op-1", "op-2"}) {
		t.Fatalf("ghost-miss membership = %v, want [op-1 op-2]", got)
	}
	if membership.candidateRows > 4 || lookups > 6 {
		t.Fatalf("ghost-miss bound: candidateRows=%d lookups=%d, want small", membership.candidateRows, lookups)
	}
	wantSourceFolders(t, s, "", "ghost-miss", []string{"alpha", "beta"})

	cycle, _ := runThreadMembership(t, s, []string{"cy-a"})
	if got := cycle.memberIDs(); !equalStrings(got, []string{"cy-a", "cy-b", "cy-c"}) {
		t.Fatalf("cycle-min membership = %v, want [cy-a cy-b cy-c]", got)
	}
	nonMin, _ := runThreadMembership(t, s, []string{"cy-b"})
	if got := nonMin.memberIDs(); len(got) != 0 {
		t.Fatalf("cycle non-min membership = %v, want empty", got)
	}

	rootMem, _ := runThreadMembership(t, s, []string{"root"})
	if got := rootMem.memberIDs(); !equalStrings(got, []string{"kid", "root"}) {
		t.Fatalf("root membership = %v, want [kid root] (root-2 traps excluded)", got)
	}
	root2Mem, _ := runThreadMembership(t, s, []string{"root-2"})
	if got := root2Mem.memberIDs(); !equalStrings(got, []string{"trap-1", "trap-2"}) {
		t.Fatalf("root-2 membership = %v, want [trap-1 trap-2]", got)
	}
	spacedMem, _ := runThreadMembership(t, s, []string{" spaced "})
	if got := spacedMem.memberIDs(); !equalStrings(got, []string{" spaced "}) {
		t.Fatalf("spaced membership = %q, want the exact spaced singleton", got)
	}

	brMem, _ := runThreadMembership(t, s, []string{"br-root"})
	if got := brMem.memberIDs(); !equalStrings(got, []string{"br-kid", "br-kid2", "br-root"}) {
		t.Fatalf("bare-string references membership = %v, want [br-kid br-kid2 br-root]", got)
	}
	exMem, _ := runThreadMembership(t, s, []string{"ex-a"})
	if got := exMem.memberIDs(); !equalStrings(got, []string{"ex-a", "ex-c", "ex-e"}) {
		t.Fatalf("missing-parent references membership = %v, want [ex-a ex-c ex-e]", got)
	}
	otherMem, _ := runThreadMembership(t, s, []string{"other-root"})
	if got := otherMem.memberIDs(); !equalStrings(got, []string{"false-kid", "other-root"}) {
		t.Fatalf("other-root membership = %v, want [false-kid other-root]", got)
	}
	selfMem, _ := runThreadMembership(t, s, []string{"selfy"})
	if got := selfMem.memberIDs(); !equalStrings(got, []string{"selfy"}) {
		t.Fatalf("self-parent membership = %v, want [selfy]", got)
	}
	expsMem, _ := runThreadMembership(t, s, []string{" exps-root "})
	if got := expsMem.memberIDs(); !equalStrings(got, []string{"exps-1", "exps-2"}) {
		t.Fatalf("spaced explicit membership = %v, want [exps-1 exps-2]", got)
	}
}

// A deep in_reply_to-only chain must not pay one linked-history
// mention scan per hop (nor one per 64 frontier IDs on a broad
// thread): reverse expansion stops at the fixed frontier cap and
// ONE forward keyset pass completes membership, retaining only
// matching IDs/folders -- including the late denied tip -- while
// unrelated linked history is streamed past page by page and dropped.
// Scan counts are asserted as fixed counters, never by timing.
func TestThreadMembershipLongChainCapsReverseScanAndForwards(t *testing.T) {
	s := openTestStore(t)

	const chainNodes = 320
	wantIDs := make([]string, 0, chainNodes)
	for i := 0; i < chainNodes; i++ {
		id := fmt.Sprintf("chain-%04d", i)
		folder := "inbox"
		switch i {
		case chainNodes - 1:
			folder = "denied"
		case chainNodes - 2:
			folder = "vault"
		}
		msg := threadTestMessage(id, folder, int64(1000+i*1000))
		if i > 0 {
			msg.InReplyTo = fmt.Sprintf("chain-%04d", i-1)
		}
		putThreadMessage(t, s, msg)
		wantIDs = append(wantIDs, id)
	}

	// Unrelated linked history in missing-parent groups: distinct
	// folders (sent/archive) prove a leak would surface in the
	// source-folder assertion below.
	noiseFolders := []string{"sent", "archive", "inbox"}
	const noiseRows = 400
	for i := 0; i < noiseRows; i++ {
		noise := threadTestMessage(fmt.Sprintf("noise-%04d", i), noiseFolders[i%len(noiseFolders)], int64(1000000+i*1000))
		noise.InReplyTo = fmt.Sprintf("noise-root-%02d", i%10)
		putThreadMessage(t, s, noise)
	}

	membership, _ := runThreadMembership(t, s, []string{"chain-0000"})
	if got := membership.memberIDs(); !equalStrings(got, wantIDs) {
		t.Fatalf("long-chain membership = %d ids %v..., want %d chain ids", len(got), got[:min(len(got), 5)], len(wantIDs))
	}
	// Fixed scan count: reverse expansion capped regardless of chain
	// length (formerly ~one mention scan per hop, i.e. ~320), then a
	// single forward pass in bounded keyset pages.
	if membership.frontierExpansions != threadMembershipMaxReverseFrontiers {
		t.Fatalf("frontierExpansions = %d, want fixed cap %d", membership.frontierExpansions, threadMembershipMaxReverseFrontiers)
	}
	if membership.mentionQueries > threadMembershipMaxReverseFrontiers {
		t.Fatalf("mentionQueries = %d, want <= fixed cap %d (one linked-history scan per hop regression)", membership.mentionQueries, threadMembershipMaxReverseFrontiers)
	}
	const linkedRows = (chainNodes - 1) + noiseRows
	wantForwardPages := (linkedRows + threadFallbackBatchSize - 1) / threadFallbackBatchSize
	if membership.forwardQueries != wantForwardPages {
		t.Fatalf("forwardQueries = %d, want %d keyset pages for %d linked rows in one pass", membership.forwardQueries, wantForwardPages, linkedRows)
	}
	if membership.forwardRows != linkedRows {
		t.Fatalf("forwardRows = %d, want %d (every linked row streamed exactly once)", membership.forwardRows, linkedRows)
	}
	if got := membership.folderByID[fmt.Sprintf("chain-%04d", chainNodes-1)]; got != "denied" {
		t.Fatalf("late denied descendant folder = %q, want denied", got)
	}
	if got := membership.folderByID[fmt.Sprintf("chain-%04d", chainNodes-2)]; got != "vault" {
		t.Fatalf("second-to-last descendant folder = %q, want vault", got)
	}
	wantFolders := []string{"denied", "inbox", "vault"}
	wantSourceFolders(t, s, "", "chain-0000", wantFolders)
	wantSourceFolders(t, s, fmt.Sprintf("chain-%04d", chainNodes-1), "", wantFolders)
}
