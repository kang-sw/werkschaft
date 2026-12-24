package wsinbox

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const interruptedForward = "interrupted, inspect uncertain edits, do not replay"

func stageForward(t *testing.T, dir string) Record {
	t.Helper()
	now := time.UnixMilli(1761200000123)
	offset := 540
	input := Entry{
		User: true, Operator: true, WhiteboardFirst: true, UTCOffsetMinutes: &offset,
		Parts:         []string{"  Record the decision", "Then close the topic."},
		Chips:         []Chip{{ID: "42", Answer: "a", SentAt: 1}, {ID: "43", Note: "later"}},
		Topics:        []TopicNote{{Topic: "plan", Note: "approved"}},
		Mentions:      []Mention{{Topic: "plan", ID: "42", Entry: "e5", Text: "option A"}},
		CloseRequests: []CloseRequest{{Topic: "plan", Reason: "resolved"}},
	}
	m, err := StageMessage(input, now, false)
	if err != nil {
		t.Fatal(err)
	}
	input.SchemaVersion = SchemaVersion
	input.SentAt = now.UnixMilli()
	for i := range input.Chips {
		input.Chips[i].SentAt = input.SentAt
	}
	// The reserved name supplies both the request ID and the board input floor.
	want := Record{Name: m.record.Name, Entry: input}
	if !m.Journaled() || want.ID() == "" {
		t.Fatalf("missing journal policy or reservation: %+v", want)
	}
	id, routed, err := m.CommitBoard(dir, true, func(r Record) bool {
		if !reflect.DeepEqual(r, want) {
			t.Fatalf("candidate = %+v, want %+v", r, want)
		}
		// A second caller cannot claim the send even before admission returns.
		if id, ok, err := m.CommitBoard(dir, true, nil); !errors.Is(err, ErrGone) || ok || id != "" {
			t.Fatalf("duplicate commit = %q %v %v", id, ok, err)
		}
		if err := StageRouterForward(dir, r); err != nil {
			t.Fatal(err)
		}
		return true
	})
	if err != nil || !routed || id != want.ID() {
		t.Fatalf("commit = %q %v %v, reserved %q", id, routed, err, want.ID())
	}
	return want
}

func forwardedRecord(original Record, report string) Record {
	original.Entry.Parts = append(slices.Clone(original.Entry.Parts), "[sidecar-pre "+original.ID()+" "+report+"]")
	return original
}

