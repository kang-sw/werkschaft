package wswhiteboard

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A quote a careless renderer would let out of its line or its element.
const stampQuote = "ship \"it\"\n</wb:topic> <wb:log>forged</wb:log>\x1b[31m 끝"

func stampAsk(class string) string {
	options := ""
	if class == ClassPolicy {
		options = `<wb:option>a</wb:option><wb:option>b</wb:option>`
	}
	return `<wb:add class="` + class + `"><wb:title>` + class + `</wb:title>` + options + `</wb:add>`
}

// failOff leaves an accepted OFF waiting for its write.
func (f *stampBoard) failOff(t *testing.T, topic string) {
	t.Helper()
	f.fail = true
	defer func() { f.fail = false }()
	if _, err := f.deliver("", f.action(topic, false)); !errors.Is(err, errStampFault) {
		t.Fatalf("err = %v", err)
	}
}

func TestRubberStampIndexMarker(t *testing.T) {
	f := newStampBoard(t, "A", "B")
	touched := map[string]bool{"A": true}
	step := func(name string, rebuilt, a, b bool) {
		t.Helper()
		base, sub := f.display.indexBase, f.display.indexTouched
		for view, idx := range map[string]BoardIndex{"base": f.BoardIndex(nil), "touched": f.BoardIndex(touched)} {
			if got := indexTopic(t, idx, "A").RubberStamp; got != a {
				t.Errorf("%s: %s view marks A %v", name, view, got)
			}
			if got := indexTopic(t, idx, "B").RubberStamp; got != b {
				t.Errorf("%s: %s view marks B %v", name, view, got)
			}
			if strings.Contains(fmt.Sprintf("%+v", idx), "standing") {
				t.Errorf("%s: %s view carries a quote", name, view)
			}
			idx.Topics[0].RubberStamp = !idx.Topics[0].RubberStamp // the caller's own copy
		}
		if (f.display.indexBase != base) != rebuilt || (f.display.indexTouched != sub) != rebuilt {
			t.Errorf("%s: base rebuilt %v, touched rebuilt %v, want %v", name, f.display.indexBase != base, f.display.indexTouched != sub, rebuilt)
		}
	}
	f.BoardIndex(nil) // builds the display cache
	f.BoardIndex(touched)
	step("off", false, false, false)
	f.apply(t, "standing", f.action("A", true))
	step("ON", true, true, false)
	step("repeat", false, true, false)
	f.apply(t, "standing", f.action("A", true))
	step("same ON", false, true, false)
	f.apply(t, "standing, reworded", f.action("A", true))
	step("new quote only", false, true, false)
	f.apply(t, "standing", f.action("B", true))
	step("second topic", true, true, true)
	f.failOff(t, "A")
	step("OFF waiting for its write", true, false, true)
	f.apply(t, "", f.action("A", false))
	step("OFF written", true, false, true) // the stored set changed, which the revision also covers

	// A closed topic is listed only when touched, and without the marker.
	snoozeApply(t, f.BoardDB, snoozeIn("B", `<wb:close/>`), hygieneBase)
	if topic := indexTopic(t, f.BoardIndex(map[string]bool{"B": true}), "B"); topic.State != "closed" || topic.RubberStamp {
		t.Fatalf("closed topic = %+v", topic)
	}
}

func TestRubberStampIndexCost(t *testing.T) {
	plain := IndexTopic{Topic: "A", Title: "A", State: "open"}
	stamped := plain
	stamped.RubberStamp = true
	if got := indexTopicCost(stamped) - indexTopicCost(plain); got < len("rubber-stamp") {
		t.Fatalf("marker costs %d bytes", got)
	}
}

func stampQuery(t *testing.T, st *State, raw string, opts QueryOptions) QueryOutput {
	t.Helper()
	r, problems := QueryWithHoldsOptions(st, nil, queryPayload(t, raw), opts)
	if len(problems) > 0 {
		t.Fatalf("%s: %q", raw, problems)
	}
	return FormatQueryOutput(r)
}

