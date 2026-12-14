package wsdashboard

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCompanionBrainSubagentSpawnDoneClassification(t *testing.T) {
	var w companionWatch
	snap := func(agents ...wslive.Agent) *wslive.Snapshot { return &wslive.Snapshot{Agents: agents} }
	keyed := func() []companionKeyedEvent { return w.keyed }

	w.observeBrain(snap(wslive.Agent{ID: "old", Status: wslive.StatusRunning}))
	if len(keyed()) != 0 {
		t.Fatalf("seed fired %v", keyed())
	}
	// New agent spawn; the legacy subagent_event trigger stays intact.
	got := w.observeBrain(snap(wslive.Agent{ID: "old", Status: wslive.StatusRunning}, wslive.Agent{ID: "a", Status: wslive.StatusRunning}))
	if want := []companionKeyedEvent{{companionBrainSubagentSpawn, "a"}}; len(keyed()) != 1 || keyed()[0] != want[0] {
		t.Fatalf("spawn keyed = %v", keyed())
	}
	if !slices.Contains(got, companionTriggerSubagentEvent) {
		t.Fatalf("subagent_event trigger lost: %v", got)
	}
	// running -> done and running -> failed.
	w.observeBrain(snap(wslive.Agent{ID: "old", Status: wslive.StatusRunning}, wslive.Agent{ID: "a", Status: wslive.StatusDone}))
	if len(keyed()) != 1 || keyed()[0] != (companionKeyedEvent{companionBrainSubagentDone, "a"}) {
		t.Fatalf("done keyed = %v", keyed())
	}
	// Terminal-to-terminal or steady state is silent.
	w.observeBrain(snap(wslive.Agent{ID: "old", Status: wslive.StatusRunning}, wslive.Agent{ID: "a", Status: wslive.StatusFailed}))
	if len(keyed()) != 0 {
		t.Fatalf("done->failed fired %v", keyed())
	}
	// A running agent evicted from the snapshot is done; an already-done one is not.
	w.observeBrain(snap())
	if len(keyed()) != 1 || keyed()[0] != (companionKeyedEvent{companionBrainSubagentDone, "old"}) {
		t.Fatalf("eviction keyed = %v", keyed())
	}
	// A new agent first seen already finished spawns and finishes.
	w.observeBrain(snap(wslive.Agent{ID: "fast", Status: wslive.StatusDone}))
	if len(keyed()) != 2 || keyed()[0].kind != companionBrainSubagentSpawn || keyed()[1].kind != companionBrainSubagentDone {
		t.Fatalf("fast agent keyed = %v", keyed())
	}
	// running -> failed
	w.observeBrain(snap(wslive.Agent{ID: "b", Status: wslive.StatusRunning}))
	w.observeBrain(snap(wslive.Agent{ID: "b", Status: wslive.StatusFailed}))
	if len(keyed()) != 1 || keyed()[0] != (companionKeyedEvent{companionBrainSubagentDone, "b"}) {
		t.Fatalf("failed keyed = %v", keyed())
	}
}

func TestCompanionBrainStateKeyJSON(t *testing.T) {
	keyed, _ := json.Marshal(CompanionBrainStateEvent{Kind: "brain_mail_send", ReplyID: "b", Seq: 1, Key: "e1"})
	if !strings.Contains(string(keyed), `"key":"e1"`) {
		t.Fatalf("keyed payload = %s", keyed)
	}
	plain, _ := json.Marshal(CompanionBrainStateEvent{Kind: "brain_idle", ReplyID: "b", Seq: 2})
	if strings.Contains(string(plain), `"key"`) {
		t.Fatalf("unkeyed payload leaked key: %s", plain)
	}
	var d *Daemon
	if d.PublishCompanionBrainStateKeyed("k", "r", "x") != 0 {
		t.Fatal("nil daemon published")
	}
}

