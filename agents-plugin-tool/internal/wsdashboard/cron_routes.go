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

// CronSummaryService is an optional extension of CronService: memory-only
// counts of active schedules for the session rail. SummaryGen is a strictly
// monotonic generation that grows whenever a schedule is added or removed
// (wscron.Scheduler.SummaryGen) and not on fires, retries or inbox drains.
type CronSummaryService interface {
	Summaries() map[string]wscron.OwnerSummary
	SummaryGen() uint64
}

// cronState is the bound CronService and the per-lead revisions a page
// stream compares. Every revision is a value of one daemon-wide counter, so
// none ever repeats. Binding a service takes the next value as the bind
// epoch: every lead's revision until its first change, whatever the service
// already held (schedules loaded from the store at start included). Each
// change then takes the next value for that lead, including the change that
// empties its schedules, so a stream that sent any earlier revision always
// sees a different one. The map holds one entry per lead whose schedules
// changed since the bind; "0" is never a bound revision. railGen is the
// CronSummaryService.SummaryGen the session rail was last woken for, so
// notifications that add or remove no schedule (fires, inbox drains, one-shot
// retries) skip rail rebuilds. A generation, unlike a count comparison, cannot
// be fooled by counts going A -> B -> A while a render observed B.
type cronState struct {
	svc     atomic.Pointer[CronService]
	mu      sync.Mutex
	seq     uint64
	epoch   uint64
	revs    map[string]uint64
	railGen uint64
}

// SetCron binds the scheduled prompts' service; before it the routes answer
// unavailable and no stream sends the cron event. Binding starts a new epoch,
// wakes the session rail so schedules loaded at start become visible, and wakes
// the open page streams so they send the lead's revision and the pages read the
// bound service's schedules. Register the change observer (CronChanged) before
// binding: a change between the two is then covered by the epoch, and every
// later one by its own revision. Binding records the service's SummaryGen as
// the generation this wake covers, so the schedules already held render now
// and any later add or removal (a boot-loaded schedule's included) moves past
// it and wakes the rail again.
func (d *Daemon) SetCron(svc CronService) {
	d.cron.mu.Lock()
	d.cron.seq++
	d.cron.epoch = d.cron.seq
	d.cron.revs = nil
	d.cron.railGen = 0
	if summary, ok := svc.(CronSummaryService); ok {
		// Memory only; lock order d.cron.mu -> scheduler s.mu as in CronChanged.
		d.cron.railGen = summary.SummaryGen()
	}
	if svc == nil {
		d.cron.svc.Store(nil)
	} else {
		d.cron.svc.Store(&svc)
	}
	d.cron.mu.Unlock()
	if d.broker != nil {
		d.broker.wake(railListRepoKey)
		d.broker.signalAll()
	}
}

// CronChanged records a change to lead owner's schedules, wakes the session
// rail only when a schedule was added or removed since the rail's last cron
// wake (CronSummaryService.SummaryGen moved past railGen; conservatively
// always when no CronSummaryService is bound), and always wakes the open
// page streams: each
// compares its lead's revision with the one it last sent and sends the opaque
// "cron" event when it differs. It is the scheduler's change observer
// (wscron.Scheduler.SetOnChange): called with no scheduler lock held, it reads
// one generation counter from memory and never blocks. Every add or removal
// is followed by its own notification, which reads a generation at least as
// new as that change, so no change is left without a wake after it. Lock order
// d.cron.mu -> scheduler s.mu is safe because the scheduler never invokes the
// observer with s.mu held. Safe from any goroutine; concurrent changes each
// take their own revision and serialize generation comparisons.
func (d *Daemon) CronChanged(owner string) {
	if owner == "" {
		return
	}
	d.cron.mu.Lock()
	d.cron.seq++
	if d.cron.revs == nil {
		d.cron.revs = map[string]uint64{}
	}
	d.cron.revs[owner] = d.cron.seq
	wakeRail := true
	if p := d.cron.svc.Load(); p != nil {
		if summary, ok := (*p).(CronSummaryService); ok {
			gen := summary.SummaryGen()
			wakeRail = gen != d.cron.railGen
			d.cron.railGen = gen
		}
	}
	d.cron.mu.Unlock()
	if d.broker != nil {
		if wakeRail {
			d.broker.wake(railListRepoKey)
		}
		d.broker.signalAll()
	}
}

// cronSummaries snapshots active schedule counts per owner from memory, or
// returns nil when no service is bound or it does not implement
// CronSummaryService.
func (d *Daemon) cronSummaries() map[string]wscron.OwnerSummary {
	if d == nil {
		return nil
	}
	p := d.cron.svc.Load()
	if p == nil {
		return nil
	}
	summary, ok := (*p).(CronSummaryService)
	if !ok {
		return nil
	}
	return summary.Summaries()
}

// cronRev is the opaque revision a localhost session stream sends, or ""
// when there is none to send (no service bound, or no session).
func (d *Daemon) cronRev(replyID string) string {
	if replyID == "" || d.cron.svc.Load() == nil {
		return ""
	}
	d.cron.mu.Lock()
	rev, ok := d.cron.revs[replyID]
	if !ok {
		rev = d.cron.epoch
	}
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
