package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestEntryFilesHeldWriteOnceCache(t *testing.T) {
	dir, id := t.TempDir(), "held-session"
	c := newEntryFiles()
	send := func(text string) string {
		t.Helper()
		name, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{text}}, time.Unix(100, 0))
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	check := func() {
		t.Helper()
		got, complete, err := c.readHeldComplete(id, dir)
		want, wc, we := wsinbox.HeldComplete(dir)
		if err != nil || we != nil || !complete || !wc || !reflect.DeepEqual(got, want) {
			t.Fatalf("cached=%v (%v, %v), uncached=%v (%v, %v)", got, complete, err, want, wc, we)
		}
		fresh, err := c.readHeld(id, dir)
		if err != nil || !reflect.DeepEqual(fresh, want) {
			t.Fatalf("authoritative=%v, %v; want %v", fresh, err, want)
		}
	}
	first := send("first")
	second := send("second")
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Interrupt: true, Parts: []string{"interrupt"}}, time.Unix(101, 0)); err != nil {
		t.Fatal(err)
	}
	check()
	before := c.heldFileReadCount()
	for range 5 {
		check()
	}
	if n := c.heldFileReadCount() - before; n != 0 {
		t.Fatalf("warm reads=%d", n)
	}
	refused := errors.New("refused")
	if _, err := wsinbox.SteerWithAdmission(dir, first, func(wsinbox.Entry) error { return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	check()
	if c.heldFileReadCount() != before {
		t.Fatal("refusal reread identical bytes")
	}
	if _, err := wsinbox.Steer(dir, second); err != nil {
		t.Fatal(err)
	}
	check()
	if c.heldFileReadCount() != before+1 {
		t.Fatal("steer did not read exactly one fresh name")
	}
	if _, err := wsinbox.Cancel(dir, first); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	check()
	send("after drain")
	check()
	before = c.heldFileReadCount()
	c.drop(id)
	if c.cached(id) {
		t.Fatal("drop retained session")
	}
	check()
	if c.heldFileReadCount() <= before {
		t.Fatal("drop retained held records")
	}
}

func TestEntryFilesHeldUnreadableRetries(t *testing.T) {
	dir, id := t.TempDir(), "held-session"
	name, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{"retry"}}, time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	c := newEntryFiles()
	got, complete, err := c.readHeldComplete(id, dir)
	if err != nil || complete || len(got) != 0 {
		t.Fatalf("unreadable=%v, %v, %v", got, complete, err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	got, complete, err = c.readHeldComplete(id, dir)
	want, _, we := wsinbox.HeldComplete(dir)
	if err != nil || we != nil || !complete || !reflect.DeepEqual(got, want) {
		t.Fatalf("retry=%v, %v, %v; want %v", got, complete, err, want)
	}
	if c.heldFileReadCount() != 2 {
		t.Fatal("unreadable entry was not retried")
	}
	if _, _, err := c.readHeldComplete(id, dir); err != nil {
		t.Fatal(err)
	}
	if c.heldFileReadCount() != 2 {
		t.Fatal("recovered entry was not cached")
	}
	var absent *entryFiles
	fallback, fc, fe := absent.readHeldComplete(id, dir)
	if fe != nil || !fc || !reflect.DeepEqual(fallback, want) {
		t.Fatalf("nil fallback=%v, %v, %v", fallback, fc, fe)
	}
}