func TestCompanionBrainMailAndSubagentSSEWithoutLLM(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}

	var llm atomic.Int32
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.CompanionPool = fakeCompanionPool{
			exec: func(_ context.Context, _ CompanionEphemeralRequest) (string, error) {
				llm.Add(1)
				return `{"expression":"happy","gesture":"wave","fx":"sparkle","quip":"x","ttl_ms":3500}`, nil
			},
		}
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	})
	f.d.director.coalesceWindow = 10 * time.Millisecond
	setCompanionConfig(f.d, CompanionConfig{Enabled: true, Director: "agent", Pack: "default", AgentCooldownSeconds: 10, AgentHourlyCap: 30})
	f.d.SetCompanionPuppeteerTier(func() (CompanionPuppeteerTier, error) {
		return CompanionPuppeteerTier{Harness: "agy", Model: "agy-small", Effort: "low", Provider: "google"}, nil
	})

	rail := openSSE(t, f.base+"/rail/events")
	collect(rail)
	f.d.SetCompanionBrainReplyID("mailbrain")
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "mailbrain"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	defer slot.Close()
	defer f.d.SetCompanionBrainReplyID("")
	dir := wslive.RingDir(SessionDir(f.dir, "mailbrain"))

	idle := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 1, Lead: idle})

	appendRing := func(e wslive.RingEntry) {
		t.Helper()
		if err := wslive.AppendRing(dir, []wslive.RingEntry{e}); err != nil {
			t.Fatal(err)
		}
		slot.RingAppended()
	}
	appendRing(wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailSent, Peer: "x", Title: "out"})
	appendRing(wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "x", Title: "in"})
	// Puppeteer self-originated mail never choreographs.
	appendRing(wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailSent, Source: "puppeteer", Title: "self"})

	// Mail alone never costs a Puppeteer LLM call.
	time.Sleep(150 * time.Millisecond)
	if n := llm.Load(); n != 0 {
		t.Fatalf("mail triggered %d puppeteer calls", n)
	}
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 2, Lead: idle, Agents: []wslive.Agent{{ID: "kid", Status: wslive.StatusRunning}}})
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 3, Lead: idle, Agents: []wslive.Agent{{ID: "kid", Status: wslive.StatusDone}}})

	events, _ := collect(rail)
	type kk struct{ kind, key string }
	var got []kk
	for _, ev := range events {
		if ev.name != companionBrainEvent {
			continue
		}
		var st CompanionBrainStateEvent
		if err := json.Unmarshal([]byte(ev.data), &st); err != nil {
			t.Fatal(err)
		}
		if st.ReplyID != "mailbrain" {
			continue
		}
		switch st.Kind {
		case companionBrainSubagentSpawn, companionBrainSubagentDone, companionBrainMailSend, companionBrainMailRecv:
			if st.Key == "" {
				t.Fatalf("keyed kind %s without key", st.Kind)
			}
			got = append(got, kk{st.Kind, st.Key})
		}
	}
	if len(got) != 4 || got[0].kind != companionBrainMailSend || got[1].kind != companionBrainMailRecv || got[0].key == got[1].key ||
		got[2] != (kk{companionBrainSubagentSpawn, "kid"}) || got[3] != (kk{companionBrainSubagentDone, "kid"}) {
		t.Fatalf("keyed SSE = %v", got)
	}
}

func TestCompanionBrainSubagentKeyIsRelayCanonicalAndEndUnknownSilent(t *testing.T) {
	var w companionWatch
	w.observeBrain(&wslive.Snapshot{})
	w.observeBrain(&wslive.Snapshot{Agents: []wslive.Agent{{ID: "pi:child1", ReplyID: "child1", Status: wslive.StatusRunning}, {ID: "u", Status: wslive.StatusRunning}}})
	if len(w.keyed) != 2 || w.keyed[0] != (companionKeyedEvent{companionBrainSubagentSpawn, "child1"}) || w.keyed[1].key != "u" {
		t.Fatalf("spawn keys = %v", w.keyed)
	}
	w.observeBrain(&wslive.Snapshot{Agents: []wslive.Agent{
		{ID: "pi:child1", ReplyID: "child1", Status: wslive.StatusDone},
		{ID: "u", Status: wslive.StatusDone, EndUnknown: true},
	}})
	if len(w.keyed) != 1 || w.keyed[0] != (companionKeyedEvent{companionBrainSubagentDone, "child1"}) {
		t.Fatalf("done keys = %v", w.keyed)
	}
}

// Mail written without slot.RingAppended (nudge lane, LeadMailbox.Drain +
// agentChanged) and a multi-entry first append after snapshot seeding.
func TestCompanionBrainMailViaNotifyAndMultiEntryFirstAppend(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	})
	setCompanionConfig(f.d, CompanionConfig{Enabled: true, Director: "off", Pack: "default"})
	rail := openSSE(t, f.base+"/rail/events")
	collect(rail)
	f.d.SetCompanionBrainReplyID("notifybrain")
	defer f.d.SetCompanionBrainReplyID("")
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "notifybrain"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	defer slot.Close()
	dir := wslive.RingDir(SessionDir(f.dir, "notifybrain"))
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingMail, Direction: wslive.MailRecv, Title: "history"}}); err != nil {
		t.Fatal(err)
	}
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 1, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	collect(rail)

	// Two entries in one append, announced only by the nudge lane.
	if err := wslive.AppendRing(dir, []wslive.RingEntry{
		{Kind: wslive.RingMail, Direction: wslive.MailSent, Title: "a"},
		{Kind: wslive.RingMail, Direction: wslive.MailRecv, Title: "b"},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.NotifySessionChange(f.d.dir, NudgeBody{ReplyID: "notifybrain"})
	// A drain announced by agentChanged, plus a repeat that must not refire.
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingMail, Direction: wslive.MailRecv, Title: "c"}}); err != nil {
		t.Fatal(err)
	}
	f.d.agentChanged("notifybrain", "")
	f.d.agentChanged("notifybrain", "")
	f.d.NotifySessionChange(f.d.dir, NudgeBody{ReplyID: "notifybrain"})
	slot.RingAppended()

	events, _ := collect(rail)
	var kinds []string
	for _, ev := range events {
		if ev.name != companionBrainEvent {
			continue
		}
		var st CompanionBrainStateEvent
		if err := json.Unmarshal([]byte(ev.data), &st); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(st.Kind, "brain_mail_") {
			kinds = append(kinds, st.Kind)
		}
	}
	want := []string{companionBrainMailSend, companionBrainMailRecv, companionBrainMailRecv}
	if !slices.Equal(kinds, want) {
		t.Fatalf("mail kinds = %v, want %v", kinds, want)
	}
}
