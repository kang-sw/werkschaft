package wsdashboard

import (
	"encoding/json"
	stdhtml "html"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// The dashboard's trimMailLegend mirrors mcp's (same table as mcp's
// trimMailLegendCases): only the generated one-line legend paragraph ahead
// of a "mail from" head is skipped.
func TestConversationMailWakeTrimsOnlyTheGeneratedLegend(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"[senders: a = A]\n\nmail from a (2026-11-22T01:00:00Z):\nbody", "mail from a (2026-11-22T01:00:00Z):\nbody"},
		{"[senders: a = A]\nmail from a:\nbody", "[senders: a = A]\nmail from a:\nbody"},
		{"[senders: a = A]\n\nnot a head:\nbody", "[senders: a = A]\n\nnot a head:\nbody"},
		{"[senders: a = A\nmore]\n\nmail from a:\nbody", "[senders: a = A\nmore]\n\nmail from a:\nbody"},
		{"[senders: a = A\n\nmail from a:\nbody", "[senders: a = A\n\nmail from a:\nbody"},
		{"[subagent id:x] done\n\nmail from a:\nbody", "[subagent id:x] done\n\nmail from a:\nbody"},
		{"mail from a:\n[senders: x = y]\n\nmail from b:\nbody", "mail from a:\n[senders: x = y]\n\nmail from b:\nbody"},
	} {
		if got := trimMailLegend(tc.in); got != tc.want {
			t.Fatalf("trimMailLegend(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestConversationMailWakeAssociationFallbacks(t *testing.T) {
	const self = "sweatradartakingoverwrite"
	const peer = "id:suspectcaboosetalonunretired"
	const body = "synthetic body\n\nmail from embedded@machine (2026-11-15T06:55:49Z):\nnot another envelope"
	const text = "[ws mailbox] 1 message(s) arrived for session_key id:" + self + ". They were already received through mailbox.recv; do not call it again for these.\n\nmail from " + peer + " (2026-11-15T06:55:49Z):\n" + body
	for _, tc := range []struct {
		name   string
		change func([]ConvEntry) []ConvEntry
		want   bool
	}{
		{"unique", nil, true},
		{"wsflow", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "[ws mailbox]", "[wsflow mailbox]", 1)
			return es
		}, true},
		{"without timestamp", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, " (2026-11-15T06:55:49Z)", "", 1)
			return es
		}, true},
		{"sender legend on the head", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "these.\n\n", "these.\n[senders: "+peer+" = EXEC 4]\n\n", 1)
			return es
		}, true},
		{"peer relation line", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, ":\n"+body, ":\n[relation: peer]\n"+body, 1)
			return es
		}, true},
		{"other recipient", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "id:"+self, "id:elsewhere", 1)
			return es
		}, false},
		{"other sender", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, peer, "id:elsewhere", 1)
			return es
		}, false},
		{"interior ambient is part of the body", func(es []ConvEntry) []ConvEntry {
			es[1].Text += "\n\n<ws-ambient>\nquoted\n</ws-ambient>\nmore text"
			return es
		}, false},
		{"other body", func(es []ConvEntry) []ConvEntry { es[0].Body = "different"; return es }, false},
		{"expired history", func(es []ConvEntry) []ConvEntry { es[0].HasBody = false; return es }, false},
		{"sent only", func(es []ConvEntry) []ConvEntry { es[0].Direction = wslive.MailSent; return es }, false},
		{"requeued history", func(es []ConvEntry) []ConvEntry {
			again := es[0]
			again.Key, again.HistoryKey, again.At = "second", "h2", 3
			return append(es, again)
		}, false},
		{"repeated wake", func(es []ConvEntry) []ConvEntry {
			again := es[1]
			again.Key, again.At = "second", 3
			again.Text = "mail from " + peer + " (2026-11-15T06:56:49Z):\n[relation: remote]\n" + body + "\n\n<ws-ambient>\ncontext\n</ws-ambient>"
			return append(es, again)
		}, false},
		{"truncated", func(es []ConvEntry) []ConvEntry { es[1].Truncated = true; return es }, false},
		{"untyped", func(es []ConvEntry) []ConvEntry { es[1].Cause = "message"; return es }, false},
		{"invalid timestamp", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "2026-11-15T06:55:49Z", "invalid", 1)
			return es
		}, false},
		{"multiple messages", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "1 message(s)", "2 message(s)", 1)
			return es
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es := []ConvEntry{
				{RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, HistoryKey: "h1"}, Key: "mail", At: 1, Body: body, HasBody: true},
				{RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: text}, Key: "wake", At: 2},
			}
			if tc.change != nil {
				es = tc.change(es)
			}
			raw := es[1].Text
			linkMailWakes(es, self)
			if es[1].MatchedMailWake() != tc.want || es[0].MailWakeSuppressed != tc.want || es[1].Text != raw || es[1].Key != "wake" || es[0].Key != "mail" {
				t.Fatalf("wrong association or changed identity/diagnostics: %+v", es)
			}
			if tc.want && (es[1].Body != body || es[1].MailBytes() < len(raw)) {
				t.Fatal("lost mail body or wake byte count")
			}
			if !tc.want {
				assets, err := loadDashboardAssets()
				if err != nil {
					t.Fatal(err)
				}
				cv := ConversationView{Entries: es}
				if err := renderEntries(assets, nil, self, &cv); err != nil {
					t.Fatal(err)
				}
				html := renderedEntries(cv.Entries)
				if strings.Contains(html, "data-mail-wake=") || strings.Count(html, "data-entry=") != len(es) || !strings.Contains(html, `data-entry="mail"`) || !strings.Contains(html, `data-entry="wake"`) {
					t.Fatalf("unmatched records did not retain separate rows: %s", html)
				}
			}
		})
	}
}

