package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// --- notes: reading ---

func prepareNotePaths(t *testing.T, s *Server, key string) map[wsnote.Layer]string {
	t.Helper()
	paths, err := wsnote.ReadPaths(s.root, s.sessionConfigOptions(key), s.stateOptions())
	if err != nil || len(paths) != 4 {
		t.Fatalf("note paths = %v, %v", paths, err)
	}
	return paths
}

// writePrepareNotes stores records past the server, as another process would.
// A record whose Visible is false ends up muted.
func writePrepareNotes(t *testing.T, s *Server, key string, layer wsnote.Layer, records ...wsnote.Record) {
	t.Helper()
	path := prepareNotePaths(t, s, key)[layer]
	var muted []string
	for _, rec := range records {
		if !rec.Visible {
			muted = append(muted, rec.Key)
		}
	}
	var err error
	if layer == wsnote.LayerRepo {
		if _, err = wsnote.RepoWrite(path, records); err == nil && len(muted) > 0 {
			err = wsnote.RepoSetVisible(path, muted, false)
		}
	} else {
		if _, err = wsnote.Write(path, records); err == nil && len(muted) > 0 {
			err = wsnote.SetVisible(path, muted, false)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// prepareNote is a visible note that workers may see.
func prepareNote(key, value string, priority int) wsnote.Record {
	return wsnote.Record{Key: key, Value: value, Priority: priority, WrittenAt: "2026-01-01T00:00:00Z", Visible: true, ExposeToWorkers: true}
}

func prepareNoteIDs(notes []PrepareNoteIndexEntry) []string {
	var ids []string
	for _, note := range notes {
		ids = append(ids, note.id())
	}
	return ids
}

func prepareSentNoteIDs(resp PrepareResponse) []string {
	var ids []string
	for _, note := range resp.Notes {
		ids = append(ids, note.Layer+":"+note.Key)
	}
	return ids
}

func TestPrepareNotePaletteOrderAndContent(t *testing.T) {
	t.Parallel()
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow}.open(t)
	newer := prepareNote("z.newer", "text", 5)
	newer.WrittenAt = "2026-02-01T00:00:00Z"
	writePrepareNotes(t, s, key, wsnote.LayerRepo, prepareNote("same", "repo", 5), prepareNote("top", "first line\n\n\tsecond   line "+strings.Repeat("한", 200), 9))
	writePrepareNotes(t, s, key, wsnote.LayerClone, prepareNote("same", "clone", 5), newer)
	writePrepareNotes(t, s, key, wsnote.LayerWorktree, prepareNote("same", "worktree", 5), prepareNote("a.first", "text", 5))
	writePrepareNotes(t, s, key, wsnote.LayerMachine, prepareNote("m.low", "text", 0), prepareNote("m.high", "text", 1))

	notes := mustPreparePalette(t, s, key).Notes
	expectPrepareIDs(t, "notes", prepareNoteIDs(notes),
		"machine:m.high", "machine:m.low",
		"repo:top", "clone:z.newer", "worktree:a.first", "worktree:same", "clone:same", "repo:same")
	top := notes[2]
	if !strings.HasPrefix(top.Value, "first line\n\n\tsecond   line ") || top.Hash != prepareContentHash(top.Value) ||
		top.Priority != 9 || !top.ExposeToWorkers || top.WrittenAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("entry = %+v", top)
	}
	if !strings.HasPrefix(top.Summary, "first line second line 한") || !strings.HasSuffix(top.Summary, "한…") || len(top.Summary) > prepareNoteSummaryMaxByte {
		t.Fatalf("summary = %q", top.Summary)
	}
}

func TestPrepareNoteMutedNeverLeaves(t *testing.T) {
	t.Parallel()
	const secret = "zebra-secret"
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprintf("fallback=%t", fallback), func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			for _, layer := range []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo} {
				muted := prepareNote("zebra.muted", secret, 9)
				muted.Visible = false
				writePrepareNotes(t, r.s, r.key, layer, muted)
			}
			writePrepareNotes(t, r.s, r.key, wsnote.LayerRepo, prepareNote("zebra.shown", "visible text", 1))
			r.setCaller("claude", "claude-self")
			r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) {
				if fallback {
					return "", errors.New("down")
				}
				return `{"intent_status":"ALLOW","note_keys":["zebra.muted","repo:zebra.muted","zebra.shown"],"situational_note":""}`, nil
			})
			expectPrepareIDs(t, "palette", prepareNoteIDs(mustPreparePalette(t, r.s, r.key).Notes), "repo:zebra.shown")
			got := r.call(t, map[string]any{"intent": "clean the zebra"})
			if (got.FallbackMode != PrepareFallbackNone) != fallback {
				t.Fatalf("fallback = %q", got.FallbackMode)
			}
			expectPrepareIDs(t, "sent", prepareSentNoteIDs(got), "repo:zebra.shown")
			if text := r.calls[0].Prompt + mustMarshalJSON(t, got); strings.Contains(text, secret) || strings.Contains(text, "zebra.muted") {
				t.Fatalf("a muted note leaked: %s", text)
			}
		})
	}
}

