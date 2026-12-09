package wswhiteboard

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"time"
)

// timestampClock projects recorded timestamps without inventing a missing time.
func timestampClock(at string, loc *time.Location) *clockView {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil
	}
	if loc == nil {
		loc = time.Local
	}
	return &clockView{At: at, Ms: t.UnixMilli(), Stamp: t.In(loc).Format("2006-01-02 15:04"), Clock: t.In(loc).Format("15:04")}
}

func timedItemView(item Item, loc *time.Location) ItemView {
	v := itemView(item)
	v.AnswerClock = timestampClock(item.AnsweredAt, loc)
	v.ReaskClock = timestampClock(item.ReaskedAt, loc)
	return v
}

func (d itemData) HistoryAnswerClock() *clockView {
	if d.HistoryAnswerTime() == "" {
		return nil
	}
	return d.AnswerClock
}

func (e EntryView) VersionRef() VersionRef {
	return VersionRef{ID: e.ID, Version: e.Version, Clock: e.Clock, At: e.At, Ms: e.Ms, Stamp: e.Stamp}
}

func (p *pageData) VersionHTML(r VersionRef) template.HTML {
	var out bytes.Buffer
	out.WriteString(fmt.Sprintf("v%d", r.Version))
	if r.Clock != "" {
		out.WriteString(" · ")
		if err := p.tmpl.ExecuteTemplate(&out, "clock", clockView{At: r.At, Ms: r.Ms, Stamp: r.Stamp, Clock: r.Clock}); err != nil {
			return template.HTML(template.HTMLEscapeString(r.Label()))
		}
	}
	return template.HTML(out.String())
}

// Escape translated prose before inserting only our clock markup.
func (p *pageData) VersionText(translated string, r VersionRef) template.HTML {
	const marker = "WB_VERSION_CLOCK"
	prose := template.HTMLEscapeString(translated)
	return template.HTML(strings.ReplaceAll(prose, marker, string(p.VersionHTML(r))))
}
