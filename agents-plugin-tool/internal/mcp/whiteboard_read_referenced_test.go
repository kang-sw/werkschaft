package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func referencedCall(t *testing.T, f *whiteboardFixture, key string, args map[string]any) response {
	t.Helper()
	args["session_key"] = key
	return f.s.callTool(context.Background(), doRequest(json.RawMessage("1"), whiteboardReadReferencedTool, args, nil))
}

func seedReferencedState(t *testing.T, f *whiteboardFixture, state *wswhiteboard.State) {
	t.Helper()
	if err := f.s.sessions.mutateRecordParts(f.key, partAll, partWhiteboard, func(rec *sessionRecord) error { rec.Whiteboard = state; return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestWhiteboardReferencedStringLeavesAndBoundaries(t *testing.T) {
	root := t.TempDir()
	// Includes nested answer/reply fields, close results, panel metadata and links.
	raw := `{"topics":[{"name":"topic.txt","body":"body.txt","recap":"recap.txt","entries":[{"id":"e1","kind":"agent","text":"log.txt","replies":[{"text":"reply.txt"}]},{"id":"e2","kind":"panel","text":"panel.txt","recap":"panel-recap.txt"}]}],"items":[{"id":1,"topic":"topic.txt","title":"title.txt","options":["option.txt"],"answer":"answer.txt","answer_quote":"quote.txt","links":["link.txt"]}],"close_results":{"topic.txt":"closed.txt"}}`
	var state wswhiteboard.State
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatal(err)
	}
	// Every string survives the State JSON decoder and is inspected, including
	// legacy replies retained in an entry's unknown raw fields.
	for _, name := range []string{"topic.txt", "body.txt", "recap.txt", "log.txt", "reply.txt", "panel.txt", "panel-recap.txt", "title.txt", "option.txt", "answer.txt", "quote.txt", "link.txt", "closed.txt"} {
		if !boardReferencesPath(&state, root, filepath.Join(root, name), nil) {
			t.Errorf("not admitted: %s", name)
		}
	}
	for _, citation := range []string{"`foo/a.go`", `"foo\a.go#L12"`, "(foo/a.go:12:3)", "foo/a.go:12", "foo/a.go#L12-L15", "[foo/a.go]", "<foo/a.go>", "foo/a.go,", "'foo/a.go';"} {
		state := &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: citation}}}
		if !boardReferencesPath(state, root, filepath.Join(root, "foo/a.go"), nil) {
			t.Errorf("citation %q denied", citation)
		}
		for _, denied := range []string{"a.go", "foo/A.go", "xfoo/a.go", "foo/a.go.bak"} {
			if boardReferencesPath(state, root, filepath.Join(root, denied), nil) {
				t.Errorf("citation %q admitted %q", citation, denied)
			}
		}
	}
}

func TestWhiteboardReferencedTicketsAndMockupSiblings(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	state := &wswhiteboard.State{}
	for i, status := range []string{"todo", "ready", ".done", ".dropped"} {
		stem := fmt.Sprintf("261210-test-linked-%d", i)
		mustWrite(t, f.root, "ai-docs/tickets/"+status+"/"+stem+".md", "linked ticket")
		state.Topics = append(state.Topics, wswhiteboard.TopicDoc{Tickets: []string{stem}})
	}
	state.Topics = append(state.Topics, wswhiteboard.TopicDoc{Tickets: []string{"261210-unresolvable"}})
	mustWrite(t, f.root, "ai-docs/tickets/ready/261210-sibling.md", "sibling")
	for _, name := range []string{"index.html", "styles.css", "app.js", "mock-api.js", "nested/data.json"} {
		mustWrite(t, f.root, "mockup/"+name, "mockup helper")
	}
	// This is exactly the src record entries.go persists for a full HTML panel.
	state.Topics = append(state.Topics, wswhiteboard.TopicDoc{Entries: []wswhiteboard.Entry{{Kind: wswhiteboard.EntryPanel, Mockup: &wswhiteboard.MockupMeta{Root: "index.html"}, Text: "Interactive HTML mockup snapshot from `mockup/index.html` (`index.html`).\n"}}})
	if boardReferencesPath(state, f.root, filepath.Join(f.root, "Mockup/styles.css"), nil) {
		t.Fatal("miscased mockup directory admitted")
	}
	seedReferencedState(t, f, state)
	for i, status := range []string{"todo", "ready", ".done", ".dropped"} {
		resp := referencedCall(t, f, key, map[string]any{"path": fmt.Sprintf("ai-docs/tickets/%s/261210-test-linked-%d.md", status, i)})
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
	}
	for _, name := range []string{"index.html", "styles.css", "app.js", "mock-api.js", "nested/data.json"} {
		resp := referencedCall(t, f, key, map[string]any{"path": "mockup/" + name})
		if responseIsError(resp) {
			t.Fatal(name, doResponseText(resp))
		}
	}
	for _, path := range []string{"ai-docs/tickets/ready/261210-sibling.md", "ai-docs/tickets/ready/261210-unresolvable.md", "elsewhere/styles.css"} {
		if !responseIsError(referencedCall(t, f, key, map[string]any{"path": path})) {
			t.Fatalf("unreferenced path admitted: %s", path)
		}
	}
}

