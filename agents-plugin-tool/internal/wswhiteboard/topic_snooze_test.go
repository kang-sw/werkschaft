package wswhiteboard

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func snoozeTag(value string) string { return `<wb:snooze for="` + value + `"/>` }

func snoozeIn(topic, commands string) string {
	return `<wb:topic name="` + topic + `">` + commands + `</wb:topic>`
}

// snoozeApply runs one batch that must be accepted whole.
func snoozeApply(t *testing.T, b *BoardDB, commands string, now time.Time) Outcome {
	t.Helper()
	out, problems, committed, err := b.Apply(commands, Env{Now: now}, nil)
	if err != nil || !committed || len(problems) != 0 {
		t.Fatalf("Apply(%s): committed %v, problems %q, err %v", commands, committed, problems, err)
	}
	return out
}

func snoozeReopen(t *testing.T, b *BoardDB) *BoardDB {
	t.Helper()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	return openTestBoardDB(t, b.dir, nil, BoardDBOptions{})
}

func snoozeExpiry(at time.Time, d time.Duration) string {
	return at.Add(d).UTC().Format(time.RFC3339Nano)
}

func TestSnoozeForm(t *testing.T) {
	now := hygieneBase
	for _, tc := range []struct{ name, tag, want string }{
		{"hours", snoozeTag("72h"), snoozeExpiry(now, 72*time.Hour)},
		{"days", snoozeTag("14d"), snoozeExpiry(now, 14*24*time.Hour)},
		{"least hours", snoozeTag("6h"), snoozeExpiry(now, 6*time.Hour)},
		{"least days", snoozeTag("1d"), snoozeExpiry(now, 24*time.Hour)},
		{"most hours", snoozeTag("2160h"), snoozeExpiry(now, 90*24*time.Hour)},
		{"most days", snoozeTag("90d"), snoozeExpiry(now, 90*24*time.Hour)},
		{"pinned", snoozeTag("pinned"), hygienePinned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
			out := snoozeApply(t, b, snoozeIn("T", tc.tag), now)
			if got := hygieneRow(b, "T").Snooze; got != tc.want {
				t.Fatalf("stored %q, want %q", got, tc.want)
			}
			if out.Accepted != 1 || !slices.Equal(out.Snoozes, []TopicSnooze{{"T", tc.want}}) {
				t.Fatalf("outcome = %+v", out)
			}
		})
	}
	for _, tc := range []struct{ name, commands string }{
		{"below hours", snoozeIn("T", snoozeTag("5h"))},
		{"above hours", snoozeIn("T", snoozeTag("2161h"))},
		{"zero days", snoozeIn("T", snoozeTag("0d"))},
		{"above days", snoozeIn("T", snoozeTag("91d"))},
		{"int overflow", snoozeIn("T", snoozeTag("99999999999999999999h"))},
		// 2^64 ns is about 5124095.6h; a wrapped product would land in range.
		{"duration overflow", snoozeIn("T", snoozeTag("5124107h"))},
		{"duration overflow days", snoozeIn("T", snoozeTag("213505d"))},
		{"no unit", snoozeIn("T", snoozeTag("72"))},
		{"unit only", snoozeIn("T", snoozeTag("h"))},
		{"other unit", snoozeIn("T", snoozeTag("600m"))},
		{"fraction", snoozeIn("T", snoozeTag("7.5h"))},
		{"compound", snoozeIn("T", snoozeTag("1d6h"))},
		{"sign", snoozeIn("T", snoozeTag("+72h"))},
		{"negative", snoozeIn("T", snoozeTag("-72h"))},
		{"space", snoozeIn("T", snoozeTag(" 72h"))},
		{"case", snoozeIn("T", snoozeTag("Pinned"))},
		{"empty", snoozeIn("T", snoozeTag(""))},
		{"missing", snoozeIn("T", `<wb:snooze/>`)},
		{"no topic scope", snoozeTag("72h")},
		{"unknown topic", snoozeIn("Other", snoozeTag("72h"))},
		{"before the topic exists", snoozeIn("Other", snoozeTag("72h")+`<wb:log>x</wb:log>`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
			hygiene := b.HygieneRevision()
			out, problems, _, err := b.Apply(tc.commands, Env{Now: now}, nil)
			if err != nil || len(problems) != 1 || !strings.Contains(problems[0], "wb:snooze") {
				t.Fatalf("problems = %q, err %v", problems, err)
			}
			if len(out.Snoozes) != 0 || hygieneRow(b, "T").Snooze != "" || b.HygieneRevision() != hygiene {
				t.Fatalf("a refused snooze was written: %+v", out)
			}
		})
	}
}

