package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Read the wire reply without expanding its manifest into an artificial inline
// response: the empty arrays are part of the transport contract under test.
func prepareHybridReply(t *testing.T, raw response) PrepareResponse {
	t.Helper()
	if responseIsError(raw) {
		t.Fatal(doResponseText(raw))
	}
	var got PrepareResponse
	if err := json.Unmarshal([]byte(doResponseText(raw)), &got); err != nil {
		t.Fatalf("prepare JSON: %v\n%s", err, doResponseText(raw))
	}
	checkPrepareResponse(t, got)
	if got.PayloadPath != "" {
		var wire map[string]json.RawMessage
		if err := json.Unmarshal([]byte(doResponseText(raw)), &wire); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"rules_verbatim", "schemas_verbatim", "notes"} {
			if string(wire[field]) != "[]" {
				t.Fatalf("manifest %s must remain a required empty array: %s", field, wire[field])
			}
		}
		if _, exists := wire["rationale"]; exists {
			t.Fatal("manifest retained optional bulk rationale")
		}
	}
	return got
}

func TestPrepareHybridEncodedBoundary(t *testing.T) {
	for _, size := range []int{4095, 4096, 4097} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			r := newPrepareRig(t)
			r.setCaller("claude", "claude-self")
			// Non-ASCII runes and JSON/HTML escapes make raw length an invalid
			// substitute for the encoded threshold.
			seed := "한🙂é\"\\\t\n<>&\u2028\u2029"
			want := PrepareResponse{
				IntentStatus: PrepareIntentAllow, UnlockedTools: []string{}, ActiveUnlockedTools: []string{},
				RulesVerbatim: []PrepareRuleVerbatim{}, SchemasVerbatim: []PrepareSchemaVerbatim{}, Notes: []PrepareNoteItem{},
				SituationalNote: seed, FallbackMode: PrepareFallbackNone,
			}
			base, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			want.SituationalNote += strings.Repeat("a", size-len(base))
			encoded, err := json.Marshal(want)
			if err != nil || len(encoded) != size {
				t.Fatalf("boundary fixture: encoded=%d want=%d err=%v", len(encoded), size, err)
			}
			selection := prepareAllow(nil, nil)
			selection.SituationalNote = want.SituationalNote
			r.selector(prepareReplies(mustMarshalJSON(t, selection)))
			scratch := r.s.fileWrites.Scratch
			before, err := os.ReadDir(scratch.CacheRoot)
			if err != nil || len(before) != 0 {
				t.Fatalf("scratch is not pristine: %v %v", before, err)
			}
			raw := r.raw(context.Background(), map[string]any{"intent": "boundary fixture"})
			got := prepareHybridReply(t, raw)
			if got.IntentStatus != PrepareIntentAllow || len(r.steps()) != 1 {
				t.Fatalf("boundary status=%s selector calls=%d", got.IntentStatus, len(r.steps()))
			}
			if size <= 4096 {
				if doResponseText(raw) != string(encoded) || got.PayloadPath != "" {
					t.Fatalf("inline response changed at %d encoded bytes", size)
				}
				after, err := os.ReadDir(scratch.CacheRoot)
				if err != nil || len(after) != 0 {
					t.Fatalf("inline response touched scratch: %v %v", after, err)
				}
			} else {
				const empty = "# Prepared Context\n\n## Rules\n\n## Schemas\n\n## Notes\n\n## Rationale\n\n"
				prepareHybridPayload(t, r.s, got, []byte(empty), 1)
			}
		})
	}
}