func TestPrepareNoteWorkerSeesOnlyExposed(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	hidden := prepareNote("lead.only", "for the lead", 9)
	hidden.ExposeToWorkers = false
	writePrepareNotes(t, r.s, r.key, wsnote.LayerMachine, hidden, prepareNote("shared", "for all", 1))
	writePrepareNotes(t, r.s, r.key, wsnote.LayerRepo, hidden)
	r.setCaller("claude", "claude-self")
	r.selector(prepareReplies(`{"intent_status":"ALLOW","note_keys":["machine:lead.only","lead.only","shared"],"situational_note":""}`))

	got := r.call(t, map[string]any{"intent": "x"})
	expectPrepareIDs(t, "lead notes", prepareSentNoteIDs(got), "machine:lead.only", "machine:shared", "repo:lead.only")

	worker, err := r.s.sessions.mint(r.s.root, roleDelegate, r.key)
	if err != nil {
		t.Fatal(err)
	}
	r.key = worker
	r.setCaller("claude", "claude-self")
	got = r.call(t, map[string]any{"intent": "x"})
	expectPrepareIDs(t, "worker notes", prepareSentNoteIDs(got), "machine:shared")
	if prompt := r.calls[len(r.calls)-1].Prompt; strings.Contains(prompt, "lead.only") || !strings.Contains(prompt, "- machine:shared (priority 1): for all\n") {
		t.Fatalf("worker prompt = %s", prompt)
	}
}

// Another process may change a store at any time, so each read is fresh with
// and without the server's note cache.
func TestPrepareNoteReadsAreFresh(t *testing.T) {
	t.Parallel()
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cache=%t", cached), func(t *testing.T) {
			t.Parallel()
			s, key := prepareSession{mode: wsflowmode.ModeWSFlow}.open(t)
			s.notes = nil
			if cached {
				s.notes = wsnote.NewCache()
			}
			if notes := mustPreparePalette(t, s, key).Notes; notes != nil {
				t.Fatalf("notes = %+v", notes)
			}
			layers := []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo}
			for _, value := range []string{"one", "two"} {
				for _, layer := range layers {
					writePrepareNotes(t, s, key, layer, prepareNote("n", value, 0))
				}
				notes := mustPreparePalette(t, s, key).Notes
				expectPrepareIDs(t, "notes", prepareNoteIDs(notes), "machine:n", "worktree:n", "clone:n", "repo:n")
				for _, note := range notes {
					if note.Value != value {
						t.Fatalf("%s = %q, want %q", note.id(), note.Value, value)
					}
				}
			}
		})
	}
}

func TestPrepareNoteUnreadableLayerIsLeftOut(t *testing.T) {
	t.Parallel()
	for _, cached := range []bool{false, true} {
		for _, broken := range []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo} {
			t.Run(fmt.Sprintf("cache=%t/%s", cached, broken), func(t *testing.T) {
				t.Parallel()
				s, key := prepareSession{mode: wsflowmode.ModeWSFlow}.open(t)
				if cached {
					s.notes = wsnote.NewCache()
				}
				var want []string
				for _, layer := range []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo} {
					writePrepareNotes(t, s, key, layer, prepareNote("n", "text", 0))
					if layer != broken {
						want = append(want, string(layer)+":n")
					}
				}
				// A repo store is a directory of files; a file in its place
				// makes the whole layer unreadable.
				path := prepareNotePaths(t, s, key)[broken]
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{broken"), 0o644); err != nil {
					t.Fatal(err)
				}
				expectPrepareIDs(t, "surviving notes", prepareNoteIDs(mustPreparePalette(t, s, key).Notes), want...)
			})
		}
	}
}

