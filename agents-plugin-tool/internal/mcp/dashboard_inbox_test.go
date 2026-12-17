package mcp

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (f liveFixture) inboxDir(replyID string) string {
	return wsinbox.Dir(f.sessionDir(replyID))
}

func sendBoard(t *testing.T, dir, text string, chips ...wsinbox.Chip) {
	t.Helper()
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{text}, Chips: chips}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// directDrain calls the handler without the stdio server, which would
// re-register an ended session and nudge on its own.
func directDrain(t *testing.T, s *Server, key string, args map[string]any) (text string, isError bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	args["session_key"] = key
	resp := s.handleDashboardInboxDrain(json.RawMessage("1"), args)
	result := resp.Result.(map[string]any)
	content := result["content"].([]map[string]string)
	isError, _ = result["isError"].(bool)
	return content[0]["text"], isError
}

func drainedBody(t *testing.T, text string) string {
	t.Helper()
	blocks, ok := wsinbox.ParseUserMessages(text)
	if !ok || len(blocks) != 1 || blocks[0].At == "" {
		t.Fatalf("invalid drained envelope: %q", text)
	}
	return blocks[0].Text
}

func TestDashboardInboxDrainThreeUserEnvelopesInOrder(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	offset := 540
	for i, text := range []string{"one", "two", "three"} {
		_, _, err := wsinbox.Send(f.inboxDir(f.replyA), wsinbox.Entry{Parts: []string{text}, UTCOffsetMinutes: &offset}, time.Date(2026, 11, 15, 2, 40+i, 59, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
	}
	out, isError := directDrain(t, f.server, f.keyA, map[string]any{"format": "json"})
	var got struct {
		Messages []struct {
			Text string `json:"text"`
		} `json:"messages"`
	}
	if isError || json.Unmarshal([]byte(out), &got) != nil || len(got.Messages) != 3 {
		t.Fatal(out)
	}
	for i, want := range []string{"one", "two", "three"} {
		if drainedBody(t, got.Messages[i].Text) != want || strings.Count(got.Messages[i].Text, "<ws:user at=") != 1 || !strings.Contains(got.Messages[i].Text, "+09:00") {
			t.Fatal(out)
		}
	}
	bundle := got.Messages[0].Text + "\n\n" + got.Messages[1].Text + "\n\n" + got.Messages[2].Text
	if blocks, ok := wsinbox.ParseUserMessages(bundle); !ok || len(blocks) != 3 {
		t.Fatalf("batch = %+v (%v)", blocks, ok)
	}
}

func TestDashboardInboxDrainDescriptionIsAdapterOnly(t *testing.T) {
	t.Parallel()

	var desc string
	for _, tool := range tools() {
		if tool["name"] == dashboardInboxDrainTool {
			desc, _ = tool["description"].(string)
		}
	}
	if !strings.HasPrefix(desc, "Adapter-only:") {
		t.Fatalf("description = %q", desc)
	}
	for _, want := range []string{"agents must not claim", "Atomically claim", "steering first then oldest", "cannot be cancelled or steered", "ws:user envelope", "scheduled-prompt (cron) envelope"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("description lacks %q: %s", want, desc)
		}
	}
}

// The scheduled-prompt envelope is named in terms both products can show: the
// wsflow rendering rewrites "ws:" to "wsflow:", but the serializer writes the
// same <ws:cron> tag for both, so the description must not spell the tag.
func TestDashboardInboxDrainDescriptionNamesTheCronEnvelopeInBothProducts(t *testing.T) {
	t.Parallel()

	for _, tool := range tools() {
		if tool["name"] != dashboardInboxDrainTool {
			continue
		}
		for _, namespace := range []string{"ws", "wsflow"} {
			desc, _ := publicToolDefinition(tool, "", namespace)["description"].(string)
			if !strings.Contains(desc, "scheduled-prompt (cron) envelope") {
				t.Errorf("%s description lacks the scheduled-prompt envelope: %s", namespace, desc)
			}
			for _, wrong := range []string{"wsflow:cron", "ws:cron"} {
				if strings.Contains(desc, wrong) {
					t.Errorf("%s description spells %q, which is not the tag the serializer writes for both products: %s", namespace, wrong, desc)
				}
			}
		}
		return
	}
	t.Fatal("no drain tool")
}

func TestDashboardInboxDrainTextAndJSONOutput(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)

	if out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, nil); out != "inbox empty\n" {
		t.Fatalf("empty inbox = %q", out)
	}
	if out := callToolWithKey(t, f.server, 4, f.keyA, dashboardInboxDrainTool, map[string]any{"format": "json"}); strings.TrimSpace(out) != `{"messages":[]}` {
		t.Fatalf("empty inbox json = %q", out)
	}

	sendBoard(t, dir, "first", wsinbox.Chip{ID: "3", Answer: "b"})
	sendBoard(t, dir, "second") // its own held entry, after the first
	names, _ := wsinbox.Names(dir)
	if len(names) != 2 {
		t.Fatalf("held = %v", names)
	}
	rec, _ := wsinbox.Held(dir)
	line := func(r wsinbox.Record) string {
		return "message " + r.ID() + " " + time.UnixMilli(r.Entry.SentAt).UTC().Format(time.RFC3339) + "\n"
	}

	out := callToolWithKey(t, f.server, 5, f.keyA, dashboardInboxDrainTool, nil)
	want := "drained 2\n" + line(rec[0]) + rec[0].Entry.Text() + "\n\n" + line(rec[1]) + rec[1].Entry.Text() + "\n\n"
	if out != want {
		t.Fatalf("drain text = %q, want %q", out, want)
	}
	if out := callToolWithKey(t, f.server, 6, f.keyA, dashboardInboxDrainTool, nil); out != "inbox empty\n" {
		t.Fatalf("second drain = %q", out)
	}

	sendBoard(t, dir, "again", wsinbox.Chip{ID: "7", Answer: "ok", Note: "fine"})
	out = callToolWithKey(t, f.server, 7, f.keyA, dashboardInboxDrainTool, map[string]any{"format": "json"})
	var got struct {
		Messages []struct {
			ID     string   `json:"id"`
			SentAt int64    `json:"sent_at"`
			Text   string   `json:"text"`
			Parts  []string `json:"parts"`
			Chips  []struct {
				ID, Answer, Note string
			} `json:"chips"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(got.Messages) != 1 {
		t.Fatalf("messages = %+v", got)
	}
	m := got.Messages[0]
	if m.ID == "" || m.SentAt == 0 || drainedBody(t, m.Text) != "<wb:answers>\n7=ok^fine\n</wb:answers>\n\nagain" || len(m.Parts) != 1 || m.Parts[0] != "again" || len(m.Chips) != 1 || m.Chips[0].Note != "fine" {
		t.Fatalf("message = %+v", m)
	}

	// A chip-only message has empty, never null, parts, topics, mentions,
	// picks, and consoles.
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Answer: "a"}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	out = callToolWithKey(t, f.server, 8, f.keyA, dashboardInboxDrainTool, map[string]any{"format": "json"})
	if !strings.Contains(out, `"parts":[]`) || !strings.Contains(out, `"topics":[]`) || !strings.Contains(out, `"mentions":[]`) || !strings.Contains(out, `"picks":[]`) || !strings.Contains(out, `"consoles":[]`) || strings.Contains(out, "null") {
		t.Fatalf("chip-only json = %q", out)
	}
}

// TestDashboardInboxDrainCarriesPicksAndConsoles: a drained message's text
// carries the pick and console elements after the mentions and before the
// typed text, and its JSON carries them as picks and consoles.
func TestDashboardInboxDrainCarriesPicksAndConsoles(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	entry := wsinbox.Entry{
		Parts:    []string{"look at this"},
		Mentions: []wsinbox.Mention{{Topic: "t", Text: "m"}},
		Picks:    []wsinbox.Pick{{URL: "http://localhost:5173/settings", Selector: "#save", Text: "Save"}},
		Consoles: []wsinbox.Console{{URL: "http://localhost:5173/settings", Lines: []string{"first error", "second error"}}},
	}
	if _, _, err := wsinbox.Send(dir, entry, time.Now()); err != nil {
		t.Fatal(err)
	}
	out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, map[string]any{"format": "json"})
	var got struct {
		Messages []struct {
			Text     string            `json:"text"`
			Picks    []wsinbox.Pick    `json:"picks"`
			Consoles []wsinbox.Console `json:"consoles"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Messages) != 1 {
		t.Fatalf("json: %v\n%s", err, out)
	}
	m := got.Messages[0]
	wantText := `<wb:mention topic="t">m</wb:mention>` + "\n\n" +
		`<wb:pick url="http://localhost:5173/settings" selector="#save">Save</wb:pick>` + "\n\n" +
		`<wb:console url="http://localhost:5173/settings">first error` + "\nsecond error</wb:console>\n\nlook at this"
	if drainedBody(t, m.Text) != wantText {
		t.Fatalf("text = %q, want %q", m.Text, wantText)
	}
	if len(m.Picks) != 1 || m.Picks[0] != entry.Picks[0] || len(m.Consoles) != 1 || m.Consoles[0].URL != entry.Consoles[0].URL || strings.Join(m.Consoles[0].Lines, "|") != "first error|second error" {
		t.Fatalf("picks = %+v, consoles = %+v", m.Picks, m.Consoles)
	}
}