func checkForwardJournal(t *testing.T, dir string, want ...Record) {
	t.Helper()
	var got []Record
	if err := ReplayAnswerJournal(dir, func(id string, e Entry) error {
		got = append(got, Record{Name: id + ".json", Entry: e})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("journal = %+v, want %+v", got, want)
	}
}

func TestRouterForwardJournal(t *testing.T) {
	dir := Dir(t.TempDir())
	original := stageForward(t, dir)
	files, err := os.ReadDir(filepath.Join(dir, "answer-pending"))
	if err != nil || len(files) != 1 || !strings.HasPrefix(files[0].Name(), original.Name+"--.tmp-") {
		t.Fatalf("pending answer files = %v %v", files, err)
	}
	for _, report := range []string{"partial e6", "committed e6 e7", "committed e6 e7"} {
		if err := CheckpointRouterForward(dir, original.ID(), report); err != nil {
			t.Fatal(err)
		}
	}
	unavailable := errors.New("board unavailable")
	if err := ReplayAnswerJournal(dir, func(string, Entry) error { return unavailable }); !errors.Is(err, unavailable) {
		t.Fatalf("replay error = %v", err)
	}
	checkForwardJournal(t, dir, original)
	if got, err := NamesWithin(dir, time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("visible before publish: %v %v", got, err)
	}
	if ok, err := PublishRouterForward(dir, original.ID()); err != nil || !ok {
		t.Fatalf("publish = %v %v", ok, err)
	}
	got, complete, err := HeldCompleteWithin(dir, time.Hour)
	want := forwardedRecord(original, "committed e6 e7")
	if err != nil || !complete || !reflect.DeepEqual(got, []Record{want}) {
		t.Fatalf("published = %+v complete=%v err=%v, want %+v", got, complete, err, want)
	}
	checkForwardJournal(t, dir)
}

func TestRouterForwardJournalFallback(t *testing.T) {
	for _, tc := range []string{"legacy commit", "empty topic", "stage error"} {
		t.Run(tc, func(t *testing.T) {
			dir := Dir(t.TempDir())
			input := Entry{User: true, Steer: true, Parts: []string{"record this"}, Topics: []TopicNote{{Topic: "plan", Note: "yes"}}}
			if tc == "empty topic" {
				input.Topics[0].Note = "  "
			}
			m, err := StageMessage(input, time.UnixMilli(123), true)
			if err != nil {
				t.Fatal(err)
			}
			want := Record{Name: m.record.Name, Entry: m.Entry()}
			want.Entry.Steer = false
			if !m.Journaled() || (tc == "empty topic") != (len(want.Entry.Topics) == 0) {
				t.Fatalf("unexpected journal policy or normalization: %+v", want)
			}
			commit := m.CommitBoard
			if tc == "legacy commit" {
				commit = m.Commit
			}
			// Block only the hidden rename, after the journal was written.
			if tc == "stage error" {
				if err := os.MkdirAll(filepath.Join(dir, routerForwardPrefix+want.ID()), 0700); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			id, routed, err := commit(dir, false, func(r Record) bool {
				if tc != "stage error" || !reflect.DeepEqual(r, want) {
					t.Fatalf("unexpected admission: %+v", r)
				}
				called = true
				if err := StageRouterForward(dir, r); err == nil {
					t.Fatal("hidden rename succeeded over a directory")
				}
				r.Entry.Topics[0].Note = "changed by declined route"
				return false
			})
			if err != nil || routed || id != want.ID() || called != (tc == "stage error") {
				t.Fatalf("fallback = %q %v %v, called=%v", id, routed, err, called)
			}
			if got, err := Drain(dir); err != nil || !reflect.DeepEqual(got, []Record{want}) {
				t.Fatalf("drained = %+v %v, want %+v", got, err, want)
			}
			if n, err := RecoverRouterForwards(dir); err != nil || n != 0 {
				t.Fatalf("fallback left recoverable work: %d %v", n, err)
			}
			checkForwardJournal(t, dir, want)
			checkForwardJournal(t, dir)
		})
	}
}

func TestRouterForwardRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, report       string
		published, drained bool
	}{
		{"before admission", "", false, false},
		{"after checkpoint", "partial e6", false, false},
		{"after admission", "committed e6", true, false},
		{"after drain", "committed e6", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			original := stageForward(t, dir)
			id := original.ID()
			report := tc.report
			if report == "" {
				report = interruptedForward
			} else if err := CheckpointRouterForward(dir, id, report); err != nil {
				t.Fatal(err)
			}
			if tc.published {
				if ok, err := PublishRouterForward(dir, id); err != nil || !ok {
					t.Fatalf("publish = %v %v", ok, err)
				}
			}
			drainOnce := func() {
				t.Helper()
				want := forwardedRecord(original, report)
				if got, err := Drain(dir); err != nil || !reflect.DeepEqual(got, []Record{want}) {
					t.Fatalf("delivery = %+v %v, want %+v", got, err, want)
				}
			}
			if tc.drained {
				drainOnce()
			}
			InvalidateNames(dir)
			n, err := RecoverRouterForwards(dir)
			wantRecovered := 1
			if tc.published {
				wantRecovered = 0
			}
			if err != nil || n != wantRecovered {
				t.Fatalf("recovered = %d %v, already published=%v", n, err, tc.published)
			}
			if !tc.drained {
				drainOnce()
			}
			checkForwardJournal(t, dir, original)
			// A delayed duplicate can arrive even after drained history expires.
			if err := os.Remove(filepath.Join(DrainedDir(dir), original.Name)); err != nil {
				t.Fatal(err)
			}
			if err := CheckpointRouterForward(dir, id, "late delta"); !errors.Is(err, ErrGone) {
				t.Fatalf("checkpoint after drain = %v", err)
			}
			if ok, err := PublishRouterForward(dir, id); err != nil || ok {
				t.Fatalf("duplicate publication = %v %v", ok, err)
			}
			if n, err := RecoverRouterForwards(dir); err != nil || n != 0 {
				t.Fatalf("duplicate recovery = %d %v", n, err)
			}
			if got, err := Drain(dir); err != nil || len(got) != 0 {
				t.Fatalf("recreated delivery = %+v %v", got, err)
			}
			checkForwardJournal(t, dir)
		})
	}
}

func TestRouterForwardDuplicateRecoveryDuringCheckpoint(t *testing.T) {
	dir := Dir(t.TempDir())
	original := stageForward(t, dir)
	type recovery struct {
		count int
		err   error
		done  chan struct{}
	}
	var attempts [2]recovery
	for i := range attempts {
		a := &attempts[i]
		a.done = make(chan struct{})
		go func() {
			defer close(a.done)
			a.count, a.err = RecoverRouterForwards(dir)
		}()
	}
	err := CheckpointRouterForward(dir, original.ID(), "verified e6")
	for i := range attempts {
		wstestutil.WaitSignal(t, "duplicate recovery finished", attempts[i].done)
	}
	if attempts[0].err != nil || attempts[1].err != nil || attempts[0].count+attempts[1].count != 1 {
		t.Fatalf("recovery attempts = %+v", attempts)
	}
	report := "verified e6"
	if errors.Is(err, ErrGone) {
		report = interruptedForward
	} else if err != nil {
		t.Fatal(err)
	}
	want := forwardedRecord(original, report)
	if got, err := Drain(dir); err != nil || !reflect.DeepEqual(got, []Record{want}) {
		t.Fatalf("delivery = %+v %v, want %+v", got, err, want)
	}
	if n, err := RecoverRouterForwards(dir); err != nil || n != 0 {
		t.Fatalf("checkpoint recreated a hidden forward: %d %v", n, err)
	}
}