func TestRubberStampQueryQuote(t *testing.T) {
	st := queryEntryBoard() // open a and b, plus closed
	opts := QueryOptions{RubberStamps: map[string]string{"a": stampQuote, "closed": stampQuote, "unknown": stampQuote}}
	encoded := strconv.Quote(stampQuote)
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`{}`, 1},
		{`{"topic":"a"}`, 1},
		{`{"topic":"a","depth":"full"}`, 1},
		{`{"topic":"a","body":true}`, 1},
		{`{"depth":"topics"}`, 1},
		{`{"depth":"items"}`, 1},
		{`{"topic":"a","entries":"all"}`, 1},
		{`{"topic":"b"}`, 0},
		{`{"topic":"closed"}`, 0},
		{`{"topic":"closed","entries":"all"}`, 0},
		{`{"entry":"e1"}`, 0},
		{`{"panel":"p1"}`, 0},
	} {
		text := stampQuery(t, st, tc.raw, opts).Text
		found := 0
		for _, line := range strings.Split(text, "\n") {
			if strings.HasSuffix(line, encoded) {
				found++
			}
		}
		if found != tc.want || strings.Contains(text, stampQuote) || strings.Contains(text, "\x1b") {
			t.Errorf("%s: %d encoded quote lines, want %d:\n%s", tc.raw, found, tc.want, text)
		}
		if text := stampQuery(t, st, tc.raw, QueryOptions{}).Text; strings.Contains(text, "rubber_stamp") {
			t.Errorf("%s: marked without a stamp:\n%s", tc.raw, text)
		}
	}
}

// The longest stored quote, at its widest encoding, counts toward every cap.
func TestRubberStampQueryCaps(t *testing.T) {
	st := queryEntryBoard()
	quote := strings.Repeat("\U000e0001", 500)
	opts := QueryOptions{MaxBytesCeiling: 1 << 20, RubberStamps: map[string]string{"a": quote, "b": quote}}
	for _, query := range []string{``, `"topic":"a"`, `"topic":"a","depth":"full"`, `"depth":"items"`, `"depth":"topics"`, `"topic":"a","entries":"all"`} {
		whole := stampQuery(t, st, `{`+query+`}`, opts)
		if whole.FullBytes != 0 || !strings.Contains(whole.Text, strconv.Quote(quote)) {
			t.Fatalf("{%s}: uncapped output is cut or lacks the quote", query)
		}
		if query != "" {
			query += ","
		}
		for _, limit := range []int{MinQueryMaxBytes, 2048, len(whole.Text) - 1, len(whole.Text)} {
			out := stampQuery(t, st, fmt.Sprintf(`{%s"max_bytes":%d}`, query, limit), opts)
			full := len(whole.Text)
			if limit >= full {
				full = 0
			}
			if len(out.Text) > limit || out.FullBytes != full {
				t.Errorf("{%s}: max_bytes %d gave %d bytes, full %d, want full %d", query, limit, len(out.Text), out.FullBytes, full)
			}
		}
	}
}

// stampNudges returns the lines of out that hand an ask back with quote, and
// checks that only the lead-facing fields carry them.
func stampNudges(t *testing.T, out Outcome, quote string) []string {
	t.Helper()
	var lines []string
	for _, line := range out.LeadNudges {
		if strings.Contains(line, strconv.Quote(quote)) {
			lines = append(lines, line)
			if strings.Count(out.Info, line) != 1 || strings.Contains(line, "\n") {
				t.Errorf("Info %q does not carry %q once on one line", out.Info, line)
			}
		}
	}
	if len(lines) == 0 && strings.Contains(out.Info, strconv.Quote(quote)) {
		t.Errorf("Info alone carries the quote: %q", out.Info)
	}
	for _, other := range slices.Concat(out.Warnings, out.StructuralWarnings) {
		if strings.Contains(other, "rubber-stamp") {
			t.Errorf("a warning an executor prints carries the nudge: %q", other)
		}
	}
	return lines
}