func TestWhiteboardReferencedConfinementSecretsAndImages(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	var citations []string
	secrets := []string{".env", ".env.local", ".envrc", ".environment", ".EnVrC", "app.env", "aws-credentials.json", "id_rsa", "server.key", ".ssh/config", ".aws/config", ".git/config"}
	for _, name := range secrets {
		if name != ".git/config" {
			mustWrite(t, f.root, name, "secret")
		}
		citations = append(citations, name)
	}
	mustWrite(t, f.root, "plain.txt", "text file")
	mustWrite(t, f.root, "binary.txt", "valid prefix\n\x00binary")
	mustWrite(t, f.root, "utf8.txt", string([]byte{'x', 0xff}))
	citations = append(citations, "plain.txt", "binary.txt", "utf8.txt", "wrong.png", "oversize.png", "escape.txt")
	mustWrite(t, f.root, "wrong.png", "not png")
	oversized := append(studioTestPNG(t), make([]byte, studioImageMaxBytes)...)
	if err := os.WriteFile(filepath.Join(f.root, "oversize.png"), oversized, 0600); err != nil {
		t.Fatal(err)
	}
	images := fsImageTestData(t)
	for ext, data := range images {
		name := "image" + ext
		citations = append(citations, name)
		if err := os.WriteFile(filepath.Join(f.root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	inbox, err := f.s.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(wsinbox.AttachmentsDir(inbox), "attached.txt")
	mustWrite(t, filepath.Dir(attachment), filepath.Base(attachment), "attachment")
	citations = append(citations, filepath.ToSlash(attachment), filepath.ToSlash(filepath.Join(f.root, "plain.txt")))
	outside := filepath.Join(t.TempDir(), "outside.txt")
	mustWrite(t, filepath.Dir(outside), filepath.Base(outside), "outside")
	citations = append(citations, filepath.ToSlash(outside))
	symlinkErr := os.Symlink(outside, filepath.Join(f.root, "escape.txt"))
	if symlinkErr != nil && runtime.GOOS != "windows" {
		t.Fatal(symlinkErr)
	}
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: strings.Join(citations, "\n")}}})
	for _, path := range []string{"plain.txt", filepath.Join(f.root, "plain.txt"), attachment} {
		if resp := referencedCall(t, f, key, map[string]any{"path": path}); responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
	}
	for _, path := range secrets {
		if !responseIsError(referencedCall(t, f, key, map[string]any{"path": path})) {
			t.Fatalf("secret read: %s", path)
		}
	}
	for _, path := range []string{"wrong.png", "oversize.png", "binary.txt", "utf8.txt", "unreferenced.txt", "../outside.txt", outside} {
		resp := referencedCall(t, f, key, map[string]any{"path": path})
		if !responseIsError(resp) {
			t.Fatalf("unsafe read: %s", path)
		}
		if (path == "binary.txt" || path == "utf8.txt") && (!strings.Contains(doResponseText(resp), "binary") || !strings.Contains(doResponseText(resp), path)) {
			t.Fatal(doResponseText(resp))
		}
	}
	if symlinkErr == nil {
		if !responseIsError(referencedCall(t, f, key, map[string]any{"path": "escape.txt"})) {
			t.Fatal("symlink escaped")
		}
	} else {
		t.Logf("symlink subcase skipped: %v", symlinkErr)
	}
	for ext, data := range images {
		resp := referencedCall(t, f, key, map[string]any{"path": "image" + ext})
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
		blocks := studioBlocks(t, resp)
		if len(blocks) != 2 || blocks[1].MIMEType != localImageMIME("image"+ext) {
			t.Fatal(blocks)
		}
		got, err := base64.StdEncoding.DecodeString(blocks[1].Data)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("image mismatch", err)
		}
	}
	// Provider credential identity protection also denies a harmlessly named alias.
	protected, err := wscred.DefaultPath(os.Getenv(wsstate.EnvCacheHome))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(protected), filepath.Base(protected), "protected credential")
	alias := filepath.Join(f.root, "harmless.txt")
	if err := os.Link(protected, alias); err != nil {
		t.Fatal(err)
	}
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "harmless.txt"}}})
	if resp := referencedCall(t, f, key, map[string]any{"path": "harmless.txt"}); !responseIsError(resp) {
		t.Fatal("credential hardlink admitted")
	}

}

