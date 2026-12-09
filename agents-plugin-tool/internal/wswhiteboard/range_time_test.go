package wswhiteboard

import (
	"bytes"
	"regexp"
	"strings"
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

// The supported legacy prefix has no creation event; its gap must stay undated.
func undatedRangeMarkup(t *testing.T) string {
	t.Helper()
	state := &State{Items: []Item{{ID: 1, Topic: "legacy", Class: ClassTechnical, Title: "legacy answer", Status: StatusAnswered, Answer: "ok"}}, Topics: []TopicDoc{{Name: "legacy"}}}
	view := BuildView(state, ViewInput{Layout: LayoutFull, Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := &pageData{tmpl: assets.templateFor("en")}
	page.Lang = "en"
	var fold bytes.Buffer
	row := StreamRow{Systems: []EntryView{{Entry: Entry{ID: "e101", Kind: EntrySystem, Text: "undated imported event"}}}}
	if err := page.tmpl.ExecuteTemplate(&fold, "logrow", page.RowOf(row)); err != nil {
		t.Fatal(err)
	}
	return string(regions.Board) + fold.String()
}

func TestRangeUndatedRenderKeepsMissingEndpoints(t *testing.T) {
	out := undatedRangeMarkup(t)
	ranges := regexp.MustCompile(`<span class="[^"]*wb-range-at"[^>]*>[^<]*</span>`).FindAllString(out, -1)
	if len(ranges) != 2 {
		t.Fatalf("want legacy gap and imported fold, got %d: %s", len(ranges), out)
	}
	for _, span := range ranges {
		for _, attr := range []string{"data-from-at=", "data-to-at=", "title="} {
			if strings.Contains(span, attr) {
				t.Fatalf("undated range has %s: %s", attr, span)
			}
		}
	}
}

func TestClockNonPositiveRenderKeepsFallback(t *testing.T) {
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, ms := range []int64{0, -1} {
		var out bytes.Buffer
		if err := assets.templateFor("en").ExecuteTemplate(&out, "clock", clockView{Ms: ms, Clock: "unknown"}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "data-at=") {
			t.Fatalf("non-positive clock has live timestamp: %s", out.String())
		}
	}
}
