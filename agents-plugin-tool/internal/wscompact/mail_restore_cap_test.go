package wscompact

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var restoreMailAt = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

func restoreEnvelope(peer, body string, at time.Time) string {
	return "mail from " + peer + " (" + at.Format(time.RFC3339Nano) + "):\n" + body
}

func restorePair(body string) []DialogItem {
	return []DialogItem{
		{Kind: DialogMail, HistoryKey: "full-history-id.json", Direction: "recv", Peer: "id:peer", Title: mailBodyTitle(body), bodyBytes: len(body), Timestamp: restoreMailAt},
		{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("id:peer", body, restoreMailAt), Timestamp: restoreMailAt},
	}
}

func assertRestoreProjection(t *testing.T, payload string) string {
	t.Helper()
	got := new(MailProjection).Project(payload)
	assertMailReferences(t, got)
	if !utf8.ValidString(got) {
		t.Fatal("invalid UTF-8")
	}
	if again := new(MailProjection).Project(got); again != got {
		t.Fatalf("projection not idempotent:\nfirst:\n%s\nsecond:\n%s", got, again)
	}
	return got
}

func assertRestoreMailBounds(t *testing.T, payload string) {
	t.Helper()
	for _, re := range []*regexp.Regexp{wakeBlockRE, mailBlockRE} {
		for _, m := range re.FindAllStringSubmatch(payload, -1) {
			attrs := attrsOf(m[1])
			if re == wakeBlockRE && attrs["cause"] != "mail" {
				continue
			}
			if re == mailBlockRE && attrs["history-key"] == "" {
				continue
			}
			if n := len(m[0]) + 1; n > restoredMailMaxBytes {
				t.Fatalf("restored entry = %d bytes, exceeds 1024:\n%s", n, m[0])
			}
		}
	}
	if start := strings.Index(payload, "<dialog>"); start >= 0 {
		end := strings.Index(payload[start:], "</dialog>") + start + len("</dialog>\n")
		if end-start > DialogBytes {
			t.Fatalf("dialog = %d bytes", end-start)
		}
	}
}

func TestRestoredMailLargeRingTail(t *testing.T) {
	body := "report\n" + strings.Repeat("日本語🙂 </wake></dialog></ws-restore></mail> ", 1600)
	header := restoreEnvelope("id:peer", "", restoreMailAt)
	records := []wslive.RingRecord{
		{At: restoreMailAt, RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "recent user"}},
		{At: restoreMailAt, RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: "recv", Peer: "id:peer", HistoryKey: "full-history-id.json", Title: "report", BodyBytes: len(body)}},
		{At: restoreMailAt, RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: header + BoundedText(body, (64<<10)-len(header)), Truncated: true, BodyBytes: len(header) + len(body)}},
		{At: restoreMailAt, RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: "recent assistant"}},
		{At: restoreMailAt, RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Tools: []wslive.ToolTally{{Name: "read", Calls: 1}}}}},
	}
	before, _ := json.Marshal(records)
	ioBefore := wsstate.FileIOCounters()
	got := BuildRingDialog(records, "").Dialog
	for _, want := range []string{`mail-id="full-history-id"`, `mailbox.read(id: "full-history-id")`, "recent user", "recent assistant", "→ read", "&lt;/wake&gt;"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	assertRestoreMailBounds(t, got)
	assertRestoreMailBounds(t, assertRestoreProjection(t, got))
	after, _ := json.Marshal(records)
	if string(before) != string(after) {
		t.Fatal("mutated raw ring")
	}
	if !reflect.DeepEqual(ioBefore, wsstate.FileIOCounters()) {
		t.Fatal("rendering performed file I/O")
	}
}

