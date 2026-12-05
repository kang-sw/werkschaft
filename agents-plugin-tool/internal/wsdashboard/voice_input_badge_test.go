package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestMessageRouteVoiceInputPersistsAndRestores(t *testing.T) {
	f := startPageFixture(t)

	// 1) POST with voiceInput:true persists Entry.VoiceInput and emits <ws:voice-input .../> in Entry.Text().
	voiceID, _ := f.send(t, `{"text":"dictated hello","voiceInput":true}`)
	held := f.held(t)
	if len(held) != 1 || held[0].ID() != voiceID || !held[0].Entry.VoiceInput {
		t.Fatalf("held voice entry = %+v", held)
	}
	if got := inboxBody(t, held[0].Entry); got != wsinbox.VoiceInputTag+"\ndictated hello" {
		t.Fatalf("voice entry body = %q", got)
	}

	// Cancel returns "voiceInput": true in heldAnswer.
	code, _, raw := postJSON(t, f.base+"/s/livesession/cancel", f.base, `{"id":"`+voiceID+`"}`)
	if code != http.StatusOK {
		t.Fatalf("cancel voice = %d: %s", code, raw)
	}
	var cancelVoice map[string]any
	if err := json.Unmarshal([]byte(raw), &cancelVoice); err != nil {
		t.Fatal(err)
	}
	if cancelVoice["voiceInput"] != true || cancelVoice["text"] != "dictated hello" {
		t.Fatalf("cancel voice answer = %+v", cancelVoice)
	}

	// 2) Non-voice message omits voiceInput in heldAnswer.
	plainID, _ := f.send(t, `{"text":"typed hello"}`)
	code, _, raw = postJSON(t, f.base+"/s/livesession/cancel", f.base, `{"id":"`+plainID+`"}`)
	if code != http.StatusOK {
		t.Fatalf("cancel plain = %d: %s", code, raw)
	}
	var cancelPlain map[string]any
	if err := json.Unmarshal([]byte(raw), &cancelPlain); err != nil {
		t.Fatal(err)
	}
	if _, exists := cancelPlain["voiceInput"]; exists {
		t.Fatalf("non-voice cancel unexpectedly carried voiceInput: %+v", cancelPlain)
	}

	// 3) Interrupt returns voiceInput:true only for voice-origin entries.
	_, _ = f.send(t, `{"text":"first voice","voiceInput":true}`)
	_, _ = f.send(t, `{"text":"second typed"}`)
	code, _, raw = postJSON(t, f.base+"/s/livesession/interrupt", f.base, `{}`)
	if code != http.StatusOK {
		t.Fatalf("interrupt = %d: %s", code, raw)
	}
	var intr struct {
		Held []map[string]any `json:"held"`
	}
	if err := json.Unmarshal([]byte(raw), &intr); err != nil {
		t.Fatal(err)
	}
	if len(intr.Held) != 2 {
		t.Fatalf("interrupt held count = %d: %+v", len(intr.Held), intr.Held)
	}
	if intr.Held[0]["voiceInput"] != true || intr.Held[0]["text"] != "first voice" {
		t.Fatalf("interrupt[0] = %+v", intr.Held[0])
	}
	if _, exists := intr.Held[1]["voiceInput"]; exists || intr.Held[1]["text"] != "second typed" {
		t.Fatalf("interrupt[1] = %+v", intr.Held[1])
	}

	// Empty text with voiceInput:true must be rejected with 400 Bad Request and leave no held entry.
	code, _, raw = postJSON(t, f.base+"/s/livesession/message", f.base, `{"text":"","voiceInput":true}`)
	if code != http.StatusBadRequest {
		t.Fatalf("empty voice message = %d: %s, want 400", code, raw)
	}
	if left := f.held(t); len(left) != 0 {
		t.Fatalf("empty voice message left held entries: %+v", left)
	}

	// Direct heldAnswer check for command entries: never sets voiceInput.
	cmdAns := heldAnswer(t.TempDir(), wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}})
	if _, exists := cmdAns["voiceInput"]; exists {
		t.Fatalf("command heldAnswer carried voiceInput: %+v", cmdAns)
	}
}