func TestConversationMailWakeHeaders(t *testing.T) {
	const key = "bankbook-maverick-liberty"
	self := wsmailbox.ReplyID(key)
	const envelope = "mail from id:peer:\nbody"
	const legend = "[senders: id:peer = Peer]\n\n"
	head := func(namespace, count, recipient string) string {
		return "[" + namespace + " mailbox] " + count + " message(s) arrived for session_key " + recipient + ". They were already received through mailbox.recv; do not call it again for these."
	}
	check := func(id, prefix string, want bool) {
		t.Helper()
		es := []ConvEntry{
			{RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:peer"}, HasBody: true, Body: "body"},
			{RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: prefix + envelope}},
		}
		linkMailWakes(es, id)
		if es[1].MatchedMailWake() != want || es[0].MailWakeSuppressed != want {
			t.Errorf("self=%q prefix=%q want match=%v, got %+v", id, prefix, want, es)
		}
	}
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, recipient := range []string{key, "id:" + self} {
			check(self, head(namespace, "12", recipient)+"\n"+legend, true)
		}
		for _, recipient := range []string{"", "id:", "id:other", "other-key", "id:" + self + ".extra"} {
			check(self, head(namespace, "2", recipient)+"\n\n", false)
		}
	}
	for _, count := range []string{"0", "01", "-1", "two", "999999999999999999999999"} {
		check(self, head("ws", count, key)+"\n\n", false)
	}
	valid := head("ws", "2", key)
	for _, prefix := range []string{valid + "\n", valid + "\nextra\n\n", valid + "\n[senders: ]\n\n", "[senders: broken\n\n", head("other", "2", key) + "\n\n"} {
		check(self, prefix, false)
	}
	for _, prefix := range []string{"", legend, valid + "\n\n", head("ws", "2", "id:") + "\n\n"} {
		check("", prefix, false)
	}
}

func TestConversationMailWakeRelations(t *testing.T) {
	check := func(body, delivered string) {
		t.Helper()
		ring := []wslive.RingRecord{
			ringRecord(1, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:peer", HistoryKey: "h"}),
			ringRecord(2, wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: "mail from id:peer:\n" + delivered}),
		}
		page := PageContent{MailBodies: map[string]string{"h": body}}
		es := historyView(ring, "", page, sessionLookup{}).Conversation.Entries
		if !es[0].MailWakeSuppressed || !es[1].MatchedMailWake() || es[1].Body != body || es[1].Text != ring[1].Text {
			t.Errorf("delivery %q did not pair with %q: %+v", delivered, body, es)
		}
	}
	const quoted = "[relation: child]\nbody"
	for _, relation := range []string{"parent", "child", "peer", "remote", "remote-owner", "remote-room"} {
		check(quoted, "[relation: "+relation+"]\n"+quoted)
	}
	const unknown = "[relation: future]\nbody"
	check(unknown, unknown)
}