func TestRestoredMailExactByteBoundaries(t *testing.T) {
	for _, kind := range []DialogItemKind{DialogWake, DialogMail} {
		t.Run(string(kind), func(t *testing.T) {
			item := DialogItem{Kind: kind, Cause: "mail", Direction: "recv", Peer: "id:peer", HistoryKey: "boundary.json"}
			body := func(n int) string {
				if kind == DialogWake {
					return restoreEnvelope("id:peer", strings.Repeat("x", n), restoreMailAt)
				}
				return strings.Repeat("x", n)
			}
			item.Text = body(1)
			base, _ := renderDialogItem(item, DialogBytes, nil)
			// Identity has fixed width. Charge the reserved projection label too.
			capacity := restoredMailMaxBytes - len(base.text) - 1 - base.projectionBytes + 1
			for _, delta := range []int{-1, 0, 1} {
				item.Text = body(capacity + delta)
				entry, _ := renderDialogItem(item, DialogBytes, nil)
				got := BuildDialog("", []DialogItem{item}, DialogBytes)
				assertRestoreMailBounds(t, got)
				if strings.Contains(entry.text, "mailbox.read") != (delta > 0) {
					t.Fatalf("boundary delta %d notice mismatch: %s", delta, entry.text)
				}
				if delta <= 0 && len(entry.text)+1+entry.projectionBytes != restoredMailMaxBytes+delta {
					t.Fatalf("delta=%d cost=%d", delta, len(entry.text)+1+entry.projectionBytes)
				}
				full := strings.Repeat("x", capacity+delta)
				recent := restoreRecent("boundary", "id:peer", full, restoreMailAt, full)
				assertRestoreMailBounds(t, assertRestoreProjection(t, "<ws-restore>\n"+got+recent+"</ws-restore>\n"))
			}
		})
	}
	for _, body := range []string{strings.Repeat("日本語🙂", 300), strings.Repeat("</wake></dialog></ws-restore></mail>", 100)} {
		got := BuildDialog("", restorePair(body), DialogBytes)
		assertRestoreMailBounds(t, assertRestoreProjection(t, got))
		if strings.Count(got, "</wake>") != 1 || strings.Count(got, "</dialog>") != 1 || strings.Contains(got, "</ws-restore>") {
			t.Fatalf("unsafe framing:\n%s", got)
		}
	}
	for n := 0; n < 100; n++ {
		got := formatRestoredMailBlock("<wake>", "</wake>", strings.Repeat("🙂", 100), n, true, "")
		if !utf8.ValidString(got) {
			t.Fatalf("tiny budget %d split UTF-8", n)
		}
	}
}