// prepareNoteFiles maps every file of the four note stores to its content.
func prepareNoteFiles(t *testing.T, s *Server, key string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, path := range prepareNotePaths(t, s, key) {
		matches, err := filepath.Glob(path + "*")
		if err != nil {
			t.Fatal(err)
		}
		inside, err := filepath.Glob(filepath.Join(path, "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range append(matches, inside...) {
			if info, err := os.Stat(file); err != nil {
				t.Fatal(err)
			} else if info.IsDir() {
				files[file] = "(directory)"
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			files[file] = string(data)
		}
	}
	return files
}

func TestPrepareMemoryLeavesNoteStoresAlone(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("claude", "claude-self")
	r.selector(prepareReplies(`{"intent_status":"ALLOW","note_keys":["n"],"situational_note":""}`))
	r.call(t, map[string]any{"intent": "x"})
	if files := prepareNoteFiles(t, r.s, r.key); len(files) != 0 {
		t.Fatalf("prepare created %v", files)
	}
	for _, layer := range []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo} {
		writePrepareNotes(t, r.s, r.key, layer, prepareNote("n", "text", 0))
	}
	before := prepareNoteFiles(t, r.s, r.key)
	if got := r.call(t, map[string]any{"intent": "x"}); len(got.Notes) != 4 {
		t.Fatalf("notes = %+v", got.Notes)
	}
	if after := prepareNoteFiles(t, r.s, r.key); len(before) < 4 || !maps.Equal(before, after) {
		t.Fatalf("stores changed from %v to %v", before, after)
	}
}

// --- notes: selection ---

// prepareNotePalette is a lead palette with one 4-priority note per ID.
func prepareNotePalette(size int, ids ...string) *PreparePalette {
	p := prepareTestPalette(0, 0)
	p.IsLead = true
	for _, id := range ids {
		layer, key, _ := strings.Cut(id, ":")
		p.Notes = append(p.Notes, prepareNoteEntry(layer, key, strings.Repeat("v", size)))
	}
	return p
}

func prepareNoteEntry(layer, key, value string) PrepareNoteIndexEntry {
	return PrepareNoteIndexEntry{Key: key, Layer: layer, Priority: 4, Summary: prepareOneLine(value, prepareNoteSummaryMaxByte), Value: value, Hash: prepareContentHash(value)}
}

func TestPrepareNotePromptIndex(t *testing.T) {
	t.Parallel()
	p := prepareNotePalette(0)
	prompt := func(intent string) string {
		return buildPrepareSelectorPrompt(prepareSelection{intent: intent, palette: p})
	}
	if text := prompt("deploy"); strings.Contains(text, "Notes:") || strings.Contains(text, "- notes:") {
		t.Fatalf("prompt without notes = %s", text)
	}
	p.Notes = []PrepareNoteIndexEntry{prepareNoteEntry("machine", "deploy.window", "only on\nweekdays"), prepareNoteEntry("repo", "style", "tabs")}
	text := prompt("deploy the site")
	for _, want := range []string{
		"\nNotes:\n- machine:deploy.window (priority 4): only on weekdays\n- repo:style (priority 4): tabs\n",
		"\n- notes: machine:deploy.window\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt lacks %q:\n%s", want, text)
		}
	}
	if text := prompt("unrelated"); strings.Contains(text, "- notes:") {
		t.Errorf("unrelated intent got a hint:\n%s", text)
	}

	bare := len(prompt("unrelated"))
	for i := range 500 {
		p.Notes = append(p.Notes, prepareNoteEntry("clone", fmt.Sprintf("bulk.%03d", i), strings.Repeat("filler ", 40)))
	}
	text = prompt("unrelated")
	if grown := len(text) - bare; grown < prepareNoteIndexMaxByte/2 || grown > prepareNoteIndexMaxByte+100 {
		t.Fatalf("500 notes add %d bytes", grown)
	}
	if !strings.Contains(text, "- machine:deploy.window") || !strings.Contains(text, " more notes are not listed)") {
		t.Fatalf("prompt = %s", text)
	}
}

func TestPrepareNoteKeywordMatch(t *testing.T) {
	t.Parallel()
	p := prepareNotePalette(0)
	p.Notes = []PrepareNoteIndexEntry{
		prepareNoteEntry("machine", "gpu.remote", "Heavy rendering goes to the desktop."),
		prepareNoteEntry("clone", "release.checklist", "Tag the release after the changelog."),
		prepareNoteEntry("repo", "한국어.문서", "번역 규칙"),
	}
	for _, tc := range []struct {
		name, intent, step string
		want               []string
	}{
		{"key word", "check the GPU", "", []string{"machine:gpu.remote"}},
		{"key word in step", "go on", "release", []string{"clone:release.checklist"}},
		{"two summary words", "rendering on my desktop", "", []string{"machine:gpu.remote"}},
		{"one summary word", "clean the desktop", "", nil},
		{"common words", "the rule goes to all", "", nil},
		{"closest first", "gpu release changelog", "", []string{"clone:release.checklist", "machine:gpu.remote"}},
		{"other script", "문서 수정", "", []string{"repo:한국어.문서"}},
		{"nothing", "", "", nil},
	} {
		expectPrepareIDs(t, tc.name, matchPrepareNotes(tc.intent, tc.step, p), tc.want...)
		expectPrepareIDs(t, tc.name+" fallback", deterministicPrepareSelection(tc.intent, tc.step, p, prepareKeywordMatch{}).NoteKeys, tc.want...)
	}
	for i := range 20 {
		p.Notes = append(p.Notes, prepareNoteEntry("repo", fmt.Sprintf("gpu.%02d", i), "text"))
	}
	if ids := matchPrepareNotes("gpu", "", p); len(ids) != prepareNoteMatchMax {
		t.Fatalf("matched %d notes", len(ids))
	}
}

