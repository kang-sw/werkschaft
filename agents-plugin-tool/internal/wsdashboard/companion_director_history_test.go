package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func directorTestCall(pack string) companionCall {
	return companionCall{sessionID: "session", pack: pack, kind: companionTriggerCommit,
		puppeteerTier: CompanionPuppeteerTier{Harness: "claude", Model: "test"}}
}

func TestCompanionDirectorHistoryOrderCapacityAndReset(t *testing.T) {
	var h companionDirectorHistory
	cat := directorReplyCatalog()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if h.recent(cat, now) != "" {
		t.Fatal("new history was not empty")
	}
	h.record(cat, CompanionCommand{Pop: &CompanionPop{ID: "sweat"}}, now.Add(-40*time.Second))
	h.record(cat, CompanionCommand{Clip: "wave"}, now.Add(-12*time.Second))
	if got := h.recent(cat, now); got != "recent: clip:wave 12s ago; pop:sweat 40s ago" {
		t.Fatal(got)
	}
	h.record(cat, CompanionCommand{Clip: "wave", Section: "peak", Overlay: "loop", Pop: &CompanionPop{ID: "sweat"}, Scenario: "celebrate_done", Gesture: "phone_typing", Expression: "happy"}, now)
	for _, want := range []string{"section:peak", "overlay:loop", "scenario:celebrate_done", "gesture:phone_typing", "expression:happy"} {
		if !strings.Contains(h.recent(cat, now), want) {
			t.Fatal(want, h.recent(cat, now))
		}
	}
	for i := 0; i < 10; i++ {
		h.record(cat, CompanionCommand{Clip: fmt.Sprintf("clip%d", i)}, now.Add(time.Duration(i)*time.Second))
	}
	got := h.recent(cat, now.Add(10*time.Second))
	if h.count != 8 || strings.Contains(got, "clip:clip1 ") || strings.Count(got, ";") != 7 ||
		!strings.HasPrefix(got, "recent: clip:clip9 1s ago; clip:clip8 2s ago") || !strings.HasSuffix(got, "clip:clip2 8s ago") {
		t.Fatal(h.count, got)
	}
	// Same identity is retained even when a new catalog value is supplied.
	same := *cat
	if h.recent(&same, now) == "" {
		t.Fatal("same revision cleared history")
	}
	same.Rev = "two"
	if h.recent(&same, now) != "" || h.count != 0 {
		t.Fatal("revision change retained history")
	}
	h.record(&same, CompanionCommand{Clip: "other"}, now)
	same.PackID = "different"
	if h.recent(&same, now) != "" {
		t.Fatal("pack change retained history")
	}
	// The record path also resets if a changed pack first publishes a command.
	h.record(cat, CompanionCommand{Clip: "wave"}, now)
	h.record(&same, CompanionCommand{Pop: &CompanionPop{ID: "sweat"}}, now)
	if got := h.recent(&same, now.Add(-time.Second)); got != "recent: pop:sweat 0s ago" {
		t.Fatal(got)
	}
}

func TestCompanionDirectorHistoryConcurrentReaders(t *testing.T) {
	var h companionDirectorHistory
	cat := directorReplyCatalog()
	now := time.Now()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				h.record(cat, CompanionCommand{Clip: "wave"}, now)
				_ = h.recent(cat, now)
			}
		}()
	}
	wg.Wait()
	if h.count != 8 {
		t.Fatal(h.count)
	}
}

func TestCompanionDirectorRunNoopAndDiscardBackoff(t *testing.T) {
	for _, tc := range []struct {
		reply, want string
		steps       int
		quiet       bool
	}{
		{`{"noop":true}`, "noop", 0, false},
		{`{}`, "noop", 0, false},
		{`{"noop":true,"pop":"sweat"}`, "noop", 0, false},
		{`{"clip":"absent"}`, "reply discarded", 1, false},
		{`{"noop":true}`, "noop", 1, true},
		{`{"clip":"absent"}`, "reply discarded", 2, true},
	} {
		t.Run(tc.reply, func(t *testing.T) {
			d := authFixture(t)
			d.director.pool = fakeCompanionPool{exec: func(context.Context, CompanionEphemeralRequest) (string, error) {
				return tc.reply, nil
			}}
			d.director.now = func() time.Time { return time.Unix(100, 0) }
			// The first call has no separate quiet-call backoff.
			if tc.quiet {
				d.director.lastCall = time.Unix(99, 0)
			}
			seq, _, _ := d.companionCommands.current()
			outcome, spawned := d.directorRun(directorTestCall(""))
			if outcome != tc.want || !spawned || d.director.backoffSteps != tc.steps {
				t.Fatalf("outcome %q spawned %v backoff %d", outcome, spawned, d.director.backoffSteps)
			}
			if after, _, _ := d.companionCommands.current(); after != seq || d.director.history.count != 0 {
				t.Fatal("noop/discard was published or recorded")
			}
			if len(d.director.calls) != 1 || d.director.spawns != 1 {
				t.Fatal("call was not charged")
			}
		})
	}
}

func TestCompanionDirectorRunHistoryAndNoPackFileOperations(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionTestClipV2Put(t, f, "wave", companionTestClipV2("wave", `["bone","head",1,0,0]`))
	d := f.d
	cat := d.companionDirectorCatalogFor("auto")
	var fileOps atomic.Int64
	d.companionPacks.trace = func(string) { fileOps.Add(1) }
	t.Cleanup(func() { d.companionPacks.trace = nil })
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d.director.now = func() time.Time { return now }
	var prompts []string
	replies := []string{`{"pop":"sweat"}`, `{"clip":"wave"}`, `{"noop":true}`, `{"clip":"absent"}`}
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
		prompts = append(prompts, req.Prompt)
		return replies[len(prompts)-1], nil
	}}
	call := directorTestCall("auto")
	seq, _, _ := d.companionCommands.current()
	for i, want := range []string{"published", "published", "noop", "reply discarded"} {
		outcome, spawned := d.directorRun(call)
		if !spawned || outcome != want {
			t.Fatalf("turn %d: %q / %v", i, outcome, spawned)
		}
		if fileOps.Load() != 0 {
			t.Fatalf("turn %d performed %d pack file operations", i, fileOps.Load())
		}
		if i == 0 {
			now = now.Add(28 * time.Second)
		} else if i == 1 {
			now = now.Add(12 * time.Second)
		}
	}
	if d.director.history.count != 2 || !strings.Contains(prompts[2], "recent: clip:wave 12s ago; pop:sweat 40s ago\nTrigger:") {
		t.Fatal("published history missing or out of order", prompts[2])
	}
	if next, payload, _ := d.companionCommands.current(); next != seq+2 {
		t.Fatal("wrong publish count", next, seq)
	} else {
		var cmd CompanionCommand
		if err := json.Unmarshal(payload, &cmd); err != nil || cmd.Clip != "wave" || cmd.TTLms != 1000 {
			t.Fatal(cmd, err)
		}
	}
	if got := d.director.history.recent(cat, now); got != "recent: clip:wave 12s ago; pop:sweat 40s ago" {
		t.Fatal(got)
	}
	// A refused publish must not add history either.
	call.sessionID = ""
	d.director.pool = fakeCompanionPool{exec: func(context.Context, CompanionEphemeralRequest) (string, error) {
		return `{"pop":"sparkle"}`, nil
	}}
	if outcome, spawned := d.directorRun(call); !spawned || outcome != "publish refused" || d.director.history.count != 2 {
		t.Fatal("refused publish entered history", outcome, spawned, d.director.history.count)
	}
}