func TestDashboardInboxDrainSteerOnlyTakesOnlySteeredMessages(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	sendBoard(t, dir, "promoted")
	names, _ := wsinbox.Names(dir)
	steered, err := wsinbox.Steer(dir, names[0])
	if err != nil {
		t.Fatal(err)
	}
	sendBoard(t, dir, "follow-up") // a new entry: a steered one accepts no merge

	out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, map[string]any{"steer_only": true, "format": "json"})
	var got struct {
		Messages []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(got.Messages) != 1 || drainedBody(t, got.Messages[0].Text) != "promoted" || got.Messages[0].ID != strings.TrimSuffix(steered, ".json") {
		t.Fatalf("steer-only drain = %+v", got)
	}
	if out := callToolWithKey(t, f.server, 4, f.keyA, dashboardInboxDrainTool, map[string]any{"steer_only": true}); out != "inbox empty\n" {
		t.Fatalf("second steer-only drain = %q", out)
	}
	// The follow-up stayed held; the full drain takes it.
	if held, _ := wsinbox.Held(dir); len(held) != 1 || drainedBody(t, held[0].Entry.Text()) != "follow-up" {
		t.Fatalf("held after the steer-only drain = %+v", held)
	}
	out = callToolWithKey(t, f.server, 5, f.keyA, dashboardInboxDrainTool, map[string]any{"steer_only": false})
	if !strings.HasPrefix(out, "drained 1\n") || !strings.Contains(out, "\nfollow-up\n") {
		t.Fatalf("full drain = %q", out)
	}
}