// --- notes: injection ---

func selectPrepareNotes(keys ...string) PrepareSelectorOutput {
	return PrepareSelectorOutput{IntentStatus: PrepareIntentAllow, NoteKeys: keys}
}

func TestPrepareNoteInjectionResolvesAndDedups(t *testing.T) {
	t.Parallel()
	p := prepareNotePalette(10, "machine:b", "worktree:a", "clone:c", "repo:a")
	for _, tc := range []struct {
		name       string
		keys, want []string
	}{
		{"exact ID", []string{"repo:a"}, []string{"repo:a"}},
		{"bare key in every layer", []string{"a"}, []string{"worktree:a", "repo:a"}},
		{"palette order", []string{"clone:c", "repo:a", "b"}, []string{"machine:b", "clone:c", "repo:a"}},
		{"unknown", []string{"nope", "machine:a", "repo:", ""}, nil},
		{"named twice", []string{"b", "machine:b", "b"}, []string{"machine:b"}},
	} {
		ledger := newPrepareLedger(0, "")
		resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: selectPrepareNotes(tc.keys...)})
		expectPrepareIDs(t, tc.name, prepareSentNoteIDs(resp), tc.want...)
		if len(ledger.DeliveredNotes) != len(tc.want) {
			t.Errorf("%s: ledger = %v", tc.name, ledger.DeliveredNotes)
		}
	}

	ledger := newPrepareLedger(0, "")
	in := prepareInjection{Palette: p, Selection: selectPrepareNotes("a", "b")}
	resp := injectPrepare(t, &ledger, in)
	if len(resp.Notes) != 3 || resp.Notes[0] != (PrepareNoteItem{Key: "b", Layer: "machine", Value: "vvvvvvvvvv"}) || ledger.DeliveredNotes["machine:b"] != p.Notes[0].Hash {
		t.Fatalf("notes = %+v, ledger = %v", resp.Notes, ledger.DeliveredNotes)
	}
	resp = injectPrepare(t, &ledger, in)
	if data := mustMarshalJSON(t, resp); !strings.Contains(data, `"notes":[]`) || strings.Contains(data, `"rationale"`) {
		t.Fatalf("repeat = %s", data)
	}
	p.Notes[3] = prepareNoteEntry("repo", "a", "changed")
	expectPrepareIDs(t, "changed", prepareSentNoteIDs(injectPrepare(t, &ledger, in)), "repo:a")
	in.ForceRedeliver = true
	expectPrepareIDs(t, "forced", prepareSentNoteIDs(injectPrepare(t, &ledger, in)), "machine:b", "worktree:a", "repo:a")

	// A blocked action still gets its notes.
	ledger = newPrepareLedger(0, "")
	in.Selection.IntentStatus = PrepareIntentBlock
	expectPrepareIDs(t, "blocked", prepareSentNoteIDs(injectPrepare(t, &ledger, in)), "machine:b", "worktree:a", "repo:a")
}

