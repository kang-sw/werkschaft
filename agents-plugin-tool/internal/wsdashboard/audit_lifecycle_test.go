package wsdashboard

import (
	"net/http"
	"testing"
	"time"
)

type auditLifecycleProbe struct {
	touches []time.Time
	ready   int
}

func (p *auditLifecycleProbe) Touch(_ string, at time.Time) { p.touches = append(p.touches, at) }
func (p *auditLifecycleProbe) MarkRunnersKnown()            { p.ready++ }

type auditRunnerProbe struct {
	live, parked map[string]bool
	records      map[string]AgentRecordSnapshot
	start        func()
}

func (p *auditRunnerProbe) Handler() http.Handler { return http.NotFoundHandler() }
func (p *auditRunnerProbe) Start(func(string, string)) {
	if p.start != nil {
		p.start()
	}
}
func (p *auditRunnerProbe) StartForPublication(notify func(string, string), _ <-chan struct{}) {
	p.Start(notify)
}
func (p *auditRunnerProbe) InboxChanged(string)       {}
func (p *auditRunnerProbe) Close()                    {}
func (p *auditRunnerProbe) OwnsLive(id string) bool   { return p.live[id] }
func (p *auditRunnerProbe) OwnsParked(id string) bool { return p.parked[id] }
func (p *auditRunnerProbe) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	r, ok := p.records[id]
	return r, ok
}

func TestAuditRunningOwnershipMapping(t *testing.T) {
	now := time.Now()
	runner := &auditRunnerProbe{live: map[string]bool{"owned": true, "parked": true}, parked: map[string]bool{"parked": true}}
	d := &Daemon{agents: runner, index: &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}}
	for _, id := range []string{"owned", "parked", "external", "stale"} {
		at := now
		if id == "stale" {
			at = now.Add(-365 * 24 * time.Hour)
		}
		d.index.sessions[id] = &indexEntry{session: Session{Registration: Registration{ReplyID: id, HeartbeatAt: at.Format(time.RFC3339)}}}
	}
	running := d.auditRunning()
	for _, tc := range []struct {
		id   string
		want bool
	}{{"owned", true}, {"parked", false}, {"external", true}, {"stale", false}, {"missing", false}} {
		if got := running(tc.id); got != tc.want {
			t.Errorf("%s running=%v want=%v", tc.id, got, tc.want)
		}
	}
	// Even if ownership probes transiently disagree, a parked owner never falls
	// through to a fresh heartbeat.
	runner.live["parked"] = false
	if running("parked") {
		t.Fatal("parked owner used heartbeat")
	}
}

func TestAuditRunnersKnownAfterStart(t *testing.T) {
	for _, kind := range []string{"none", "plain", "publication"} {
		t.Run(kind, func(t *testing.T) {
			probe := &auditLifecycleProbe{}
			d := &Daemon{audit: &auditState{lifecycle: probe}}
			check := func() {
				want := 0
				if kind == "plain" {
					want = 1
				}
				if d.audit != nil && probe.ready != want {
					t.Fatal("readiness preceded recovery")
				}
			}
			switch kind {
			case "plain":
				d.agents = &auditPlainRunner{start: check}
			case "publication":
				d.agents = &auditRunnerProbe{start: check}
			}
			d.startAgents(make(chan struct{})) // accepting is deliberately not closed
			if probe.ready != 1 {
				t.Fatalf("readiness=%d", probe.ready)
			}
			d.audit = nil
			d.startAgents(make(chan struct{})) // disabled audit is safe
		})
	}
}

// Expose only AgentHost, without publication or ownership capabilities.
type auditPlainRunner struct{ start func() }

func (p *auditPlainRunner) Handler() http.Handler      { return http.NotFoundHandler() }
func (p *auditPlainRunner) Start(func(string, string)) { p.start() }
func (p *auditPlainRunner) InboxChanged(string)        {}
func (p *auditPlainRunner) Close()                     {}

func TestAuditRegistryClosureTouchesOnlyFlips(t *testing.T) {
	probe := &auditLifecycleProbe{}
	d := &Daemon{audit: &auditState{lifecycle: probe, seen: map[string]bool{}}}
	reg := Registration{ReplyID: "sess", HeartbeatAt: time.Now().Format(time.RFC3339)}
	d.auditSessionSeen(reg)
	d.auditSessionSeen(reg)
	if len(probe.touches) != 1 || probe.touches[0].IsZero() {
		t.Fatal(probe.touches)
	}
	reg.EndedAt = reg.HeartbeatAt
	d.auditSessionSeen(reg)
	d.auditSessionSeen(reg)
	if len(probe.touches) != 2 || !probe.touches[1].IsZero() {
		t.Fatal(probe.touches)
	}
	reg.EndedAt = ""
	d.auditSessionSeen(reg)
	if len(probe.touches) != 3 || !probe.touches[2].IsZero() {
		t.Fatal(probe.touches)
	}
	d.auditSessionRemoved("sess", reg)
	if len(d.audit.alive) != 0 || len(d.audit.seen) != 0 {
		t.Fatal("removal retained lifecycle state")
	}
}

func TestAuditRunnerClosureTouchesOnlyFlips(t *testing.T) {
	probe := &auditLifecycleProbe{}
	runner := &auditRunnerProbe{records: map[string]AgentRecordSnapshot{"sess": {}}}
	d := &Daemon{agents: runner, audit: &auditState{lifecycle: probe}}
	d.auditAgentChanged("sess")
	runner.records["sess"] = AgentRecordSnapshot{ClosedAt: time.Now().Format(time.RFC3339)}
	d.auditAgentChanged("sess")
	d.auditAgentChanged("sess")
	if len(probe.touches) != 1 || !probe.touches[0].IsZero() {
		t.Fatal(probe.touches)
	}
}
