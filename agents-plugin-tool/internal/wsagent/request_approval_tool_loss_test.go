package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// heldAcrossRestart leaves a writable worker whose daemon died while it held a
// turn that lost its ws tools: the automatic continuation is the first input
// the next daemon sends it.
func heldAcrossRestart(t *testing.T) *lossFixture {
	t.Helper()
	f := newLossFixture(t, "worker", false)
	f.lose(f.holder)
	c := f.conv()
	f.crashAt(true, atStage(wsToolLossStageHeld))
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	f.waitCrash(c)
	f.stop()
	return f
}

func TestRequestApprovalToolLossContinuationCarriesTheRestartNotice(t *testing.T) {
	t.Parallel()
	f := heldAcrossRestart(t)
	f.boot()
	next := f.waitForRestartedContinuation(f.holder)
	prompt := wsToolLossContinuePrompt(true)
	requireRestartDenial(t, f.h.userInputs(next)[0], prompt, 1)
	requireOwesRestartDenial(t, f.h.runner, f.id, false)

	var wakes []string
	for _, rec := range readConvRing(t, f.h.dir, f.id) {
		if rec.Kind == wslive.RingWake && rec.Source == wsToolLossWakeSource {
			wakes = append(wakes, rec.Text)
		}
	}
	if len(wakes) != 1 || wakes[0] != prompt {
		t.Fatalf("wake entries = %q, want the prompt alone", wakes)
	}

	f.h.holders.out(next, startLines("worker")...)
	f.end(next, endLines("u2", "complete report")...)
	f.requireMails("complete report")
	if _, err := f.h.runner.Send(f.id, "later input"); err != nil {
		t.Fatal(err)
	}
	var later string
	wstestutil.Wait(t, "the later input", func() (bool, string) {
		for _, in := range f.h.userInputs(f.h.record(f.id).HolderID) {
			if strings.Contains(in, "later input") {
				later = in
				return true, ""
			}
		}
		return false, f.h.log.String()
	})
	requireRestartDenial(t, later, "later input", 0)
}

func TestRequestApprovalToolLossFailedContinuationStaysOwed(t *testing.T) {
	t.Parallel()
	f := heldAcrossRestart(t)
	f.h.holders.failInputs("user", 1)
	f.boot()
	wstestutil.Wait(t, "the held turn given up", func() (bool, string) {
		log := f.h.log.String()
		return strings.Contains(log, "continuation send failed: ") && f.h.record(f.id).WSToolLoss == nil, log
	})
	f.settled()
	requireOwesRestartDenial(t, f.h.runner, f.id, true)
	f.requireNoContinuation()
}