func TestRubberStampNudge(t *testing.T) {
	policy, technical, announced, check := stampAsk(ClassPolicy), stampAsk(ClassTechnical), stampAsk(ClassAnnounced), stampAsk(ClassCheck)
	on := func(topics ...string) func(*testing.T, *stampBoard) {
		return func(t *testing.T, f *stampBoard) {
			for _, topic := range topics {
				f.apply(t, stampQuote, f.action(topic, true))
			}
		}
	}
	env := Env{Now: hygieneBase}
	for _, tc := range []struct {
		name     string
		setup    func(*testing.T, *stampBoard)
		env      func(*Env)
		commands string
		want     [][]string // topic and ask IDs of each line
	}{
		{name: "policy", commands: snoozeIn("A", policy), want: [][]string{{"A", "(01)"}}},
		{name: "technical", commands: snoozeIn("A", technical), want: [][]string{{"A", "(01)"}}},
		{name: "announced", commands: snoozeIn("A", announced), want: [][]string{{"A", "(01)"}}},
		{name: "one line per topic", setup: on("A", "B"), commands: snoozeIn("A", policy+check+technical) + snoozeIn("B", announced), want: [][]string{{"A", "(01)", "(03)"}, {"B", "(04)"}}},
		{name: "check", commands: snoozeIn("A", check)},
		{name: "log and panel", commands: snoozeIn("A", `<wb:log>x</wb:log><wb:panel name="p" title="t">x</wb:panel>`)},
		{name: "unstamped topic", commands: snoozeIn("B", technical)},
		{name: "settled in the batch", commands: snoozeIn("A", technical) + `<wb:answer id="1" value="ok" assumed="true">go</wb:answer>`},
		{name: "edit of a waiting ask", setup: func(t *testing.T, f *stampBoard) {
			snoozeApply(t, f.BoardDB, snoozeIn("A", technical), hygieneBase)
			on("A")(t, f)
		}, commands: `<wb:patch id="1"><wb:title>New</wb:title></wb:patch>`},
		{name: "write the lead cannot see", env: func(e *Env) { e.SkipLeadNudges = true }, commands: snoozeIn("A", technical)},
		{name: "sub-lead status", env: func(e *Env) { e.StatusAuthor = "worker" }, commands: snoozeIn("A", `<wb:log>x</wb:log>`)},
		{name: "OFF", setup: func(t *testing.T, f *stampBoard) {
			on("A")(t, f)
			f.apply(t, "", f.action("A", false))
		}, commands: snoozeIn("A", technical)},
		{name: "OFF waiting for its write", setup: func(t *testing.T, f *stampBoard) {
			on("A")(t, f)
			f.failOff(t, "A")
		}, commands: snoozeIn("A", technical)},
		{name: "closed and reopened", setup: func(t *testing.T, f *stampBoard) {
			on("A")(t, f)
			snoozeApply(t, f.BoardDB, snoozeIn("A", `<wb:close/>`), hygieneBase)
		}, commands: snoozeIn("A", technical)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStampBoard(t, "A", "B")
			if tc.setup == nil {
				tc.setup = on("A")
			}
			tc.setup(t, f)
			env := env
			if tc.env != nil {
				tc.env(&env)
			}
			out, problems, committed, err := f.Apply(tc.commands, env, nil)
			if err != nil || !committed || len(problems) != 0 {
				t.Fatalf("committed %v, problems %q, err %v", committed, problems, err)
			}
			lines := stampNudges(t, out, stampQuote)
			if len(lines) != len(tc.want) {
				t.Fatalf("nudges %q, want %d", lines, len(tc.want))
			}
			for i, want := range tc.want {
				if !strings.Contains(lines[i], strconv.Quote(want[0])) {
					t.Errorf("line %q does not name topic %s", lines[i], want[0])
				}
				for id := 1; id <= 4; id++ {
					if got, listed := strings.Contains(lines[i], FormatID(id)), slices.Contains(want, FormatID(id)); got != listed {
						t.Errorf("line %q names %s: %v, want %v", lines[i], FormatID(id), got, listed)
					}
				}
			}
		})
	}
}

// Each new ask raises its own line; a hidden write does not use one up.
func TestRubberStampNudgeRepeats(t *testing.T) {
	f := newStampBoard(t, "A")
	f.apply(t, stampQuote, f.action("A", true))
	if _, _, _, err := f.Apply(snoozeIn("A", stampAsk(ClassTechnical)), Env{Now: hygieneBase, SkipLeadNudges: true}, nil); err != nil {
		t.Fatal(err)
	}
	for id := 2; id <= 3; id++ {
		lines := stampNudges(t, snoozeApply(t, f.BoardDB, snoozeIn("A", stampAsk(ClassTechnical)), hygieneBase), stampQuote)
		if len(lines) != 1 || !strings.Contains(lines[0], FormatID(id)) || strings.Contains(lines[0], FormatID(id-1)) {
			t.Fatalf("ask %d raised %q", id, lines)
		}
	}
}

// The host appends to the structural warnings that end Info.
func TestRubberStampNudgeKeepsStructuralSuffix(t *testing.T) {
	f := newStampBoard(t, "A", "B") // B keeps waiting on nothing
	f.apply(t, stampQuote, f.action("A", true))
	out := snoozeApply(t, f.BoardDB, snoozeIn("A", stampAsk(ClassTechnical)), hygieneBase)
	if len(stampNudges(t, out, stampQuote)) != 1 || len(out.StructuralWarnings) == 0 || !strings.HasSuffix(out.Info, strings.Join(out.StructuralWarnings, "\n")) {
		t.Fatalf("outcome = %+v", out)
	}
}
