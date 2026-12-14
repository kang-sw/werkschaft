package wswhiteboard

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestQueryPageContractValidation(t *testing.T) {
	cases := map[string]string{
		`{"offset":-1}`:        "payload.offset: must not be negative; got -1",
		`{"limit":0}`:          "payload.limit: must be between 1 and 100; got 0",
		`{"limit":101}`:        "payload.limit: must be between 1 and 100; got 101",
		`{"offset":0.5}`:       "payload.offset: must be a whole number",
		`{"limit":1.5}`:        "payload.limit: must be a whole number",
		`{"max_bytes":1024.5}`: "payload.max_bytes: must be a whole number",
		`{"max_bytes":1023}`:   "payload.max_bytes: must be between 1024 and 65536; got 1023",
		`{"max_bytes":65537}`:  "payload.max_bytes: must be between 1024 and 65536; got 65537",
	}
	for _, field := range []string{"offset", "limit"} {
		cases[fmt.Sprintf(`{"%s":1,"depth":"topics"}`, field)] = fmt.Sprintf(`payload.%s: cannot be combined with depth: "topics" (it lists no items)`, field)
		for _, stream := range []string{`"entries":"all"`, `"since":"e1"`, `"last":1`, `"kind":"agent"`} {
			cases[fmt.Sprintf(`{"%s":1,%s}`, field, stream)] = "payload: item/content selectors (id, ids, status, depth, fields, body, offset, limit) cannot be combined with stream selectors (entries, since, last, kind)"
		}
	}
	for _, field := range []string{"panel", "entry"} {
		cases[fmt.Sprintf(`{"%s":"%s1","max_bytes":1024}`, field, field[:1])] = "payload.max_bytes: cannot be combined with panel or entry retrieval (direct reads are verbatim and uncapped)"
	}
	for raw, want := range cases {
		t.Run(raw, func(t *testing.T) {
			_, problems := Query(queryEntryBoard(), queryPayload(t, raw))
			wantProblems(t, problems, want)
		})
	}
}

func pageContractBoard(n int, interleaved bool, detail string) *State {
	st := &State{}
	for id := 1; id <= n; id++ {
		topic := "a"
		if interleaved && id%2 == 0 {
			topic = "b"
		}
		st.Items = append(st.Items, Item{ID: id, Topic: topic, Status: StatusOpen, Class: ClassTechnical, Title: fmt.Sprintf("item %d", id), Rationale: detail})
	}
	return st
}

func TestQueryPageContractWindows(t *testing.T) {
	for _, interleaved := range []bool{false, true} {
		st := pageContractBoard(25, interleaved, "")
		ids := make([]string, 25)
		for i := range ids {
			ids[i] = strconv.Itoa(i + 1)
		}
		selector := `"ids":[` + strings.Join(ids, ",") + `]`
		for _, tc := range []struct {
			offset, count int
			footer        string
		}{
			{0, 20, "showing 1-20 of 25; next: offset=20\n"},
			{20, 5, "showing 21-25 of 25\n"},
			{25, 0, "showing none of 25: offset 25 is past the last matching item\n"},
		} {
			out := FormatQueryOutput(queryResult(t, st, fmt.Sprintf(`{%s,"offset":%d}`, selector, tc.offset)))
			want := []int(nil)
			for i := 0; i < tc.count; i++ {
				want = append(want, tc.offset+i+1)
			}
			if !reflect.DeepEqual(out.PrintedIDs, want) {
				t.Fatalf("offset %d: ids %v want %v", tc.offset, out.PrintedIDs, want)
			}
			wantText(t, "page", out.Text, []string{tc.footer}, []string{"no matching items"})
			if tc.offset > 0 && strings.Contains(out.Text, "next:") {
				t.Fatal(out.Text)
			}
		}
	}
	st := queryBoard(t)
	wantText(t, "zero match first", queryText(t, st, `{"depth":"items","limit":1}`), []string{`topic "d"`}, []string{`topic "b"`})
	wantText(t, "zero match later", queryText(t, st, `{"depth":"items","limit":1,"offset":1}`), []string{"(04)"}, []string{`topic "d"`, `topic "a"`})
}

var pageContractNext = regexp.MustCompile(`next: offset=(\d+)`)