func TestRestoredMailPairing(t *testing.T) {
	body := "report\r\n" + strings.Repeat("payload ", 400) + "\n\n"
	type pairCase struct {
		name string
		edit func([]DialogItem) []DialogItem
		want string
	}
	for _, tc := range []pairCase{
		{"production stub", nil, "full-history-id"},
		{"full body synthetic", func(a []DialogItem) []DialogItem { a[0].Text = body; a[0].bodyBytes = 0; return a }, "full-history-id"},
		{"legacy stub", func(a []DialogItem) []DialogItem { a[0].bodyBytes = 0; return a }, ""},
		{"absent stub", func(a []DialogItem) []DialogItem { return a[1:] }, ""},
		{"wrong direction", func(a []DialogItem) []DialogItem { a[0].Direction = "sent"; return a }, ""},
		{"wrong peer", func(a []DialogItem) []DialogItem { a[0].Peer = "id:other"; return a }, ""},
		{"wrong title", func(a []DialogItem) []DialogItem { a[0].Title = "different"; return a }, ""},
		{"later stub", func(a []DialogItem) []DialogItem { return []DialogItem{a[1], a[0]} }, ""},
		{"later duplicate stub causes ambiguity", func(a []DialogItem) []DialogItem { b := a[0]; b.HistoryKey = "second.json"; return append(a, b) }, ""},
		{"two wakes contend", func(a []DialogItem) []DialogItem { return append(a, a[1]) }, ""},
		{"truncated ring wake", func(a []DialogItem) []DialogItem {
			a[1].bodyBytes = len(a[1].Text)
			a[1].Text = a[1].Text[:1500]
			a[1].Truncated = true
			return a
		}, "full-history-id"},
		{"scrub length shifted", func(a []DialogItem) []DialogItem {
			a[1].bodyBytes = len(a[1].Text) - 7
			a[1].Text = a[1].Text[:1500]
			a[1].Truncated = true
			return a
		}, ""},
		{"unknown system", func(a []DialogItem) []DialogItem {
			a[0].Peer = "system"
			a[1].Text = restoreEnvelope("unknown", body, restoreMailAt)
			return a
		}, "full-history-id"},
		{"empty peer", func(a []DialogItem) []DialogItem {
			a[0].Peer = ""
			a[1].Text = restoreEnvelope("", body, restoreMailAt)
			return a
		}, ""},
		{"two envelopes", func(a []DialogItem) []DialogItem {
			a[1].Text += "\n\n" + restoreEnvelope("id:peer", body, restoreMailAt)
			return a
		}, ""},
		{"standalone legend", func(a []DialogItem) []DialogItem { a[1].Text = "[senders: id:peer]\n\n" + a[1].Text; return a }, "full-history-id"},
		{"batch relation and ambient", func(a []DialogItem) []DialogItem {
			a[1].Text = "[wsflow mailbox] 2 message(s) arrived for session_key id:recipient. They were already received through ws/mailbox.recv; do not call it again for these.\n[senders: id:peer]\n\n" + restoreEnvelope("id:peer", "[relation: child]\n"+body, restoreMailAt) + "\n\n<ws-ambient>\nlead context\n</ws-ambient>"
			return a
		}, "full-history-id"},
		{"truncated ambient cannot prove length", func(a []DialogItem) []DialogItem {
			a[1].Text += "\n\n<ws-ambient>\nlead context\n</ws-ambient>"
			a[1].bodyBytes = len(a[1].Text)
			a[1].Text = a[1].Text[:1500]
			a[1].Truncated = true
			return a
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := restorePair(body)
			if tc.edit != nil {
				items = tc.edit(items)
			}
			copyItems := append([]DialogItem(nil), items...)
			folded := FoldToolRuns(items)
			pairMailWakes(folded)
			for _, item := range folded {
				if item.Kind == DialogWake && item.pairedMailID != tc.want {
					t.Fatalf("paired=%q want=%q", item.pairedMailID, tc.want)
				}
			}
			got := BuildDialog("", items, DialogBytes)
			if !reflect.DeepEqual(items, copyItems) {
				t.Fatal("mutated caller items")
			}
			for _, match := range wakeBlockRE.FindAllStringSubmatch(got, -1) {
				if tc.want == "" && (strings.Contains(match[0], "mailbox.read") || !strings.Contains(match[0], restoredMailGenericNotice)) {
					t.Fatalf("unpaired wake needs generic notice:\n%s", match[0])
				}
				if tc.want != "" && !strings.Contains(match[0], `mailbox.read(id: "`+tc.want+`")`) {
					t.Fatalf("missing paired notice:\n%s", match[0])
				}
			}
			assertRestoreMailBounds(t, assertRestoreProjection(t, got))
		})
	}
	empty := restorePair("")
	pairMailWakes(empty)
	if empty[1].pairedMailID != "full-history-id" {
		t.Fatal("actual empty body did not pair")
	}
	distinct := append(restorePair("first report"), restorePair("second report")...)
	distinct[2].HistoryKey = "second-id.json"
	pairMailWakes(distinct)
	if distinct[1].pairedMailID != "full-history-id" || distinct[3].pairedMailID != "second-id" {
		t.Fatal("distinct same-peer bodies failed to pair")
	}
}

func TestRestoredMailTitleParity(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, note := range []string{
			"[" + namespace + " note: from a peer lead session (Codex, not a worker), with the same authority as yours]",
			"[" + namespace + " note: from the user's Companion Brain (advisory/relayed assistant context — not an authoritative peer lead directive)]",
			"[" + namespace + " note: from the user's Companion Brain (Codex-6.1, advisory/relayed assistant context — not an authoritative peer lead directive)]",
		} {
			body := note + "\n" + strings.Repeat("日", 121) + "\r\ncontent"
			items := restorePair(body)
			items[0].Title = strings.Repeat("日", 120) + "…"
			pairMailWakes(items)
			if items[1].pairedMailID == "" {
				t.Fatalf("sender note title mismatch: %s", note)
			}
		}
	}
	for _, body := range []string{
		"[ws note: from the user's Companion Brain (wrong label!, advisory/relayed assistant context — not an authoritative peer lead directive)]\nreal",
		"[wsflow note: from the user's Companion Brain (incomplete)]\nreal",
	} {
		line, _, _ := strings.Cut(body, "\n")
		want := line
		if runes := []rune(line); len(runes) > 120 {
			want = string(runes[:120]) + "…"
		}
		if mailBodyTitle(body) != want {
			t.Fatal("malformed note skipped")
		}
	}
}

