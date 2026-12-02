package wsremote

import (
	"strings"
	"testing"
)

func TestDurableRemoteInputAttributionReopensAndClearsOnlySubmitted(t *testing.T) {
	dir := t.TempDir()
	opts := options(newMailbox())
	s := openTest(t, dir, opts)
	bind(t, s, "target", RemoteBound)
	a := admit(t, s, request("target", "first", "one"))
	b := admit(t, s, request("target", "second", "two"))
	if err := s.StageInput("target", "prepared", []string{a.Handle, b.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := s.EndTurn("target"); err != nil {
		t.Fatal(err)
	}
	if len(s.inputs) != 1 {
		t.Fatal("an earlier turn removed future input")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	if err := s.SubmittedInput("target", "prepared"); err != nil {
		t.Fatal(err)
	}
	if err := s.SendReply("target", a.Handle, "answered"); err != nil {
		t.Fatal(err)
	}
	if err := s.SubmittedInput("target", "prepared"); err != nil {
		t.Fatal(err)
	}
	if err := s.EndTurn("target"); err != nil {
		t.Fatal(err)
	}
	var statuses []OutboxRow
	for _, r := range pending(t, s, "dev-test") {
		if r.Kind == "turn_status" {
			statuses = append(statuses, r)
		}
	}
	if len(statuses) != 1 || statuses[0].Handle != b.Handle {
		t.Fatalf("statuses=%+v", statuses)
	}
	if err := s.FinishInputs("target"); err != nil {
		t.Fatal(err)
	}
	if len(s.inputs) != 0 {
		t.Fatal("settled attribution retained")
	}
	// Finishing again is a memory-only no-op, even with the connection unavailable.
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.StageInput("target", "local", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SubmittedInput("target", "local"); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInputs("target"); err != nil {
		t.Fatal(err)
	}
}

func TestDurableRemoteInputOrphansAndUntrustedHandles(t *testing.T) {
	s := openTest(t, t.TempDir(), options(newMailbox()))
	bind(t, s, "target", RemoteBound)
	a := admit(t, s, request("target", "room", "one"))
	group := request("target", "group", "two")
	group.ConvKind = Group
	g := admit(t, s, group)
	for _, handles := range [][]string{nil, {g.Handle}, {"id:remote-forged001"}, {a.Handle}} {
		if err := s.StageInput("other", "forged", handles); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.inputs) != 0 {
		t.Fatal("non-owner attribution persisted")
	}
	if err := s.StageInput("target", "orphan", []string{a.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := s.StageInput("target", "actual", []string{a.Handle}); err != nil {
		t.Fatal(err)
	}
	if len(s.inputs) != 1 {
		t.Fatal("orphan not retired")
	}
	if err := s.DiscardInput("target", "actual"); err != nil {
		t.Fatal(err)
	}
	if len(s.inputs) != 0 {
		t.Fatal("failed record commit attribution retained")
	}
	for _, r := range pending(t, s, "dev-test") {
		if strings.Contains(string(r.PayloadJSON), "turn_ended") {
			t.Fatal("staging emitted status")
		}
	}
}