func TestDashboardInboxDrainIsPerSessionAndRefusesUnknown(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	sendBoard(t, f.inboxDir(f.replyB), "for B")

	if out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, nil); out != "inbox empty\n" {
		t.Fatalf("A drained %q", out)
	}
	if names, _ := wsinbox.Names(f.inboxDir(f.replyB)); len(names) != 1 {
		t.Fatalf("A's drain touched B's inbox: %v", names)
	}
	if out := callToolWithKey(t, f.server, 4, "no-such-key-here", dashboardInboxDrainTool, nil); !strings.Contains(out, "unknown_session") {
		t.Fatalf("unknown key = %q", out)
	}
}

func TestDashboardInboxDrainWorksWithTheDashboardKeyOff(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, false)
	sendBoard(t, f.inboxDir(f.replyA), "queued")
	out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, nil)
	if !strings.HasPrefix(out, "drained 1\n") || !strings.Contains(out, "queued") {
		t.Fatalf("drain with the key off = %q", out)
	}
}

// TestDashboardInboxDrainClaimsEachEntryOnce pins the atomic claim: two
// concurrent drains of one inbox get disjoint sets that together hold every
// entry, and a drained entry is never returned again.
func TestDashboardInboxDrainClaimsEachEntryOnce(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	const entries = 12
	// Send merges into a held entry, so distinct held entries are written
	// through a scratch inbox beside the real one and renamed in.
	scratch := filepath.Join(f.sessionDir(f.replyA), "scratch-inbox")
	for i := 0; i < entries; i++ {
		name, _, err := wsinbox.Send(scratch, wsinbox.Entry{Parts: []string{"m"}}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(scratch, name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}

	const drainers = 6
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen = map[string]int{}
	)
	for i := 0; i < drainers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			text, isErr := directDrain(t, f.server, f.keyA, map[string]any{"format": "json"})
			if isErr {
				t.Errorf("drain error: %s", text)
				return
			}
			var got struct {
				Messages []struct {
					ID string `json:"id"`
				} `json:"messages"`
			}
			if err := json.Unmarshal([]byte(text), &got); err != nil {
				t.Errorf("json: %v", err)
				return
			}
			mu.Lock()
			for _, m := range got.Messages {
				seen[m.ID]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(seen) != entries {
		t.Fatalf("drained %d distinct entries, want %d", len(seen), entries)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("entry %s drained %d times", id, n)
		}
	}
	if out, _ := directDrain(t, f.server, f.keyA, nil); out != "inbox empty\n" {
		t.Fatalf("drain after the race = %q", out)
	}
}

// TestDashboardInboxDrainNudgesOnlyAfterClaiming pins the nudge: a drain
// that claimed an entry nudges the daemon with the session's reply-id so the
// held bubble clears; an empty drain sends none.
func TestDashboardInboxDrainNudgesOnlyAfterClaiming(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	fake := startFakeDaemon(t, f.stateDir, http.StatusNoContent, false)
	count := func(replyID string) int {
		n := 0
		for _, body := range fake.received() {
			if body.ReplyID == replyID {
				n++
			}
		}
		return n
	}
	callToolWithKey(t, f.server, 3, f.keyA, "mailbox.lookup_peers", nil) // registers
	// The sender delivers in queue order and folds duplicate bodies. B's
	// distinct nudge proves it has sent all earlier nudges for A.
	flush := func() {
		t.Helper()
		before := count(f.replyB)
		f.server.dashboardMailNudge(f.keyB, f.root)
		wstestutil.Wait(t, "dashboard nudge queue drained through B", func() (bool, string) {
			return count(f.replyB) > before, f.replyB
		})
	}
	flush()
	base := count(f.replyA)
	if base == 0 {
		t.Fatal("missing registration nudge")
	}
	if out, _ := directDrain(t, f.server, f.keyA, nil); out != "inbox empty\n" {
		t.Fatalf("empty drain = %q", out)
	}
	flush()
	if got := count(f.replyA); got != base {
		t.Fatalf("an empty drain sent %d nudges", got-base)
	}

	sendBoard(t, f.inboxDir(f.replyA), "hello")
	if out, _ := directDrain(t, f.server, f.keyA, nil); !strings.HasPrefix(out, "drained 1\n") {
		t.Fatalf("drain = %q", out)
	}
	flush()
	if count(f.replyA) <= base {
		t.Fatal("missing nudge after claiming an entry")
	}
}

// TestDashboardSessionFingerprintTracksTheInbox pins that a send and a
// drain each change the session's fingerprint, so the daemon's stream
// re-renders the held bubble and the sent mark.
func TestDashboardSessionFingerprintTracksTheInbox(t *testing.T) {
	f := newLiveFixture(t, true)
	callToolWithKey(t, f.server, 3, f.keyA, "mailbox.lookup_peers", nil) // registers
	reg, ok := readRegistration(t, f.stateDir, f.keyA)
	if !ok {
		t.Fatal("no registration")
	}
	src := dashboardPageSource(t, nil)
	src.stateDir = func() (string, error) { return f.stateDir, nil }
	src.now = time.Now
	read := func() string {
		t.Helper()
		data, ok, err := src.ReadSession(reg)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatal("ReadSession found no session")
		}
		return data.Fingerprint
	}

	empty := read()
	dir := f.inboxDir(f.replyA)
	sendBoard(t, dir, "one")
	sent := read()
	if sent == empty {
		t.Fatal("a send kept the fingerprint")
	}
	sendBoard(t, dir, "two") // a merge replaces the held entry by a new name
	merged := read()
	if merged == sent {
		t.Fatal("a merge kept the fingerprint")
	}
	if _, isErr := directDrain(t, f.server, f.keyA, nil); isErr {
		t.Fatal("drain failed")
	}
	if drained := read(); drained == merged || drained == empty {
		t.Fatalf("a drain left the fingerprint at a previous value (%s)", drained)
	}
}