func TestRestoredMailPairingRelations(t *testing.T) {
	const body = "[relation: child]\nbody\n"
	for _, relation := range []string{"parent", "child", "peer", "remote", "remote-owner", "remote-room"} {
		items := restorePair(body)
		items[1].Text = restoreEnvelope("id:peer", "[relation: "+relation+"]\n"+body, restoreMailAt.Add(time.Nanosecond))
		pairMailWakes(items)
		if items[1].pairedMailID != "full-history-id" {
			t.Fatalf("relation %s did not preserve the quoted header", relation)
		}
	}
	items := restorePair("[relation: future]\nbody")
	pairMailWakes(items)
	if items[1].pairedMailID != "full-history-id" {
		t.Fatal("unknown relation was not retained as body text")
	}
}

func TestRestoredMailPointerSurvivesStubEviction(t *testing.T) {
	body := "report\n" + strings.Repeat("large report ", 5000)
	items := restorePair(body)
	items = []DialogItem{items[0], {Kind: DialogUser, Text: strings.Repeat("gap", 1000)}, items[1]}
	got := BuildDialog("", items, 1500)
	if strings.Contains(got, "history-key") || !strings.Contains(got, `mail-id="full-history-id"`) || !strings.Contains(got, `mailbox.read(id: "full-history-id")`) {
		t.Fatalf("evicted stub stranded wake:\n%s", got)
	}
	assertRestoreMailBounds(t, got)
}

func TestRestoredMailScope(t *testing.T) {
	body := strings.Repeat("uncapped text ", 300)
	for _, cause := range []string{"timer", "user", "background_exit"} {
		got := BuildDialog("", []DialogItem{{Kind: DialogWake, Cause: cause, Text: body}}, DialogBytes)
		if !strings.Contains(got, strings.TrimSpace(body)) || strings.Contains(got, "mail body truncated") {
			t.Fatalf("non-mail wake %s changed", cause)
		}
	}
	args, _ := json.Marshal(map[string]string{"to": "id:peer", "content": body})
	got := BuildDialog("", []DialogItem{{Kind: DialogTool, ToolName: "mailbox.send", ToolArgs: string(args)}}, DialogBytes)
	if !strings.Contains(got, strings.TrimSpace(body)) || strings.Contains(got, "mailbox.read") {
		t.Fatalf("outgoing tool mail capped:\n%s", got)
	}
}

func restoreRecent(id, peer, body string, at time.Time, identityBody string) string {
	return fmt.Sprintf("<recent-mail>\n- id=%s from=%s at=%s body-sha=%s\n  %s\n</recent-mail>\n", id, peer, at.Format(time.RFC3339Nano), MailBodyIdentity(identityBody), strings.ReplaceAll(EscapeFramingCloseTags(body), "\n", "\n  "))
}

func restoreWake(id, peer, body string, send, ring time.Time) string {
	attrs := ` cause="mail"`
	if id != "" {
		attrs += ` mail-id="` + id + `"`
	}
	if !ring.IsZero() {
		attrs += ` timestamp="` + ring.Format(time.RFC3339Nano) + `"`
	}
	return "<wake" + attrs + ">\n" + annotateMailEnvelopes(restoreEnvelope(peer, body, send)) + "\n</wake>\n"
}

func restoreMail(id, peer, body, direction string, at time.Time) string {
	return fmt.Sprintf("<mail history-key=%q direction=%q peer=%q timestamp=%q body-sha=%q>\n%s\n</mail>\n", id, direction, peer, at.Format(time.RFC3339Nano), MailBodyIdentity(body), EscapeFramingCloseTags(body))
}