func TestQueryPageContractByteContinuation(t *testing.T) {
	st := pageContractBoard(12, true, strings.Repeat("界\n", 45))
	for budget := 1024; budget <= 4096; budget += 256 {
		seen := map[int]bool{}
		offset := 0
		for page := 0; page < 13; page++ {
			out := FormatQueryOutput(queryResult(t, st, fmt.Sprintf(`{"depth":"full","limit":12,"offset":%d,"max_bytes":%d}`, offset, budget)))
			if len(out.Text) > budget || !utf8.ValidString(out.Text) {
				t.Fatalf("budget %d: bytes=%d valid=%v", budget, len(out.Text), utf8.ValidString(out.Text))
			}
			if len(out.PrintedIDs) == 0 {
				t.Fatalf("no progress: %s", out.Text)
			}
			for i, id := range out.PrintedIDs {
				if id != offset+i+1 || seen[id] {
					t.Fatalf("not a global prefix: offset=%d ids=%v seen=%v", offset, out.PrintedIDs, seen)
				}
				seen[id] = true
			}
			// Enumerate all prefixes: continuation alone also permits one item per page.
			r := queryResult(t, st, fmt.Sprintf(`{"depth":"full","limit":12,"offset":%d,"max_bytes":%d}`, offset, budget))
			ids := queryPageIDs(r)
			longest := 0
			for k := 1; k <= len(ids); k++ {
				selected := map[int]bool{}
				for _, id := range ids[:k] {
					selected[id] = true
				}
				notice := ""
				if k < len(ids) {
					notice = fmt.Sprintf("max_bytes=%d reached after %d of %d page items; continue with next: offset=%d, or narrow with ids, fields, or a smaller limit", budget, k, len(ids), offset+k)
				}
				text := queryPartsText(itemQueryParts(r, selected, nil)) + queryFooter(r, k, notice)
				if len(text) <= budget {
					longest = k
				}
			}
			if len(out.PrintedIDs) != longest {
				t.Fatalf("budget %d offset %d: printed %d, longest fitting prefix %d", budget, offset, len(out.PrintedIDs), longest)
			}
			next := pageContractNext.FindStringSubmatch(out.Text)
			if next == nil {
				break
			}
			n, _ := strconv.Atoi(next[1])
			if n != offset+len(out.PrintedIDs) {
				t.Fatal(out.Text)
			}
			offset = n
		}
		if len(seen) != 12 {
			t.Fatalf("budget %d visited %v", budget, seen)
		}
	}
}

func TestQueryPageContractOversizedParts(t *testing.T) {
	for _, title := range []bool{false, true} {
		st := pageContractBoard(2, false, strings.Repeat("界\n", 2000))
		field := "rationale"
		if title {
			st.Items[0].Title = st.Items[0].Rationale
			field = "title"
		}
		out := FormatQueryOutput(queryResult(t, st, `{"depth":"full","max_bytes":1024}`))
		wantText(t, "oversized", out.Text, []string{" [cut]\n", "showing 1-1 of 2; next: offset=1", "(01) alone exceeds max_bytes=1024", "cut inside " + field, "re-query ids: [1]"}, nil)
		if len(out.Text) > 1024 || !utf8.ValidString(out.Text) {
			t.Fatal("invalid capped output")
		}
		if title {
			if len(out.PrintedIDs) != 0 {
				t.Fatal(out.PrintedIDs)
			}
		} else {
			if !reflect.DeepEqual(out.PrintedIDs, []int{1}) {
				t.Fatal(out.PrintedIDs)
			}
			wantText(t, "detail hint", out.Text, []string{`fields: ["rationale"]`, "(8000 bytes)"}, nil)
		}
	}
	st := pageContractBoard(1, false, strings.Repeat("x", 70000))
	text := queryText(t, st, `{"id":1,"fields":["rationale"],"max_bytes":65536}`)
	wantText(t, "over maximum", text, []string{"(70000 bytes)", `fields: ["rationale"]`}, nil)
	if len(text) > 65536 {
		t.Fatal(len(text))
	}
	st = pageContractBoard(1, false, "")
	st.Items[0].AnswerQuote = strings.Repeat("\"界\n", 2000)
	text = queryText(t, st, `{"id":1,"fields":["answer_quote"],"max_bytes":1024}`)
	wantText(t, "quote stored bytes", text, []string{"cut inside answer_quote (10000 bytes)"}, nil)
	if len(text) > 1024 || !utf8.ValidString(text) {
		t.Fatal("invalid capped quote")
	}

}

