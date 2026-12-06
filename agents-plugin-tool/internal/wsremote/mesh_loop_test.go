package wsremote

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func meshTestEdge() MeshEdge {
	return MeshEdge{MeshEndpoint{"host-alpha", "alpha"}, MeshEndpoint{"host-bravo", "bravo"}}
}
func meshReverse(edge MeshEdge) MeshEdge { return MeshEdge{edge.Dst, edge.Src} }

func TestMeshLoopRepeatAndCheck(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	d := NewMeshLoopDetector(func() time.Time { return now })
	edge := meshTestEdge()
	for _, text := range []string{"  CAFÉ\tHello  ", "cafe\u0301\nHELLO"} {
		if v := d.Record(edge, text); v.Refused {
			t.Fatal("first two repeats refused")
		}
	}
	id := MeshPairID(edge)
	before := append([]meshObservation(nil), d.pairs[id].observations...)
	for i := 0; i < 5; i++ {
		v := d.Check(edge, "café hello")
		if !v.Refused || !v.Tripped || !v.Until.Equal(now.Add(meshBreakerOpen)) {
			t.Fatal("third repeat must be refused")
		}
	}
	if !reflect.DeepEqual(before, d.pairs[id].observations) || len(d.OpenBreakers()) != 0 {
		t.Fatal("Check mutated detector")
	}
	if v := d.Check(meshReverse(edge), "café hello"); v.Refused {
		t.Fatal("repeat counted opposite direction")
	}
	if v := d.Record(edge, "café hello"); !v.Refused || !v.Tripped {
		t.Fatal("third record did not open breaker")
	}
	if v := d.Check(meshReverse(edge), "different"); !v.Refused || v.Tripped {
		t.Fatal("breaker must cover both directions")
	}
	until := d.OpenBreakers()[0].Until
	now = now.Add(time.Minute)
	if v := d.Record(edge, "blocked"); v.Tripped || !v.Until.Equal(until) {
		t.Fatal("blocked record extended breaker")
	}
	now = until
	if len(d.OpenBreakers()) != 0 || d.Check(edge, "café hello").Refused {
		t.Fatal("breaker did not expire")
	}
	if v := d.Record(edge, "café hello"); v.Refused {
		t.Fatal("old observations survived expiry")
	}
}
func TestMeshLoopAlternationThresholdAndInterruptedRun(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	edge := meshTestEdge()
	d := NewMeshLoopDetector(func() time.Time { return now })
	for i := 1; i <= 21; i++ {
		direction := edge
		if i%2 == 0 {
			direction = meshReverse(edge)
		}
		text := fmt.Sprintf("distinct %d", i)
		check := d.Check(direction, text)
		got := d.Record(direction, text)
		if check != got || got.Refused != (i == 21) || got.Tripped != (i == 21) {
			t.Fatalf("alternation threshold at %d", i)
		}
	}
	if MeshPairID(edge) != MeshPairID(meshReverse(edge)) {
		t.Fatal("pair ID is directional")
	}
	d.ResetAll()
	for i := 0; i < 40; i++ {
		direction := edge
		// Runs of two in each direction prevent strict alternation.
		if i%4 >= 2 {
			direction = meshReverse(edge)
		}
		if d.Record(direction, fmt.Sprint(i)).Refused {
			t.Fatal("nonalternating traffic tripped")
		}
	}
}
func TestMeshLoopWindowExpiryAndIsolation(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	d := NewMeshLoopDetector(func() time.Time { return now })
	edge := meshTestEdge()
	d.Record(edge, "repeat")
	d.Record(edge, "repeat")
	now = now.Add(meshLoopWindow)
	if d.Check(edge, "repeat").Refused {
		t.Fatal("window boundary retained repeats")
	}
	d.Record(edge, "repeat")
	other := edge
	other.Dst.SessionID = "other"
	if d.Record(other, "repeat").Refused {
		t.Fatal("pairs share repeat state")
	}
	d.ResetAll()
	for i := 0; i < 20; i++ {
		direction := edge
		if i%2 == 1 {
			direction = meshReverse(edge)
		}
		d.Record(direction, fmt.Sprint(i))
	}
	now = now.Add(meshLoopWindow)
	if d.Record(edge, "next").Refused {
		t.Fatal("expired alternation tripped")
	}
	if len(d.pairs) != 1 {
		t.Fatal("idle state was not pruned")
	}
}
func TestMeshLoopPeerBreakerCapResetAndNewFlag(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	d := NewMeshLoopDetector(func() time.Time { return now })
	edge := meshTestEdge()
	if d.InstallPeerBreaker(edge, now) {
		t.Fatal("installed expired breaker")
	}
	if !d.InstallPeerBreaker(edge, now.Add(time.Hour)) {
		t.Fatal("first install not new")
	}
	breakers := d.OpenBreakers()
	if len(breakers) != 1 || !breakers[0].Until.Equal(now.Add(meshBreakerOpen)) {
		t.Fatal("peer breaker not capped")
	}
	if d.InstallPeerBreaker(meshReverse(edge), now.Add(time.Minute)) {
		t.Fatal("repeated install reported new")
	}
	if !reflect.DeepEqual(breakers, d.OpenBreakers()) {
		t.Fatal("existing breaker changed")
	}
	other := edge
	other.Dst.SessionID = "other"
	d.InstallPeerBreaker(other, now.Add(time.Minute))
	d.Reset(MeshPairID(edge))
	if len(d.OpenBreakers()) != 1 || d.Check(edge, "ok").Refused {
		t.Fatal("pair reset failed")
	}
	now = now.Add(time.Minute)
	if len(d.OpenBreakers()) != 0 {
		t.Fatal("peer expiry failed")
	}
	if !d.InstallPeerBreaker(other, now.Add(time.Second)) {
		t.Fatal("expired pair was not newly opened")
	}
	d.ResetAll()
	if len(d.OpenBreakers()) != 0 || len(d.pairs) != 0 {
		t.Fatal("reset all failed")
	}
}
func TestMeshLoopUnicodeNormalization(t *testing.T) {
	if meshTextHash("  Straße\u2003CAFÉ\n") != meshTextHash("strasse cafe\u0301") {
		t.Fatal("normalization mismatch")
	}
}
