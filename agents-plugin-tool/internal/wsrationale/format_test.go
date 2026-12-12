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
		res.Threads = append(res.Threads, Thread{Stem: fmt.Sprint(i), Records: []Record{{Kind: "commit", Hash: "abcdef", Paths: paths, Text: "decision"}}})
	}
	for _, budget := range []int{32767, 1024, 512} {
		data := FormatJSONBounded(res, budget)
		var got jsonResult
		if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) == 0 || !got.Truncated || !strings.Contains(strings.Join(got.Omitted, ";"), "paths/stems clipped") {
			t.Fatalf("budget %d: %s", budget, data)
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