// Check the projection and its rendered cursor markers against the same
// records. Hidden history and collapsed wakes still occupy their own slots.
func renderMailWakePage(t *testing.T, ring []wslive.RingRecord, page PageContent, cache *entryCache, suppressed ...int) ([]ConvEntry, string) {
	t.Helper()
	before, err := json.Marshal(ring)
	if err != nil {
		t.Fatal(err)
	}
	v := historyView(ring, "", page, sessionLookup{})
	set, err := renderSessionRegions(v, cache)
	if err != nil {
		t.Fatal(err)
	}
	es, html := v.Conversation.Entries, string(set[regionEntries].HTML)
	if after, err := json.Marshal(ring); err != nil || string(after) != string(before) {
		t.Fatalf("render changed serialized ring: %s (err=%v)", after, err)
	}
	if len(es) != len(ring) || strings.Count(html, "data-entry=") != len(ring) {
		t.Fatalf("ring positions changed: %s", html)
	}
	for i, r := range ring {
		key := `data-entry="` + r.Name + `"`
		hidden := slices.Contains(suppressed, i)
		marker := `<span hidden ` + key + ` data-mail-wake="suppressed"`
		if es[i].Key != r.Name || es[i].MailWakeSuppressed != hidden || strings.Count(html, key) != 1 || strings.Contains(html, marker) != hidden {
			t.Fatalf("entry %d want hidden=%v: %+v\n%s", i, hidden, es[i], html)
		}
		if r.Kind == wslive.RingWake && (es[i].Text != r.Text || es[i].At != r.At.UnixMilli() || es[i].Source != r.Source || es[i].Caption != r.Caption) {
			t.Fatalf("lost original wake %d: %+v", i, es[i])
		}
	}
	return es, html
}

func assertMailWakeCard(t *testing.T, html string, e ConvEntry, mail, wake wslive.RingRecord, body string) {
	t.Helper()
	// The wake supplies the position, but data-at retains the mail stamp.
	card := `<article class="mail-block" data-entry="` + wake.Name + `" data-mail-wake="matched" data-at="` + mail.At.UTC().Format(time.RFC3339Nano) + `">`
	wantBytes := max(mail.BodyBytes, wake.BodyBytes, len(wake.Text), len(body))
	if !e.MatchedMailWake() || e.HistoryKey != mail.HistoryKey || e.Body != body || e.MailBytes() != wantBytes || strings.Count(html, card) != 1 {
		t.Fatalf("want %s (%d bytes), got %+v\n%s", card, wantBytes, e, html)
	}
}

func TestConversationMailWakeConfirmSteer(t *testing.T) {
	const interior = "quoted\n\n<ws-ambient>\nuser text\n</ws-ambient>\nkeep this"
	const trailer = "\n\n<ws-ambient>\ninjected\n</ws-ambient>"
	const envelope = "mail from id:peer (2026-11-15T06:55:49.123456789Z):\n"
	const legend = "[senders: id:peer = Peer]\n\n"
	page := PageContent{MailBodies: map[string]string{"a": "first", "b": interior, "c": "last"}}
	// confirmSteer can publish wakes separately. Interleave replies and
	// reverse the confirmations to catch pairing by position or proximity.
	batch := boardNudgeBatchRing(envelope+"first", legend+envelope+"[relation: remote-room]\n"+interior+trailer, envelope+"last")
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:peer", HistoryKey: "a"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:peer", HistoryKey: "b", BodyBytes: 800}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:peer", HistoryKey: "c"}),
		ringRecord(4, batch[0].RingEntry),
		ringRecord(5, wslive.RingEntry{Kind: wslive.RingReply, Text: "interleaved"}),
		ringRecord(6, batch[2].RingEntry),
		ringRecord(7, wslive.RingEntry{Kind: wslive.RingReply, Text: "still working"}),
		ringRecord(8, batch[1].RingEntry),
	}
	ring[7].Caption, ring[5].BodyBytes = "steered", 900
	es, html := renderMailWakePage(t, ring, page, nil, 0, 1, 2)
	for _, pair := range []struct{ mail, wake int }{{0, 3}, {1, 7}, {2, 5}} {
		mail, wake := ring[pair.mail], ring[pair.wake]
		body := page.MailBodies[mail.HistoryKey]
		assertMailWakeCard(t, html, es[pair.wake], mail, wake, body)
		if pair.mail != 0 {
			partial, fragment := renderMailWakePage(t, []wslive.RingRecord{mail, wake}, page, nil, 0)
			assertMailWakeCard(t, fragment, partial[1], mail, wake, body)
		}
	}
	if strings.Count(html, `class="mail-block"`) != 3 || strings.Contains(html, "mail-notification") || strings.Contains(html, "injected") || !strings.Contains(stdhtml.UnescapeString(html), interior) {
		t.Fatalf("steer leaked an envelope or lost quoted context: %s", html)
	}
}

