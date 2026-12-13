// cron_routes.go is the dashboard side of a hosted lead's scheduled prompts
// (ws/cron): the composer's cron capsule lists them and deletes one, behind
// the same localhost-only composer gate as the user commands. Schedule bodies
// and prompts are served by these routes only; a page stream carries an
// opaque per-lead revision and nothing else.
package wsdashboard

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscron"
)

// CronService is the dashboard's narrow dependency on the daemon's scheduled
// prompts, bound by the command layer. Reads are memory only.
type CronService interface {
	// List is the lead's schedules (any order; the route sorts them).
	List(replyID string) ([]wscron.DashboardInfo, error)
	// Delete removes the lead's schedule id: wscron.ErrUnknownSchedule when
	// the lead holds no schedule with that id.
	Delete(replyID, id string) error
}

// cronState is the bound CronService and the per-lead revisions a page
// stream compares. A lead's revision is a value of one daemon-wide counter
// taken at its last change, so it never repeats; a lead whose schedules are
// all gone drops its entry (revision "0", which only ever means "none").
type cronState struct {
	svc  atomic.Pointer[CronService]
	mu   sync.Mutex
	seq  uint64
	revs map[string]uint64
}

// SetCron binds the scheduled prompts' service; before it the routes answer
// unavailable and no stream sends the cron event. Binding wakes the open
// page streams so they send the lead's first revision.
func (d *Daemon) SetCron(svc CronService) {
	if svc == nil {
		d.cron.svc.Store(nil)
	} else {
		d.cron.svc.Store(&svc)
	}
	if d.broker != nil {
		d.broker.signalAll()
	}
}

// CronChanged records a change to lead owner's schedules and wakes the open
// page streams: each compares its lead's revision with the one it last sent
// and sends the opaque "cron" event when it differs. It is the scheduler's
// change observer (wscron.Scheduler.SetOnChange): called with no scheduler
// lock held, it never blocks. Safe from any goroutine.
func (d *Daemon) CronChanged(owner string) {
	if owner == "" {
		return
	}
	empty := false
	if p := d.cron.svc.Load(); p != nil {
		jobs, err := (*p).List(owner)
		empty = err == nil && len(jobs) == 0
	}
	d.cron.mu.Lock()
	d.cron.seq++
	if empty {
		delete(d.cron.revs, owner)
	} else {
		if d.cron.revs == nil {
			d.cron.revs = map[string]uint64{}
		}
		d.cron.revs[owner] = d.cron.seq
	}
	d.cron.mu.Unlock()
	if d.broker != nil {
		d.broker.signalAll()
	}
}

// cronRev is the opaque revision a localhost session stream sends, or ""
// when there is none to send (no service bound, or no session).
func (d *Daemon) cronRev(replyID string) string {
	if replyID == "" || d.cron.svc.Load() == nil {
		return ""
	}
	d.cron.mu.Lock()
	rev := d.cron.revs[replyID]
	d.cron.mu.Unlock()
	return strconv.FormatUint(rev, 10)
}

// cronJob is one schedule in GET /s/<reply-id>/cron.
type cronJob struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Expr      string `json:"expr"`
	TZ        string `json:"tz"`
	At        string `json:"at"`
	Once      bool   `json:"once"`
	NextAt    string `json:"next_at"`
	LastAt    string `json:"last_at"`
	CreatedAt string `json:"created_at"`
	Prompt    string `json:"prompt"`
	Pending   bool   `json:"pending"`
	Dropped   int    `json:"dropped"`
}

type cronList struct {
	Rev  string    `json:"rev"`
	Jobs []cronJob `json:"jobs"`
}

type cronDeleted struct {
	OK  bool   `json:"ok"`
	Rev string `json:"rev"`
}

// handleCron serves GET /s/<reply-id>/cron and
// POST /s/<reply-id>/cron/<id>/delete.
func (d *Daemon) handleCron(w http.ResponseWriter, r *http.Request, replyID, rest string) {
	_, _, write, ok := d.composerGateMethod(w, r, replyID, false)
	if !ok {
		return
	}
	p := d.cron.svc.Load()
	if p == nil {
		http.Error(w, "scheduled prompts are unavailable", http.StatusServiceUnavailable)
		return
	}
	svc := *p
	rest = strings.TrimPrefix(rest, "/")
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case rest == "" && !write:
		d.cronList(w, svc, replyID)
	case write:
		id, action, _ := strings.Cut(rest, "/")
		if action != "delete" || !wscron.ValidID(id) {
			http.NotFound(w, r)
			return
		}
		switch err := svc.Delete(replyID, id); {
		case err == nil:
			writeJSON(w, http.StatusOK, cronDeleted{OK: true, Rev: d.cronRev(replyID)})
		case errors.Is(err, wscron.ErrUnknownSchedule):
			http.Error(w, "unknown schedule", http.StatusNotFound)
		default:
			http.Error(w, "could not delete the schedule: "+err.Error(), http.StatusInternalServerError)
		}
	default:
		http.NotFound(w, r)
	}
}

// cronList answers the lead's schedules, soonest next fire first (none
// last), then by id. The revision is read before the list, so a change
// racing the read leaves the page a revision its stream will still move past.
func (d *Daemon) cronList(w http.ResponseWriter, svc CronService, replyID string) {
	rev := d.cronRev(replyID)
	infos, err := svc.List(replyID)
	if err != nil {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	type ranked struct {
		next time.Time
		job  cronJob
	}
	rows := make([]ranked, len(infos))
	for i, in := range infos {
		rows[i].job = cronJob{
			ID: in.ID, Name: in.Name, Expr: in.Expr, TZ: in.TZ, At: in.At, Once: in.Once,
			NextAt: in.NextAt, LastAt: in.LastAt, CreatedAt: in.CreatedAt, Prompt: in.Prompt,
			Pending: in.Pending, Dropped: in.Dropped,
		}
		if in.NextAt != "" {
			rows[i].next, _ = time.Parse(time.RFC3339, in.NextAt)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.next.IsZero() != b.next.IsZero() {
			return !a.next.IsZero()
		}
		if !a.next.Equal(b.next) {
			return a.next.Before(b.next)
		}
		return a.job.ID < b.job.ID
	})
	out := cronList{Rev: rev, Jobs: make([]cronJob, len(rows))}
	for i, row := range rows {
		out.Jobs[i] = row.job
	}
	writeJSON(w, http.StatusOK, out)
}
