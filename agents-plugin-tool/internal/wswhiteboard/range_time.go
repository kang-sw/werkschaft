package wswhiteboard

import (
	"strings"
	"time"
)

// rangeTimeView is display-only metadata for an exact range hover.
type rangeTimeView struct {
	FromMs, ToMs int64
	Stamp        string
}

func rangeTime(from, to string, loc *time.Location) rangeTimeView {
	if loc == nil {
		loc = time.Local
	}
	a, errA := time.Parse(time.RFC3339Nano, from)
	b, errB := time.Parse(time.RFC3339Nano, to)
	if errA != nil || errB != nil {
		return rangeTimeView{}
	}
	return rangeTimeView{FromMs: a.UnixMilli(), ToMs: b.UnixMilli(), Stamp: rangeStamp(a.In(loc).Format("2006-01-02 15:04"), b.In(loc).Format("2006-01-02 15:04"))}
}

func rangeStamp(from, to string) string {
	if from == "" || to == "" {
		return ""
	}
	if a, _, ok := strings.Cut(from, " "); ok && strings.HasPrefix(to, a+" ") {
		to = strings.TrimPrefix(to, a+" ")
	}
	return from + " – " + to
}

func (r StreamRow) RangeTime() rangeTimeView {
	entries := r.entries()
	if len(entries) == 0 {
		return rangeTimeView{}
	}
	a, b := entries[0], entries[len(entries)-1]
	return rangeTimeView{FromMs: a.Ms, ToMs: b.Ms, Stamp: rangeStamp(a.Stamp, b.Stamp)}
}
