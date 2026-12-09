package wswhiteboard

import (
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestTimestampClockProjection(t *testing.T) {
	loc := time.FixedZone("UTC+9", 9*60*60)
	c := timestampClock("2026-01-02T03:04:05.123Z", loc)
	if c == nil || c.Stamp != "2026-01-02 12:04" || c.Clock != "12:04" || c.Ms != 1767323045123 {
		t.Fatalf("clock = %+v", c)
	}
	if timestampClock("invalid", loc) != nil || timestampClock("", loc) != nil {
		t.Fatal("missing times must stay absent")
	}
}

func TestWhiteboardAdditionalTimestampTargets(t *testing.T) {
	st := &State{}
	mustApply(t, st, logXML("a", "recap"))
	mustApply(t, st, addXML(ClassTechnical, "a", "tech"))
	mustApply(t, st, panelXML("a", "first", "<p>first</p>"))
	mustApply(t, st, panelXML("a", "second", "<p>second</p>"))
	st.Items[0].ReaskedAt = "2026-01-02T03:04:05Z"
	// A converted settled item has no transition event and legitimately shows
	// its recorded answer time in its undated history disclosure. Keep the
	// created item open so its re-ask remains on the question/card paths.
	st.Items = append(st.Items, Item{ID: 2, Topic: "a", Class: ClassTechnical,
		Title: "legacy answer", Status: StatusAnswered, Answer: "ok",
		AnsweredAt: "2026-01-02T04:05:06Z"})
	v := BuildView(st, ViewInput{Layout: LayoutFull, Location: time.FixedZone("UTC+9", 9*60*60)})
	out := markup(render(t, v))
	wantAll(t, out, `title="2026-01-02 12:04" data-stamp="2026-01-02 12:04"`, `title="2026-01-02 13:05" data-stamp="2026-01-02 13:05"`)
	wantNone(t, out, `>2026-01-02T04:05:06Z</time>`)
	for _, topic := range v.Topics {
		if topic.UpdatedAt != "" && topic.UpdatedStamp == "" {
			t.Fatal("topic lacks exact hover stamp")
		}
	}
}

func TestVersionClockMarkupAndEscapedProse(t *testing.T) {
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	p := &pageData{tmpl: assets.templateFor("en")}
	p.Lang = "en"
	c := timestampClock("2026-01-02T03:04:05Z", time.UTC)
	r := VersionRef{ID: "p1", Version: 2, At: c.At, Ms: c.Ms, Stamp: c.Stamp, Clock: c.Clock}
	for _, key := range []string{"wb.panel.prev", "wb.panel.oldnote", "wb.panel.oldnote.latest", "wb.panel.diff.note"} {
		out := string(p.VersionText(wsi18n.T("en", key, "WB_VERSION_CLOCK"), r))
		wantAll(t, out, `v2 · <time class="entry-at"`, `title="2026-01-02 03:04"`, `data-at="1767323045000"`)
		if strings.Contains(out, "&lt;time") {
			t.Fatal("clock markup escaped")
		}
	}
	if got := string(p.VersionHTML(VersionRef{Version: 1})); got != "v1" {
		t.Fatalf("undated version = %s", got)
	}
}
