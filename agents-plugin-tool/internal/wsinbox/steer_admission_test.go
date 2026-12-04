package wsinbox

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestSteeredFromRoundTripAndT0UnknownFields(t *testing.T) {
	dir := Dir(t.TempDir())
	now := time.Now()
	origName, _, err := Send(dir, Entry{Parts: []string{"promote me"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	origID := Record{Name: origName}.ID()

	steeredName, err := SteerWithAdmission(dir, origName, func(Entry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	held, err := Held(dir)
	if err != nil || len(held) != 1 || held[0].Name != steeredName {
		t.Fatalf("held after steer = %+v, err=%v", held, err)
	}
	if held[0].Entry.SteeredFrom != origID {
		t.Fatalf("SteerWithAdmission SteeredFrom = %q, want %q", held[0].Entry.SteeredFrom, origID)
	}

	// SteerAllRemappedWithAdmission also stamps SteeredFrom for each promoted entry.
	aName, _, err := Send(dir, Entry{Parts: []string{"a"}}, now.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	bName, _, err := Send(dir, Entry{Parts: []string{"b"}}, now.Add(2*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	remapped, err := SteerAllRemappedWithAdmission(dir, func([]Entry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	held, err = Held(dir)
	if err != nil || len(held) != 3 {
		t.Fatalf("held after steer-all = %+v, err=%v", held, err)
	}
	wantFrom := map[string]string{
		Record{Name: steeredName}.ID():  origID,
		remapped[Record{Name: aName}.ID()]: Record{Name: aName}.ID(),
		remapped[Record{Name: bName}.ID()]: Record{Name: bName}.ID(),
	}
	for _, rec := range held {
		if got, want := rec.Entry.SteeredFrom, wantFrom[rec.ID()]; got != want || want == "" {
			t.Fatalf("held %s (%s) SteeredFrom = %q, want %q", rec.Name, rec.ID(), got, want)
		}
	}

	// T0 compatibility: old entry JSON without steeredFrom and new entry JSON
	// carrying unknown fields alongside steeredFrom both decode cleanly.
	var oldEntry Entry
	if err := json.Unmarshal([]byte(`{"parts":["legacy"],"steer":true}`), &oldEntry); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if oldEntry.SteeredFrom != "" || !oldEntry.Steer {
		t.Fatalf("legacy entry = %+v", oldEntry)
	}
	var legacyReaderView struct {
		Parts []string `json:"parts"`
		Steer bool     `json:"steer,omitempty"`
	}
	raw, err := json.Marshal(held[0].Entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &legacyReaderView); err != nil {
		t.Fatalf("old reader shape failed on SteeredFrom entry: %v", err)
	}
	if !legacyReaderView.Steer || len(legacyReaderView.Parts) != 1 || legacyReaderView.Parts[0] != "promote me" {
		t.Fatalf("old reader view lost data: %+v", legacyReaderView)
	}
}

func TestSteerAdmissionReusesEntryRead(t *testing.T) {
	for _, reject := range []bool{false, true} {
		dir := Dir(t.TempDir())
		name, _, err := Send(dir, Entry{Parts: []string{"held"}, Chips: []Chip{{ID: "01", Answer: "ok"}}}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		refused := errors.New("refused")
		calls := 0
		before := wsstate.FileIOCounters()["file_io_read_file"]
		_, err = SteerWithAdmission(dir, name, func(entry Entry) error {
			calls++
			if entry.Steer || len(entry.Chips) != 1 || entry.Chips[0].Answer != "ok" {
				t.Fatalf("admission did not receive original entry: %+v", entry)
			}
			if reject {
				return refused
			}
			return nil
		})
		if got := wsstate.FileIOCounters()["file_io_read_file"] - before; got != 1 {
			t.Fatalf("steer admission did %d file reads, want the existing single entry read", got)
		}
		if calls != 1 || reject != errors.Is(err, refused) || (!reject && err != nil) {
			t.Fatalf("calls=%d, reject=%v, err=%v", calls, reject, err)
		}
		held, err := Held(dir)
		if err != nil || len(held) != 1 || held[0].Entry.Steer == reject {
			t.Fatalf("steer state after admission: %+v, %v", held, err)
		}
		if reject && held[0].Name != name {
			t.Fatal("refusal failed to restore original held name")
		}
	}
}