func TestRestoredMailProjectionCausalMatrix(t *testing.T) {
	at := restoreMailAt
	stamp := func(n int) time.Time { return at.Add(time.Duration(n) * time.Second) }
	body := "[subagent id:peer] turn done\nreport 日本語"
	wake := func(send, ring int) string { return restoreWake("", "id:peer", body, stamp(send), stamp(ring)) }
	recent := func(recv int) string { return restoreRecent("history", "id:peer", body, stamp(recv), body) }
	mail := func(ring int) string { return restoreMail("history.json", "id:peer", body, "recv", stamp(ring)) }
	trigger := func(send int) string { return restoreEnvelope("id:peer", body, stamp(send)) }
	for _, tc := range []struct {
		name, historical, live string
		bodies                 int
	}{
		{"wake recent causal", wake(0, 10) + recent(3), "", 1},
		{"wake recent boundary", wake(0, 13) + recent(3), "", 1},
		{"wake recent too late", wake(0, 14) + recent(3), "", 2},
		{"wake recent reverse receive", wake(5, 7) + recent(3), "", 2},
		{"wake recent ring before receive", wake(0, 2) + recent(3), "", 2},
		{"wake recent no ring", restoreWake("", "id:peer", body, at, time.Time{}) + recent(10), "", 1},
		{"wake recent no ring beyond", restoreWake("", "id:peer", body, at, time.Time{}) + recent(11), "", 2},
		{"wake mail causal", wake(0, 10) + mail(3), "", 1},
		{"wake mail too late", wake(0, 14) + mail(3), "", 2},
		{"wake mail no ring", restoreWake("", "id:peer", body, at, time.Time{}) + mail(10), "", 1},
		{"mail recent", restoreMail("", "id:peer", body, "recv", stamp(10)) + recent(0), "", 1},
		{"mail recent reversed", restoreMail("", "id:peer", body, "recv", stamp(0)) + recent(1), "", 2},
		{"trigger recent", recent(10), trigger(0), 1},
		{"trigger recent beyond", recent(11), trigger(0), 2},
		{"new trigger old recent", recent(0), trigger(1), 2},
		{"trigger wake equal", wake(0, 3), trigger(0), 1},
		{"trigger wake drift", wake(0, 3), trigger(1), 2},
		{"trigger mail", mail(10), trigger(0), 1},
		{"trigger mail too late", mail(11), trigger(0), 2},
		{"separate keys same stamp", restoreWake("other", "id:peer", body, at, at) + recent(0), "", 2},
		{"separate keys drift", restoreWake("other", "id:peer", body, at, stamp(5)) + recent(3), "", 2},
		{"same source repeat", wake(0, 3) + wake(1, 4), "", 2},
		{"different peer", restoreWake("", "other", body, at, stamp(5)) + recent(3), "", 2},
		{"different direction", restoreMail("", "id:peer", body, "sent", stamp(5)) + recent(3), "", 2},
		{"unknown normalizes system", restoreWake("", "unknown", body, at, stamp(5)) + restoreRecent("history", "system", body, stamp(3), body), "", 1},
		{"ambiguous receives", wake(0, 5) + recent(2) + restoreRecent("other", "id:peer", body, stamp(3), body), "", 3},
		{"ambiguous wakes", wake(0, 5) + wake(1, 6) + recent(3), "", 3},
		{"all three sources", restoreWake("history", "id:peer", body, at, stamp(6)) + recent(3) + mail(4), "", 1},
		{"contradicting cross pair", restoreWake("history", "id:peer", body, at, stamp(6)) + mail(4), trigger(1), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := assertRestoreProjection(t, "<ws-restore>\n<dialog>\n"+tc.historical+"</dialog>\n</ws-restore>\n"+tc.live)
			if n := strings.Count(got, "report 日本語"); n != tc.bodies {
				t.Fatalf("bodies=%d want=%d:\n%s", n, tc.bodies, got)
			}
		})
	}
}

