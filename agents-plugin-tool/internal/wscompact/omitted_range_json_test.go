package wscompact

import (
	"encoding/json"
	"reflect"
	"testing"
)

// OmittedRange persists with snake_case keys (cut_link.omitted) and
// round-trips unchanged.
func TestOmittedRangeJSONKeys(t *testing.T) {
	r := OmittedRange{
		FirstID: "ev-001", LastID: "ring-005", FirstSource: FlatSourceAudit, LastSource: FlatSourceRing,
		FirstAt: fixedFlatTime(1), LastAt: fixedFlatTime(5), Count: 7,
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"first_id": "ev-001", "last_id": "ring-005", "first_source": FlatSourceAudit, "last_source": FlatSourceRing,
		"first_at": "2026-12-13T12:00:01Z", "last_at": "2026-12-13T12:00:05Z", "count": float64(7),
	}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("OmittedRange JSON = %s", raw)
	}
	var back OmittedRange
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, r) {
		t.Fatalf("round trip = %+v, want %+v", back, r)
	}
}