// Replace only fixture-owned resources so the complete render/selection/ledger
// path sees long lines, embedded Markdown fences, CRLF, and Unicode verbatim.
func prepareHybridResources(t *testing.T) []PrepareRuleVerbatim {
	t.Helper()
	useResourceFixture(t, shippedRsrcRootForTest())
	rules := []PrepareRuleVerbatim{
		{ID: "risk-rubric", Text: "risk fixture\n````\n## Notes\n" + strings.Repeat("한🙂", 1400) + "\r\nlast risk byte"},
		{ID: "explanations", Text: "calling fixture\n```\n" + strings.Repeat("é\\\"<>&", 900) + "\nlast calling byte"},
	}
	root := filepath.Join(os.Getenv("WS_RSRC_DEV_CHECKOUT"), "agents-plugin-wsflow", "rsrc")
	for i, rel := range []string{"risk-rubric.md", "lead-workflow-manual/explanations.md"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(rules[i].Text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	workerPath := filepath.Join(root, "code-review-lite", "code-review-lite.md")
	workerBody, err := os.ReadFile(workerPath)
	if err != nil {
		t.Fatal(err)
	}
	workerBody = append(workerBody, []byte("\n\n## Hybrid Payload Fixture\n\n"+strings.Repeat("한🙂", 1400)+"\n")...)
	if err := os.WriteFile(workerPath, workerBody, 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, err := wsrsrc.GenerateManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsrsrc.WriteManifest(root, manifest); err != nil {
		t.Fatal(err)
	}
	// wsrsrc/frontmatter.go normalizes resource CRLF before the render
	// pipeline; prepare must preserve those post-pipeline bytes.
	for i := range rules {
		rules[i].Text = strings.ReplaceAll(rules[i].Text, "\r\n", "\n")
	}
	return rules
}

type prepareHybridFixture struct {
	r         *prepareRig
	p         *PreparePalette
	selection PrepareSelectorOutput
	want      []byte
}

func newPrepareHybridFixture(t *testing.T) prepareHybridFixture {
	t.Helper()
	rules := prepareHybridResources(t)
	r := newPrepareRig(t)
	r.setCaller("claude", "claude-self")
	writePrepareNotes(t, r.s, r.key, wsnote.LayerRepo,
		prepareNote("hybrid.second", "second note\r\n\twith whitespace & quotes \"", 1),
		prepareNote("hybrid.first", strings.Repeat("note 한🙂 ", 260)+"\n``\nend note", 2))
	commitDated(t, r.s.root, "2026-01-02", "hybrid rationale\n\n## AI Context\n- retain hybridneedle bytes\n",
		map[string]string{"fixture.txt": "hybridneedle\n"})
	hash := strings.TrimSpace(string(runGitOutput(t, r.s.root, "rev-parse", "HEAD")))
	p := mustPreparePalette(t, r.s, r.key)
	for _, rule := range rules {
		if got := p.Parts[rule.ID]; got.Text != rule.Text || got.ByteLen <= 5120 {
			t.Fatalf("rendered %s differs from the long fixture: bytes=%d", rule.ID, got.ByteLen)
		}
	}
	selection := prepareAllow([]string{"risk-rubric", "explanations"}, []string{"git.status", "git.diff"})
	selection.FlowOverview, selection.SituationalNote = "fixture flow", "fixture situation"
	selection.NoteKeys = []string{"repo:hybrid.second", "repo:hybrid.first"}
	selection.RationaleQueries = []PrepareRationaleQuery{{Query: "hybridneedle"}}
	r.selector(prepareReplies(mustMarshalJSON(t, selection)))

	// Independent exact Markdown expectation. These fence lengths correspond
	// to the literal fixture bodies above, not to the production renderer.
	want := "# Prepared Context\n\n## Rules\n\n" +
		"### Rule: \"risk-rubric\"\n\n`````\n" + rules[0].Text + "\n`````\n\n" +
		"### Rule: \"explanations\"\n\n````\n" + rules[1].Text + "\n````\n\n## Schemas\n\n"
	for _, tool := range selection.UnlockTools {
		entry, ok := p.Tools[tool]
		if !ok {
			t.Fatalf("missing eligible fixture tool %s", tool)
		}
		want += "### Schema: \"" + tool + "\"\n\n```\n" + entry.DTS + "\n```\n\n"
	}
	want += "## Notes\n\n"
	for _, note := range p.Notes {
		want += "### Note: [\"" + note.Layer + "\",\"" + note.Key + "\"]\n\n```\n" + note.Value + "\n```\n\n"
	}
	want += "## Rationale\n\n### Rationale: \"" + hash[:8] + "\"\n\n```\n2026-01-02 hybrid rationale — retain hybridneedle bytes\n```\n\n"
	if len(want) <= 8192 || len(rules[0].Text) <= 8192 || len(p.Notes) != 2 {
		t.Fatal("fixture must exceed both retired caps and include both notes")
	}
	return prepareHybridFixture{r: r, p: p, selection: selection, want: []byte(want)}
}

func prepareHybridPayload(t *testing.T, s *Server, got PrepareResponse, want []byte, files int) {
	t.Helper()
	if got.PayloadPath == "" || !filepath.IsAbs(got.PayloadPath) || filepath.Dir(got.PayloadPath) != filepath.Join(s.fileWrites.Scratch.SessionDir(), "prepare") || filepath.Ext(got.PayloadPath) != ".md" {
		t.Fatalf("not a session-owned Markdown payload: %q", got.PayloadPath)
	}
	content, err := os.ReadFile(got.PayloadPath)
	if err != nil || !bytes.Equal(content, want) {
		t.Fatalf("persisted Markdown differs: got=%d want=%d err=%v\ngot: %q\nwant: %q", len(content), len(want), err, content, want)
	}
	if got.PayloadBytes != len(want) || got.PayloadLines != bytes.Count(want, []byte("\n")) || !slices.Equal(got.PayloadSections, []string{"Rules", "Schemas", "Notes", "Rationale"}) {
		t.Fatalf("manifest metadata: bytes=%d lines=%d sections=%v", got.PayloadBytes, got.PayloadLines, got.PayloadSections)
	}
	entries, err := os.ReadDir(filepath.Dir(got.PayloadPath))
	if err != nil || len(entries) != files {
		t.Fatalf("publication left extra/missing files: %v %v", entries, err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "prepare-") || filepath.Ext(entry.Name()) != ".md" || entry.IsDir() {
			t.Fatalf("unpublished temporary artifact: %s", entry.Name())
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(got.PayloadPath)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("payload permissions: %v %v", info, err)
		}
		for dir := filepath.Dir(got.PayloadPath); dir != s.fileWrites.Scratch.CacheRoot; dir = filepath.Dir(dir) {
			info, err := os.Stat(dir)
			if err != nil || info.Mode().Perm() != 0o700 {
				t.Fatalf("scratch directory permissions: %s %v %v", dir, info, err)
			}
		}
	}
}

func prepareHybridLedger(t *testing.T, f prepareHybridFixture) PrepareLedger {
	t.Helper()
	l, found, err := f.r.s.sessions.loadPrepareLedger(f.r.key)
	if err != nil || !found {
		t.Fatalf("committed ledger: found=%t err=%v", found, err)
	}
	rules, schemas, notes := map[string]string{}, map[string]string{}, map[string]string{}
	for _, id := range f.selection.RuleIDs {
		rules[id] = f.p.Parts[id].Hash
	}
	for _, tool := range f.selection.UnlockTools {
		schemas[tool] = f.p.Tools[tool].Hash
	}
	for _, note := range f.p.Notes {
		notes[note.Layer+":"+note.Key] = note.Hash
	}
	if !maps.Equal(l.DeliveredSections, rules) || !maps.Equal(l.DeliveredSchemas, schemas) || !maps.Equal(l.DeliveredNotes, notes) || !slices.Equal(l.UnlockedTools, f.selection.UnlockTools) || len(l.PendingRuleIDs)+len(l.PendingTools) != 0 || l.Epoch != 0 || l.UpdatedAt == "" {
		t.Fatalf("delivery IDs/hashes not committed exactly: %+v", l)
	}
	return l
}

func TestPrepareHybridFullDeliveryHistoryAndRedelivery(t *testing.T) {
	f := newPrepareHybridFixture(t)
	call := func(intent string, force bool) PrepareResponse {
		return prepareHybridReply(t, f.r.raw(context.Background(), map[string]any{"intent": intent, "force_redeliver": force}))
	}
	first := call("hybrid-first", false)
	if first.IntentStatus != PrepareIntentAllow || first.FallbackMode != PrepareFallbackNone || first.FlowOverview != f.selection.FlowOverview || first.Epoch != 0 || !strings.HasPrefix(first.SituationalNote, f.selection.SituationalNote+"\n") {
		t.Fatalf("inline metadata lost: %+v", first)
	}
	expectPrepareIDs(t, "unlocks", first.UnlockedTools, "git.status", "git.diff")
	expectPrepareIDs(t, "active unlocks", first.ActiveUnlockedTools, "git.status", "git.diff")
	prepareHybridPayload(t, f.r.s, first, f.want, 1)
	prepareHybridLedger(t, f)

	second := call("hybrid-dedup", false)
	if second.PayloadPath != "" || len(second.RulesVerbatim)+len(second.SchemasVerbatim)+len(second.Notes) != 0 || len(second.UnlockedTools) != 0 {
		t.Fatalf("dedup redelivered bulk payload: %+v", second)
	}
	entries, err := os.ReadDir(filepath.Dir(first.PayloadPath))
	if err != nil || len(entries) != 1 {
		t.Fatalf("dedup wrote another file: %v %v", entries, err)
	}
	prepareHybridLedger(t, f)
	forced := call("hybrid-forced", true)
	if forced.IntentStatus != PrepareIntentAllow || forced.Epoch != first.Epoch || forced.PayloadPath == first.PayloadPath {
		t.Fatalf("force redelivery: %+v", forced)
	}
	prepareHybridPayload(t, f.r.s, forced, f.want, 2)
	prepareHybridLedger(t, f)
	call("hybrid-after-forced", false)
	if len(f.r.calls) != 4 {
		t.Fatalf("single-shot calls retried/drained: %d selector calls", len(f.r.calls))
	}
	// Inspect actual subsequent Selector requests. Calling the history formatter
	// directly would miss a lost delivered-ID handoff from the spill manifest.
	for _, i := range []int{1, 2, 3} {
		prompt := f.r.calls[i].Prompt
		if !strings.Contains(prompt, `ALLOW intent="hybrid-first" step="" rules=risk-rubric,explanations tools=git.status,git.diff`) {
			t.Fatalf("selector request %d lost persisted rule/tool IDs", i+1)
		}
	}
	if !strings.Contains(f.r.calls[3].Prompt, `ALLOW intent="hybrid-forced" step="" rules=risk-rubric,explanations tools=git.status,git.diff`) || !strings.Contains(f.r.calls[2].Prompt, `ALLOW intent="hybrid-dedup" step="" rules= tools=`) {
		t.Fatal("actual Selector history lost forced or dedup delivery semantics")
	}
}

func TestPrepareHybridPersistenceFailureRollsBack(t *testing.T) {
	for _, prior := range []bool{false, true} {
		t.Run(fmt.Sprintf("prior-delivery=%t", prior), func(t *testing.T) {
			f := newPrepareHybridFixture(t)
			dir := filepath.Join(f.r.s.fileWrites.Scratch.SessionDir(), "prepare")
			if prior {
				prepareHybridReply(t, f.r.raw(context.Background(), map[string]any{"intent": "prior-success"}))
				if err := os.Rename(dir, dir+"-saved"); err != nil {
					t.Fatal(err)
				}
			}
			before, foundBefore, err := f.r.s.sessions.loadPrepareLedger(f.r.key)
			if err != nil {
				t.Fatal(err)
			}
			// A regular file blocks directory creation on every OS, without
			// depending on chmod failures that privileged runners can bypass.
			if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir, []byte("publication obstruction"), 0o600); err != nil {
				t.Fatal(err)
			}
			failed := f.r.raw(context.Background(), map[string]any{"intent": "failed-publication", "force_redeliver": true})
			if !responseIsError(failed) || !strings.Contains(doResponseText(failed), "persist prepared context:") {
				t.Fatalf("expected persistence error: %s", doResponseText(failed))
			}
			after, foundAfter, err := f.r.s.sessions.loadPrepareLedger(f.r.key)
			if err != nil || foundBefore != foundAfter || !reflect.DeepEqual(before, after) {
				t.Fatalf("failed publication changed ledger: before=%+v after=%+v found=%t/%t err=%v", before, after, foundBefore, foundAfter, err)
			}
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			if prior {
				if err := os.Rename(dir+"-saved", dir); err != nil {
					t.Fatal(err)
				}
			}
			retry := prepareHybridReply(t, f.r.raw(context.Background(), map[string]any{"intent": "retry-publication", "force_redeliver": true}))
			count := 1
			if prior {
				count++
			}
			prepareHybridPayload(t, f.r.s, retry, f.want, count)
			prepareHybridLedger(t, f)
			prompt := f.r.calls[len(f.r.calls)-1].Prompt
			if strings.Contains(prompt, "failed-publication") || strings.Contains(prompt, "prior-success") != prior {
				t.Fatalf("failed call entered successful Selector history: %s", prompt)
			}
		})
	}
}

func TestPrepareHybridRefusalNeverUnlocks(t *testing.T) {
	for _, status := range []string{PrepareIntentBlock, PrepareIntentRedirect} {
		t.Run(status, func(t *testing.T) {
			f := newPrepareHybridFixture(t)
			f.selection.IntentStatus = status
			f.r.selector(prepareReplies(mustMarshalJSON(t, f.selection)))
			got := prepareHybridReply(t, f.r.raw(context.Background(), map[string]any{"intent": "refusal fixture"}))
			if got.IntentStatus != status || got.PayloadPath == "" || len(got.UnlockedTools)+len(got.ActiveUnlockedTools) != 0 {
				t.Fatalf("refusal status/unlocks: %+v", got)
			}
			body := readPrepareTestPayload(t, got)
			expectPrepareIDs(t, "refusal rules", prepareRuleIDs(body), "risk-rubric", "explanations")
			l := mustPrepareLedger(t, f.r.s.sessions, f.r.key)
			if len(l.UnlockedTools)+len(l.DeliveredSchemas) != 0 || len(l.DeliveredSections) != 2 {
				t.Fatalf("refusal committed an early unlock/schema: %+v", l)
			}
		})
	}
}

// Reconstruct through actual dispatch using the returned line/byte cursor.
// The small direct page size forces splits inside multibyte lines over 512 B.
func prepareHybridReadAll(t *testing.T, s *Server, key string, manifest PrepareResponse, want []byte, inner bool, firstCode string) {
	t.Helper()
	var content []byte
	offset, byteOffset, splits, pages := 0, 0, 0, 0
	wantSHA := fmt.Sprintf("%x", sha256.Sum256(want))
	for {
		var page fsReadJSONResult
		if inner {
			code := firstCode
			if pages > 0 {
				literal, _ := json.Marshal(manifest.PayloadPath)
				code = fmt.Sprintf(`return ws.fs_read({path:%s,format:"json",max_bytes:4096,offset:%d,byte_offset:%d});`, literal, offset, byteOffset)
			}
			value := doValue(t, runDo(t, s, key, code))
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &page); err != nil {
				t.Fatal(err)
			}
		} else {
			raw := prepareGateCall(s, key, "fs.read", map[string]any{"path": manifest.PayloadPath, "format": "json", "max_bytes": 257, "offset": offset, "byte_offset": byteOffset})
			if responseIsError(raw) {
				t.Fatal(doResponseText(raw))
			}
			if err := json.Unmarshal([]byte(doResponseText(raw)), &page); err != nil {
				t.Fatalf("fs.read page JSON: %v\n%s", err, doResponseText(raw))
			}
		}
		pages++
		if page.Path != manifest.PayloadPath || page.Offset != offset || page.ByteOffset != byteOffset || page.SHA256 != wantSHA || page.TotalLines != manifest.PayloadLines || !utf8.ValidString(page.Content) || len(page.Content) == 0 {
			t.Fatalf("invalid page %d: %+v", pages, page)
		}
		content = append(content, page.Content...)
		if !page.Truncated {
			if page.NextOffset != nil || page.NextByteOffset != nil {
				t.Fatal("finished page retained a continuation")
			}
			break
		}
		if page.NextOffset == nil || len(content) >= len(want) || pages > len(want) {
			t.Fatal("truncated page has no valid progress")
		}
		nextByte := 0
		if page.NextByteOffset != nil {
			nextByte = *page.NextByteOffset
			splits++
		}
		if *page.NextOffset < offset || *page.NextOffset == offset && nextByte <= byteOffset {
			t.Fatal("continuation did not advance")
		}
		offset, byteOffset = *page.NextOffset, nextByte
	}
	if !bytes.Equal(content, want) || pages < 2 || splits == 0 {
		t.Fatalf("lossless continuation: bytes=%d/%d pages=%d long-line splits=%d", len(content), len(want), pages, splits)
	}
}

// Descriptor-only registrations model tool naming, but cannot admit a
// selector candidate. Keep that descriptor and supply its missing worker role.
func prepareHybridSelectorHost(t *testing.T, s *Server, key string) {
	t.Helper()
	regs := descriptorRegistrations()
	reg := regs[wsagent.BackendClaude]
	reg.Backend = &lifecycleBackend{}
	reg.WorkerCapable = true
	reg.WorkerProfile = wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude].WorkerProfile
	regs[wsagent.BackendClaude] = reg
	runner := wsagent.NewRunner(wsagent.Options{Backends: regs})
	s.agents, s.curlAccessReader = runner, runner
	s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{s.conversation: wsagent.BackendClaude}}
	setPrepareSlots(t, s.sessionConfigOptions(key))
	caller := s.resolvePrepareCaller(key)
	chain, err := s.ResolvePrepareChain(key, s.tierContext(caller.harness, key), caller.self)
	if err != nil || len(chain.Candidates) == 0 {
		t.Fatalf("fixture selector chain: err=%v warnings=%q", err, chain.Warnings)
	}
}