func TestPrepareNoteRoleCaps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lead  bool
		limit int
		want  []string
	}{
		{true, PrepareNoteByteCapLead, []string{"repo:n0", "repo:n1", "repo:n2", "repo:small"}},
		{false, PrepareNoteByteCapWorker, []string{"repo:n0", "repo:n1", "repo:small"}},
	} {
		p := prepareNotePalette(1960, "repo:n0", "repo:n1", "repo:n2", "repo:n3")
		p.IsLead = tc.lead
		p.Notes = append(p.Notes, prepareNoteEntry("repo", "small", "s"))
		ledger := newPrepareLedger(0, "")
		resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: selectPrepareNotes("n0", "n1", "n2", "n3", "small")})
		// The note that does not fit is skipped, and a later one still goes out.
		expectPrepareIDs(t, "sent", prepareSentNoteIDs(resp), tc.want...)
		if size := len(mustMarshalJSON(t, resp.Notes)); size > tc.limit {
			t.Errorf("lead=%t: notes take %d of %d bytes", tc.lead, size, tc.limit)
		}
		expectPrepareIDs(t, "recorded", slices.Sorted(maps.Keys(ledger.DeliveredNotes)), tc.want...)

		// The cap is exact, and a note over it is never cut.
		frame := len(mustMarshalJSON(t, []PrepareNoteItem{{Key: "x", Layer: "repo"}}))
		for extra, want := range map[int]int{0: 1, 1: 0} {
			value := strings.Repeat("v", tc.limit-frame+extra)
			p.Notes = []PrepareNoteIndexEntry{prepareNoteEntry("repo", "x", value)}
			ledger := newPrepareLedger(0, "")
			resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: selectPrepareNotes("x")})
			if len(resp.Notes) != want || len(ledger.DeliveredNotes) != want || want == 1 && resp.Notes[0].Value != value {
				t.Errorf("lead=%t, %d over the cap: sent %d, recorded %v", tc.lead, extra, len(resp.Notes), ledger.DeliveredNotes)
			}
		}
	}
}

func prepareRationaleItems(n, size int) []PrepareRationaleItem {
	var items []PrepareRationaleItem
	for i := range n {
		items = append(items, PrepareRationaleItem{Commit: fmt.Sprintf("%08d", i), Summary: strings.Repeat("s", size)})
	}
	return items
}

func TestPrepareMemoryYieldsToRulesAndTools(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("r", 3300)
	p := prepareTestPalette(1, 600, [2]string{"r1", text}, [2]string{"r2", text})
	p.IsLead = true
	for i := range 3 {
		p.Notes = append(p.Notes, prepareNoteEntry("repo", fmt.Sprintf("n%d", i), strings.Repeat("v", 2000)))
	}
	in := prepareInjection{Palette: p, Selection: prepareAllow([]string{"r1", "r2"}, []string{"t00"}), Rationale: prepareRationaleItems(1, 900)}
	in.Selection.NoteKeys = []string{"n0", "n1", "n2"}
	ledger := newPrepareLedger(0, "")
	resp := injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "rules", prepareRuleIDs(resp), "r1", "r2")
	expectPrepareIDs(t, "tools", resp.UnlockedTools, "t00")
	if len(resp.Notes)+len(resp.Rationale)+len(ledger.DeliveredNotes) != 0 {
		t.Fatalf("notes %q, rationale %+v, ledger %v", prepareSentNoteIDs(resp), resp.Rationale, ledger.DeliveredNotes)
	}

	// With the rules delivered, notes go first and rationale gets the rest.
	in.Rationale = prepareRationaleItems(10, 500)
	resp = injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "notes", prepareSentNoteIDs(resp), "repo:n0", "repo:n1", "repo:n2")
	if n := len(resp.Rationale); n == 0 || n == 10 {
		t.Fatalf("rationale has %d items", n)
	}
	if room := PrepareResponseByteCap - len(mustMarshalJSON(t, resp)); room > 600 {
		t.Fatalf("%d bytes left unused", room)
	}
}

func TestPrepareRationaleByteCap(t *testing.T) {
	t.Parallel()
	ledger := newPrepareLedger(0, "")
	items := prepareRationaleItems(30, 280)
	resp := injectPrepare(t, &ledger, prepareInjection{Palette: prepareTestPalette(0, 0), Selection: prepareAllow(nil, nil), Rationale: items})
	size := len(mustMarshalJSON(t, resp.Rationale))
	if size > PrepareRationaleByteCap || size < PrepareRationaleByteCap-350 || !slices.Equal(resp.Rationale, items[:len(resp.Rationale)]) {
		t.Fatalf("%d items take %d bytes", len(resp.Rationale), size)
	}
}

// --- rationale ---