// The bad value's problem must tell the caller what is accepted.
func TestSnoozeProblemNamesForms(t *testing.T) {
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
	_, problems, committed, _ := b.Apply(snoozeIn("T", snoozeTag("soon")), Env{Now: hygieneBase}, nil)
	if committed || len(problems) != 1 {
		t.Fatalf("committed %v, problems %q", committed, problems)
	}
	for _, want := range []string{"6h", "90d", "72h", "14d", "pinned", "none", `"soon"`} {
		if !strings.Contains(problems[0], want) {
			t.Errorf("problem lacks %s: %s", want, problems[0])
		}
	}
}

func TestSnoozeRefusals(t *testing.T) {
	now := hygieneBase.Add(time.Hour)
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("Open", "", StateWaiting, "")+hygieneTopic("Shut", "", "", `<wb:close/>`)), BoardDBOptions{})
	hygiene := b.HygieneRevision()
	for name, tc := range map[string]struct {
		commands string
		env      Env
	}{
		"status author": {snoozeIn("Open", snoozeTag("pinned")), Env{Now: now, StatusAuthor: "runner"}},
		"closed topic":  {snoozeIn("Shut", snoozeTag("pinned")), Env{Now: now}},
	} {
		out, problems, committed, err := b.Apply(tc.commands, tc.env, nil)
		if err != nil || committed || out.Accepted != 0 || len(problems) != 1 {
			t.Errorf("%s: committed %v, accepted %d, problems %q, err %v", name, committed, out.Accepted, problems, err)
		}
	}
	if b.HygieneRevision() != hygiene {
		t.Fatal("a refused snooze was written")
	}
}

func TestSnoozeOnlyBatchLeavesBoardAlone(t *testing.T) {
	now := hygieneBase.Add(8 * time.Hour)
	seed := ""
	for _, name := range []string{"s1", "s2", "s3", "s4", "s5"} {
		seed += hygieneTopic(name, "", StateWaiting, "")
	}
	b := hygieneBoard(t, hygieneState(t, seed), BoardDBOptions{})
	before, hygiene := hygieneFootprint(t, b), b.HygieneRevision()

	// Two plain groups and two commands, the later one for s1 winning.
	out := snoozeApply(t, b, snoozeIn("s1", snoozeTag("6h"))+snoozeIn("s2", snoozeTag("14d"))+snoozeIn("s1", snoozeTag("pinned")), now)
	want := []TopicSnooze{{"s1", hygienePinned}, {"s2", snoozeExpiry(now, 14*24*time.Hour)}}
	if out.Accepted != 3 || !slices.Equal(out.Snoozes, want) {
		t.Fatalf("outcome = %+v", out)
	}
	if len(out.Summaries) != 2 || !strings.Contains(out.Summaries[0], "s1") || !strings.Contains(out.Summaries[1], "s2") {
		t.Fatalf("summaries = %q", out.Summaries)
	}
	if len(out.LeadNudges) != 0 {
		t.Fatalf("snooze-only batch evaluated the lead nudges: %q", out.LeadNudges)
	}
	if after := hygieneFootprint(t, b); after != before {
		t.Fatalf("snooze-only batch changed the board:\n%s\n%s", before, after)
	}
	if b.HygieneRevision() != hygiene+1 {
		t.Fatalf("HygieneRevision moved %d, want 1", b.HygieneRevision()-hygiene)
	}

	// Writing what is already set is accepted and commits nothing.
	hygiene = b.HygieneRevision()
	if out := snoozeApply(t, b, snoozeIn("s1", snoozeTag("pinned"))+snoozeIn("s3", snoozeTag("none")), now); out.Accepted != 2 || len(out.Snoozes) != 0 {
		t.Fatalf("unchanged snooze outcome = %+v", out)
	}
	if b.HygieneRevision() != hygiene {
		t.Fatal("unchanged snooze advanced HygieneRevision")
	}

	// A refused neighbor does not turn the batch into a board change.
	out, problems, committed, err := b.Apply(snoozeIn("s3", snoozeTag("pinned")+`<wb:state value="nope"/>`), Env{Now: now}, nil)
	if err != nil || !committed || out.Accepted != 1 || len(problems) != 1 || hygieneRow(b, "s3").Snooze != hygienePinned {
		t.Fatalf("mixed batch: committed %v, outcome %+v, problems %q, err %v", committed, out, problems, err)
	}
	if after := hygieneFootprint(t, b); after != before {
		t.Fatal("a refused neighbor changed the board")
	}

	// The stale nudge the batch skipped is still there for the next write.
	if out := snoozeApply(t, b, snoozeIn("s1", `<wb:log>more</wb:log>`), now); len(out.LeadNudges) == 0 {
		t.Fatal("snooze-only batch consumed the stale nudge")
	}

	b = snoozeReopen(t, b)
	if hygieneRow(b, "s1").Snooze != hygienePinned || hygieneRow(b, "s2").Snooze != want[1].Until {
		t.Fatal("snoozes lost on reopen")
	}
}