func TestQueryPageContractZeroMatchHeaderPriority(t *testing.T) {
	st := pageContractBoard(2, false, "")
	st.Items[0].Status = StatusAnswered
	st.Items[1].Topic = "b"
	st.Topics = []TopicDoc{{Name: "a", Body: strings.Repeat("界", 2000)}}
	out := FormatQueryOutput(queryResult(t, st, `{"body":true,"max_bytes":1024}`))
	wantText(t, "drop zero-match", out.Text, []string{"(02)", `1 topic without matching items cut, listed by depth: "topics"`}, []string{" [cut]"})
	if !reflect.DeepEqual(out.PrintedIDs, []int{2}) || len(out.Text) > 1024 {
		t.Fatal(out)
	}
}

func TestQueryPageContractLargeDirectVerbatim(t *testing.T) {
	st := queryEntryBoard()
	body := " \t\r\n" + strings.Repeat("界<&>\n", 20000) + "\n "
	st.Topics[0].Entries[3].Text = body
	st.Topics[0].Entries[2].Text = body
	for _, raw := range []string{`{"panel":"p1"}`, `{"entry":"e3"}`} {
		out := FormatQueryOutput(queryResult(t, st, raw))
		parts := strings.SplitN(out.Text, "\n", 2)
		if len(parts) != 2 || parts[1] != body || len(out.PrintedIDs) != 0 {
			t.Fatalf("%s changed direct bytes", raw)
		}
	}
}

func TestQueryPageContractMetadataCap(t *testing.T) {
	for _, panel := range []bool{false, true} {
		st := &State{Topics: []TopicDoc{{Name: "a"}}}
		for i := 1; i <= 8; i++ {
			e := Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, At: queryEntryTime, Text: strings.Repeat("x", 250)}
			if panel {
				e.Kind = EntryPanel
				e.PanelID = fmt.Sprintf("p%d", i)
				e.Recap = e.Text
			}
			st.Topics[0].Entries = append(st.Topics[0].Entries, e)
		}
		for _, selector := range []string{"", `,"entries":"all"`} {
			out := FormatQueryOutput(queryResult(t, st, `{"max_bytes":1024`+selector+`}`))
			if len(out.Text) > 1024 || len(out.PrintedIDs) != 0 {
				t.Fatal(out)
			}
			wantText(t, "metadata cap", out.Text, []string{"truncated: max_bytes=1024 reached", "whole with"}, []string{" [cut]"})
			locator := `entry: "e`
			if panel {
				locator = `panel: "p`
			}
			wantText(t, "locator", out.Text, []string{locator}, nil)
		}
	}
	for _, raw := range []string{`{"max_bytes":1024}`, `{"entries":"all","max_bytes":1024}`, `{"depth":"topics","max_bytes":1024}`} {
		st := &State{Topics: []TopicDoc{{Name: strings.Repeat("界", 2000)}}}
		out := FormatQueryOutput(queryResult(t, st, raw))
		if len(out.Text) > 1024 || !utf8.ValidString(out.Text) {
			t.Fatalf("header cap: %d", len(out.Text))
		}
		wantText(t, "header anti-stall", out.Text, []string{" [cut]\n", "header alone exceeds max_bytes=1024", "cut inside topic line"}, nil)
	}
}

// Topic plus text selects items and applies the open default, including
// hidden settled matches even when no open item matches.
func TestQueryPageContractTopicTextDefault(t *testing.T) {
	st := queryBoard(t)
	text := queryText(t, st, `{"topic":"a","text":"q","depth":"items"}`)
	wantText(t, "topic text settled matches", text,
		[]string{"omitted: 2 items not open (answered 1, assumed 1), shown by status or ids"},
		[]string{"e14 [system]", "e15 [system]"})
}

func TestQueryPageContractDefaults(t *testing.T) {
	st := queryBoard(t)
	for _, raw := range []string{`{"topic":"a","depth":"items"}`} {
		text := queryText(t, st, raw)
		wantText(t, raw, text, []string{"omitted: 2 items not open (answered 1, assumed 1), shown by status or ids"}, []string{"(02)", "(03)"})
	}
	wantText(t, "counts", queryText(t, st, `{"topic":"a","depth":"items"}`), []string{"items: open 1, answered 1, assumed 1", "(01)"}, nil)
	if r := queryResult(t, st, `{"topic":"a"}`); r.Mode != "discovery" {
		t.Fatalf("bare topic mode = %q", r.Mode)
	}
	for _, raw := range []string{`{"id":2}`, `{"ids":[2]}`, `{"text":"settled","depth":"items"}`, `{"topic":"a","text":"settled","status":"answered"}`} {
		wantText(t, raw, queryText(t, st, raw), []string{"(02) [answered]"}, nil)
	}
}