func TestWhiteboardReferencedScratchpadConfinement(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	inbox, err := f.s.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, cacheRoot string
		insideReadRoot  bool
	}{
		{"outside", t.TempDir(), false},
		{"lead-worktree", filepath.Join(f.root, "cache"), true},
		{"inbox-attachments", filepath.Join(wsinbox.AttachmentsDir(inbox), "cache"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scratch := wsfs.ScratchBinding{CacheRoot: tc.cacheRoot, RootReplyID: "explorerparent", ReplyID: "explorerchild"}
			f.s.fileWrites = &FileWriteSession{Root: f.root, Authority: wsfs.AuthorityReadOnly, Scratch: scratch}
			path := filepath.Join(scratch.ChildDir(), "handoff.txt")
			mustWrite(t, filepath.Dir(path), filepath.Base(path), "scratch handoff")
			for _, cited := range []bool{false, true} {
				body := "No file citation."
				if cited {
					body = "`" + filepath.ToSlash(path) + "`"
				}
				seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: body}}})
				resp := referencedCall(t, f, key, map[string]any{"path": path})
				wantAllowed := cited && tc.insideReadRoot
				if allowed := !responseIsError(resp); allowed != wantAllowed {
					t.Fatalf("cited=%v allowed=%v want=%v: %s", cited, allowed, wantAllowed, doResponseText(resp))
				}
				if wantAllowed && !strings.Contains(doResponseText(resp), "scratch handoff") {
					t.Fatal(doResponseText(resp))
				}
			}
		})
	}
}

func TestWhiteboardReferencedTextCapsAndCursors(t *testing.T) {
	for _, test := range []struct {
		name, text              string
		cap, offset, byteOffset int
		want                    string
		lines, next, byteNext   int
		truncated               bool
	}{
		{name: "full", text: "a\r\nb\nlast", cap: 100, want: "a\r\nb\nlast", lines: 3},
		{name: "line boundary", text: "one\ntwo\nthree\n", cap: 8, want: "one\ntwo\n", lines: 2, next: 2, truncated: true},
		{name: "line resume", text: "one\ntwo\nthree\n", cap: 8, offset: 2, want: "three\n", lines: 1},
		{name: "line cap", text: strings.Repeat("x\n", 2001), cap: 65536, want: strings.Repeat("x\n", 2000), lines: 2000, next: 2000, truncated: true},
		{name: "UTF8 cut", text: "가나다라\n", cap: 7, want: "가나", lines: 1, next: 0, byteNext: 6, truncated: true},
		{name: "UTF8 resume", text: "가나다라\n", cap: 7, byteOffset: 6, want: "다라\n", lines: 1},
		{name: "default cap", text: strings.Repeat("x", 17000), cap: 16384, want: strings.Repeat("x", 16384), lines: 1, byteNext: 16384, truncated: true},
		{name: "maximum cap", text: strings.Repeat("x", 70000), cap: 65536, want: strings.Repeat("x", 65536), lines: 1, byteNext: 65536, truncated: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := readBoardReferencedText(strings.NewReader(test.text), "test.txt", test.offset, test.byteOffset, test.cap, boardReferencedMaxLines)
			if err != nil {
				t.Fatal(err)
			}
			if result.Content != test.want || result.Truncated != test.truncated || result.LinesReturned != test.lines {
				t.Fatalf("unexpected chunk: bytes=%d lines=%d truncated=%v", len(result.Content), result.LinesReturned, result.Truncated)
			}
			if test.truncated && (result.NextOffset == nil || *result.NextOffset != test.next) {
				t.Fatal(result)
			}
			if test.byteNext > 0 {
				if result.NextByteOffset == nil || *result.NextByteOffset != test.byteNext {
					t.Fatal(result)
				}
			} else if result.NextByteOffset != nil {
				t.Fatal(result)
			}
		})
	}
	// Oversized UTF-8 line crosses both buffer and response boundaries. Preserve
	// every original byte, including the newline and the following line.
	original := strings.Repeat("한abc", 20000) + "\nlast\n"
	var chunks strings.Builder
	offset, byteOffset := 0, 0
	for calls := 0; calls < 100; calls++ {
		result, err := readBoardReferencedText(strings.NewReader(original), "long.txt", offset, byteOffset, 16384, boardReferencedMaxLines)
		if err != nil {
			t.Fatal(err)
		}
		chunks.WriteString(result.Content)
		if !result.Truncated {
			break
		}
		offset = *result.NextOffset
		byteOffset = 0
		if result.NextByteOffset != nil {
			byteOffset = *result.NextByteOffset
		}
	}
	if chunks.String() != original {
		t.Fatal("cursor repeated or skipped bytes")
	}
	for _, text := range []string{"\x00", "a\n" + string([]byte{0xff}), "a\xe3\x81"} {
		if _, err := readBoardReferencedText(strings.NewReader(text), "binary.bin", 0, 0, 10, boardReferencedMaxLines); err == nil || !strings.Contains(err.Error(), "binary.bin is binary") {
			t.Fatal("binary accepted", err)
		}
	}
	for _, cursor := range [][2]int{{0, 1}, {0, 100}, {10, 1}} {
		if _, err := readBoardReferencedText(strings.NewReader("한글\n"), "utf8.txt", cursor[0], cursor[1], 10, boardReferencedMaxLines); err == nil {
			t.Fatal("invalid cursor admitted", cursor)
		}
	}
}

