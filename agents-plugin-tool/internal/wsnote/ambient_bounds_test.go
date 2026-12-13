package wsnote

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wsstate"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAmbientByteBounds(t *testing.T) {
	for _, size := range []int{500, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var notes []layeredRecord
			for i := 0; i < 100; i++ {
				notes = append(notes, layeredRecord{Record: Record{Key: fmt.Sprintf("n%03d", i), Value: strings.Repeat("界", size), Priority: 100 - i}, Layer: LayerRepo})
			}
			lead, hidden := boundedLeadNotes(notes, 20, 30)
			worker, more := boundedWorkerNotes(notes)
			body := strings.Repeat("界", size)
			for _, tc := range []struct {
				s   string
				cap int
			}{{lead, 6144}, {worker, 4096}} {
				if !utf8.ValidString(tc.s) || !strings.Contains(tc.s, "n000") {
					t.Fatal("highest priority missing or invalid UTF-8")
				}
				// Every rendered body is whole; nothing is cut mid-text.
				budgeted := tc.s
				for i, line := range strings.SplitAfter(tc.s, "\n") {
					if !strings.HasPrefix(line, "- [repo]") {
						continue
					}
					if !strings.HasSuffix(line, ": "+body+"\n") {
						t.Fatalf("note body cut: %d bytes", len(line))
					}
					// Only the first-ranked note may exceed the budget on its own.
					if i == 0 && len(line) > tc.cap {
						budgeted = strings.TrimPrefix(budgeted, line)
					}
				}
				if len(budgeted) > tc.cap {
					t.Fatalf("remaining notes exceed budget: %d/%d", len(budgeted), tc.cap)
				}
			}
			shown := strings.Count(lead, "[repo]")
			if len(hidden) != 100-shown {
				t.Fatalf("lead hidden %d shown %d", len(hidden), shown)
			}
			if more != 100-strings.Count(worker, "[repo]") {
				t.Fatalf("worker hidden %d", more)
			}
			if size == 10000 {
				// The oversized first note renders whole; later notes degrade to
				// key-only identities (lead) or the hidden count (worker).
				if !strings.HasPrefix(lead, leadNoteLine(notes[0])) || !strings.Contains(lead, "Key only (note.query for the body): [repo] n001") {
					t.Fatal("lead did not render the first note whole and later notes key-only")
				}
				if worker != "- [repo] n000: "+body+"\n" || more != 99 {
					t.Fatalf("worker did not render the first note whole: %d bytes, %d more", len(worker), more)
				}
			}
		})
	}
}

func TestAmbientMachineExemptionAndTimestamp(t *testing.T) {
	opts := isolatedNoteEnv(t)
	root := initGitFixture(t)
	path, err := MachinePath(opts)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("host rule 界\n", 1000)
	if _, err = Write(path, []Record{{Key: "machine", Value: body, WrittenAt: "2026-12-09T00:00:00Z", ExposeToWorkers: true}}); err != nil {
		t.Fatal(err)
	}
	var notes []Record
	for i := 0; i < 80; i++ {
		notes = append(notes, Record{Key: fmt.Sprintf("n%03d", i), Value: strings.Repeat("界", 10000), Priority: 80 - i, ExposeToWorkers: true})
	}
	if _, err = RepoWrite(RepoDir(root), notes); err != nil {
		t.Fatal(err)
	}
	lead := Compute(root, opts, 20, 30)
	worker, err := WorkerNotesBlock(&Cache{}, root, opts, wsstate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{lead.Text, worker} {
		if !strings.Contains(text, body) || strings.Index(text, "[machine]") > strings.Index(text, "[repo]") {
			t.Fatal("machine body lost or reordered")
		}
		if strings.Contains(text, "2026-12-09T00:00:00Z") {
			t.Fatal("ambient timestamp")
		}
		if !utf8.ValidString(text) {
			t.Fatal("invalid utf8")
		}
	}
	for _, tc := range []struct {
		text string
		cap  int
	}{{lead.Text, 6144}, {worker, 4096}} {
		start := strings.Index(tc.text, "- [repo]")
		end := strings.Index(tc.text[start:], "\n+")
		if start < 0 || end < 0 {
			t.Fatal("missing note or overflow")
		}
		// The oversized first-ranked note renders whole and is exempt; the
		// budget bounds the remaining notes.
		rendered := tc.text[start : start+end+1]
		first, rest, _ := strings.Cut(rendered, "\n")
		if !strings.HasSuffix(first, ": "+strings.Repeat("界", 10000)) {
			t.Fatalf("first-ranked note body cut: %d bytes", len(first))
		}
		if size := len(rest); size > tc.cap {
			t.Fatalf("rendered non-machine bytes %d > %d", size, tc.cap)
		}
	}
	if !strings.Contains(lead.Text, fmt.Sprintf("+%d hidden", lead.HiddenTotal())) {
		t.Fatal("lead overflow count")
	}
	if !strings.Contains(worker, "+79 more — call ws/note.query") {
		t.Fatal("worker overflow count")
	}
	stored, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if stored["machine"].WrittenAt != "2026-12-09T00:00:00Z" {
		t.Fatal("storage timestamp lost")
	}
}