// Compare against the original greedy renderer, including the exact changing
// footer and fresh item quote dedupe on each candidate.
func TestQueryPageZeroHeadersMatchGreedyRenderer(t *testing.T) {
	r := QueryResult{Depth: DepthFull, Limit: 20, Total: 2}
	for i := 0; i < 12; i++ {
		r.Topics = append(r.Topics, QueryTopic{Label: fmt.Sprintf("zero-%d", i), Body: strings.Repeat("界", 10+i*7)})
		if i == 4 || i == 8 {
			r.Topics = append(r.Topics, QueryTopic{Label: "items", Items: []Item{{ID: i, Status: StatusOpen, Title: "title", AnswerQuote: "shared quote"}}})
		}
	}
	notice := func(cut int) string {
		if cut == 0 {
			return ""
		}
		return plural(cut, "topic") + ` without matching items cut, listed by depth: "topics"`
	}
	render := func(zeros map[int]bool, cut int) QueryOutput {
		parts := itemQueryParts(r, nil, zeros)
		text := queryPartsText(parts) + queryFooter(r, 2, notice(cut))
		return QueryOutput{Text: text, PrintedIDs: queryPrintedIDs(parts, len(text))}
	}
	for budget := 1024; budget <= 5000; budget++ {
		r.MaxBytes = budget
		want := render(nil, 0)
		if full := len(want.Text); full > budget {
			zeros := map[int]bool{}
			cut := 12
			if len(render(zeros, cut).Text) > budget {
				t.Fatal("fixture item page does not fit")
			}
			for i, topic := range r.Topics {
				if len(topic.Items) > 0 {
					continue
				}
				zeros[i] = true
				if len(render(zeros, cut-1).Text) <= budget {
					cut--
				} else {
					delete(zeros, i)
				}
			}
			want = render(zeros, cut)
			want.FullBytes = full
		}
		got := FormatQueryOutput(r)
		if !reflect.DeepEqual(got, want) || len(got.Text) > budget || !utf8.ValidString(got.Text) {
			t.Fatalf("budget %d: got %#v want %#v", budget, got, want)
		}
	}
}

// Compare exact greedy bytes, including a large rejected header before smaller
// headers and changing footer digit counts.
func TestQueryPageOnlyHeadersMatchGreedyRenderer(t *testing.T) {
	for _, depth := range []string{DepthTopics, DepthFull} {
		r := QueryResult{Depth: depth}
		for i := 0; i < 24; i++ {
			body := strings.Repeat("界", 5+i%4*17)
			if i == 2 {
				body = strings.Repeat("界", 2000)
			}
			r.Topics = append(r.Topics, QueryTopic{Label: fmt.Sprintf("topic-%02d", i), Body: body})
		}
		notice := func(cut int) string {
			if cut == 0 {
				return ""
			}
			if depth == DepthTopics {
				return plural(cut, "topic") + " cut; narrow with topic"
			}
			return plural(cut, "topic") + ` cut, listed by depth: "topics"`
		}
		for budget := 1024; budget <= 4096; budget++ {
			r.MaxBytes = budget
			var kept []queryPart
			count := 0
			for _, topic := range r.Topics {
				trial := append(append([]queryPart(nil), kept...), queryHeaderParts(r, topic, true)...)
				if len(queryPartsText(trial))+len(queryFooter(r, 0, notice(len(r.Topics)-count-1))) <= budget {
					kept = trial
					count++
				}
			}
			want := queryPartsText(kept) + queryFooter(r, 0, notice(len(r.Topics)-count))
			got := FormatQueryOutput(r)
			if got.Text != want || len(got.PrintedIDs) != 0 || len(got.Text) > budget || !utf8.ValidString(got.Text) {
				t.Fatalf("depth %s budget %d: got %#v want %q", depth, budget, got, want)
			}
		}
	}
}
