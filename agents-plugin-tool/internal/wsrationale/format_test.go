package wsrationale

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestJSONLargePathRecords(t *testing.T) {
	var paths []string
	for i := 0; i < 708; i++ {
		paths = append(paths, fmt.Sprintf("internal/long-directory-name/component-%04d/implementation.go", i))
	}
	res := Result{}
	for i := 0; i < 30; i++ {
		res.Threads = append(res.Threads, Thread{Stem: fmt.Sprint(i), Records: []Record{{Kind: "commit", Hash: fmt.Sprintf("abcdef%02d", i), Paths: paths, Text: "decision"}}})
	}
	// Compact: no per-record paths; each thread carries a capped sample plus
	// total_paths, so 30 high-fanout threads fit the 32 KiB budget whole.
	for _, budget := range []int{32767, 1024, 512} {
		data := FormatJSONBounded(res, budget)
		var got jsonResult
		if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) == 0 || got.Truncated != (budget < 32767) {
			t.Fatalf("compact budget %d: %s", budget, data)
		}
		for _, th := range got.Threads {
			if len(th.Paths) > maxThreadPaths || (len(th.Paths) > 0 && th.TotalPaths != 708) {
				t.Fatalf("compact budget %d thread paths: %+v", budget, th)
			}
			for _, rec := range th.Records {
				if rec.Paths != nil || rec.Stems != nil {
					t.Fatalf("compact budget %d emitted record paths/stems: %s", budget, data)
				}
			}
		}
	}
	// Full: per-record paths are restored; one 708-path record outweighs every
	// budget, so the first unit is emitted with its fields clipped.
	res.detail = DetailFull
	for _, budget := range []int{32767, 1024, 512} {
		data := FormatJSONBounded(res, budget)
		var got jsonResult
		if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) != 1 || !got.Truncated || !strings.Contains(strings.Join(got.Omitted, ";"), "paths/stems clipped") {
			t.Fatalf("full budget %d: %s", budget, data)
		}
	}
	if len(res.Threads[0].Records[0].Paths) != 708 {
		t.Fatal("input mutated")
	}
}

func TestJSONCombinedPayloadFloor(t *testing.T) {
	huge := strings.Repeat("界\"", 10000)
	res := Result{Threads: []Thread{{Records: []Record{{Kind: "commit", Hash: "top", Paths: []string{huge}, Stems: []string{huge}, Text: huge}}}}}
	for budget := 0; budget <= 2048; budget++ {
		data := FormatJSONBounded(res, budget)
		if len(data) > budget || (budget > 0 && !json.Valid([]byte(data))) {
			t.Fatalf("budget %d: %q", budget, data)
		}
		if budget >= 512 {
			var got jsonResult
			if json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) == 0 || len(got.Threads[0].Records) == 0 {
				t.Fatalf("floor %d: %s", budget, data)
			}
		}
		if len(FormatTextBounded(res, budget)) > budget {
			t.Fatalf("text budget %d", budget)
		}
	}
}

func TestJSONMetadataFloorPreservesIdentityAndCounts(t *testing.T) {
	for _, tc := range []struct{ kind, hash, stem, section, pointer string }{
		{"commit", "abcdef", "", "", "abcdef"},
		{"ticket", "", "260701-feat-floor", "Decisions", "260701-feat-floor#Decisions"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			huge := strings.Repeat("x", 10000)
			res := Result{ScannedCommits: 100, Omitted: []string{huge}, Threads: []Thread{
				{Stem: tc.stem, Title: huge, Records: []Record{
					{Kind: tc.kind, Hash: tc.hash, Stem: tc.stem, Section: tc.section, Subject: huge, Date: huge, Text: "decision"},
					{Kind: "commit", Hash: "second", Text: "another decision"},
				}},
				{Records: []Record{{Kind: "commit", Hash: "third"}}},
			}}
			data := FormatJSONBounded(res, 512)
			var got jsonResult
			if len(data) > 512 || json.Unmarshal([]byte(data), &got) != nil {
				t.Fatalf("invalid budget: %s", data)
			}
			if !got.Truncated || got.ScannedCommits != 100 || len(got.Threads) != 1 || len(got.Threads[0].Records) != 1 {
				t.Fatalf("floor: %s", data)
			}
			if got.Threads[0].Records[0].Pointer != tc.pointer {
				t.Fatalf("pointer: %s", data)
			}
			if !strings.Contains(strings.Join(got.Omitted, ";"), "2 records omitted by byte budget") {
				t.Fatalf("accounting: %s", data)
			}
			if res.Threads[0].Records[0].Subject != huge || res.Omitted[0] != huge {
				t.Fatal("input mutated")
			}
		})
	}
}