func TestPrepareRationaleSanitizesQueries(t *testing.T) {
	t.Parallel()
	type queries = []PrepareRationaleQuery
	for _, tc := range []struct {
		name     string
		in, want queries
		conflict bool
	}{
		{"none", nil, nil, false},
		{"trimmed", queries{{Query: " a ", Paths: []string{" x.go ", "", "  "}}}, queries{{Query: "a", Paths: []string{"x.go"}}}, false},
		{"empty ones do not count", queries{{}, {Query: " ", Paths: []string{" "}, Site: "\t", Pickaxe: "\n"}, {Query: "a"}, {Site: "f#L1"}}, queries{{Query: "a"}, {Site: "f#L1"}}, false},
		{"at most two", queries{{Query: "a"}, {Pickaxe: "b"}, {Query: "c", Site: "s", Pickaxe: "p"}}, queries{{Query: "a"}, {Pickaxe: "b"}}, false},
		{"paths win", queries{{Query: "a", Paths: []string{"x"}, Site: "s", Pickaxe: "p"}}, queries{{Query: "a", Paths: []string{"x"}}}, true},
		{"site beats pickaxe", queries{{Site: "s", Pickaxe: "p"}}, queries{{Site: "s"}}, true},
		{"blank paths do not win", queries{{Paths: []string{" "}, Pickaxe: "p"}}, queries{{Pickaxe: "p"}}, false},
	} {
		got, conflict := sanitizePrepareRationaleQueries(tc.in)
		if !reflect.DeepEqual(got, tc.want) || conflict != tc.conflict {
			t.Errorf("%s: %+v, %t", tc.name, got, conflict)
		}
	}
}

func TestPrepareRationaleItems(t *testing.T) {
	t.Parallel()
	commit := func(hash string, score float64) wsrationale.Record {
		return wsrationale.Record{Kind: "commit", Hash: hash, Date: "2026-01-02", Subject: "fix: it", Text: "because\n  of   that", Score: score}
	}
	seen := map[string]bool{}
	items := appendPrepareRationale(nil, wsrationale.Result{Threads: []wsrationale.Thread{
		{Records: []wsrationale.Record{commit("aaaaaaaaaaaa", 1), commit("bbbbbbbbbbbb", 3), commit("bbbbbbbbbbbb", 2), commit("cccccccccccc", 0)}},
		{Records: []wsrationale.Record{{Kind: "ticket", Stem: "260101-feat-x", Section: "Decisions", Date: "2026-01-01", Text: strings.Repeat("long ", 200)}}},
	}}, seen)
	if len(items) != 3 || items[0] != (PrepareRationaleItem{Commit: "bbbbbbbb", Summary: "2026-01-02 fix: it — because of that"}) || items[1].Commit != "aaaaaaaa" {
		t.Fatalf("items = %+v", items)
	}
	if ticket := items[2]; ticket.Commit != "260101-feat-x#Decisions" || len(ticket.Summary) > prepareRationaleSummaryMaxByte || !strings.HasSuffix(ticket.Summary, "…") {
		t.Fatalf("ticket = %+v", ticket)
	}
	// A later query adds only what is new.
	items = appendPrepareRationale(items, wsrationale.Result{Threads: []wsrationale.Thread{{Records: []wsrationale.Record{commit("aaaaaaaaaaaa", 1), commit("dddddddddddd", 0)}}}}, seen)
	if len(items) != 4 || items[3].Commit != "dddddddd" {
		t.Fatalf("items = %+v", items)
	}
}

func prepareRationaleReply(t *testing.T, queries ...PrepareRationaleQuery) string {
	t.Helper()
	return mustMarshalJSON(t, PrepareSelectorOutput{IntentStatus: PrepareIntentAllow, RationaleQueries: queries})
}

// forbiddenRationaleRunner fails the test on any history scan.
type forbiddenRationaleRunner struct{ t *testing.T }

func (r forbiddenRationaleRunner) RunGit(context.Context, string, ...string) ([]byte, error) {
	r.t.Error("a history scan ran")
	return nil, errors.New("forbidden")
}

func (r forbiddenRationaleRunner) StreamGit(context.Context, string, func(io.Reader) error, ...string) error {
	r.t.Error("a history scan ran")
	return errors.New("forbidden")
}

func TestPrepareRationaleRunsOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, reply, fallback string }{
		{"no queries", prepareRationaleReply(t), PrepareFallbackNone},
		{"only empty queries", prepareRationaleReply(t, PrepareRationaleQuery{Query: " "}), PrepareFallbackNone},
		{"fallback", "not JSON", PrepareFallbackExhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			r.s.rationaleRunner = forbiddenRationaleRunner{t}
			r.setCaller("claude", "claude-self")
			r.selector(prepareReplies(tc.reply))
			got := r.call(t, map[string]any{"intent": "why did past commits decide the design rationale?"})
			if got.FallbackMode != tc.fallback || got.Rationale != nil || strings.Contains(got.SituationalNote, "Rationale") {
				t.Fatalf("resp = %+v", got)
			}
		})
	}
}