func TestSnoozeWithBoardChanges(t *testing.T) {
	now := hygieneBase.Add(time.Hour)
	for _, tc := range []struct {
		name, commands string
		topic, want    string
		report         []TopicSnooze
	}{
		{name: "new topic", commands: snoozeIn("New", `<wb:log>x</wb:log>`+snoozeTag("pinned")), topic: "New", want: hygienePinned, report: []TopicSnooze{{"New", hygienePinned}}},
		{name: "latest wins", commands: snoozeIn("T", snoozeTag("pinned")+`<wb:log>x</wb:log>`+snoozeTag("72h")), topic: "T", want: snoozeExpiry(now, 72*time.Hour), report: []TopicSnooze{{"T", snoozeExpiry(now, 72*time.Hour)}}},
		{name: "cleared last", commands: snoozeIn("T", snoozeTag("pinned")+`<wb:log>x</wb:log>`+snoozeTag("none")), topic: "T"},
		{name: "adopted after", commands: snoozeIn("T", snoozeTag("pinned")) + `<wb:topic name="stem" label="T"/>`, topic: "stem", want: hygienePinned, report: []TopicSnooze{{"stem", hygienePinned}}},
		{name: "adopted before", commands: `<wb:topic name="stem" label="T">` + snoozeTag("pinned") + `</wb:topic>`, topic: "stem", want: hygienePinned, report: []TopicSnooze{{"stem", hygienePinned}}},
		{name: "closed after", commands: snoozeIn("T", snoozeTag("pinned")+`<wb:close/>`), topic: "T"},
		{name: "closed then reopened", commands: snoozeIn("T", snoozeTag("pinned")+`<wb:close/><wb:log>again</wb:log>`), topic: "T"},
		{name: "snoozed after reopening", commands: snoozeIn("T", `<wb:close/><wb:log>again</wb:log>`+snoozeTag("pinned")), topic: "T", want: hygienePinned, report: []TopicSnooze{{"T", hygienePinned}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
			revision := b.Revision()
			out := snoozeApply(t, b, tc.commands, now)
			if got := hygieneRow(b, tc.topic).Snooze; got != tc.want {
				t.Fatalf("stored %q, want %q", got, tc.want)
			}
			if !slices.Equal(out.Snoozes, tc.report) {
				t.Fatalf("reported %+v, want %+v", out.Snoozes, tc.report)
			}
			if b.Revision() != revision+1 {
				t.Fatalf("revision moved %d", b.Revision()-revision)
			}
			if b = snoozeReopen(t, b); hygieneRow(b, tc.topic).Snooze != tc.want {
				t.Fatal("snooze differs after reopen")
			}
		})
	}
}

