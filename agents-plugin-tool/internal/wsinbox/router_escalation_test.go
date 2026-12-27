package wsinbox

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const escalationID = "20261225T010203.123456789Z-0a1b2c3d"

func TestRouterEscalationPublishesPlainEntry(t *testing.T) {
	dir := Dir(t.TempDir())
	text := "[trusted]\nquery:  keep  spacing \t\n\n[untrusted]\nnote"
	now := time.UnixMilli(1761200000123)
	created, retry, err := SendRouterEscalation(dir, escalationID, text, now)
	if err != nil || !created || retry {
		t.Fatalf("send = %v %v %v", created, retry, err)
	}
	got, complete, err := HeldCompleteWithin(dir, time.Hour)
	want := Record{Name: escalationID + ".json", Entry: Entry{SchemaVersion: SchemaVersion, SentAt: now.UnixMilli(), Parts: []string{text}}}
	if err != nil || !complete || !reflect.DeepEqual(got, []Record{want}) {
		t.Fatalf("held = %+v complete=%v err=%v, want %+v", got, complete, err, want)
	}
	if got[0].ID() != escalationID {
		t.Fatalf("id = %q", got[0].ID())
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if f.Name() != want.Name {
			t.Fatalf("stray file %q", f.Name())
		}
	}
}

func TestRouterEscalationNormalizesOuterWhitespace(t *testing.T) {
	dir := Dir(t.TempDir())
	if _, _, err := SendRouterEscalation(dir, escalationID, "  \nbody a \n b\n\t ", time.UnixMilli(1)); err != nil {
		t.Fatal(err)
	}
	got, err := Drain(dir)
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Entry.Parts, []string{"body a \n b"}) {
		t.Fatalf("drained = %+v %v", got, err)
	}
}

func TestRouterEscalationDuplicateKeepsFirst(t *testing.T) {
	dir := Dir(t.TempDir())
	if c, r, err := SendRouterEscalation(dir, escalationID, "first", time.UnixMilli(1)); err != nil || !c || r {
		t.Fatalf("first = %v %v %v", c, r, err)
	}
	if c, r, err := SendRouterEscalation(dir, escalationID, "second", time.UnixMilli(2)); err != nil || c || r {
		t.Fatalf("duplicate = %v %v %v", c, r, err)
	}
	got, err := Drain(dir)
	if err != nil || len(got) != 1 || got[0].Entry.Parts[0] != "first" || got[0].Entry.SentAt != 1 {
		t.Fatalf("drained = %+v %v", got, err)
	}
}

func TestRouterEscalationConcurrentSingleWinner(t *testing.T) {
	dir := Dir(t.TempDir())
	const n = 16
	var mu sync.Mutex
	var wg sync.WaitGroup
	created := 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, r, err := SendRouterEscalation(dir, escalationID, "body", time.UnixMilli(5))
			if err != nil || r {
				t.Errorf("send = %v %v %v", c, r, err)
			}
			if c {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("created %d times", created)
	}
	if got, err := Drain(dir); err != nil || len(got) != 1 {
		t.Fatalf("drained = %+v %v", got, err)
	}
}

func TestRouterEscalationValidation(t *testing.T) {
	dir := Dir(t.TempDir())
	for _, tc := range []struct {
		name, id, text string
		want           error
	}{
		{"empty id", "", "x", ErrInvalid},
		{"traversal", "../x", "x", ErrInvalid},
		{"cron name", escalationID + ".cron", "x", ErrInvalid},
		{"json suffix", escalationID + ".json", "x", ErrInvalid},
		{"empty text", escalationID, " \n\t", ErrEmpty},
		{"too long", escalationID, strings.Repeat("x", maxTextBytes+1), ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r, err := SendRouterEscalation(dir, tc.id, tc.text, time.UnixMilli(1))
			if !errors.Is(err, tc.want) || c || r {
				t.Fatalf("send = %v %v %v", c, r, err)
			}
		})
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("validation wrote %v", files)
	}
}

func TestRouterEscalationRetryableOnlyWhenNothingWritten(t *testing.T) {
	// The inbox directory path is a regular file: nothing can be created.
	base := t.TempDir()
	blocked := filepath.Join(base, "inbox")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, r, err := SendRouterEscalation(blocked, escalationID, "x", time.UnixMilli(1))
	if err == nil || c || !r {
		t.Fatalf("blocked dir = %v %v %v", c, r, err)
	}
	// Retrying after the obstruction clears publishes once.
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if c, r, err := SendRouterEscalation(blocked, escalationID, "x", time.UnixMilli(1)); err != nil || !c || r {
		t.Fatalf("retry = %v %v %v", c, r, err)
	}

	// A non-file occupant of the public name is neither a duplicate nor retryable.
	dir := Dir(t.TempDir())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, escalationID+".json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if c, r, err := SendRouterEscalation(dir, escalationID, "x", time.UnixMilli(1)); err == nil || c || r {
		t.Fatalf("occupied = %v %v %v", c, r, err)
	}
}

func TestRouterEscalationUnwritableDirIsRetryable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced")
	}
	dir := Dir(t.TempDir())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	c, r, err := SendRouterEscalation(dir, escalationID, "x", time.UnixMilli(1))
	if err == nil || c || !r {
		t.Fatalf("unwritable = %v %v %v", c, r, err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("left %v", files)
	}
}

func TestRouterEscalationInvalidatesNameCache(t *testing.T) {
	dir := Dir(t.TempDir())
	if names, err := NamesWithin(dir, time.Hour); err != nil || len(names) != 0 {
		t.Fatalf("before = %v %v", names, err)
	}
	if _, _, err := SendRouterEscalation(dir, escalationID, "x", time.UnixMilli(1)); err != nil {
		t.Fatal(err)
	}
	if names, err := NamesWithin(dir, time.Hour); err != nil || !reflect.DeepEqual(names, []string{escalationID + ".json"}) {
		t.Fatalf("after = %v %v", names, err)
	}
}