// commitDated sets the environment, so the tests that use it are not parallel.
func newPrepareHistoryRig(t *testing.T) (r *prepareRig, first, second string) {
	t.Helper()
	r = newPrepareRig(t)
	first = commitDated(t, r.s.root, "2026-01-01", "seed\n\n## AI Context\n- wired the cached widget\n", map[string]string{"svc/widget.go": "package svc\n"})
	second = commitDated(t, r.s.root, "2026-01-02", "follow\n\n## AI Context\n- tuned the cached widget\n", map[string]string{"svc/other.go": "package svc\n"})
	r.setCaller("claude", "claude-self")
	return r, first[:7], second[:7]
}

func expectPrepareCommits(t *testing.T, what string, resp PrepareResponse, want ...string) {
	t.Helper()
	var got []string
	for _, item := range resp.Rationale {
		got = append(got, item.Commit[:7])
	}
	slices.Sort(got)
	slices.Sort(want)
	expectPrepareIDs(t, what, got, want...)
}

func TestPrepareRationaleUsesTheSharedCorpusCache(t *testing.T) {
	r, first, second := newPrepareHistoryRig(t)
	var reply string
	r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) { return reply, nil })
	ask := func(queries ...PrepareRationaleQuery) PrepareResponse {
		reply = prepareRationaleReply(t, queries...)
		return r.call(t, map[string]any{"intent": "x"})
	}

	// Pickaxe and site scans leave the cache alone, as in rationale.query.
	expectPrepareCommits(t, "pickaxe", ask(PrepareRationaleQuery{Pickaxe: "package svc"}), first, second)
	expectPrepareCommits(t, "site", ask(PrepareRationaleQuery{Site: "svc/widget.go#L1"}), first)
	if currentRationaleCorpusCache(r.s) != nil {
		t.Fatal("a pickaxe or site query created the corpus cache")
	}

	got := ask(PrepareRationaleQuery{Query: "widget"}, PrepareRationaleQuery{Query: "cached widget"})
	expectPrepareCommits(t, "text", got, first, second)
	if !strings.Contains(mustMarshalJSON(t, got.Rationale), "wired the cached widget") || got.SituationalNote != "" {
		t.Fatalf("resp = %+v", got)
	}
	cache := currentRationaleCorpusCache(r.s)
	if cache == nil {
		t.Fatal("no shared corpus cache")
	}
	wantRationaleCorpusCounters(t, cache, "two queries", 1, 1, 1, 1)
	toolText(t, callToolOnce(t, r.s, 2, "rationale.query", map[string]any{"session_key": r.key, "query": "widget"}))
	wantRationaleCorpusCounters(t, cache, "rationale.query", 1, 1, 1, 2)
	if r.clock.activeTimers() != 0 {
		t.Fatal("a timer still runs")
	}
}

func TestPrepareRationaleThreadCap(t *testing.T) {
	r, _, _ := newPrepareHistoryRig(t)
	// A ticket stem in the body makes a thread; commits without one share a thread.
	for i := range PrepareRationaleMaxThreads + 1 {
		commitDated(t, r.s.root, fmt.Sprintf("2026-02-%02d", i+1), fmt.Sprintf("change\n\n## AI Context\n- moved the gizmo for 260201-feat-part%d\n", i),
			map[string]string{fmt.Sprintf("svc/part%d.go", i): "package svc\n"})
	}
	all, err := wsrationale.Query(context.Background(), r.s.rationaleGitRunner(), r.s.root, wsrationale.Options{Query: "gizmo", Detail: wsrationale.DetailCompact})
	if err != nil || len(all.Threads) <= PrepareRationaleMaxThreads {
		t.Fatalf("precondition: %d matching threads, %v", len(all.Threads), err)
	}
	items, notices, err := r.s.queryPrepareRationale(context.Background(), r.clock, r.clock.Now().Add(time.Minute), r.key, []PrepareRationaleQuery{{Query: "gizmo"}})
	if err != nil || len(notices) != 0 || len(items) != PrepareRationaleMaxThreads {
		t.Fatalf("%d items, %q, %v; want one from each of %d threads", len(items), notices, err, PrepareRationaleMaxThreads)
	}
}

func TestPrepareRationaleWithoutCorpusCache(t *testing.T) {
	r, first, second := newPrepareHistoryRig(t)
	r.s.rationaleCacheHosted = true
	r.selector(prepareReplies(prepareRationaleReply(t, PrepareRationaleQuery{Query: "widget"})))
	expectPrepareCommits(t, "hosted", r.call(t, map[string]any{"intent": "x"}), first, second)
	if currentRationaleCorpusCache(r.s) != nil || currentRationaleCache(r.s) != nil {
		t.Fatal("a hosted server made its own cache")
	}
}