func TestWhiteboardReferencedTextHandlerFormatsAndLimits(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	text := strings.Repeat("한abc", 12000) + "\n"
	mustWrite(t, f.root, "long.txt", text)
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "long.txt"}}})
	resp := referencedCall(t, f, key, map[string]any{"path": "long.txt"})
	if responseIsError(resp) || !strings.Contains(doResponseText(resp), "[truncated; resume with offset=0 byte_offset=") {
		t.Fatal(doResponseText(resp))
	}
	var joined strings.Builder
	args := map[string]any{"path": "long.txt", "format": "json", "max_bytes": 65536}
	for i := 0; i < 10; i++ {
		resp := referencedCall(t, f, key, args)
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
		var result boardReferencedText
		if err := json.Unmarshal([]byte(doResponseText(resp)), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Content) > 65536 {
			t.Fatal("max cap exceeded")
		}
		joined.WriteString(result.Content)
		if !result.Truncated {
			break
		}
		args["offset"] = *result.NextOffset
		args["byte_offset"] = 0
		if result.NextByteOffset != nil {
			args["byte_offset"] = *result.NextByteOffset
		}
	}
	if joined.String() != text {
		t.Fatal("handler cursor lost bytes")
	}
	for _, cap := range []int{-1, 0, 65537} {
		if !responseIsError(referencedCall(t, f, key, map[string]any{"path": "long.txt", "max_bytes": cap})) {
			t.Fatal("invalid max_bytes", cap)
		}
	}
}

func TestWhiteboardReferencedCanonicalRootsAndSecretAliases(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	mustWrite(t, root, "source.txt", "safe")
	outside := wstestutil.CanonicalTempDir(t)
	// An absolute alias may start outside the lexical root, but its canonical
	// destination must remain within an allowed root.
	alias := filepath.Join(outside, "alias.txt")
	if err := os.Symlink(filepath.Join(root, "source.txt"), alias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	f, resolved, err := openBoardReferencedFile([]string{root}, alias)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if resolved != filepath.Join(root, "source.txt") {
		t.Fatal(resolved)
	}
	mustWrite(t, root, "credentials/token.txt", "secret")
	if f, _, err := openBoardReferencedFile([]string{root}, filepath.Join(root, "credentials/token.txt")); err == nil {
		f.Close()
		t.Fatal("credential directory read")
	}
	mustWrite(t, root, "server.key", "secret")
	safeAlias := filepath.Join(root, "apparently-safe.txt")
	if err := os.Symlink(filepath.Join(root, "server.key"), safeAlias); err != nil {
		t.Fatal(err)
	}
	if f, _, err := openBoardReferencedFile([]string{root}, safeAlias); err == nil {
		f.Close()
		t.Fatal("secret canonical alias read")
	}
}

func TestWhiteboardReferencedImageProviderCap(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	f.s.sessionHarness = "claude"
	path := filepath.Join(f.root, "provider.png")
	data := make([]byte, fsAnthropicImageMaxBytes+1)
	copy(data, studioTestPNG(t))
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "provider.png"}}})
	if resp := referencedCall(t, f, key, map[string]any{"path": "provider.png"}); !responseIsError(resp) {
		t.Fatal("provider byte cap exceeded")
	}
	if err := os.WriteFile(path, data[:fsAnthropicImageMaxBytes], 0600); err != nil {
		t.Fatal(err)
	}
	if resp := referencedCall(t, f, key, map[string]any{"path": "provider.png"}); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
}

func TestWhiteboardReadReferencedDotPrefix(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	mustWrite(t, f.root, "docs/design.md", "design content")
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "`./docs/design.md:12`"}}})
	for _, path := range []string{"./docs/design.md", "docs/design.md"} {
		res := referencedCall(t, f, key, map[string]any{"path": path})
		if responseIsError(res) || !strings.Contains(doResponseText(res), "design content") {
			t.Fatal(doResponseText(res))
		}
	}
}