func TestConversationMailWakeReplyIDHeader(t *testing.T) {
	const key = "bankbook-maverick-liberty"
	const peer = "id:suspectcaboosetalonunretired"
	const body = "[ws note: from a peer lead session (pi, not a worker), with the same authority as yours]\nSynthetic regression <text>"
	self := wsmailbox.ReplyID(key)
	for _, recipient := range []string{"id:" + self, key} {
		t.Run(recipient, func(t *testing.T) {
			text := "[ws mailbox] 1 message(s) arrived for session_key " + recipient + ". They were already received through mailbox.recv; do not call it again for these.\n\nmail from " + peer + " (2026-11-15T06:55:49Z):\n" + body
			ring := []wslive.RingRecord{
				ringRecord(1, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, HistoryKey: "h1", Title: "Synthetic regression"}),
				ringRecord(2, wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: text}),
			}
			original, _ := json.Marshal(ring)
			lookup := sessionLookup{session: func(id string) (Session, bool) {
				s := liveSession(id, "/proj", testNow)
				s.Label = "EXEC 4"
				return s, id == "suspectcaboosetalonunretired"
			}}
			page := PageContent{MailBodies: map[string]string{"h1": body}}
			build := func(records []wslive.RingRecord, p PageContent) SessionView {
				return buildSessionView(pageInputs{Session: liveSession(self, "/proj", testNow), Snapshot: liveSnap(testNow, wslive.Lead{}), Ring: records, Now: testNow, Page: p, Lookup: lookup})
			}
			cache := newEntryCache()
			// Prime the separate mail row before the wake arrives.
			if _, err := renderSessionRegions(build(ring[:1], page), cache); err != nil {
				t.Fatal(err)
			}
			v := build(ring, page)
			if len(v.Conversation.Entries) != 2 || v.Conversation.Mails != 1 || !v.Conversation.Entries[0].MailWakeSuppressed {
				t.Fatalf("association changed ring indexing/counts or did not suppress the mail: %+v", v.Conversation)
			}
			if e := v.Conversation.Entries[1]; e.Kind != wslive.RingMail || !e.PeerLinked || !e.PeerLead() || e.Body != body || e.Key != ring[1].Name || e.At != ring[1].At.UnixMilli() {
				t.Fatalf("wake did not receive linked peer-mail presentation: %+v", e)
			}
			set, err := renderSessionRegions(v, cache)
			if err != nil {
				t.Fatal(err)
			}
			html := string(set[regionEntries].HTML)
			if strings.Contains(html, "mail-notification") || strings.Count(html, `href="/s/suspectcaboosetalonunretired"`) != 1 || !strings.Contains(html, `<div class="row-details"><div class="mbody">Synthetic regression &lt;text&gt;</div></div>`) || strings.Count(html, "Synthetic regression &lt;text&gt;") != 2 || strings.Contains(html, "[ws mailbox]") || strings.Contains(html, "[ws note:") || strings.Contains(html, "mail-delivery") || strings.Contains(html, "wake-body") || strings.Count(html, ">EXEC 4</a>") != 1 || strings.Count(html, `class="mail-block"`) != 1 || strings.Count(html, `class="mailline turn-trigger recv"`) != 1 {
				t.Fatalf("unexpected linked mail presentation or duplicate/envelope leakage: %s", html)
			}
			if !strings.Contains(html, `<span class="arr">←</span><svg class="i mail-icon"`) || strings.Count(html, `class="i mail-icon"`) != 1 {
				t.Fatalf("matched wake must have one mail icon immediately after its inbound arrow: %s", html)
			}
			matchedHash := set[regionEntries].Hash
			marker := `<span hidden data-entry="` + ring[0].Name + `" data-mail-wake="suppressed" data-at="` + ring[0].At.UTC().Format("2006-01-02T15:04:05.999999999Z") + `"></span>`
			if !strings.Contains(html, marker) || !strings.Contains(html, `<article class="mail-block" data-entry="`+ring[1].Name+`" data-mail-wake="matched" data-at="`+ring[0].At.UTC().Format("2006-01-02T15:04:05.999999999Z")+`">`) || strings.Count(html, "data-entry=") != 2 {
				t.Fatalf("lost keyed cursor marker or delivery position: %s", html)
			}
			// Losing retained history must undo the association on the next
			// render, including when the entry cache already holds the match.
			v = build(ring, PageContent{})
			set, err = renderSessionRegions(v, cache)
			if err != nil {
				t.Fatal(err)
			}
			html = string(set[regionEntries].HTML)
			if strings.Count(html, `class="mail-notification turn-trigger"`) != 1 || strings.Count(html, `class="mailline turn-trigger recv nobody"`) != 1 || strings.Contains(html, "data-mail-wake=") || strings.Count(html, "data-entry=") != 2 || strings.Count(html, ">EXEC 4</a>") != 1 {
				t.Fatalf("expired history did not restore both separate rows: %s", html)
			}
			if set[regionEntries].Hash == matchedHash {
				t.Fatal("expiry did not change the entries region diff")
			}
			set, err = renderSessionRegions(build(ring, page), cache)
			if err != nil {
				t.Fatal(err)
			}
			if set[regionEntries].Hash != matchedHash {
				t.Fatal("restored history did not recover the same single-mail region")
			}
			// A page without the wake must also restore the retained mail row,
			// even though its body/link cache inputs match the suppressed row.
			set, err = renderSessionRegions(build(ring[:1], page), cache)
			if err != nil {
				t.Fatal(err)
			}
			if html = string(set[regionEntries].HTML); strings.Contains(html, "data-mail-wake=") || strings.Count(html, `class="mail-block"`) != 1 {
				t.Fatalf("mail-only page reused the suppressed cache entry: %s", html)
			}
			after, _ := json.Marshal(ring)
			if string(after) != string(original) {
				t.Fatal("presentation mutated stored ring")
			}
		})
	}
}