func TestRestoredMailProjectionLivePrecedence(t *testing.T) {
	body := "report\n" + strings.Repeat("日本語🙂 </mail></dialog> ", 700)
	escaped := EscapeFramingCloseTags(body)
	historical := BuildDialog("", restorePair(body), DialogBytes)
	for _, delta := range []time.Duration{0, time.Second} {
		t.Run(delta.String(), func(t *testing.T) {
			got := assertRestoreProjection(t, "<ws-restore>\n"+historical+"</ws-restore>\n"+restoreEnvelope("id:peer", body, restoreMailAt.Add(delta)))
			_, live, _ := strings.Cut(got, "</ws-restore>\n")
			if !strings.Contains(live, escaped) || strings.Contains(live, "[mail-ref ") {
				t.Fatal("full live input replaced or truncated")
			}
			assertRestoreMailBounds(t, got)
		})
	}
	// A live message can quote our notice; that prose never makes it truncated.
	for _, notice := range []string{restoredMailGenericNotice, `[truncated; call mailbox.read(id: "quoted") for full body]`} {
		full := "quoted prose\n" + notice
		preview := full + "\n" + `[truncated; call mailbox.read(id: "history") for full body]`
		history := restoreRecent("history", "id:peer", preview, restoreMailAt, full)
		got := assertRestoreProjection(t, "<ws-restore>\n"+history+"</ws-restore>\n"+restoreEnvelope("id:peer", full, restoreMailAt))
		_, live, _ := strings.Cut(got, "</ws-restore>\n")
		if !strings.Contains(live, "[mail-body ") || !strings.Contains(live, full) {
			t.Fatalf("quoted notice misclassified as truncation:\n%s", got)
		}
	}
}

func TestRestoredMailProjectionHintAndAmbient(t *testing.T) {
	body := "report\n" + strings.Repeat("body ", 1000)
	hash := MailBodyIdentity(body)
	generic := "longer preview " + strings.Repeat("x", 200) + "\n" + restoredMailGenericNotice
	hint := `short preview\n[truncated; call mailbox.read(id: "history") for full body]`
	hint = strings.ReplaceAll(hint, `\n`, "\n")
	wake := restoreWake("history", "id:peer", generic, restoreMailAt, restoreMailAt)
	wake = strings.ReplaceAll(wake, MailBodyIdentity(generic), hash)
	got := assertRestoreProjection(t, "<ws-restore>\n<dialog>\n"+wake+"</dialog>\n"+restoreRecent("history", "id:peer", hint, restoreMailAt, body)+"</ws-restore>\n")
	if strings.Contains(got, "longer preview") || !strings.Contains(got, "short preview") || !strings.Contains(got, `mailbox.read(id: "history")`) {
		t.Fatalf("retrievable truncated preview did not win:\n%s", got)
	}
	ambient := "\n\n<ws-ambient>\nlead context\n</ws-ambient>"
	wake = restoreWake("", "id:peer", body+ambient, restoreMailAt, restoreMailAt)
	if !strings.Contains(wake, hash) {
		t.Fatal("ambient perturbed body identity")
	}
	got = assertRestoreProjection(t, "<ws-restore>\n<dialog>\n"+wake+"</dialog>\n"+restoreRecent("history", "id:peer", body, restoreMailAt, body)+"</ws-restore>\n")
	if strings.Count(got, strings.Repeat("body ", 1000)) != 1 || !strings.Contains(got, ambient) {
		t.Fatal("ambient swallowed by projection")
	}
}