// A bad query costs only itself.
func TestPrepareRationaleErrorsDegrade(t *testing.T) {
	r, first, second := newPrepareHistoryRig(t)
	r.selector(prepareReplies(prepareRationaleReply(t,
		PrepareRationaleQuery{Paths: []string{"svc/{a"}},
		PrepareRationaleQuery{Paths: []string{"svc/*.go"}, Pickaxe: "x"})))
	got := r.call(t, map[string]any{"intent": "x"})
	expectPrepareCommits(t, "second query", got, first, second)
	for _, want := range []string{"Rationale query omitted: unbalanced path glob braces", "Rationale query narrowed: "} {
		if !strings.Contains(got.SituationalNote, want) {
			t.Errorf("note %q lacks %q", got.SituationalNote, want)
		}
	}

	plain, err := r.s.sessions.mint(t.TempDir(), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	query := []PrepareRationaleQuery{{Query: "widget"}}
	now := r.clock.Now()
	items, notices, err := r.s.queryPrepareRationale(context.Background(), r.clock, now.Add(time.Minute), plain, query)
	if err != nil || len(items) != 0 || len(notices) != 1 || !strings.HasPrefix(notices[0], "Rationale query omitted: ") || len(notices[0]) > 250 {
		t.Fatalf("plain folder: %+v, %q, %v", items, notices, err)
	}

	r.s.rationaleRunner = forbiddenRationaleRunner{t}
	items, notices, err = r.s.queryPrepareRationale(context.Background(), r.clock, now, r.key, query)
	if err != nil || items != nil || !slices.Equal(notices, []string{"Rationale query omitted: no time left."}) {
		t.Fatalf("no time left: %+v, %q, %v", items, notices, err)
	}
	if r.clock.activeTimers() != 0 {
		t.Fatal("a timer still runs")
	}
}

func TestPrepareRationaleTimeout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		left time.Duration // what the Selector leaves of the call's budget
		want time.Duration
	}{
		{"own limit", DefaultPrepareTimeout, PrepareRationaleSubTimeout},
		{"less left", 3 * time.Second, 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			git := &blockingRationaleStreamRunner{started: make(chan struct{})}
			r.s.rationaleRunner = git
			r.setCaller("claude", "claude-self")
			r.selector(func(_ context.Context, _ int, req PrepareAttemptRequest) (string, error) {
				req.MarkStarted()
				r.clock.Advance(DefaultPrepareTimeout - tc.left)
				return prepareRationaleReply(t, PrepareRationaleQuery{Query: "a"}, PrepareRationaleQuery{Query: "b"}), nil
			})
			result, done := r.start(map[string]any{"intent": "x"})
			wstestutil.WaitSignalOr(t, "history scan", git.started, result)
			r.clock.Advance(tc.want - 1)
			if r.clock.activeTimers() != 1 {
				t.Fatal("the scan ended early")
			}
			r.clock.Advance(1)
			wstestutil.WaitSignal(t, "reply", done)
			got := r.parse(t, <-result)
			if got.FallbackMode != PrepareFallbackNone || got.IntentStatus != PrepareIntentAllow || got.Rationale != nil || got.SituationalNote != "Rationale query omitted: timed out." {
				t.Fatalf("resp = %+v", got)
			}
			if r.clock.activeTimers() != 0 {
				t.Fatal("a timer still runs")
			}
		})
	}
}

func TestPrepareRationaleCallerCancelStops(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	git := &blockingRationaleStreamRunner{started: make(chan struct{})}
	r.s.rationaleRunner = git
	r.setCaller("claude", "claude-self")
	r.selector(prepareReplies(prepareRationaleReply(t, PrepareRationaleQuery{Query: "a"})))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, done := make(chan response, 1), make(chan struct{})
	go func() {
		defer close(done)
		result <- r.raw(ctx, map[string]any{"intent": "x"})
	}()
	wstestutil.WaitSignalOr(t, "history scan", git.started, result)
	cancel()
	wstestutil.WaitSignal(t, "reply", done)
	resp := <-result
	if fields, _ := resp.Result.(map[string]any); fields["isError"] != true || doResponseText(resp) != context.Canceled.Error() {
		t.Fatalf("resp = %+v", resp)
	}
	if ledger := mustPrepareLedger(t, r.s.sessions, r.key); ledger.UpdatedAt != "" {
		t.Fatalf("a canceled call changed the ledger: %+v", ledger)
	}
	if r.clock.activeTimers() != 0 {
		t.Fatal("a timer still runs")
	}
}
