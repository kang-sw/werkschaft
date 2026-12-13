package wscron

import (
	"sort"
	"time"
)

// DashboardInfo is one schedule as the dashboard's localhost-only cron route
// shows it: List's fields plus whether it is a one-shot, when it was created
// and its prompt. The ws/cron tool keeps reporting Info, so its output does
// not grow with these.
type DashboardInfo struct {
	ID, Name, Expr, TZ, At string
	// Once marks a one-shot schedule (At set, Expr empty).
	Once bool
	// NextAt, LastAt, CreatedAt are RFC 3339 in the schedule's offset; NextAt
	// is empty while a one-shot's delivery is under way, LastAt before the
	// first fire.
	NextAt, LastAt, CreatedAt string
	Prompt                    string
	Pending                   bool
	Dropped                   int
}

// ValidID reports whether key has the form of a schedule id (cron-<hex>).
// No name has it (checkName refuses one), so Delete with such a key can
// only match by id.
func ValidID(key string) bool { return idShaped(key) }

// ListDashboard reports owner's schedules for the dashboard, soonest next
// fire first (a schedule with none last), then by id. It reads memory only.
func (s *Scheduler) ListDashboard(owner string) []DashboardInfo {
	type ranked struct {
		next time.Time
		info DashboardInfo
	}
	s.mu.Lock()
	mine := make([]ranked, 0, len(s.byOwner[owner]))
	for _, sch := range s.byOwner[owner] {
		info := DashboardInfo{
			ID: sch.id, Name: sch.name, TZ: sch.tz, Once: sch.once, Prompt: sch.prompt,
			Pending: sch.pending, Dropped: sch.dropped,
			CreatedAt: sch.created.In(sch.loc).Format(time.RFC3339),
		}
		if sch.once {
			info.At = sch.runAt.In(sch.loc).Format(time.RFC3339)
		} else {
			info.Expr = sch.expr.String()
		}
		if !sch.next.IsZero() {
			info.NextAt = sch.next.In(sch.loc).Format(time.RFC3339)
		}
		if !sch.last.IsZero() {
			info.LastAt = sch.last.In(sch.loc).Format(time.RFC3339)
		}
		mine = append(mine, ranked{next: sch.next, info: info})
	}
	s.mu.Unlock()
	sort.Slice(mine, func(i, j int) bool {
		a, b := mine[i], mine[j]
		if a.next.IsZero() != b.next.IsZero() {
			return !a.next.IsZero()
		}
		if !a.next.Equal(b.next) {
			return a.next.Before(b.next)
		}
		return a.info.ID < b.info.ID
	})
	out := make([]DashboardInfo, len(mine))
	for i, m := range mine {
		out[i] = m.info
	}
	return out
}