func TestPrepareHybridReadOnlyWorkerJSONContinuation(t *testing.T) {
	rules := prepareHybridResources(t)
	s, key, _ := matrixRole(t, "ReadOnlyWorker", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
	// Match the daemon cache used by the real confinement artifact classifier;
	// matrixRole's generic scratch temp root is outside that daemon cache.
	cache, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	s.fileWrites.Scratch.CacheRoot = cache
	setPrepareConfig(t, s, key, wsconfig.ItemFSReadConfinement, "enforce")
	prepareHybridSelectorHost(t, s, key)
	s.prepareClock = newPrepareFakeClock()
	// Workers select an actual rendered playbook part; the extra-long exposed
	// note supplies the multi-byte line without broadening worker rule access.
	writePrepareNotes(t, s, key, wsnote.LayerRepo, prepareNote("hybrid.worker", strings.Repeat("한🙂", 480), 1))
	p := mustPreparePalette(t, s, key)
	if len(p.PartOrder) == 0 || s.fileWrites.Authority != wsfs.AuthorityReadOnly || s.fileWrites.Grants != nil {
		t.Fatal("fixture is not a read-only worker without grants")
	}
	const id = "code-review-lite#hybrid-payload-fixture"
	if !strings.Contains(p.Parts[id].Text, "## Hybrid Payload Fixture\n\n"+strings.Repeat("한🙂", 1400)) || p.Parts[id].ByteLen <= 8192 {
		t.Fatalf("long worker rule missing: bytes=%d parts=%v", p.Parts[id].ByteLen, p.PartOrder)
	}
	selection := prepareAllow([]string{id}, nil)
	selection.NoteKeys = []string{"repo:hybrid.worker"}
	s.prepareExecutor = func(context.Context, PrepareAttemptRequest) (string, error) {
		return mustMarshalJSON(t, selection), nil
	}
	got := prepareHybridReply(t, prepareGateCall(s, key, prepareTool, map[string]any{"intent": "worker payload"}))
	if got.IntentStatus != PrepareIntentAllow || got.FallbackMode != PrepareFallbackNone || got.PayloadPath == "" || len(got.UnlockedTools) != 0 {
		t.Fatalf("worker preparation: %+v", got)
	}
	body := readPrepareTestPayload(t, got)
	if len(body.RulesVerbatim) != 1 || body.RulesVerbatim[0].ID != id || body.RulesVerbatim[0].Text != p.Parts[id].Text || len(body.Notes) != 1 || body.Notes[0].Value != strings.Repeat("한🙂", 480) {
		t.Fatal("worker payload changed the selected post-pipeline rule or note")
	}
	want, err := os.ReadFile(got.PayloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(want, []byte(rules[0].Text)) {
		t.Fatal("worker fixture leaked a lead-only rule")
	}
	prepareHybridPayload(t, s, got, want, 1)
	prepareHybridReadAll(t, s, key, got, want, false, "")
	if s.fileWrites.Grants != nil || s.fileWrites.Authority != wsfs.AuthorityReadOnly {
		t.Fatal("read required an extra grant or authority change")
	}
}

func TestPrepareHybridLeadManifestExampleUnderEnforce(t *testing.T) {
	rules := prepareHybridResources(t)
	s, f := hostedBackendConnection(t, "claude", descriptorRegistrations())
	key := f.hosted
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeSession)
	setPrepareGateUnlocks(t, s.sessions, key)
	prepareHybridSelectorHost(t, s, key)
	s.prepareClock = newPrepareFakeClock()
	selection := prepareAllow([]string{"risk-rubric"}, nil)
	s.prepareExecutor = func(context.Context, PrepareAttemptRequest) (string, error) {
		return mustMarshalJSON(t, selection), nil
	}
	got := prepareHybridReply(t, prepareGateCall(s, key, prepareTool, map[string]any{"intent": "lead payload"}))
	if got.IntentStatus != PrepareIntentAllow || got.FallbackMode != PrepareFallbackNone || got.PayloadPath == "" || s.effectivePrepareMode(key) != PrepareModeEnforce {
		t.Fatalf("lead preparation: %+v", got)
	}
	want := []byte("# Prepared Context\n\n## Rules\n\n### Rule: \"risk-rubric\"\n\n`````\n" + rules[0].Text + "\n`````\n\n## Schemas\n\n## Notes\n\n## Rationale\n\n")
	prepareHybridPayload(t, s, got, want, 1)
	// Execute the emitted sample itself, including its literal escaped absolute
	// path and page budget, rather than a hand-recreated approximation.
	examples := regexp.MustCompile(`return ws\.fs_read\(\{[^\n]*?\}\);`).FindAllString(got.SituationalNote, -1)
	if len(examples) != 1 {
		t.Fatalf("manifest has %d executable literal read examples", len(examples))
	}
	prepareHybridReadAll(t, s, key, got, want, true, examples[0])
	names := prepareWireNames(t, s)
	if !maps.Equal(names, map[string]bool{"do": true, prepareTool: true}) {
		t.Fatalf("top-level Lead two-tool surface changed: %v", names)
	}
	ledger := mustPrepareLedger(t, s.sessions, key)
	if len(ledger.UnlockedTools) != 0 {
		t.Fatalf("manifest reads unlocked tools: %v", ledger.UnlockedTools)
	}
}

func TestPrepareHybridOptionalManifestReturnShape(t *testing.T) {
	meta, ok := ToolCatalogMetadata(prepareTool)
	if !ok {
		t.Fatal("prepare return contract missing")
	}
	for _, field := range []string{"payload_path?: string", "payload_bytes?: number", "payload_lines?: number", "payload_sections?: string[]"} {
		if !strings.Contains(meta.ReturnShape, field) {
			t.Errorf("generated return shape lacks optional %s", field)
		}
	}
	for _, field := range []string{"rules_verbatim", "schemas_verbatim", "notes"} {
		if !strings.Contains(meta.ReturnShape, field+": ") || strings.Contains(meta.ReturnShape, field+"?:") {
			t.Errorf("generated return shape changed requiredness of %s", field)
		}
	}
	r := newPrepareRig(t)
	r.setCaller("claude", "claude-self")
	r.selector(prepareReplies(`{"intent_status":"ALLOW","situational_note":""}`))
	raw := r.raw(context.Background(), map[string]any{"intent": "small return contract"})
	prepareHybridReply(t, raw)
	var wire map[string]json.RawMessage
	if err := json.Unmarshal([]byte(doResponseText(raw)), &wire); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"payload_path", "payload_bytes", "payload_lines", "payload_sections"} {
		if _, exists := wire[field]; exists {
			t.Errorf("inline response emitted optional %s", field)
		}
	}
}
