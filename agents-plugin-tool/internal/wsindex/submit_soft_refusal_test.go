package wsindex

import (
	"strings"
	"testing"
)

// softCloseFixture leaves a lease held by another person and returns a client
// of a second clone whose cache has read it, plus the close that second clone
// attempts without an override: the Soft refusal Submit turns into a warning.
func softCloseFixture(t *testing.T) (h *harness, x *testClone, cl *Client, stem string, closeEntry PendingEntry) {
	t.Helper()
	h = newHarness(t)
	y := h.clone("y", "y@example.com")
	h.initIndex(y)
	stem = "260924-feat-a"
	holder := Owner{Email: "y@example.com", CloneID: "cy", Track: "develop"}
	if _, _, err := y.client().Submit(bg, &Submission{Entry: PendingEntry{Op: OpAcquire, Stem: stem, Owner: holder}, Applier: &Applier{Now: h.clock.Now()}}); err != nil {
		t.Fatal(err)
	}
	x = h.clone("x", "x@example.com")
	cl = x.client()
	if view, err := cl.Read(bg); err != nil || view.State != ViewFresh {
		t.Fatalf("Read = %s, %v", view.State, err)
	}
	actor := Owner{Email: "x@example.com", CloneID: "cx", Track: "develop"}
	return h, x, cl, stem, PendingEntry{Op: OpClose, Stem: stem, Owner: actor}
}

// An offline soft refusal is a Declined warning: the overlay's guard refuses
// the close, so nothing may reach the pending log.
func TestSubmitOfflineSoftRefusalDeclinesWithoutPending(t *testing.T) {
	h, x, cl, stem, entry := softCloseFixture(t)
	x.setOriginURL(unreachableURL)
	res, out, err := cl.Submit(bg, &Submission{Entry: entry, Applier: &Applier{Now: h.clock.Now()}})
	if err != nil {
		t.Fatalf("Submit = %+v, %v; a soft refusal is a warning, not an error", res, err)
	}
	if res.Status != WriteUnreachable {
		t.Fatalf("Status = %s, want unreachable (a declined op is not recorded as pending)", res.Status)
	}
	if !out.Declined || out.Refusal != nil || !strings.Contains(out.Warning, stem) || !strings.Contains(out.Warning, "y@example.com") {
		t.Fatalf("Outcome = %+v, want Declined with the lease warning", out)
	}
	if pending, err := cl.Pending(bg); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %v, %v; a declined op must not be appended", pending, err)
	}
}

// Online, the same soft refusal changes nothing: the write is a no-change
// result with a Declined warning and the remote index stays put.
func TestSubmitOnlineSoftRefusalIsNoChange(t *testing.T) {
	h, _, cl, stem, entry := softCloseFixture(t)
	tip := h.remoteTip()
	res, out, err := cl.Submit(bg, &Submission{Entry: entry, Applier: &Applier{Now: h.clock.Now()}})
	if err != nil || res.Status != WriteNoChange {
		t.Fatalf("Submit = %+v, %v; want no-change, nil", res, err)
	}
	if !out.Declined || out.Refusal != nil || !strings.Contains(out.Warning, stem) {
		t.Fatalf("Outcome = %+v, want Declined with the lease warning", out)
	}
	if h.remoteTip() != tip {
		t.Fatal("a declined close moved the remote index")
	}
	if pending, err := cl.Pending(bg); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %v, %v; want none", pending, err)
	}
}
