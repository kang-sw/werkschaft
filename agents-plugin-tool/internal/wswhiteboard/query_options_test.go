package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

// A positive MaxBytesCeiling (a ws/do inner query) replaces the 64 KiB cap:
// omitted max_bytes selects the ceiling, explicit values clamp to it, and
// FullBytes reports the uncapped size whenever the cap cut the output.
func TestQueryOptionsCeilingAdmissionAndFullBytes(t *testing.T) {
	const ceiling = 1 << 20
	st := pageContractBoard(20, false, strings.Repeat("r", 8000)) // ~160 KB at depth full
	query := func(t *testing.T, opts QueryOptions, extra string) (QueryResult, QueryOutput) {
		t.Helper()
		r, problems := QueryWithHoldsOptions(st, nil, queryPayload(t, `{"topic":"a","depth":"full"`+extra+`}`), opts)
		if len(problems) > 0 {
			t.Fatal(problems)
		}
		return r, FormatQueryOutput(r)
	}

	r, whole := query(t, QueryOptions{MaxBytesCeiling: ceiling}, "")
	if r.MaxBytes != ceiling || r.MaxBytesExplicit || whole.FullBytes != 0 || len(whole.Text) <= 128<<10 || strings.Contains(whole.Text, "truncated:") {
		t.Fatalf("omitted max_bytes under the ceiling: cap=%d explicit=%v full=%d len=%d", r.MaxBytes, r.MaxBytesExplicit, whole.FullBytes, len(whole.Text))
	}
	if strings.Count(whole.Text, strings.Repeat("r", 8000)) != 20 || len(whole.PrintedIDs) != 20 {
		t.Fatalf("lossless page lost items: %d printed", len(whole.PrintedIDs))
	}

	for _, tc := range []struct {
		value, want int
	}{{200000, 200000}, {8 << 20, ceiling}, {MinQueryMaxBytes, MinQueryMaxBytes}} {
		r, out := query(t, QueryOptions{MaxBytesCeiling: ceiling}, fmt.Sprintf(`,"max_bytes":%d`, tc.value))
		if r.MaxBytes != tc.want || !r.MaxBytesExplicit {
			t.Fatalf("max_bytes %d: cap=%d explicit=%v, want %d", tc.value, r.MaxBytes, r.MaxBytesExplicit, tc.want)
		}
		if cut := tc.want < len(whole.Text); (out.FullBytes != 0) != cut || cut && (out.FullBytes != len(whole.Text) || len(out.Text) > tc.want) {
			t.Fatalf("max_bytes %d: full=%d len=%d, whole=%d", tc.value, out.FullBytes, len(out.Text), len(whole.Text))
		}
	}
	if _, problems := QueryWithHoldsOptions(st, nil, queryPayload(t, `{"topic":"a","max_bytes":1023}`), QueryOptions{MaxBytesCeiling: ceiling}); len(problems) != 1 || problems[0] != "payload.max_bytes: must be at least 1024; got 1023" {
		t.Fatalf("minimum under a ceiling = %v", problems)
	}

	// A ceiling below the page reports the uncapped size; the anti-stall hint
	// names the ceiling as the largest max_bytes.
	_, small := query(t, QueryOptions{MaxBytesCeiling: 4096}, "")
	if small.FullBytes != len(whole.Text) || len(small.Text) > 4096 || !strings.Contains(small.Text, "(up to 4096)") {
		t.Fatalf("small ceiling: full=%d len=%d: %q", small.FullBytes, len(small.Text), small.Text)
	}

	// Without options the direct caps are unchanged.
	r, direct := query(t, QueryOptions{}, "")
	if r.MaxBytes != DefaultQueryMaxBytes || direct.FullBytes != len(whole.Text) || len(direct.Text) > DefaultQueryMaxBytes {
		t.Fatalf("direct: cap=%d full=%d len=%d", r.MaxBytes, direct.FullBytes, len(direct.Text))
	}
	if _, problems := Query(st, queryPayload(t, `{"topic":"a","max_bytes":65537}`)); len(problems) != 1 || !strings.Contains(problems[0], "between 1024 and 65536") {
		t.Fatalf("direct max_bytes bound = %v", problems)
	}
}

func TestQueryOptionsCeilingStreamFullBytes(t *testing.T) {
	topic := TopicDoc{Name: "a"}
	for n := 1; n <= 5; n++ {
		topic.Entries = append(topic.Entries, Entry{ID: fmt.Sprintf("e%d", n), Kind: EntryAgent, Text: strings.Repeat(fmt.Sprint(n), 40000), At: queryEntryTime})
	}
	st := &State{EntrySeq: 5, Topics: []TopicDoc{topic}}
	payload := queryPayload(t, `{"topic":"a","entries":"log"}`)

	r, problems := QueryWithHoldsOptions(st, nil, payload, QueryOptions{MaxBytesCeiling: 1 << 20})
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	whole := FormatQueryOutput(r)
	if whole.FullBytes != 0 || len(whole.Text) <= 200000 || strings.Contains(whole.Text, "truncated:") {
		t.Fatalf("stream under the ceiling: full=%d len=%d", whole.FullBytes, len(whole.Text))
	}
	r, _ = QueryWithHoldsOptions(st, nil, payload, QueryOptions{MaxBytesCeiling: 64 << 10})
	if cut := FormatQueryOutput(r); cut.FullBytes != len(whole.Text) || len(cut.Text) > 64<<10 {
		t.Fatalf("stream over the ceiling: full=%d len=%d, whole=%d", cut.FullBytes, len(cut.Text), len(whole.Text))
	}
}
