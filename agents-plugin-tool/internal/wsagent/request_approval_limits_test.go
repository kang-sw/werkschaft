package wsagent

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// denyUndelivered opens a request of owner and denies it while owner takes no
// notices, so its record stays. have counts the records left that way before.
func (f *approvalFixture) denyUndelivered(owner, digest string, have int) string {
	f.t.Helper()
	prompts := f.timers.armed(approvalAncestorWait)
	id := f.pending(owner, digest)
	// The prompt is out, so the denial is the next event of its goroutine.
	f.timers.awaitArmed(f.t, approvalAncestorWait, prompts+1)
	if err := f.r.DecideAncestorApproval("lead", 0, id, false); err != nil {
		f.t.Fatal(err)
	}
	f.timers.awaitArmed(f.t, curlNoticeRetryMin, have+1)
	return id
}

func (f *approvalFixture) requireRefused(owner, digest string) {
	f.t.Helper()
	before := f.openRecords()
	if res, err := askApproval(f.r, owner, 0, approvalTestAsk(f.slot, digest)); err == nil || res.PendingID != "" || res.Granted != nil {
		f.t.Fatalf("excess request = %+v, %v", res, err)
	}
	if after := f.openRecords(); after != before {
		f.t.Fatalf("a refused request changed the records from %d to %d", before, after)
	}
}

func (f *approvalFixture) openRecords() int {
	f.r.approvals.mu.Lock()
	defer f.r.approvals.mu.Unlock()
	return len(f.r.approvals.open)
}

// Denied requests whose notices are stuck keep a goroutine each, so they are
// bounded too, while requests already open keep working.
func TestRequestApprovalCapsUndeliveredDenialsPerRequester(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	f.child("sibling", "lead")
	allow := f.deferDelivery("child")
	t.Cleanup(allow)
	const denied = approvalRequesterOpenCap - approvalRequesterCap + 1
	var over []string
	// The same request may be asked again at once: a denial frees its place.
	for i := range denied {
		over = append(over, f.denyUndelivered("child", "again", i))
	}
	var active []string
	for i := range approvalRequesterOpenCap - denied {
		active = append(active, f.pending("child", fmt.Sprint(i)))
	}
	// One place is free among the active requests, none among all records.
	f.requireRefused("child", "excess")
	if again := f.pending("child", "0"); again != active[0] {
		t.Fatalf("duplicate at the ceiling = %s, want %s", again, active[0])
	}
	f.pending("sibling", "0")
	// Every prompt is out, sibling's too, so the approval is the next event of
	// its goroutine and leaves no wake that would skip the first retry wait.
	f.timers.awaitArmed(t, approvalAncestorWait, len(active)+1)
	// An approval can still be used, and its end makes room.
	if err := f.r.DecideAncestorApproval("lead", 0, active[0], true); err != nil {
		t.Fatal(err)
	}
	// Its notice is stuck too, so the use has to end a waiting retry.
	f.timers.awaitArmed(t, curlNoticeRetryMin, denied+1)
	f.granted("child", "0")
	awaitApprovalOver(t, f.r, active[0])
	f.pending("child", "after use")
	f.requireRefused("child", "excess")

	allow()
	f.timers.awaitArmed(t, curlNoticeRetryMin, denied)
	f.timers.fire(t, curlNoticeRetryMin)
	for _, id := range over {
		awaitApprovalOver(t, f.r, id)
		f.requireTold("child", id, "denied")
	}
	f.pending("child", "after delivery")
}

func TestRequestApprovalCapsUndeliveredDenialsGlobally(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	owners := []string{"a", "b", "c", "d"}
	for _, owner := range owners {
		f.child(owner, "lead")
	}
	allow := f.deferDelivery(owners...)
	t.Cleanup(allow)
	var over []string
	for _, owner := range owners {
		for range approvalGlobalOpenCap / len(owners) {
			over = append(over, f.denyUndelivered(owner, "d", len(over)))
		}
	}
	if n := f.openRecords(); n != approvalGlobalOpenCap {
		t.Fatalf("%d records, want %d", n, approvalGlobalOpenCap)
	}
	// A session with nothing open is refused as well.
	f.requireRefused("child", "excess")

	allow()
	f.timers.fire(t, curlNoticeRetryMin)
	for _, id := range over {
		awaitApprovalOver(t, f.r, id)
	}
	f.pending("child", "after delivery")
}

// Nothing can tell whether a path holds a credential before one is resolved,
// so the audit of an unsent request leaves it out.
func TestRequestApprovalAuditLeavesOutThePath(t *testing.T) {
	t.Parallel()
	for _, target := range []string{
		"https://example.test/bot-path-secret/send?token=query-secret",
		"https://user:path-secret@example.test/a%2Dpath-secret#path-secret",
	} {
		got := curlApprovalAudit(wsdashboard.CurlApprovalFacts{Method: "GET", Target: target, HasQuery: true, HasHeaders: true, BodyBytes: 3})
		if want := (wsdashboard.CurlAudit{Method: "GET", Host: "example.test"}); got != want {
			t.Fatalf("audit = %+v, want %+v", got, want)
		}
	}
}
