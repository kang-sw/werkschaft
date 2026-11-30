package wsdashboard

import (
	"encoding/json"
	stdhtml "html"
	"strings"
	"testing"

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
		{"other body", func(es []ConvEntry) []ConvEntry { es[0].Body = "different"; return es }, false},
		{"expired history", func(es []ConvEntry) []ConvEntry { es[0].HasBody = false; return es }, false},
		{"sent only", func(es []ConvEntry) []ConvEntry { es[0].Direction = wslive.MailSent; return es }, false},
		{"reclaimed mail", func(es []ConvEntry) []ConvEntry { return append(es, es[0]) }, false},
		{"repeated wake", func(es []ConvEntry) []ConvEntry { return append(es, es[1]) }, false},
		{"truncated", func(es []ConvEntry) []ConvEntry { es[1].Truncated = true; return es }, false},
		{"untyped", func(es []ConvEntry) []ConvEntry { es[1].Cause = "message"; return es }, false},
		{"invalid timestamp", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "2026-11-15T06:55:49Z", "invalid", 1)
			return es
		}, false},
		{"multiple messages", func(es []ConvEntry) []ConvEntry {
			es[1].Text = strings.Replace(es[1].Text, "1 message(s)", "2 message(s)", 1)
			return es
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es := []ConvEntry{
				{RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer}, Key: "mail", Body: body, HasBody: true},
				{RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: text}, Key: "wake"},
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

	t.Run("folded turnmailitem", func(t *testing.T) {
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
		if !strings.Contains(html, `class="d-turn-gap d-turn-mail-gap"`) {
			t.Fatalf("expected mails to fold into turn drawer: %s", html)
		}
		assertSingleBodyHTML(t, html)
	})
}
