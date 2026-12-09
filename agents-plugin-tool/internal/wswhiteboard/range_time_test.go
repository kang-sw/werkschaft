package wswhiteboard

import (
	"testing"
	"time"
)

func TestRangeTimeExactHover(t *testing.T) {
	loc := time.FixedZone("reader", 9*60*60)
	for _, tc := range []struct{ from, to, want string }{
		{"2026-12-08T03:00:00Z", "2026-12-08T04:00:00Z", "2026-12-08 12:00 – 13:00"},
		{"2026-12-08T14:00:00Z", "2026-12-08T16:00:00Z", "2026-12-08 23:00 – 2026-12-09 01:00"},
	} {
		got := rangeTime(tc.from, tc.to, loc)
		if got.Stamp != tc.want || got.FromMs == 0 || got.ToMs <= got.FromMs {
			t.Fatalf("rangeTime = %+v, want %q", got, tc.want)
		}
	}
	if got := rangeTime("", "bad", loc); got != (rangeTimeView{}) {
		t.Fatalf("invalid range = %+v", got)
	}
}
