package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardReferencedCompleteCandidates(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "lead worktree")
	for _, name := range []string{"docs/design notes.md", "docs/design(v2).md", "docs/design (v2) notes.md"} {
		for _, spelling := range []string{name, filepath.Join(root, filepath.FromSlash(name))} {
			for _, citation := range []string{spelling, strings.ReplaceAll(spelling, "/", `\`)} {
				state := &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: `"` + citation + `"`}}}
				if !boardReferencesPath(state, root, filepath.Join(root, filepath.FromSlash(name)), nil) {
					t.Errorf("complete citation denied: %q", citation)
				}
			}
		}
	}
	candidate := "foo/a.go"
	for _, text := range []string{
		"xfoo/a.go", "/foo/a.go", "dir/foo/a.go", "foo/a.go.bak",
		"foo/a.go#L12oops", "foo/a.go:12:3oops", "foo/a.go#L12/path",
		"foo/a.go/child", "foo/a.go#L", "foo/a.go:",
	} {
		if boardContainsReference(text, []string{candidate}) {
			t.Errorf("partial citation admitted: %q", text)
		}
	}
	for _, text := range []string{"wrong/foo/a.go then foo/a.go", "foo/a.go.bak;foo/a.go#L12-L15", "　foo/a.go　"} {
		if !boardContainsReference(text, []string{candidate}) {
			t.Errorf("later or Unicode-delimited citation denied: %q", text)
		}
	}
	state := &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Entries: []wswhiteboard.Entry{{
		Kind: wswhiteboard.EntryPanel, Mockup: &wswhiteboard.MockupMeta{Root: "index.html"},
		Text: "Interactive HTML mockup snapshot from `mockup (v2)/index.html` (`index.html`).\n",
	}}}}}
	if !boardReferencesPath(state, root, filepath.Join(root, "mockup (v2)/nested/app.js"), nil) {
		t.Fatal("nested mockup helper with punctuation denied")
	}
	state.Topics[0].Entries[0].Text = "Interactive HTML mockup snapshot from `index.html`"
	if boardReferencesPath(state, root, filepath.Join(t.TempDir(), "app.js"), nil) {
		t.Fatal("root mockup admitted a helper outside its directory")
	}
}

func TestWhiteboardReferencedSpacedCitationsHandler(t *testing.T) {
	f := newWhiteboardFixture(t)
	key := mintBoardExplorer(t, f)
	names := []string{"docs/design notes.md", "docs/design(v2).md"}
	var citations []string
	for _, name := range names {
		mustWrite(t, f.root, name, "cited document")
		citations = append(citations, `"`+name+`"`)
	}
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: strings.Join(citations, "\n")}}})
	for _, name := range names {
		for _, suffix := range []string{"", "#L12", ":12:3"} {
			if resp := referencedCall(t, f, key, map[string]any{"path": name + suffix}); responseIsError(resp) {
				t.Fatal(doResponseText(resp))
			}
		}
	}
}

// Populate every exported string-bearing field from the actual struct shape.
// A new field omitted by the typed walk fails without updating a field list.
func TestWhiteboardReferencedEveryStringField(t *testing.T) {
	t.Parallel()

	var state wswhiteboard.State
	var names []string
	rawType := reflect.TypeOf(json.RawMessage{})
	var fill func(reflect.Value)
	next := func() string {
		name := fmt.Sprintf("field-%d.txt", len(names))
		names = append(names, name)
		return name
	}
	fill = func(value reflect.Value) {
		if !value.CanSet() {
			return
		}
		if value.Type() == rawType {
			value.SetBytes([]byte(`{"nested":[{"text":"` + next() + `"}]}`))
			return
		}
		switch value.Kind() {
		case reflect.String:
			value.SetString(next())
		case reflect.Struct:
			for i := 0; i < value.NumField(); i++ {
				fill(value.Field(i))
			}
		case reflect.Pointer:
			value.Set(reflect.New(value.Type().Elem()))
			fill(value.Elem())
		case reflect.Slice:
			value.Set(reflect.MakeSlice(value.Type(), 1, 1))
			fill(value.Index(0))
		case reflect.Map:
			value.Set(reflect.MakeMap(value.Type()))
			element := reflect.New(value.Type().Elem()).Elem()
			fill(element)
			// Map keys are deliberately not content leaves.
			value.SetMapIndex(reflect.ValueOf("not-a-citation.txt"), element)
		}
	}
	fill(reflect.ValueOf(&state).Elem())
	root := t.TempDir()
	for _, name := range names {
		if !boardReferencesPath(&state, root, filepath.Join(root, name), nil) {
			t.Errorf("string field omitted: %s", name)
		}
	}
	if boardReferencesPath(&state, root, filepath.Join(root, "not-a-citation.txt"), nil) {
		t.Fatal("map key became a citation")
	}
	var opaque wswhiteboard.State
	if err := json.Unmarshal([]byte(`{"topics":[{"body_time_proof":{"future":["proof.txt"]},"entries":[{"future":{"replies":[{"text":"future.txt"}]}}]}]}`), &opaque); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"proof.txt", "future.txt"} {
		if !boardReferencesPath(&opaque, root, filepath.Join(root, name), nil) {
			t.Errorf("opaque field omitted: %s", name)
		}
	}
	visits := 0
	if !state.AnyString(func(string) bool { visits++; return true }) || visits != 1 {
		t.Fatalf("walk failed to stop after first match: %d", visits)
	}
}

func TestWhiteboardReferencedOnlyResolvesCandidateTicket(t *testing.T) {
	root := t.TempDir()
	state := &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{
		Entries: []wswhiteboard.Entry{{
			Kind: wswhiteboard.EntryPanel, Mockup: &wswhiteboard.MockupMeta{Root: "index.html"},
			Text: "Interactive HTML mockup snapshot from `mockup/index.html`",
		}},
	}}}
	for i := 0; i < 100; i++ {
		state.Topics[0].Tickets = append(state.Topics[0].Tickets, fmt.Sprintf("261210-test-linked-%d", i))
	}
	calls := 0
	original := boardFindTicketPath
	boardFindTicketPath = func(gotRoot, stem string, env []string) (string, string, bool, error) {
		calls++
		if gotRoot != root || stem != "261210-test-linked-77" {
			t.Fatalf("resolved unrelated ticket: %s %s", gotRoot, stem)
		}
		return "ai-docs/tickets/.done/" + stem + ".md", ".done", false, nil
	}
	t.Cleanup(func() { boardFindTicketPath = original })
	for _, path := range []string{
		"mockup/nested/app.js", "uncited-helper.md",
		"elsewhere/261210-test-linked-77.md", "ai-docs/tickets/other/261210-test-linked-77.md",
		"ai-docs/tickets/ready/261210-unlinked.md",
	} {
		allowed := boardReferencesPath(state, root, filepath.Join(root, filepath.FromSlash(path)), nil)
		if allowed != (path == "mockup/nested/app.js") {
			t.Fatalf("unexpected helper admission %s: %v", path, allowed)
		}
	}
	if calls != 0 {
		t.Fatalf("non-ticket or unlinked helper caused %d resolutions", calls)
	}
	if !boardReferencesPath(state, root, filepath.Join(root, "ai-docs/tickets/.done/261210-test-linked-77.md"), nil) || calls != 1 {
		t.Fatalf("candidate was not resolved exactly once: %d", calls)
	}
	if boardReferencesPath(state, root, filepath.Join(root, "ai-docs/tickets/ready/261210-test-linked-77.md"), nil) || calls != 2 {
		t.Fatal("linked stem admitted wrong status path")
	}
}

type referencedCountingReader struct {
	io.Reader
	bytes int
}

func (r *referencedCountingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.bytes += n
	return n, err
}

func TestWhiteboardReferencedPageReadBound(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		strings.Repeat("x", 8<<20),
		strings.Repeat("short line\n", (8<<20)/11),
		strings.Repeat("x\n", 4<<20),
	} {
		const budget = 16384
		reader := &referencedCountingReader{Reader: strings.NewReader(text)}
		result, err := readBoardReferencedText(reader, "large.txt", 0, 0, budget, boardReferencedMaxLines)
		if err != nil || !result.Truncated {
			t.Fatalf("first page: %+v %v", result, err)
		}
		if reader.bytes > budget+4096 || reader.bytes >= len(text) {
			t.Fatalf("page read %d bytes for %d-byte budget", reader.bytes, budget)
		}
		if result.LinesReturned == 2000 && reader.bytes > 2000*2+4096 {
			t.Fatalf("line cap still read %d bytes", reader.bytes)
		}
		t.Logf("file=%d consumed=%d underlying_read=%d", len(text), len(result.Content), reader.bytes)
	}
	// Offset scans are permitted, but must not scan the unrelated suffix.
	prefix := strings.Repeat("skip\n", 100)
	reader := &referencedCountingReader{Reader: strings.NewReader(prefix + strings.Repeat("x", 8<<20))}
	result, err := readBoardReferencedText(reader, "offset.txt", 100, 12345, 100, boardReferencedMaxLines)
	if err != nil || len(result.Content) != 100 || *result.NextByteOffset != 12445 || reader.bytes > len(prefix)+12345+100+4096 {
		t.Fatalf("offset scan unbounded or cursor wrong: %+v read=%d err=%v", result, reader.bytes, err)
	}
}

func TestWhiteboardReferencedValidatesOnlyConsumedText(t *testing.T) {
	t.Parallel()

	for _, tail := range []string{string([]byte{0xff}), "\x00"} {
		text := strings.Repeat("a", 17000) + tail
		first, err := readBoardReferencedText(strings.NewReader(text), "deferred.bin", 0, 0, 10, boardReferencedMaxLines)
		if err != nil || first.Content != "aaaaaaaaaa" || !first.Truncated {
			t.Fatalf("unconsumed tail prevented first page: %+v %v", first, err)
		}
		if _, err := readBoardReferencedText(strings.NewReader(text), "deferred.bin", 0, 17000, 10, boardReferencedMaxLines); err == nil || !strings.Contains(err.Error(), "deferred.bin is binary") {
			t.Fatalf("consumed binary tail accepted: %v", err)
		}
	}
}

func TestWhiteboardReferencedEnvCanonicalAliases(t *testing.T) {
	for _, secret := range []string{".envrc", ".environment", ".EnVrC"} {
		t.Run(secret, func(t *testing.T) {
			f := newWhiteboardFixture(t)
			key := mintBoardExplorer(t, f)
			mustWrite(t, f.root, secret, "secret")
			alias := filepath.Join(f.root, "harmless.txt")
			if err := os.Symlink(filepath.Join(f.root, secret), alias); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlink unavailable: %v", err)
				}
				t.Fatal(err)
			}
			seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "harmless.txt"}}})
			if resp := referencedCall(t, f, key, map[string]any{"path": "harmless.txt"}); !responseIsError(resp) {
				t.Fatal("canonical .env* target admitted")
			}
		})
	}
}