func TestSnoozeFollowsRenamedTopic(t *testing.T) {
	now := hygieneBase.Add(time.Hour)
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("Long name", "", StateWaiting, "")), BoardDBOptions{})
	snoozeApply(t, b, snoozeIn("Long name", snoozeTag("pinned")), now)
	// Adoption changes the key; relabeling the stem changes the shown name.
	for _, label := range []string{"Long name", "Other name"} {
		snoozeApply(t, b, `<wb:topic name="stem" label="`+label+`"/>`, now)
		if hygieneRow(b, "stem").Snooze != hygienePinned {
			t.Fatalf("snooze lost at label %q", label)
		}
		if b = snoozeReopen(t, b); hygieneRow(b, "stem").Snooze != hygienePinned {
			t.Fatalf("snooze lost on reopen at label %q", label)
		}
	}
}

// A close removes the exception in the batch, by a later batch and from the
// dashboard, and leaves the user's last activity.
func TestSnoozeRemovedByClose(t *testing.T) {
	const ask = `<wb:add class="check"><wb:title>Verify</wb:title></wb:add>`
	at := hygieneBase.Add(time.Hour)
	for name, closeTopic := range map[string]func(*testing.T, *BoardDB){
		"command": func(t *testing.T, b *BoardDB) { snoozeApply(t, b, snoozeIn("T", `<wb:close/>`), at) },
		"command and reopen": func(t *testing.T, b *BoardDB) {
			out := snoozeApply(t, b, snoozeIn("T", `<wb:close/><wb:log>again</wb:log>`), at)
			if !slices.Equal(out.Snoozes, []TopicSnooze{{"T", ""}}) {
				t.Fatalf("reported %+v", out.Snoozes)
			}
		},
		"dashboard": func(t *testing.T, b *BoardDB) {
			if _, err := b.UserCloseTopic("T", b.State().LoadedAt, at); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, ask)), BoardDBOptions{Now: func() time.Time { return at }})
			if _, err := b.SetHold(1, true); err != nil {
				t.Fatal(err)
			}
			snoozeApply(t, b, snoozeIn("T", snoozeTag("pinned")), at)
			before := hygieneRow(b, "T")
			if before.Snooze != hygienePinned || before.UserAt == "" {
				t.Fatalf("setup row = %+v", before)
			}
			hygiene := b.HygieneRevision()
			closeTopic(t, b)
			want := before
			want.Snooze = ""
			if b.HygieneRevision() == hygiene {
				t.Fatal("removing the snooze left HygieneRevision")
			}
			if b = snoozeReopen(t, b); hygieneRow(b, "T") != want {
				t.Fatalf("row = %+v, want %+v", hygieneRow(b, "T"), want)
			}
		})
	}
}

func TestSnoozeRollsBackWithCommit(t *testing.T) {
	now := hygieneBase.Add(time.Hour)
	for name, commands := range map[string]string{
		"snooze only":   snoozeIn("T", snoozeTag("pinned")),
		"board changes": snoozeIn("T", `<wb:log>x</wb:log>`+snoozeTag("pinned")),
	} {
		t.Run(name, func(t *testing.T) {
			fail := false
			fault := errors.New("fault")
			b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{Fault: func(at string) error {
				if fail && at == "transaction-before-commit" {
					return fault
				}
				return nil
			}})
			before, hygiene := hygieneFootprint(t, b), b.HygieneRevision()
			fail = true
			out, _, committed, err := b.Apply(commands, Env{Now: now}, nil)
			fail = false
			if !errors.Is(err, fault) || committed || len(out.Snoozes) != 0 {
				t.Fatalf("committed %v, snoozes %+v, err %v", committed, out.Snoozes, err)
			}
			if hygieneRow(b, "T").Snooze != "" || b.HygieneRevision() != hygiene || hygieneFootprint(t, b) != before {
				t.Fatal("a failed commit left a change in memory")
			}
			if b = snoozeReopen(t, b); hygieneRow(b, "T").Snooze != "" {
				t.Fatal("a failed commit left a stored snooze")
			}
		})
	}
}