func TestParseUserContentAndCopyStripLeadingVoiceInput(t *testing.T) {
	sel, err := wsinbox.SelectionBlock(wsinbox.Selection{
		Mentions: []wsinbox.Mention{{Topic: "t1", Text: "quoted line"}},
		Comment:  "looks good",
	})
	if err != nil {
		t.Fatal(err)
	}
	offset := 540
	voiceEntry := wsinbox.Entry{
		SentAt:           testNow.UnixMilli(),
		UTCOffsetMinutes: &offset,
		VoiceInput:       true,
		Chips:            []wsinbox.Chip{{ID: "03", Answer: "a", Note: "ship it"}},
		Mentions:         []wsinbox.Mention{{Topic: "design", ID: "04", Text: "keep simple"}},
		CloseRequests:    []wsinbox.CloseRequest{{Topic: "design", Reason: "settled"}},
		Picks:            []wsinbox.Pick{{URL: "https://example.test", Selector: "#ok", Text: "OK"}},
		Parts:            []string{sel + "\n\nDictated follow-up note."},
	}

	entries := []ConvEntry{{
		Key:       "e1",
		RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: voiceEntry.Text()},
	}}
	splitUserEntries(entries, "", "self")
	got := entries[0]
	if !got.VoiceInput {
		t.Fatalf("expected VoiceInput=true after splitUserEntries: %+v", got)
	}
	if strings.Contains(got.Text, "<ws:voice-input") {
		t.Fatalf("raw voice-input tag leaked into ConvEntry.Text: %q", got.Text)
	}
	if len(got.Answers) != 1 || got.Answers[0].IDs != "03" || got.Answers[0].Value != "a" {
		t.Fatalf("Answers not parsed after stripping voice tag: %+v", got.Answers)
	}
	if len(got.Mentions) != 1 || got.Mentions[0].Topic != "design" {
		t.Fatalf("Mentions not parsed after stripping voice tag: %+v", got.Mentions)
	}
	if len(got.CloseRequests) != 1 || got.CloseRequests[0].Topic != "design" {
		t.Fatalf("CloseRequests not parsed after stripping voice tag: %+v", got.CloseRequests)
	}
	if len(got.Picks) != 1 || got.Picks[0].Selector != "#ok" {
		t.Fatalf("Picks not parsed after stripping voice tag: %+v", got.Picks)
	}
	hasSelection := false
	for _, part := range got.Content {
		if part.Selection != nil {
			hasSelection = true
		}
	}
	if !hasSelection {
		t.Fatalf("Selection not parsed after stripping voice tag: %+v", got.Content)
	}

	// Mid-body literal <ws:voice-input .../> must NOT set VoiceInput and must stay verbatim.
	midLiteral := "Discussing the tag:\n" + wsinbox.VoiceInputTag + "\nin prose."
	plainEntry := wsinbox.Entry{
		SentAt:           testNow.UnixMilli(),
		UTCOffsetMinutes: &offset,
		Parts:            []string{midLiteral},
	}
	plainEntries := []ConvEntry{{
		Key:       "e2",
		RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: plainEntry.Text()},
	}}
	splitUserEntries(plainEntries, "", "self")
	if plainEntries[0].VoiceInput {
		t.Fatalf("mid-body literal unexpectedly set VoiceInput=true")
	}
	if plainEntries[0].Text != midLiteral {
		t.Fatalf("mid-body literal modified: %q, want %q", plainEntries[0].Text, midLiteral)
	}

	// Copy action (userBlockTexts) strips strictly leading <ws:voice-input .../>
	// while keeping mid-body literals intact, including across batched envelopes.
	voiceSimple := wsinbox.Entry{
		SentAt:           testNow.UnixMilli(),
		UTCOffsetMinutes: &offset,
		VoiceInput:       true,
		Parts:            []string{"spoken body"},
	}
	if texts := userBlockTexts(voiceSimple.Text()); len(texts) != 1 || texts[0] != "spoken body" {
		t.Fatalf("userBlockTexts(voice) = %#v, want [\"spoken body\"]", texts)
	}
	if texts := userBlockTexts(plainEntry.Text()); len(texts) != 1 || texts[0] != midLiteral {
		t.Fatalf("userBlockTexts(mid-body literal) = %#v, want [%q]", texts, midLiteral)
	}
	batch := voiceSimple.Text() + "\n\n" + plainEntry.Text()
	if texts := userBlockTexts(batch); len(texts) != 2 || texts[0] != "spoken body" || texts[1] != midLiteral {
		t.Fatalf("userBlockTexts(batch) = %#v", texts)
	}
	if texts := userBlockTexts(wsinbox.VoiceInputTag + "\nlegacy plain"); len(texts) != 1 || texts[0] != "legacy plain" {
		t.Fatalf("userBlockTexts(legacy leading) = %#v", texts)
	}

	// Malformed envelopes (!ok) and non-enveloped segments in a mixed batch (b.At == "")
	// skip ParseVoiceInput in both splitUserEntries and userBlockTexts.
	malformed := wsinbox.VoiceInputTag + "\n<ws:user at=\"bad\">\nhi\n</ws:user>"
	malformedEntries := []ConvEntry{{
		Key:       "e3",
		RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: malformed},
	}}
	splitUserEntries(malformedEntries, "", "self")
	if malformedEntries[0].VoiceInput || malformedEntries[0].Text != malformed {
		t.Fatalf("splitUserEntries(malformed) = %+v, want untouched plain text", malformedEntries[0])
	}
	if texts := userBlockTexts(malformed); len(texts) != 1 || texts[0] != malformed {
		t.Fatalf("userBlockTexts(malformed) = %#v, want [%q]", texts, malformed)
	}

	rawOutside := wsinbox.VoiceInputTag + "\noutside segment"
	mixed := rawOutside + "\n\n" + voiceSimple.Text()
	mixedEntries := []ConvEntry{{
		Key:       "e4",
		RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: mixed},
	}}
	splitUserEntries(mixedEntries, "", "self")
	if len(mixedEntries[0].UserBlocks) != 2 || mixedEntries[0].UserBlocks[0].VoiceInput || mixedEntries[0].UserBlocks[0].Text != rawOutside || !mixedEntries[0].UserBlocks[1].VoiceInput || mixedEntries[0].UserBlocks[1].Text != "spoken body" {
		t.Fatalf("splitUserEntries(mixed) = %+v", mixedEntries[0].UserBlocks)
	}
	if texts := userBlockTexts(mixed); len(texts) != 2 || texts[0] != rawOutside || texts[1] != "spoken body" {
		t.Fatalf("userBlockTexts(mixed) = %#v, want [%q, \"spoken body\"]", texts, rawOutside)
	}
}