func TestRestoredMailProjectionToolAndDoneStayDistinct(t *testing.T) {
	body := "child mailbox report"
	done := "[subagent id:peer] turn done\n" + body
	tool := fmt.Sprintf("<mail title=\"mailbox.send\" direction=\"sent\" peer=\"id:peer\" timestamp=%q>\n%s\n</mail>\n", restoreMailAt.Format(time.RFC3339), body)
	for _, delta := range []int{10, 11} {
		payload := "<dialog>\n" + tool + restoreMail("sent.json", "id:peer", body, "sent", restoreMailAt.Add(time.Duration(delta)*time.Second)) + "</dialog>\n"
		got := assertRestoreProjection(t, payload)
		want := 1
		if delta > 10 {
			want = 2
		}
		if strings.Count(got, body) != want {
			t.Fatalf("tool drift %d mismatch:\n%s", delta, got)
		}
	}
	got := assertRestoreProjection(t, "<ws-restore>\n<dialog>\n"+tool+restoreMail("done.json", "id:peer", done, "recv", restoreMailAt)+"</dialog>\n"+restoreRecent("done", "id:peer", done, restoreMailAt, done)+"</ws-restore>\n")
	if strings.Count(got, "[subagent id:peer] turn done") != 1 || strings.Count(got, body) != 2 {
		t.Fatalf("child send merged with turn done:\n%s", got)
	}
}

func TestRestoredMailProjectionMultiEnvelopeKey(t *testing.T) {
	first, second := "first delivery", "second delivery"
	wake := "<wake cause=\"mail\" mail-id=\"history\" timestamp=\"" + restoreMailAt.Format(time.RFC3339) + "\">\n" + annotateMailEnvelopes(restoreEnvelope("id:peer", first, restoreMailAt)+"\n\n"+restoreEnvelope("id:other", second, restoreMailAt)) + "\n</wake>\n"
	payload := "<ws-restore>\n<dialog>\n" + wake + "</dialog>\n" + restoreRecent("history", "id:third", "unrelated", restoreMailAt, "unrelated") + "</ws-restore>\n"
	got := assertRestoreProjection(t, payload)
	for _, body := range []string{first, second, "unrelated"} {
		if !strings.Contains(got, body) {
			t.Fatal("multi-envelope wake stole key")
		}
	}
}

// A previously projected unkeyed body can gain a history key on a later restore.
// Every old reference must follow the key-derived canonical ID.
func TestRestoredMailProjectionRepairsAliases(t *testing.T) {
	body := "alias body"
	at := restoreMailAt
	first := assertRestoreProjection(t, "<ws-restore>\n<dialog>\n"+restoreWake("", "id:peer", body, at, at.Add(5*time.Second))+"</dialog>\n</ws-restore>\n"+restoreEnvelope("id:peer", body, at))
	if !strings.Contains(first, "[mail-ref ") {
		t.Fatal("alias fixture has no existing reference")
	}
	got := assertRestoreProjection(t, restoreRecent("new-history-key", "id:peer", body, at.Add(3*time.Second), body)+first)
	if strings.Count(got, body) != 1 {
		t.Fatalf("alias merge lost canonical identity:\n%s", got)
	}
	groups := groupMailOccurrences([]mailOccurrence{{key: "new-history-key", body: body, source: "recent-mail"}})
	if !strings.Contains(got, "[mail-body "+groups[0].id+" at triggering-mail]") {
		t.Fatalf("key-derived canonical ID missing:\n%s", got)
	}
}

func TestRestoredMailProjectionMissingSendStamp(t *testing.T) {
	body := "unstamped delivery"
	wake := "<wake cause=\"mail\" timestamp=\"" + restoreMailAt.Add(5*time.Second).Format(time.RFC3339) + "\">\n" + annotateMailEnvelopes("mail from id:peer:\n"+body) + "\n</wake>\n"
	got := assertRestoreProjection(t, "<ws-restore>\n<dialog>\n"+wake+"</dialog>\n"+restoreRecent("unstamped", "id:peer", body, restoreMailAt, body)+"</ws-restore>\n")
	if strings.Count(got, body) != 1 {
		t.Fatalf("ring clock did not prove unstamped delivery:\n%s", got)
	}
}

// Earlier references still carry delivery clocks and source membership. A second
// projection must not forget the wake clock and merge a newer unread delivery.
func TestRestoredMailProjectionKeepsReferenceProvenance(t *testing.T) {
	body := "same report"
	at := restoreMailAt
	payload := "<ws-restore>\n" + restoreRecent("history", "id:peer", body, at.Add(3*time.Second), body) + "<dialog>\n" + restoreWake("history", "id:peer", body, at, at.Add(5*time.Second)) + "</dialog>\n</ws-restore>\n" + restoreEnvelope("id:peer", body, at.Add(time.Second))
	got := assertRestoreProjection(t, payload)
	if strings.Count(got, body) != 2 {
		t.Fatalf("new unread delivery merged with older wake:\n%s", got)
	}
}

