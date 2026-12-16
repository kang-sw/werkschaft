package wsagent

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestSharedHostRegistration(t *testing.T) {
	rec := Record{Lead: true, ReplyID: "shared", Root: t.TempDir(), Backend: BackendPi, HostPID: 4242, HolderID: "gs-gen-1"}
	now := time.Unix(1000, 0)
	reg := registration(rec, now)
	if reg.SharedHolderID != rec.HolderID || reg.HostPID != rec.HostPID {
		t.Fatalf("missing child identity: %+v", reg)
	}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Hosted  bool
		HostPID int `json:"host_pid"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || !old.Hosted || old.HostPID != rec.HostPID {
		t.Fatalf("legacy decode: %+v, %v", old, err)
	}
	for _, tc := range []struct {
		lead   bool
		holder string
	}{{true, "gc-gen-1"}, {true, ""}, {false, rec.HolderID}} {
		rec.Lead, rec.HolderID = tc.lead, tc.holder
		raw, err := json.Marshal(registration(rec, now))
		if err != nil || bytes.Contains(raw, []byte("shared_holder_id")) {
			t.Fatalf("unexpected marker for %+v: %s, %v", tc, raw, err)
		}
	}
}

func TestSharedHostLeadHandoff(t *testing.T) {
	h := newLeadHarness(t).start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	// A retained holder is no longer in the census. HandOff must retire the
	// association and rewrite this session as an ended terminal row.
	if _, err := h.runner.act(id, func(c *conv) error {
		if err := c.update(func(rec *Record) {
			rec.SessionID, rec.HolderID, rec.HostPID = "sess-1", "gs-gen-1", 4242
		}); err != nil {
			return err
		}
		c.writeRegistration()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if row := h.row(id); row.SharedHolderID != "gs-gen-1" {
		t.Fatalf("missing child before handoff: %+v", row)
	}
	if _, err := h.runner.HandOff(id); err != nil {
		t.Fatal(err)
	}
	if row := h.row(id); row.Hosted || row.HostPID != 0 || row.SharedHolderID != "" || row.EndedAt == "" {
		t.Fatalf("handoff retained shared host: %+v", row)
	}
}

func TestSharedHostSummaryProof(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir(), Log: io.Discard, Alive: func(pid int) bool { return pid == 4242 }})
	t.Cleanup(r.Close)
	c := newLockSeamLead(t, r, "shared")
	install := func(id string) *streamProcess {
		p := newStreamProcess(nil, nil)
		p.holder = &holderChild{id: id}
		c.rec.HolderID, c.proc = id, &codexProcess{streamProcess: p}
		return p
	}
	check := func(want bool) {
		t.Helper()
		release, ok := c.lockSummaryWriterRAM()
		if ok {
			release()
		}
		if ok != want {
			t.Fatalf("publish for %q = %v, want %v", c.rec.HolderID, ok, want)
		}
	}
	install("gs-gen-1")
	if !c.writeRegistration() {
		t.Fatal("failed to record first child")
	}
	check(true)
	reads := c.rowReads.Load()
	check(true)
	if c.rowReads.Load() != reads {
		t.Fatal("cached proof reread registration")
	}
	// The record advanced but the row still names the previous child.
	second := install("gs-gen-2")
	check(false)
	if c.rowReads.Load() == reads || c.ownerProof.Load() != nil {
		t.Fatal("same PID bypassed the registration fence")
	}
	if !c.writeRegistration() {
		t.Fatal("failed to record replacement child")
	}
	check(true)
	reads = c.rowReads.Load()
	second.finish(nil)
	check(false)
	if c.ownerProof.Load() != nil || c.rowReads.Load() != reads {
		t.Fatal("queued publish after stream exit retained proof or read the row")
	}
	install("gs-gen-3")
	if !c.writeRegistration() {
		t.Fatal("failed to record third child")
	}
	check(true)
	c.proc = nil
	check(false)
	c.rec.HostPID, c.rec.HolderID = 0, ""
	if !c.writeRegistration() {
		t.Fatal("failed to record stop")
	}
	check(false)
	reg, err := wsdashboard.ReadRegistration(r.opts.Dir, c.rec.ReplyID)
	if err != nil || reg.SharedHolderID != "" || !reg.HostStopped {
		t.Fatalf("stopped row = %+v, %v", reg, err)
	}
}