func TestDashboardInboxDrainInterruptOnlyTakesOnlyInterruptEntries(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	sendBoard(t, dir, "taken back")
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	held, interrupt, err := wsinbox.Interrupt(dir, now)
	if err != nil || len(held) != 1 {
		t.Fatalf("Interrupt = %+v, %v", held, err)
	}
	sendBoard(t, dir, "follow-up")

	// A steer-only drain leaves the interrupt entry in place.
	if out := callToolWithKey(t, f.server, 2, f.keyA, dashboardInboxDrainTool, map[string]any{"steer_only": true}); out != "inbox empty\n" {
		t.Fatalf("steer-only drain = %q", out)
	}
	out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, map[string]any{"interrupt_only": true, "format": "json"})
	var got struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(got.Messages) != 1 {
		t.Fatalf("interrupt-only drain = %s", out)
	}
	m := got.Messages[0]
	if m["id"] != strings.TrimSuffix(interrupt, ".json") || m["interrupt"] != true || m["sent_at"] != float64(now.UnixMilli()) || m["text"] != "" {
		t.Fatalf("interrupt record = %v", m)
	}
	if parts, ok := m["parts"].([]any); !ok || len(parts) != 0 {
		t.Fatalf("interrupt record parts = %v", m["parts"])
	}
	if chips, ok := m["chips"].([]any); !ok || len(chips) != 0 {
		t.Fatalf("interrupt record chips = %v", m["chips"])
	}
	if out := callToolWithKey(t, f.server, 4, f.keyA, dashboardInboxDrainTool, map[string]any{"interrupt_only": true}); out != "inbox empty\n" {
		t.Fatalf("second interrupt-only drain = %q", out)
	}
	// The follow-up stayed held; a full drain returns it without an
	// interrupt field.
	out = callToolWithKey(t, f.server, 5, f.keyA, dashboardInboxDrainTool, map[string]any{"format": "json"})
	var follow struct {
		Messages []struct {
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &follow); err != nil || len(follow.Messages) != 1 {
		t.Fatalf("full drain = %s: %v", out, err)
	}
	if drainedBody(t, follow.Messages[0].Text) != "follow-up" || strings.Contains(out, `"interrupt"`) {
		t.Fatalf("full drain = %s", out)
	}
}