func TestHeldViewsAndTemplatesRenderVoiceInputBadge(t *testing.T) {
	offset := 540
	voiceEntry := wsinbox.Entry{
		SentAt:           testNow.UnixMilli(),
		UTCOffsetMinutes: &offset,
		VoiceInput:       true,
		Parts:            []string{"dictated message"},
	}
	plainEntry := wsinbox.Entry{
		SentAt:           testNow.UnixMilli(),
		UTCOffsetMinutes: &offset,
		Parts:            []string{"typed message\n" + wsinbox.VoiceInputTag},
	}
	cmdEntry := wsinbox.Entry{
		SentAt:  testNow.UnixMilli(),
		Command: &wsinbox.Command{Name: "compact"},
	}

	// heldViews propagates VoiceInput.
	hvs := heldViews([]wsinbox.Record{
		{Name: "1.json", Entry: voiceEntry},
		{Name: "2.json", Entry: plainEntry},
		{Name: "3.json", Entry: cmdEntry},
	}, "", "self")
	if len(hvs) != 3 || !hvs[0].VoiceInput || hvs[1].VoiceInput || hvs[2].VoiceInput {
		t.Fatalf("heldViews VoiceInput = [%v, %v, %v], want [true, false, false]", hvs[0].VoiceInput, hvs[1].VoiceInput, hvs[2].VoiceInput)
	}

	wantBadgePrefix := `<div class="bub"><span class="vox-badge" role="img" aria-label="Voice input" title="Voice input"><svg`

	// 1) Render {{define "held"}} for VoiceInput:true, VoiceInput:false, and Command.
	heldVoiceSet, err := renderSessionRegions(buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", testNow),
		Snapshot: liveSnap(testNow, wslive.Lead{}),
		Held:     []wsinbox.Record{{Name: "1.json", Entry: voiceEntry}},
		Now:      testNow,
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	heldVoiceHTML := string(heldVoiceSet[regionConvLive].HTML)
	if !strings.Contains(heldVoiceHTML, wantBadgePrefix) {
		t.Fatalf("held voice bubble missing leading .vox-badge:\n%s", heldVoiceHTML)
	}
	if strings.Contains(heldVoiceHTML, "ws:voice-input") {
		t.Fatalf("held voice bubble leaked raw voice-input tag:\n%s", heldVoiceHTML)
	}

	heldPlainSet, err := renderSessionRegions(buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", testNow),
		Snapshot: liveSnap(testNow, wslive.Lead{}),
		Held:     []wsinbox.Record{{Name: "2.json", Entry: plainEntry}},
		Now:      testNow,
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if html := string(heldPlainSet[regionConvLive].HTML); strings.Contains(html, "vox-badge") {
		t.Fatalf("plain held bubble unexpectedly rendered .vox-badge:\n%s", html)
	}

	// Even if a HeldView with Command somehow had VoiceInput:true, template omits the badge.
	cmdView := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", testNow),
		Snapshot: liveSnap(testNow, wslive.Lead{}),
		Held:     []wsinbox.Record{{Name: "3.json", Entry: cmdEntry}},
		Now:      testNow,
	})
	cmdView.Conversation.Held[0].VoiceInput = true
	heldCmdSet, err := renderSessionRegions(cmdView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if html := string(heldCmdSet[regionConvLive].HTML); strings.Contains(html, "vox-badge") {
		t.Fatalf("command held bubble unexpectedly rendered .vox-badge:\n%s", html)
	}

	// 2) Render {{define "userentry"}} for voice-origin vs plain (with mid-body literal).
	deliveredVoiceSet, err := renderSessionRegions(buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", testNow),
		Snapshot: liveSnap(testNow, wslive.Lead{}),
		Ring:     []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: voiceEntry.Text()})},
		Now:      testNow,
	}), newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	deliveredVoiceHTML := string(deliveredVoiceSet[regionEntries].HTML)
	if !strings.Contains(deliveredVoiceHTML, wantBadgePrefix) {
		t.Fatalf("userentry voice bubble missing leading .vox-badge:\n%s", deliveredVoiceHTML)
	}
	if strings.Contains(deliveredVoiceHTML, "ws:voice-input") {
		t.Fatalf("userentry voice bubble leaked raw voice-input tag:\n%s", deliveredVoiceHTML)
	}

	deliveredPlainSet, err := renderSessionRegions(buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", testNow),
		Snapshot: liveSnap(testNow, wslive.Lead{}),
		Ring:     []wslive.RingRecord{ringRecord(2, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: plainEntry.Text()})},
		Now:      testNow,
	}), newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	deliveredPlainHTML := string(deliveredPlainSet[regionEntries].HTML)
	if strings.Contains(deliveredPlainHTML, "vox-badge") {
		t.Fatalf("plain userentry unexpectedly rendered .vox-badge:\n%s", deliveredPlainHTML)
	}
	if !strings.Contains(deliveredPlainHTML, "&lt;ws:voice-input") {
		t.Fatalf("mid-body literal should remain HTML-escaped text:\n%s", deliveredPlainHTML)
	}

	// Verify Korean localized tooltip renders cleanly in template.
	if got := wsi18n.T("ko", "voice.input.badge"); got != "음성 입력됨" {
		t.Fatalf("ko voice.input.badge = %q, want %q", got, "음성 입력됨")
	}
}

func TestVoiceInputInlineBadgeBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium inline voice badge verification")
	}
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/voice-inline-badge.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium inline voice badge: %v", err)
	}
}

func TestVoiceInputBoardOnlyRendersBadges(t *testing.T) {
	for _, tc := range []struct{ name, payload string }{
		{"chip", `{"text":"","chips":[{"id":"01","answer":"ok","note":"dictated note"}],"voiceInput":true}`},
		{"topic", `{"text":"","topics":[{"topic":"work","note":"dictated note"}],"voiceInput":true}`},
		{"selection", `{"text":"","mentions":[{"topic":"work","text":"selected quote"}],"voiceInput":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startPageFixture(t)
			id, _ := f.send(t, tc.payload)
			held := f.held(t)
			if len(held) != 1 || held[0].ID() != id || !held[0].Entry.VoiceInput {
				t.Fatalf("board voice entry = %+v", held)
			}
			text := held[0].Entry.Text()
			markup := "<wb:answers>"
			if tc.name == "selection" {
				markup = "<wb:mention "
			}
			if !strings.HasPrefix(inboxBody(t, held[0].Entry), wsinbox.VoiceInputTag) || !strings.Contains(text, markup) {
				t.Fatalf("board-only voice envelope = %q", text)
			}
			for _, delivered := range []bool{false, true} {
				in := pageInputs{Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, wslive.Lead{}), Now: testNow}
				region := regionConvLive
				if delivered {
					in.Ring = []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: text})}
					region = regionEntries
				} else {
					in.Held = held
				}
				rendered, err := renderSessionRegions(buildSessionView(in), newEntryCache())
				if err != nil {
					t.Fatal(err)
				}
				html := string(rendered[region].HTML)
				if !strings.Contains(html, "vox-badge") || strings.Contains(html, "ws:voice-input") {
					t.Fatalf("delivered=%v board-only voice bubble: %s", delivered, html)
				}
			}
		})
	}
}