func TestSnoozeOnFirstBatch(t *testing.T) {
	commands := hygieneTopic("Keep", "", StateWaiting, snoozeTag("pinned")) + hygieneTopic("Shut", "", "", snoozeTag("pinned")+`<wb:close/>`)
	build := func(t *testing.T) (*State, Outcome) {
		t.Helper()
		s := &State{}
		return s, stateApply(t, s, commands, hygieneBase)
	}
	s, out := build(t)
	b, err := CreateBoardDBFromBatch(filepath.Join(t.TempDir(), "board"), s, &out, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if !slices.Equal(out.Snoozes, []TopicSnooze{{"Keep", hygienePinned}}) {
		t.Fatalf("reported %+v", out.Snoozes)
	}
	for range 2 {
		if hygieneRow(b, "Keep").Snooze != hygienePinned || hygieneRow(b, "Shut").Snooze != "" {
			t.Fatal("first batch stored the wrong snoozes")
		}
		b = snoozeReopen(t, b)
	}

	s, out = build(t)
	fault := errors.New("fault")
	dir := filepath.Join(t.TempDir(), "board")
	if _, err := CreateBoardDBFromBatch(dir, s, &out, BoardDBOptions{Fault: func(at string) error {
		if at == "transaction-before-commit" {
			return fault
		}
		return nil
	}}); !errors.Is(err, fault) || len(out.Snoozes) != 0 {
		t.Fatalf("snoozes %+v, err %v", out.Snoozes, err)
	}
	if present, err := boardAuthorityPresent(dir); err != nil || present {
		t.Fatalf("a failed first batch left a board: %v %v", present, err)
	}
}

func TestSnoozeDetector(t *testing.T) {
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
	now := hygieneBase.Add(8 * time.Hour)
	listed := func(at time.Time) bool { return len(hygieneListed(hygienePeek(t, b, "lead", at, nil))) == 1 }
	if !listed(now) {
		t.Fatal("setup topic is not stale")
	}
	snoozeApply(t, b, snoozeIn("T", snoozeTag("72h")), now)
	if plan := hygienePeek(t, b, "lead", now, nil); plan.Due() || !plan.Next.Equal(now.Add(72*time.Hour)) {
		t.Fatalf("plan = %+v", plan)
	}
	if !listed(now.Add(72 * time.Hour)) {
		t.Fatal("an expired snooze still applies")
	}
	snoozeApply(t, b, snoozeIn("T", snoozeTag("pinned")), now)
	if listed(now.Add(1000 * time.Hour)) {
		t.Fatal("a pinned topic is listed")
	}
	snoozeApply(t, b, snoozeIn("T", snoozeTag("none")), now)
	if !listed(now) {
		t.Fatal("a cleared snooze still applies")
	}
}

func TestSnoozeQuery(t *testing.T) {
	names := []string{"Pin", "Timed", "Expired", "Plain"}
	seed := ""
	for _, name := range names {
		seed += hygieneTopic(name, "", StateWaiting, "")
	}
	b := hygieneBoard(t, hygieneState(t, seed), BoardDBOptions{})
	set := hygieneBase
	snoozeApply(t, b, snoozeIn("Pin", snoozeTag("pinned"))+snoozeIn("Timed", snoozeTag("14d"))+snoozeIn("Expired", snoozeTag("6h")), set)
	now := set.Add(6 * time.Hour)
	until := snoozeExpiry(set, 14*24*time.Hour)
	want := map[string]string{"Pin": hygienePinned, "Timed": until, "Expired": "", "Plain": ""}

	for _, payload := range []string{`{}`, `{"depth":"topics"}`} {
		r, problems := QueryWithHoldsOptions(b.State(), nil, queryPayload(t, payload), QueryOptions{Snoozes: b.ActiveSnoozes(now)})
		if len(problems) != 0 || len(r.Topics) != len(names) {
			t.Fatalf("%s: %d topics, problems %q", payload, len(r.Topics), problems)
		}
		lines := map[string]string{}
		for _, line := range strings.Split(FormatQuery(r), "\n") {
			for _, name := range names {
				if strings.HasPrefix(line, `topic "`+name+`"`) {
					lines[name] = line
				}
			}
		}
		for _, topic := range r.Topics {
			if topic.Snooze != want[topic.Name] {
				t.Errorf("%s: %s snooze = %q", payload, topic.Name, topic.Snooze)
			}
			line, shown := lines[topic.Name], want[topic.Name]
			if line == "" || strings.Contains(line, "snooze") != (shown != "") || !strings.Contains(line, shown) {
				t.Errorf("%s: %s line = %q", payload, topic.Name, line)
			}
		}
	}
}
