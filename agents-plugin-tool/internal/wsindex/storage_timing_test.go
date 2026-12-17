//go:build timing

package wsindex

import (
	"testing"
	"time"
)

// Category C companion: both elapsed bounds keep their original thresholds.
func TestA4UnreachableWithCacheIsBoundedAndPendingTiming(t *testing.T) {
	h, cl := newA4UnreachableFixture(t)

	start := time.Now()
	view, err := cl.Read(bg)
	// The read bound: the 1.5 s read timeout plus local work (~2.5 s).
	if elapsed := time.Since(start); elapsed > boundSlack*2500*time.Millisecond {
		t.Fatalf("Read took %v, want under the read bound", elapsed)
	}
	assertA4StaleRead(t, view, err)

	start = time.Now()
	res, _, err := cl.Submit(bg, &Submission{Entry: registerEntry("260924-feat-offline"), Applier: &Applier{Now: h.clock.Now()}})
	// The write bound: the 1.5 s write timeout plus local work (~4 s).
	if elapsed := time.Since(start); elapsed > boundSlack*4*time.Second {
		t.Fatalf("Submit took %v, want within the write timeout", elapsed)
	}
	assertA4PendingSubmit(t, cl, res, err)
}