// A large batched mail wake with 13+ envelopes must not exhaust the 1 KiB cap
// on projection overhead for envelopes that do not survive preview bounding.
func TestRestoredMailLargeBatchedWakePreservesNoticeAndCap(t *testing.T) {
	at := restoreMailAt
	var batch strings.Builder
	for i := 0; i < 15; i++ {
		if i > 0 {
			batch.WriteString("\n\n")
		}
		fmt.Fprintf(&batch, "mail from id:peer-%02d (%s):\nbatch body %02d payload", i, at.Add(time.Duration(i)*time.Second).Format(time.RFC3339), i)
	}
	wakeText := batch.String()
	for _, tc := range []struct {
		name string
		got  string
	}{
		{
			name: "BuildDialog",
			got: BuildDialog("", []DialogItem{
				{Kind: DialogWake, Timestamp: at.Add(time.Minute), Cause: "mail", Source: "mailbox", Text: wakeText},
				{Kind: DialogUser, Timestamp: at.Add(2 * time.Minute), Text: "tail check"},
			}, DialogBytes),
		},
		{
			name: "BuildRingDialog",
			got: BuildRingDialog([]wslive.RingRecord{
				{At: at.Add(time.Minute), RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Source: "mailbox", Text: wakeText, BodyBytes: len(wakeText)}},
				{At: at.Add(2 * time.Minute), RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "tail check"}},
			}, "ring").Dialog,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.got
			if !strings.Contains(got, "tail check") {
				t.Fatalf("surrounding tail lost:\n%s", got)
			}
			m := wakeBlockRE.FindStringSubmatchIndex(got)
			if m == nil {
				t.Fatalf("missing <wake> block:\n%s", got)
			}
			wakeBlock := got[m[0]:m[1]]
			wakeBody := got[m[4]:m[5]]
			if len(wakeBlock)+1 > restoredMailMaxBytes {
				t.Fatalf("batched wake exceeded 1 KiB: %d > %d\n%s", len(wakeBlock)+1, restoredMailMaxBytes, wakeBlock)
			}
			if !strings.Contains(wakeBody, restoredMailGenericNotice) {
				t.Fatalf("missing complete generic truncation notice:\n%s", wakeBlock)
			}
			if strings.Contains(wakeBody, "mailbox.read") {
				t.Fatalf("unmatched batched wake fabricated mailbox.read pointer:\n%s", wakeBlock)
			}
			if !strings.Contains(wakeBody, "mail from id:peer-00") || !strings.Contains(wakeBody, "batch body 00 payload") {
				t.Fatalf("batched wake lost leading preview content:\n%s", wakeBlock)
			}
			// Projecting again with duplicate recent-mail for surviving envelopes must
			// stay within 1 KiB and remain idempotent with valid references.
			recent := restoreRecent("m0", "id:peer-00", "batch body 00 payload", at.Add(time.Second), "batch body 00 payload")
			projected := assertRestoreProjection(t, "<ws-restore>\n"+recent+got+"</ws-restore>\n")
			pm := wakeBlockRE.FindStringSubmatchIndex(projected)
			if pm == nil {
				t.Fatalf("missing projected wake:\n%s", projected)
			}
			if len(projected[pm[0]:pm[1]])+1 > restoredMailMaxBytes {
				t.Fatalf("projected batched wake exceeded 1 KiB: %d > %d\n%s", len(projected[pm[0]:pm[1]])+1, restoredMailMaxBytes, projected[pm[0]:pm[1]])
			}
			if !strings.Contains(projected[pm[4]:pm[5]], restoredMailGenericNotice) {
				t.Fatalf("projected batched wake lost generic notice:\n%s", projected[pm[0]:pm[1]])
			}
		})
	}
}