func TestConversationMailRendersBodyOnceWithoutDuplicateDeliveryDump(t *testing.T) {
	const key = "bankbook-maverick-liberty"
	const peer = "id:suspectcaboosetalonunretired"
	const note = "[ws note: from a peer lead session (pi, not a worker), with the same authority as yours]"
	const matchedUnique = "alpha-unique-second-line"
	const unmatchedUnique = "beta-unique-second-line"
	const matchedBody = note + "\nMatched first line\n" + matchedUnique
	const unmatchedBody = note + "\nUnmatched first line\n" + unmatchedUnique
	self := wsmailbox.ReplyID(key)
	wakeText := "[ws mailbox] 1 message(s) arrived for session_key id:" + self + ". They were already received through mailbox.recv; do not call it again for these.\n\nmail from " + peer + " (2026-11-15T06:55:49Z):\n" + matchedBody

	assertSingleBodyHTML := func(t *testing.T, html string) {
		t.Helper()
		for _, forbidden := range []string{"mail-delivery", "wake-body", "[ws mailbox]", "[ws note:"} {
			if strings.Contains(html, forbidden) {
				t.Fatalf("unexpected %q in expanded mail HTML: %s", forbidden, html)
			}
		}
		for _, want := range []string{
			`<div class="row-details"><div class="mbody">Matched first line` + "\n" + matchedUnique + `</div></div>`,
			`<div class="row-details"><div class="mbody">Unmatched first line` + "\n" + unmatchedUnique + `</div></div>`,
		} {
			if strings.Count(html, want) != 1 {
				t.Fatalf("expected %q once in HTML, got %d: %s", want, strings.Count(html, want), html)
			}
		}
		if strings.Count(html, matchedUnique) != 1 || strings.Count(html, unmatchedUnique) != 1 {
			t.Fatalf("mail body duplicated in HTML: %s", html)
		}
	}

	page := PageContent{MailBodies: map[string]string{"h-matched": matchedBody, "h-unmatched": unmatchedBody}}

	t.Run("top-level peermailentry", func(t *testing.T) {
		ring := []wslive.RingRecord{
			ringRecord(1, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, HistoryKey: "h-matched", Title: "Matched first line"}),
			ringRecord(2, wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: wakeText}),
			ringRecord(3, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, HistoryKey: "h-unmatched", Title: "Unmatched first line"}),
		}
		v := buildSessionView(pageInputs{Session: liveSession(self, "/proj", testNow), Snapshot: liveSnap(testNow, wslive.Lead{}), Ring: ring, Now: testNow, Page: page})
		matched := v.Conversation.Entries[1]
		unmatched := v.Conversation.Entries[2]
		if !matched.MatchedMailWake() || unmatched.MatchedMailWake() || !unmatched.PeerLead() {
			t.Fatalf("unexpected mail classification: matched=%+v unmatched=%+v", matched, unmatched)
		}
		if matched.MailBody() != "Matched first line\n"+matchedUnique || unmatched.MailBody() != "Unmatched first line\n"+unmatchedUnique {
			t.Fatalf("MailBody failed to strip note line: matched=%q unmatched=%q", matched.MailBody(), unmatched.MailBody())
		}
		if matched.MailBytes() != len(wakeText) || unmatched.MailBytes() != len(unmatchedBody) {
			t.Fatalf("MailBytes mismatch: matched=%d (want %d), unmatched=%d (want %d)", matched.MailBytes(), len(wakeText), unmatched.MailBytes(), len(unmatchedBody))
		}
		set, err := renderSessionRegions(v, newEntryCache())
		if err != nil {
			t.Fatal(err)
		}
		html := string(set[regionEntries].HTML)
		assertSingleBodyHTML(t, html)
		unescaped := stdhtml.UnescapeString(html)
		if !strings.Contains(unescaped, matched.MailTokText()) || !strings.Contains(unescaped, matched.MailTokTitle()) {
			t.Fatalf("missing preserved MailTokText/MailTokTitle (%q / %q): %s", matched.MailTokText(), matched.MailTokTitle(), html)
		}
	})

	t.Run("flat mail entries", func(t *testing.T) {
		ring := []wslive.RingRecord{
			ringRecord(1, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, HistoryKey: "h-matched", Title: "Matched first line"}),
			ringRecord(2, wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: wakeText}),
			ringRecord(3, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, HistoryKey: "h-unmatched", Title: "Unmatched first line"}),
			ringRecord(4, wslive.RingEntry{Kind: wslive.RingReply, Text: "Handled both mails."}),
			ringRecord(5, wslive.RingEntry{Kind: wslive.RingTurn, WakeTurn: true, Done: 0, DurationMs: 500, AddedTokens: 300, Reason: "mail"}),
		}
		v := buildSessionView(pageInputs{Session: liveSession(self, "/proj", testNow), Snapshot: liveSnap(testNow, wslive.Lead{}), Ring: ring, Now: testNow, Page: page})
		set, err := renderSessionRegions(v, newEntryCache())
		if err != nil {
			t.Fatal(err)
		}
		html := string(set[regionEntries].HTML)
		if strings.Contains(html, `class="d-turn-gap d-turn-mail-gap"`) {
			t.Fatalf("mails must remain flat: %s", html)
		}
		assertSingleBodyHTML(t, html)
	})
}