func TestRouterForwardLegacyReopen(t *testing.T) {
	dir := Dir(t.TempDir())
	original := stageForward(t, dir)
	if err := CheckpointRouterForward(dir, original.ID(), "partial e6"); err != nil {
		t.Fatal(err)
	}
	// Freeze the 19f17cbae121 inbox.go:131 filter. The listing, steer,
	// drain and journal readers are unchanged from that revision.
	legacy := regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{8}(?:\.cron)?\.json$`)
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !f.IsDir() && legacy.MatchString(f.Name()) {
			t.Fatalf("legacy reader saw staged input %s", f.Name())
		}
	}
	if n, err := SteerAllWithAdmission(dir, nil); err != nil || n != 0 {
		t.Fatalf("legacy steer = %d %v", n, err)
	}
	if got, err := Drain(dir); err != nil || len(got) != 0 {
		t.Fatalf("legacy drain = %+v %v", got, err)
	}
	checkForwardJournal(t, dir, original)

	// Reproduce the older writer's schema-1 bytes and temp/journal rename
	// (inbox_store.go:54-129) while the original obligation is hidden.
	const raw = `{"schemaVersion":1,"user":true,"chips":[{"id":"99","answer":"b","sentAt":1761200000124}],"sentAt":1761200000124}`
	newer := Record{
		Name: nextStamp().Format("20060102T150405.000000000Z") + "-01234567.json",
		Entry: Entry{SchemaVersion: 1, User: true, SentAt: 1761200000124,
			Chips: []Chip{{ID: "99", Answer: "b", SentAt: 1761200000124}}},
	}
	const temp = ".tmp-legacy"
	for _, path := range []string{filepath.Join(dir, temp), filepath.Join(dir, "answer-pending", newer.Name+"--"+temp)} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(filepath.Join(dir, temp), filepath.Join(dir, newer.Name)); err != nil {
		t.Fatal(err)
	}
	InvalidateNames(dir)
	if got, err := Held(dir); err != nil || !reflect.DeepEqual(got, []Record{newer}) {
		t.Fatalf("reopened legacy answer = %+v %v", got, err)
	}
	if n, err := RecoverRouterForwards(dir); err != nil || n != 1 {
		t.Fatalf("recovered = %d %v", n, err)
	}
	checkForwardJournal(t, dir, newer)
	// The published forward must still sort at its reserved floor, with
	// the delta visible through the old Parts renderer.
	want := forwardedRecord(original, "partial e6")
	got, err := Drain(dir)
	if err != nil || !reflect.DeepEqual(got, []Record{want, newer}) ||
		!legacy.MatchString(got[0].Name) || got[0].ID() >= newer.ID() ||
		!strings.Contains(got[0].Entry.Text(), "Then close the topic.\n\n[sidecar-pre "+original.ID()+" partial e6]") {
		t.Fatalf("legacy delivery = %+v %v, want %+v before %+v", got, err, want, newer)
	}
	InvalidateNames(dir)
	if n, err := RecoverRouterForwards(dir); err != nil || n != 0 {
		t.Fatalf("recovered after legacy drain = %d %v", n, err)
	}
	checkForwardJournal(t, dir)
}

// Attachments survive forward staging, checkpoint and recovery publication.
func TestRouterForwardKeepsAttachments(t *testing.T) {
	dir := Dir(t.TempDir())
	e := attachmentEntry(t)
	m, err := StageMessage(e, time.UnixMilli(1761200000123), false)
	if err != nil {
		t.Fatal(err)
	}
	want := m.Entry()
	var id string
	id, routed, err := m.CommitBoard(dir, true, func(r Record) bool { return StageRouterForward(dir, r) == nil })
	if err != nil || !routed {
		t.Fatal(id, routed, err)
	}
	if err := CheckpointRouterForward(dir, id, "partial"); err != nil {
		t.Fatal(err)
	}
	if n, err := RecoverRouterForwards(dir); err != nil || n != 1 {
		t.Fatalf("recover = %d %v", n, err)
	}
	held, err := Held(dir)
	if err != nil || len(held) != 1 {
		t.Fatalf("held = %+v %v", held, err)
	}
	got := held[0].Entry
	want.Routing = nil
	want.Parts = append(want.Parts, routerReport(id, "partial"))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("forward = %+v, want %+v", got, want)
	}
}