func TestDashboardInboxDrainFullDrainNeverReturnsAnInterruptEntry(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	if _, _, err := wsinbox.Interrupt(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	if out := callToolWithKey(t, f.server, 2, f.keyA, dashboardInboxDrainTool, nil); out != "inbox empty\n" {
		t.Fatalf("full drain over an interrupt entry = %q", out)
	}
	if names, _ := wsinbox.Names(dir); len(names) != 0 {
		t.Fatalf("inbox after the full drain = %v, want the interrupt entry dropped", names)
	}
	if names, _ := wsinbox.DrainedNames(dir); len(names) != 0 {
		t.Fatalf("drained records = %v, want none", names)
	}
}

func TestDashboardInboxDrainRefusesSteerOnlyWithInterruptOnly(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	if _, _, err := wsinbox.Interrupt(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	text, isError := directDrain(t, f.server, f.keyA, map[string]any{"steer_only": true, "interrupt_only": true})
	if !isError || !strings.Contains(text, "cannot be combined") {
		t.Fatalf("steer_only with interrupt_only = %q (error %v)", text, isError)
	}
	if names, _ := wsinbox.InterruptNames(dir); len(names) != 1 {
		t.Fatalf("a refused drain took %v", names)
	}
}

// TestDashboardInboxDrainCarriesACommandInOrder pins the command field: a
// drained command entry keeps its place among the messages, its text is the
// typed line, its JSON record carries {name, args}, a text message carries
// no command field, and the text output heads its block "command".
func TestDashboardInboxDrainCarriesACommandInOrder(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)
	sendBoard(t, dir, "A")
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact", Args: "keep the plan"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	sendBoard(t, dir, "B")
	out := callToolWithKey(t, f.server, 3, f.keyA, dashboardInboxDrainTool, map[string]any{"format": "json"})
	var got struct {
		Messages []struct {
			Text    string           `json:"text"`
			Command *wsinbox.Command `json:"command"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(got.Messages) != 3 || drainedBody(t, got.Messages[0].Text) != "A" || got.Messages[0].Command != nil ||
		got.Messages[1].Command == nil || *got.Messages[1].Command != (wsinbox.Command{Name: "compact", Args: "keep the plan"}) || got.Messages[1].Text != "/compact keep the plan" ||
		drainedBody(t, got.Messages[2].Text) != "B" || got.Messages[2].Command != nil {
		t.Fatalf("messages = %s", out)
	}
	if strings.Count(out, `"command"`) != 1 {
		t.Fatalf("command field outside the command record: %s", out)
	}

	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Command: &wsinbox.Command{Name: "context"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	out = callToolWithKey(t, f.server, 4, f.keyA, dashboardInboxDrainTool, nil)
	if !strings.HasPrefix(out, "drained 1\ncommand ") || !strings.HasSuffix(out, "\n/context\n\n") {
		t.Fatalf("command drain text = %q", out)
	}
}

// TestDashboardInboxDrainChipTimestamps pins the wire-only chip timestamp
// rename: disk keeps each chip's sentAt, MCP JSON exposes sent_at, a zero chip
// timestamp is omitted, and a no-chip message still carries chips as [].
func TestDashboardInboxDrainChipTimestamps(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	dir := f.inboxDir(f.replyA)

	// A real send writes nested sentAt on disk and never sent_at; Send stamps
	// every chip with the send time.
	sendAt := int64(1_700_000_000_000)
	name, merged, err := wsinbox.Send(dir, wsinbox.Entry{
		Parts: []string{"sent from the board"},
		Chips: []wsinbox.Chip{
			{ID: "1", Answer: "a", Note: "first", SentAt: 5},
			{ID: "2", Answer: "ok"},
		},
	}, time.UnixMilli(sendAt))
	if err != nil || merged {
		t.Fatalf("Send: name=%q merged=%v err=%v", name, merged, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var disk map[string]json.RawMessage
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("disk json: %v\n%s", err, raw)
	}
	if _, ok := disk["sent_at"]; ok {
		t.Fatalf("disk entry carries sent_at: %s", raw)
	}
	sentRaw, ok := disk["sentAt"]
	var diskSentAt int64
	if err := json.Unmarshal(sentRaw, &diskSentAt); !ok || err != nil || diskSentAt != sendAt {
		t.Fatalf("disk sentAt = %d (present %v, err %v), want %d\n%s", diskSentAt, ok, err, sendAt, raw)
	}
	var diskChips []map[string]json.RawMessage
	if err := json.Unmarshal(disk["chips"], &diskChips); err != nil || len(diskChips) != 2 {
		t.Fatalf("disk chips = %s (err %v)", disk["chips"], err)
	}
	for i, chip := range diskChips {
		if _, ok := chip["sent_at"]; ok {
			t.Fatalf("disk chip %d carries sent_at: %s", i, raw)
		}
		chipSentRaw, ok := chip["sentAt"]
		var chipSentAt int64
		if err := json.Unmarshal(chipSentRaw, &chipSentAt); !ok || err != nil || chipSentAt != sendAt {
			t.Fatalf("disk chip %d sentAt = %d (present %v, err %v), want %d\n%s", i, chipSentAt, ok, err, sendAt, raw)
		}
	}
	if out, isError := directDrain(t, f.server, f.keyA, map[string]any{"format": "json"}); isError {
		t.Fatalf("drain sent entry: %s", out)
	}

	// A historic merged entry: one chip keeps its own send time, the other
	// predates the field, and the parent entry carries its own first-send time.
	parentAt := int64(1_700_000_100_000)
	chipAt := int64(1_700_000_050_000)
	historic, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"parts":         []string{"historic merged"},
		"sentAt":        parentAt,
		"chips": []map[string]any{
			{"id": "03", "answer": "a", "note": "own", "sentAt": chipAt},
			{"id": "04", "answer": "ok", "note": "old"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	historicName := "20261115T024059.000000001Z-deadbeef.json"
	if err := os.WriteFile(filepath.Join(dir, historicName), historic, 0o644); err != nil {
		t.Fatal(err)
	}
	out, isError := directDrain(t, f.server, f.keyA, map[string]any{"format": "json"})
	if isError {
		t.Fatalf("drain historic entry: %s", out)
	}
	var decoded any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("drain json: %v\n%s", err, out)
	}
	var hasKey func(any, string) bool
	hasKey = func(v any, key string) bool {
		switch x := v.(type) {
		case map[string]any:
			if _, ok := x[key]; ok {
				return true
			}
			for _, child := range x {
				if hasKey(child, key) {
					return true
				}
			}
		case []any:
			for _, child := range x {
				if hasKey(child, key) {
					return true
				}
			}
		}
		return false
	}
	if hasKey(decoded, "sentAt") {
		t.Fatalf("drain output still carries nested sentAt: %s", out)
	}

	type chipOut struct {
		ID     string `json:"id"`
		Answer string `json:"answer"`
		Note   string `json:"note"`
		SentAt int64  `json:"sent_at"`
	}
	var got struct {
		Messages []struct {
			ID     string            `json:"id"`
			SentAt int64             `json:"sent_at"`
			Chips  []json.RawMessage `json:"chips"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Messages) != 1 {
		t.Fatalf("drain messages: %v\n%s", err, out)
	}
	message := got.Messages[0]
	if message.ID != strings.TrimSuffix(historicName, ".json") || message.SentAt != parentAt || len(message.Chips) != 2 {
		t.Fatalf("message = %+v\n%s", message, out)
	}
	wantChips := []chipOut{
		{ID: "03", Answer: "a", Note: "own", SentAt: chipAt},
		{ID: "04", Answer: "ok", Note: "old"},
	}
	for i, rawChip := range message.Chips {
		var fields map[string]json.RawMessage
		var chip chipOut
		if err := json.Unmarshal(rawChip, &fields); err != nil {
			t.Fatalf("chip %d fields: %v\n%s", i, err, out)
		}
		if err := json.Unmarshal(rawChip, &chip); err != nil {
			t.Fatalf("chip %d json: %v\n%s", i, err, out)
		}
		if _, ok := fields["sentAt"]; ok {
			t.Fatalf("chip %d carries nested sentAt: %s", i, rawChip)
		}
		if chip != wantChips[i] {
			t.Fatalf("chip %d = %+v, want %+v\n%s", i, chip, wantChips[i], out)
		}
		if i == 0 {
			if _, ok := fields["sent_at"]; !ok {
				t.Fatalf("chip 0 omits sent_at: %s", rawChip)
			}
		} else if _, ok := fields["sent_at"]; ok {
			t.Fatalf("chip %d zero sent_at was not omitted: %s", i, rawChip)
		}
	}

	// A message with no chips still exposes chips as an empty array.
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{"no chips"}}, time.UnixMilli(parentAt+1_000)); err != nil {
		t.Fatal(err)
	}
	out, isError = directDrain(t, f.server, f.keyA, map[string]any{"format": "json"})
	if isError {
		t.Fatalf("drain no-chip entry: %s", out)
	}
	var emptyGot struct {
		Messages []map[string]json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &emptyGot); err != nil || len(emptyGot.Messages) != 1 {
		t.Fatalf("no-chip json: %v\n%s", err, out)
	}
	chipsRaw, ok := emptyGot.Messages[0]["chips"]
	if !ok {
		t.Fatalf("no-chip message omits chips: %s", out)
	}
	var emptyChips []json.RawMessage
	if err := json.Unmarshal(chipsRaw, &emptyChips); err != nil || emptyChips == nil || len(emptyChips) != 0 {
		t.Fatalf("no-chip chips = %s (err %v)", chipsRaw, err)
	}
}
