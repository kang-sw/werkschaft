package wsagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	migrationJobActiveCap = 8
	migrationJobRecentCap = 32
	migrationJobLoadLimit = 50
)

var (
	errMigrationJobCanceled = errors.New("session migration job canceled")
	errMigrationJobShutdown = errors.New("session migration job interrupted by shutdown")
)

type sessionMigrationJob struct {
	r *Runner

	jobID            string
	sourceID         string
	targetID         string
	mode             wsdashboard.SessionMigrationMode
	targetRoot       string
	canonicalRoot    string
	label            string
	targetKey        string
	preallocatedKey  string
	forcedMechanical bool
	rehydrated       bool

	ctx       context.Context
	cancel    context.CancelFunc
	ready     chan struct{}
	readyOnce sync.Once

	opMu sync.Mutex
	mu   sync.Mutex

	admitting          bool
	started            bool
	phase              string
	terminal           bool
	canceled           bool
	fallback           bool
	restartResumeCount int
	sourceConv         *conv
	turnSnap           migrationTurnSnap
	continuity         migrationContinuity
	snapshot           *migrationSnapshot
}

func newSessionMigrationJob(r *Runner, sourceID string, mode wsdashboard.SessionMigrationMode, targetRoot string) *sessionMigrationJob {
	ctx, cancel := context.WithCancel(context.Background())
	return &sessionMigrationJob{
		r: r, jobID: newMigrationJobID(), sourceID: sourceID, mode: mode,
		targetRoot: targetRoot, ctx: ctx, cancel: cancel, ready: make(chan struct{}),
		admitting: true,
	}
}

func newMigrationJobID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "mig-" + hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("mig-%d", time.Now().UnixNano())
}

func (j *sessionMigrationJob) closeReady() {
	j.readyOnce.Do(func() { close(j.ready) })
}

func (j *sessionMigrationJob) releaseSnapshot() {
	j.mu.Lock()
	j.snapshot = nil
	j.mu.Unlock()
}

func (j *sessionMigrationJob) clearTerminalEvidenceLocked() {
	j.snapshot = nil
	j.continuity = migrationContinuity{}
}

func (j *sessionMigrationJob) isCanceled() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.canceled
}

func (j *sessionMigrationJob) isTerminal() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.terminal
}

func (j *sessionMigrationJob) view() wsdashboard.SessionMigrationView {
	j.mu.Lock()
	defer j.mu.Unlock()
	root := j.targetRoot
	if j.canonicalRoot != "" {
		root = j.canonicalRoot
	}
	return wsdashboard.SessionMigrationView{
		JobID: j.jobID, SourceReplyID: j.sourceID, ReplyID: j.targetID,
		Root: root, Label: j.label, Status: j.phase, Mode: j.mode, Fallback: j.fallback,
	}
}

// activeView returns the view only for a non-admitting, non-terminal job.
// Canceled/terminal jobs are never exposed as active rows even before the
// terminal projection removal runs.
func (j *sessionMigrationJob) activeView() (wsdashboard.SessionMigrationView, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.admitting || j.canceled || j.terminal || migrationPhaseTerminal(j.phase) {
		return wsdashboard.SessionMigrationView{}, false
	}
	root := j.targetRoot
	if j.canonicalRoot != "" {
		root = j.canonicalRoot
	}
	return wsdashboard.SessionMigrationView{
		JobID: j.jobID, SourceReplyID: j.sourceID, ReplyID: j.targetID,
		Root: root, Label: j.label, Status: j.phase, Mode: j.mode, Fallback: j.fallback,
	}, true
}

func migrationPhaseTerminal(phase string) bool {
	switch phase {
	case wsmeta.SessionMigrationPhaseCompleted, wsmeta.SessionMigrationPhaseFailed, wsmeta.SessionMigrationPhaseCanceled:
		return true
	}
	return false
}

func (j *sessionMigrationJob) checkActive() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.canceled {
		return errMigrationJobCanceled
	}
	if j.terminal {
		return errors.New("session migration job already terminal")
	}
	return nil
}

// validateMigrationRequest is shared by direct execution and async admission.
func (r *Runner) validateMigrationRequest(ctx context.Context, req wsdashboard.SessionMigrationRequest) (string, string, error) {
	if r == nil || r.opts.SessionMigration == nil {
		return "", "", errSessionMigrationDisabled
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if req.Mode != wsdashboard.MigrationClone && req.Mode != wsdashboard.MigrationMove {
		return "", "", badRequest("migration mode must be %q or %q; got %q", wsdashboard.MigrationClone, wsdashboard.MigrationMove, req.Mode)
	}
	targetRoot := req.TargetRoot
	if targetRoot == "" || !filepathIsAbsClean(targetRoot) {
		return "", "", badRequest("target_root must be an absolute, clean path; got %q", req.TargetRoot)
	}
	if info, err := statMigrationDir(targetRoot); err != nil || !info.IsDir() {
		return "", "", badRequest("target_root %q must be an existing directory", targetRoot)
	}
	sourceID := strings.TrimSpace(req.SourceReplyID)
	if sourceID == "" {
		return "", "", &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationUnknown}
	}
	return sourceID, targetRoot, nil
}

// SessionMigrationViews returns the bounded active job views plus the bounded
// recent terminal overlay from RAM only. It performs no store or filesystem
// I/O; startup explicitly warms metadata before views are served.
func (r *Runner) SessionMigrationViews() []wsdashboard.SessionMigrationView {
	if r == nil {
		return nil
	}
	r.migrationJobsMu.Lock()
	defer r.migrationJobsMu.Unlock()
	active := make([]wsdashboard.SessionMigrationView, 0, len(r.migrationJobs)+len(r.migrationLoadedActive))
	seen := make(map[string]bool, len(r.migrationJobs)+len(r.migrationLoadedActive))
	// Live jobs override any loaded metadata row for the same job id.
	for _, j := range r.migrationJobs {
		v, ok := j.activeView()
		if !ok {
			continue
		}
		active = append(active, v)
		seen[v.JobID] = true
	}
	for id, v := range r.migrationLoadedActive {
		if seen[id] || migrationPhaseTerminal(v.Status) {
			continue
		}
		active = append(active, v)
	}
	if len(active) > migrationJobActiveCap {
		active = active[:migrationJobActiveCap]
	}
	out := make([]wsdashboard.SessionMigrationView, 0, len(active)+len(r.migrationRecent))
	out = append(out, active...)
	out = append(out, r.migrationRecent...)
	if len(out) > migrationJobActiveCap+migrationJobRecentCap {
		out = out[:migrationJobActiveCap+migrationJobRecentCap]
	}
	return out
}

// WarmSessionMigrationViews explicitly loads the bounded active/recent job
// metadata projection once at startup. Render paths never call it.
func (r *Runner) WarmSessionMigrationViews(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.migrationViewsLoadMu.Lock()
	defer r.migrationViewsLoadMu.Unlock()
	r.migrationJobsMu.Lock()
	loaded := r.migrationViewsLoaded
	meta := r.meta
	r.migrationJobsMu.Unlock()
	if loaded || meta == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, migrationStartupTimeout)
		defer cancel()
	}
	active, err := meta.ActiveSessionMigrationJobs(ctx, migrationJobLoadLimit)
	if err != nil {
		return err
	}
	recent, err := meta.RecentSessionMigrationJobs(ctx, migrationJobRecentCap)
	if err != nil {
		return err
	}
	r.migrationJobsMu.Lock()
	defer r.migrationJobsMu.Unlock()
	if r.migrationViewsLoaded {
		return nil
	}
	if r.migrationLoadedActive == nil {
		r.migrationLoadedActive = map[string]wsdashboard.SessionMigrationView{}
	}
	for _, row := range active {
		if _, live := r.migrationJobs[row.JobID]; live {
			continue
		}
		r.migrationLoadedActive[row.JobID] = migrationViewFromRow(row)
	}
	for _, row := range recent {
		r.addRecentLocked(migrationViewFromRow(row))
	}
	r.migrationViewsLoaded = true
	return nil
}

// loadMigrationViews preserves the existing internal startup seam.
func (r *Runner) loadMigrationViews() {
	if r == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	if err := r.WarmSessionMigrationViews(ctx); err != nil && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent: warm session migration views: %v\n", err)
	}
}

func migrationViewFromRow(row wsmeta.SessionMigrationJob) wsdashboard.SessionMigrationView {
	return wsdashboard.SessionMigrationView{
		JobID: row.JobID, SourceReplyID: row.SourceReplyID, ReplyID: row.TargetReplyID,
		Root: row.TargetRoot, Label: row.Label, Status: row.Phase,
		Mode: wsdashboard.SessionMigrationMode(row.Mode), Fallback: row.Fallback,
		UpdatedAt: row.UpdatedAt,
	}
}

// SetSessionMigrationWake installs the daemon's rail invalidation callback.
func (r *Runner) SetSessionMigrationWake(wake func()) {
	if r == nil {
		return
	}
	r.migrationJobsMu.Lock()
	r.migrationWake = wake
	r.migrationJobsMu.Unlock()
}

func (r *Runner) migrationWakeFn() func() {
	r.migrationJobsMu.Lock()
	wake := r.migrationWake
	r.migrationJobsMu.Unlock()
	return wake
}

func (r *Runner) wakeMigrationViews() {
	if wake := r.migrationWakeFn(); wake != nil {
		wake()
	}
}

// markMigrationRowTerminalView moves a persisted job row out of the loaded
// active overlay and into the bounded recent terminal overlay. It is used by
// startup recovery, which settles rows without constructing a live job.
func (r *Runner) markMigrationRowTerminalView(row wsmeta.SessionMigrationJob, phase string, fallback bool) {
	v := migrationViewFromRow(row)
	v.Status = phase
	v.UpdatedAt = time.Now().UnixMilli()
	if fallback {
		v.Fallback = true
	}
	r.migrationJobsMu.Lock()
	if r.migrationLoadedActive != nil {
		delete(r.migrationLoadedActive, row.JobID)
	}
	r.addRecentLocked(v)
	r.migrationJobsMu.Unlock()
	r.wakeMigrationViews()
}

func (r *Runner) recordJobView(job *sessionMigrationJob, terminal bool) {
	v := job.view()
	if terminal && v.UpdatedAt == 0 {
		v.UpdatedAt = time.Now().UnixMilli()
	}
	r.migrationJobsMu.Lock()
	if r.migrationLoadedActive == nil {
		r.migrationLoadedActive = map[string]wsdashboard.SessionMigrationView{}
	}
	if terminal {
		if r.migrationJobs[job.jobID] == job {
			delete(r.migrationJobs, job.jobID)
		}
		if r.migrationJobsBySource[job.sourceID] == job {
			delete(r.migrationJobsBySource, job.sourceID)
		}
		if r.migrationJobs[job.jobID] == nil {
			delete(r.migrationLoadedActive, job.jobID)
		}
		r.addRecentLocked(v)
	} else if r.migrationJobs[job.jobID] == job {
		r.migrationLoadedActive[job.jobID] = v
	}
	r.migrationJobsMu.Unlock()
	r.wakeMigrationViews()
}

func (r *Runner) addRecentLocked(v wsdashboard.SessionMigrationView) {
	for i := range r.migrationRecent {
		if r.migrationRecent[i].JobID == v.JobID {
			r.migrationRecent = append(r.migrationRecent[:i], r.migrationRecent[i+1:]...)
			break
		}
	}
	r.migrationRecent = append([]wsdashboard.SessionMigrationView{v}, r.migrationRecent...)
	if len(r.migrationRecent) > migrationJobRecentCap {
		r.migrationRecent = r.migrationRecent[:migrationJobRecentCap]
	}
}

func (r *Runner) removePendingJob(job *sessionMigrationJob) {
	r.migrationJobsMu.Lock()
	if r.migrationJobs[job.jobID] == job {
		delete(r.migrationJobs, job.jobID)
	}
	if r.migrationJobsBySource[job.sourceID] == job {
		delete(r.migrationJobsBySource, job.sourceID)
	}
	r.migrationJobsMu.Unlock()
	job.closeReady()
}

// migrationInputGate is a bounded per-source gate. It serializes migration
// admission against in-flight source input without holding any lock across
// input I/O or callbacks, so a slow or reentrant write on one source cannot
// block another source.
type migrationInputGate struct {
	mu        sync.Mutex
	cond      *sync.Cond
	refs      int  // guarded by Runner.migrationInputMu
	inputs    int  // guarded by mu: registered input operations
	admitting bool // guarded by mu: admission owns the gate
}

func (r *Runner) acquireMigrationInputGate(id string) (*migrationInputGate, func()) {
	r.migrationInputMu.Lock()
	if r.migrationInputGates == nil {
		r.migrationInputGates = map[string]*migrationInputGate{}
	}
	g := r.migrationInputGates[id]
	if g == nil {
		g = &migrationInputGate{}
		g.cond = sync.NewCond(&g.mu)
		r.migrationInputGates[id] = g
	}
	g.refs++
	r.migrationInputMu.Unlock()
	var once sync.Once
	return g, func() {
		once.Do(func() {
			r.migrationInputMu.Lock()
			g.refs--
			if g.refs == 0 && r.migrationInputGates[id] == g {
				delete(r.migrationInputGates, id)
			}
			r.migrationInputMu.Unlock()
		})
	}
}

// lockMigrationInputAdmission acquires the source's gate exclusively after
// all registered inputs finish. The returned release unlocks g.mu and drops
// the gate reference.
func (r *Runner) lockMigrationInputAdmission(id string) (*migrationInputGate, func()) {
	g, releaseRef := r.acquireMigrationInputGate(id)
	g.mu.Lock()
	for g.admitting {
		g.cond.Wait()
	}
	g.admitting = true
	for g.inputs > 0 {
		g.cond.Wait()
	}
	var once sync.Once
	return g, func() {
		once.Do(func() {
			g.admitting = false
			g.cond.Broadcast()
			g.mu.Unlock()
			releaseRef()
		})
	}
}

func (r *Runner) beginSessionMigrationOwned(id string, hold bool, job *sessionMigrationJob) (*conv, bool) {
	c, ok := r.beginSessionMigrationHolding(id, hold)
	if !ok {
		return nil, false
	}
	r.mu.Lock()
	if _, still := r.migrating[id]; !still {
		r.mu.Unlock()
		return nil, false
	}
	if r.migrationReservationOwners == nil {
		r.migrationReservationOwners = map[string]*sessionMigrationJob{}
	}
	r.migrationReservationOwners[id] = job
	r.mu.Unlock()
	return c, true
}

// releaseJobSourceOwned releases the source migration hold and reservation only
// while job still owns the reservation. Late cleanup from an older job can
// never release a newer job's reservation or clear its hold.
func (r *Runner) releaseJobSourceOwned(job *sessionMigrationJob, releaseHold bool) bool {
	if job == nil {
		return false
	}
	id := job.sourceID
	job.mu.Lock()
	c := job.sourceConv
	job.sourceConv = nil
	job.mu.Unlock()
	r.mu.Lock()
	if r.migrationReservationOwners[id] != job {
		r.mu.Unlock()
		return false
	}
	if c == nil && releaseHold {
		// Startup may cancel the job between actor construction and source
		// binding; the reservation owner still proves the hold belongs to it.
		c = r.convs[id]
	}
	if c != nil && releaseHold {
		c.releaseMigrationHold()
	}
	delete(r.migrationReservationOwners, id)
	delete(r.migrating, id)
	r.mu.Unlock()
	r.forgetMigrationReplaySettled(c)
	return true
}

// enterMigrationInput registers one source input operation and serializes it
// against migration admission/cancellation. It never holds the gate lock
// across I/O or callbacks. A pending Move admission is awaited; an active Move
// is durably canceled before the input is admitted.
func (r *Runner) enterMigrationInput(id string) (func(), error) {
	g, releaseRef := r.acquireMigrationInputGate(id)
	g.mu.Lock()
	for g.admitting {
		g.cond.Wait()
	}
	g.inputs++
	g.mu.Unlock()
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			g.mu.Lock()
			g.inputs--
			if g.inputs == 0 {
				g.cond.Broadcast()
			}
			g.mu.Unlock()
			releaseRef()
		})
	}
	for {
		r.migrationJobsMu.Lock()
		job := r.migrationJobsBySource[id]
		r.migrationJobsMu.Unlock()
		if job == nil || job.mode != wsdashboard.MigrationMove {
			return release, nil
		}
		job.mu.Lock()
		admitting := job.admitting
		ready := job.ready
		job.mu.Unlock()
		if admitting {
			<-ready
			continue
		}
		// Active Move preparation: durable cancel fence first, then release
		// the source hold/reservation, all before admitting this input.
		if err := r.cancelSessionMigrationJob(job, "source input"); err != nil {
			release()
			return nil, err
		}
		r.migrationJobsMu.Lock()
		still := r.migrationJobsBySource[id] == job
		r.migrationJobsMu.Unlock()
		if still {
			// Cancellation could not win because publication/recovery owns
			// the source; refuse input instead of admitting it under a fence.
			release()
			return nil, conflict("session is unavailable during migration or recovery")
		}
		// inputs is still registered, so no new admission can start before
		// this input finishes; loop once to verify the source is clear.
	}
}

// AdmitSessionMigration performs synchronous preflight and frozen snapshot
// capture, persists a preparing job, and starts the daemon-owned background
// fold/publication. The destination key/reply-id is pre-allocated before
// returning.
func (r *Runner) AdmitSessionMigration(ctx context.Context, req wsdashboard.SessionMigrationRequest) (wsdashboard.SessionMigrationResult, error) {
	sourceID, targetRoot, err := r.validateMigrationRequest(ctx, req)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	if r.meta == nil {
		return wsdashboard.SessionMigrationResult{}, errors.New("session migration jobs require the durable metadata store")
	}
	if r.opts.LeadKeys == nil {
		return wsdashboard.SessionMigrationResult{}, badRequest("session migration requires a lead key store")
	}
	isMove := req.Mode == wsdashboard.MigrationMove
	job := newSessionMigrationJob(r, sourceID, req.Mode, targetRoot)

	_, releaseAdmission := r.lockMigrationInputAdmission(sourceID)
	gateHeld := true
	releaseGate := func() {
		if gateHeld {
			gateHeld = false
			releaseAdmission()
		}
	}
	defer releaseGate()
	if r.stopping.Load() {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	heldSrc, reserved := r.beginSessionMigrationOwned(sourceID, isMove, job)
	if !reserved {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	job.mu.Lock()
	job.sourceConv = heldSrc
	job.mu.Unlock()

	admitted := false
	wgAdded := false
	defer func() {
		if admitted {
			return
		}
		r.releaseJobSourceOwned(job, true)
		job.mu.Lock()
		job.clearTerminalEvidenceLocked()
		job.mu.Unlock()
		r.removePendingJob(job)
		if wgAdded {
			r.migrationJobWG.Done()
		}
	}()

	r.migrationJobsMu.Lock()
	if r.migrationJobsShutdown || len(r.migrationJobs) >= migrationJobActiveCap {
		count := len(r.migrationJobs)
		r.migrationJobsMu.Unlock()
		releaseGate()
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition, Count: count}},
		}
	}
	if r.migrationJobs == nil {
		r.migrationJobs = map[string]*sessionMigrationJob{}
	}
	if r.migrationJobsBySource == nil {
		r.migrationJobsBySource = map[string]*sessionMigrationJob{}
	}
	r.migrationJobs[job.jobID] = job
	r.migrationJobsBySource[sourceID] = job
	r.migrationJobWG.Add(1)
	wgAdded = true
	r.migrationJobsMu.Unlock()
	releaseGate()

	var baseline migrationTurnSnap
	readiness, err := r.evaluateMigrationReadiness(ctx, sourceID, true, &baseline)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	if !readiness.Eligible {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Ineligible: readiness.Ineligible}
	}
	if isMove && r.sameMigrationRoot(readiness.SourceRoot, targetRoot) {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root %q must differ from source root", targetRoot)
	}
	switch req.Mode {
	case wsdashboard.MigrationClone:
		if !readiness.CloneReady {
			return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Blockers: readiness.CloneBlockers}
		}
	case wsdashboard.MigrationMove:
		if !readiness.MoveReady {
			return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Blockers: readiness.MoveBlockers}
		}
	}
	srcConv := r.resident(sourceID)
	if srcConv == nil {
		return wsdashboard.SessionMigrationResult{}, r.closedMigrationRefusal(sourceID)
	}
	if isMove && srcConv != heldSrc {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	srcRec := srcConv.record()
	if isMove && r.sameMigrationRoot(srcRec.Root, targetRoot) {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root %q must differ from source root", targetRoot)
	}
	frozen, turnSnap, err := srcConv.freezeMigration(ctx, &baseline)
	if err != nil {
		if errors.Is(err, errClosed) {
			return wsdashboard.SessionMigrationResult{}, r.closedMigrationRefusal(sourceID)
		}
		return wsdashboard.SessionMigrationResult{}, err
	}
	if !isMove {
		if err := srcConv.recheckCloneSnapshot(turnSnap); err != nil {
			return wsdashboard.SessionMigrationResult{}, err
		}
	}
	var continuity migrationContinuity
	var continuityRaw []byte
	if isMove {
		continuity, continuityRaw, err = r.captureMigrationContinuity(srcConv)
		if err != nil {
			return wsdashboard.SessionMigrationResult{}, err
		}
	}
	canonicalRoot, err := r.opts.LeadKeys.LeadRoot(targetRoot)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, badRequest("a lead session needs a git worktree or a plain folder: %v", err)
	}
	preKey, targetID, err := r.mintMigrationDestination(canonicalRoot)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	snapshotRaw, err := frozen.marshal()
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	srcLabel := readiness.Label
	if srcLabel == "" {
		srcLabel = r.leadLabelOf(srcRec)
	}

	// The big snapshot write runs outside migrationJobsMu so rail views and
	// other sources are never blocked behind SQLite/WAL I/O.
	r.migrationJobsMu.Lock()
	shutting := r.migrationJobsShutdown || r.stopping.Load()
	r.migrationJobsMu.Unlock()
	if shutting {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	err = r.meta.CreateSessionMigrationJob(context.Background(), wsmeta.SessionMigrationJob{
		JobID: job.jobID, SourceReplyID: sourceID, TargetReplyID: targetID,
		Mode: string(req.Mode), TargetRoot: targetRoot, Phase: wsmeta.SessionMigrationPhasePreparing,
		Label: srcLabel, TargetKey: preKey, Snapshot: snapshotRaw, Continuity: continuityRaw,
	})
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	snapshotRaw = nil
	continuityRaw = nil
	job.mu.Lock()
	job.targetID = targetID
	job.canonicalRoot = canonicalRoot
	job.label = srcLabel
	job.targetKey = preKey
	job.preallocatedKey = preKey
	job.phase = wsmeta.SessionMigrationPhasePreparing
	job.sourceConv = srcConv
	job.turnSnap = turnSnap
	job.continuity = continuity
	job.snapshot = frozen
	job.admitting = false
	job.mu.Unlock()
	admitted = true
	job.closeReady()
	r.recordJobView(job, false)
	go func() {
		defer r.migrationJobWG.Done()
		r.runSessionMigrationJob(job)
	}()
	return wsdashboard.SessionMigrationResult{
		ReplyID: targetID, Mode: req.Mode, Root: canonicalRoot,
		SourceRetired: false, JobID: job.jobID, Status: wsdashboard.MigrationPreparing,
	}, nil
}

func (r *Runner) mintMigrationDestination(canonicalRoot string) (string, string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		// A migration destination lead runs at its canonical root: no
		// distinct launch cwd exists to record (empty is fail-open).
		key, err := mintLeadWithLaunchCwd(r.opts.LeadKeys, canonicalRoot, "")
		if err != nil {
			return "", "", fmt.Errorf("mint the lead session key: %w", err)
		}
		if key == "" {
			continue
		}
		id := wsmailboxReplyID(key)
		if id == "" || !wsdashboard.ValidReplyID(id) {
			continue
		}
		if r.migrationDestinationCollision(id) {
			continue
		}
		return key, id, nil
	}
	return "", "", errors.New("could not mint a collision-free destination reply-id")
}

func (r *Runner) migrationDestinationCollision(id string) bool {
	r.mu.Lock()
	_, resident := r.convs[id]
	_, closed := r.closedRecordLocked(id)
	_, parked := r.parked[id]
	_, migrating := r.migrating[id]
	closing := r.closing
	r.mu.Unlock()
	if resident || closed || parked || migrating || closing {
		return true
	}
	if r.provisionalMigrationDestination(id) || r.migrationRecoveryPending(id) || r.RetiredByMove(id) {
		return true
	}
	r.migrationJobsMu.Lock()
	for _, j := range r.migrationJobs {
		j.mu.Lock()
		match := j.targetID == id || j.sourceID == id
		j.mu.Unlock()
		if match {
			r.migrationJobsMu.Unlock()
			return true
		}
	}
	for _, v := range r.migrationLoadedActive {
		if v.ReplyID == id || v.SourceReplyID == id {
			r.migrationJobsMu.Unlock()
			return true
		}
	}
	for _, v := range r.migrationRecent {
		if v.ReplyID == id {
			r.migrationJobsMu.Unlock()
			return true
		}
	}
	r.migrationJobsMu.Unlock()
	if err := r.checkFreshClone(MigrationSessionRef{ReplyID: id, Root: ""}); err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return false
}

// transitionJob persists one active phase transition and updates the RAM
// projection. The caller must hold job.opMu.
func (r *Runner) transitionJobPhaseLocked(job *sessionMigrationJob, to string, fallback bool) (bool, error) {
	job.mu.Lock()
	from := job.phase
	if job.canceled || job.terminal {
		job.mu.Unlock()
		return false, errMigrationJobCanceled
	}
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, to, fallback)
	if err != nil || !changed {
		return false, err
	}
	job.mu.Lock()
	job.phase = to
	if fallback {
		job.fallback = true
	}
	terminal := to == wsmeta.SessionMigrationPhaseCompleted || to == wsmeta.SessionMigrationPhaseFailed || to == wsmeta.SessionMigrationPhaseCanceled
	if terminal {
		job.terminal = true
		job.clearTerminalEvidenceLocked()
	}
	job.mu.Unlock()
	if terminal {
		r.recordJobView(job, true)
	} else {
		r.recordJobView(job, false)
	}
	return true, nil
}

func (r *Runner) beginJobSummarizing(job *sessionMigrationJob) error {
	job.opMu.Lock()
	defer job.opMu.Unlock()
	if job.isCanceled() {
		return errMigrationJobCanceled
	}
	if job.isTerminal() {
		return nil
	}
	if r.stopping.Load() || job.ctx.Err() != nil {
		return errMigrationJobShutdown
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	to := wsmeta.SessionMigrationPhaseSummarizing
	if from == to {
		return nil
	}
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, to, false)
	if err != nil {
		return err
	}
	if !changed {
		if job.isCanceled() {
			return errMigrationJobCanceled
		}
		return errors.New("session migration job could not enter summarizing")
	}
	job.mu.Lock()
	job.phase = to
	job.mu.Unlock()
	r.recordJobView(job, false)
	return nil
}

// beginJobPublishing durably fences the publishing phase and returns the held
// publication lock. Cancellation waits on this lock, so a late cancel can
// never interleave with the atomic retirement/publication.
func (r *Runner) beginJobPublishing(job *sessionMigrationJob, fallback bool) (func(), error) {
	job.opMu.Lock()
	if err := job.checkActive(); err != nil {
		job.opMu.Unlock()
		return nil, err
	}
	if job.isCanceled() {
		job.opMu.Unlock()
		return nil, errMigrationJobCanceled
	}
	if r.stopping.Load() || job.ctx.Err() != nil {
		job.opMu.Unlock()
		return nil, errMigrationJobShutdown
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, wsmeta.SessionMigrationPhasePublishing, fallback)
	if err != nil {
		job.opMu.Unlock()
		return nil, err
	}
	if !changed {
		job.opMu.Unlock()
		return nil, errMigrationJobCanceled
	}
	job.mu.Lock()
	job.phase = wsmeta.SessionMigrationPhasePublishing
	if fallback {
		job.fallback = true
	}
	job.mu.Unlock()
	r.recordJobView(job, false)
	return func() { job.opMu.Unlock() }, nil
}

// finishJobPublishingLocked records the terminal outcome while the publication
// lock is held. recovery leaves the row in publishing for startup recovery.
func (r *Runner) finishJobPublishingLocked(job *sessionMigrationJob, completed, fallback bool, recovery bool) {
	job.mu.Lock()
	skip := job.canceled || job.terminal
	job.mu.Unlock()
	if skip {
		return
	}
	if recovery {
		job.mu.Lock()
		if fallback {
			job.fallback = true
		}
		job.mu.Unlock()
		return
	}
	to := wsmeta.SessionMigrationPhaseFailed
	if completed {
		to = wsmeta.SessionMigrationPhaseCompleted
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, to, fallback)
	if err != nil {
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent: session migration job %s transition %s: %v\n", job.jobID, to, err)
		}
		return
	}
	if !changed {
		return
	}
	job.mu.Lock()
	job.phase = to
	job.terminal = true
	job.clearTerminalEvidenceLocked()
	if fallback {
		job.fallback = true
	}
	job.mu.Unlock()
	r.recordJobView(job, true)
}

func (r *Runner) cancelSessionMigrationJob(job *sessionMigrationJob, reason string) error {
	job.opMu.Lock()
	defer job.opMu.Unlock()
	if job.isCanceled() || job.isTerminal() {
		return nil
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, wsmeta.SessionMigrationPhaseCanceled, false)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	job.mu.Lock()
	job.phase = wsmeta.SessionMigrationPhaseCanceled
	job.canceled = true
	job.terminal = true
	job.clearTerminalEvidenceLocked()
	job.mu.Unlock()
	job.cancel()
	r.releaseJobSourceLocked(job)
	r.recordJobView(job, true)
	return nil
}

// releaseJobSourceLocked releases the source migration hold and reservation.
// Cancellation calls it only after the durable canceled CAS.
func (r *Runner) releaseJobSourceLocked(job *sessionMigrationJob) {
	r.releaseJobSourceOwned(job, true)
}

// CancelSessionMigration durably cancels an active job, releases its source
// hold/reservation, and wakes rail views. Explicit cancellation never leaves a
// late fold/copy/publication able to publish.
func (r *Runner) CancelSessionMigration(jobID string) error {
	if r == nil {
		return nil
	}
	r.migrationJobsMu.Lock()
	job := r.migrationJobs[jobID]
	r.migrationJobsMu.Unlock()
	if job == nil {
		return nil
	}
	job.mu.Lock()
	admitting := job.admitting
	ready := job.ready
	job.mu.Unlock()
	if admitting {
		<-ready
		return r.CancelSessionMigration(jobID)
	}
	return r.cancelSessionMigrationJob(job, "explicit cancel")
}

// CancelSessionMigrationForSource cancels the active job for sourceReplyID.
func (r *Runner) CancelSessionMigrationForSource(sourceReplyID string) error {
	if r == nil {
		return nil
	}
	r.migrationJobsMu.Lock()
	job := r.migrationJobsBySource[strings.TrimSpace(sourceReplyID)]
	r.migrationJobsMu.Unlock()
	if job == nil {
		return nil
	}
	job.mu.Lock()
	admitting := job.admitting
	ready := job.ready
	job.mu.Unlock()
	if admitting {
		<-ready
		return r.CancelSessionMigrationForSource(sourceReplyID)
	}
	return r.cancelSessionMigrationJob(job, "explicit cancel")
}

// cancelSessionMigrationJobsForShutdown stops active inference without writing
// a terminal cancellation fence; the durable rows remain resumable.
func (r *Runner) cancelSessionMigrationJobsForShutdown() {
	if r == nil {
		return
	}
	r.migrationJobsMu.Lock()
	r.migrationJobsShutdown = true
	jobs := make([]*sessionMigrationJob, 0, len(r.migrationJobs))
	for _, j := range r.migrationJobs {
		jobs = append(jobs, j)
	}
	r.migrationJobsMu.Unlock()
	for _, j := range jobs {
		j.cancel()
	}
}

func (r *Runner) shutdownSessionMigrationJobs() {
	r.cancelSessionMigrationJobsForShutdown()
	r.migrationJobWG.Wait()
}

func (r *Runner) failSessionMigrationJob(job *sessionMigrationJob, cause error, releaseSource bool) {
	job.opMu.Lock()
	if job.isTerminal() || job.isCanceled() {
		job.opMu.Unlock()
		return
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, wsmeta.SessionMigrationPhaseFailed, false)
	if err == nil && changed {
		job.mu.Lock()
		job.phase = wsmeta.SessionMigrationPhaseFailed
		job.terminal = true
		job.clearTerminalEvidenceLocked()
		job.mu.Unlock()
		r.recordJobView(job, true)
	}
	job.opMu.Unlock()
	job.cancel()
	if releaseSource {
		r.releaseJobSourceLocked(job)
	}
	if r.opts.Log != nil && cause != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: session migration job %s failed: %v\n", job.sourceID, job.jobID, cause)
	}
}

func (r *Runner) runSessionMigrationJob(job *sessionMigrationJob) {
	if err := r.beginJobSummarizing(job); err != nil {
		if errors.Is(err, errMigrationJobCanceled) || job.isCanceled() {
			return
		}
		if errors.Is(err, errMigrationJobShutdown) || r.stopping.Load() || job.ctx.Err() != nil {
			return
		}
		r.failSessionMigrationJob(job, err, true)
		return
	}
	if job.isCanceled() || job.isTerminal() {
		return
	}
	if job.mode == wsdashboard.MigrationMove {
		if err := r.verifyJobMoveContinuity(job); err != nil {
			if job.isCanceled() {
				return
			}
			if r.stopping.Load() || job.ctx.Err() != nil {
				return
			}
			r.failSessionMigrationJob(job, err, true)
			return
		}
	}
	job.mu.Lock()
	frozen := job.snapshot
	forced := job.forcedMechanical
	srcConv := job.sourceConv
	turnSnap := job.turnSnap
	srcLabel := job.label
	continuity := job.continuity
	preallocatedKey := job.preallocatedKey
	if preallocatedKey == "" {
		preallocatedKey = job.targetKey
	}
	job.mu.Unlock()
	if srcConv == nil {
		srcConv = r.resident(job.sourceID)
		if srcConv != nil {
			job.mu.Lock()
			job.sourceConv = srcConv
			if job.turnSnap.source == nil {
				job.turnSnap = srcConv.migrationTurnSnapNow()
			}
			turnSnap = job.turnSnap
			job.mu.Unlock()
		}
	}
	if frozen == nil {
		r.failSessionMigrationJob(job, errors.New("migration job snapshot is missing"), true)
		return
	}
	if err := r.migrationJobSourceLifecycle(srcConv); err != nil {
		if job.isCanceled() {
			return
		}
		if r.stopping.Load() || job.ctx.Err() != nil {
			return
		}
		r.failSessionMigrationJob(job, err, true)
		return
	}
	checkpoint, fallback, err := r.foldMigration(job.ctx, frozen, forced)
	job.releaseSnapshot()
	if err != nil {
		if job.isCanceled() {
			return
		}
		if r.stopping.Load() || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && job.ctx.Err() != nil {
			return // shutdown leaves the job resumable
		}
		r.failSessionMigrationJob(job, err, true)
		return
	}
	if job.isCanceled() {
		return
	}
	if r.stopping.Load() || job.ctx.Err() != nil {
		return
	}
	if srcConv == nil {
		r.failSessionMigrationJob(job, errors.New("migration job source conversation is missing"), true)
		return
	}
	// Keep only the cloned source record for publication; the full frozen
	// snapshot evidence is no longer retained through copy/publication.
	srcRec := cloneMigrationRecord(frozen.Source)
	frozen = nil
	outcome, err := r.publishSessionMigration(job.ctx, migrationPublishInput{
		sourceID: job.sourceID, mode: job.mode, targetRoot: job.targetRoot,
		srcConv: srcConv, srcRec: srcRec, checkpoint: checkpoint,
		fallback: fallback, preallocatedKey: preallocatedKey,
		turnSnap: turnSnap, srcLabel: srcLabel,
		job: job, continuity: continuity, verifyContinuity: job.mode == wsdashboard.MigrationMove,
	})
	if job.isCanceled() {
		return
	}
	if err != nil && (r.stopping.Load() || job.ctx.Err() != nil) && !outcome.Committed {
		// Shutdown before publication: destination rolled back, job row and
		// snapshot remain resumable; keep the source hold for restart.
		return
	}
	if err != nil && r.opts.Log != nil {
		var refusal *wsdashboard.SessionMigrationRefusal
		if errors.As(err, &refusal) {
			fmt.Fprintf(r.opts.Log, "agent %s: session migration job %s publish refusal: ineligible=%s blockers=%+v\n", job.sourceID, job.jobID, refusal.Ineligible, refusal.Blockers)
		} else {
			fmt.Fprintf(r.opts.Log, "agent %s: session migration job %s publish: %v\n", job.sourceID, job.jobID, err)
		}
	}
	recovery := outcome.RecoveryPending || (outcome.DestinationID != "" && r.migrationRecoveryPending(outcome.DestinationID))
	job.opMu.Lock()
	r.finishJobPublishingLocked(job, err == nil && outcome.Committed, fallback, recovery)
	job.opMu.Unlock()
	if recovery {
		if outcome.Committed && outcome.SourceRetired {
			r.releaseJobSourceOwned(job, false)
		}
		return
	}
	if outcome.Committed {
		r.releaseJobSourceOwned(job, !outcome.SourceRetired)
		return
	}
	r.releaseJobSourceLocked(job)
}

func (c *conv) migrationTurnSnapNow() migrationTurnSnap {
	if c == nil {
		return migrationTurnSnap{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.migrationTurnSnapLocked()
}

func (r *Runner) verifyJobMoveContinuity(job *sessionMigrationJob) error {
	job.mu.Lock()
	c := job.sourceConv
	continuity := job.continuity
	var frozenPreRouter bool
	var haveSnapshot bool
	if job.snapshot != nil {
		frozenPreRouter = job.snapshot.Source.UserMessagePreRouter
		haveSnapshot = true
	}
	job.mu.Unlock()
	if c == nil || !haveSnapshot {
		return errors.New("source continuity evidence unavailable")
	}
	if err := migrationPreRouterRefusal(frozenPreRouter, c.record().UserMessagePreRouter); err != nil {
		return err
	}
	return r.verifyMigrationContinuityValue(c, continuity)
}

// RehydrateSessionMigrationJob is the reusable restart seam: it installs a
// persisted unfinished job and, for Move, the source hold before startup kicks
// conversations. It loads the persisted frozen snapshot/continuity without
// starting inference. The restart leaf calls this before starting source work,
// then compares continuity and invokes ResumeSessionMigrationJobWithSnapshot.
func (r *Runner) RehydrateSessionMigrationJob(ctx context.Context, jobID string, sourceConv *conv) (*sessionMigrationJob, bool, error) {
	if r == nil || r.meta == nil {
		return nil, false, errors.New("session migration jobs require the durable metadata store")
	}
	row, found, err := r.meta.SessionMigrationJob(ctx, jobID)
	if err != nil || !found {
		return nil, found, err
	}
	if migrationPhaseTerminal(row.Phase) {
		return nil, false, nil
	}
	if row.Phase == wsmeta.SessionMigrationPhasePublishing {
		// Publishing/committed recovery uses the existing clone/Move startup
		// fencing rather than a fresh LLM resume.
		return nil, true, nil
	}
	failRow := func(err error) (*sessionMigrationJob, bool, error) {
		if changed, terr := r.meta.TransitionSessionMigrationJob(ctx, row.JobID, row.Phase, wsmeta.SessionMigrationPhaseFailed, false); terr == nil && changed {
			r.markMigrationRowTerminalView(row, wsmeta.SessionMigrationPhaseFailed, false)
		}
		return nil, true, err
	}
	if row.Phase != wsmeta.SessionMigrationPhasePreparing && row.Phase != wsmeta.SessionMigrationPhaseSummarizing {
		return failRow(fmt.Errorf("unsupported session migration job phase %q", row.Phase))
	}
	if err := validateSessionMigrationJobIdentity(row, true); err != nil {
		return failRow(err)
	}
	mode := wsdashboard.SessionMigrationMode(row.Mode)
	frozen, err := decodeMigrationSnapshot(row.Snapshot)
	if err != nil {
		return failRow(err)
	}
	if frozen.Source.ReplyID != row.SourceReplyID {
		return failRow(errors.New("session migration snapshot source identity does not match job row"))
	}
	var continuity migrationContinuity
	if mode == wsdashboard.MigrationMove {
		continuity, err = decodeMigrationContinuity(row.Continuity)
		if err != nil {
			return failRow(err)
		}
		if continuity.SourceReplyID != row.SourceReplyID || continuity.SourceWSKey != frozen.Source.WSKey ||
			continuity.SourceRoot != frozen.Source.Root {
			return failRow(errors.New("session migration continuity identity does not match job row"))
		}
	}
	if sourceConv == nil {
		sourceConv = r.resident(row.SourceReplyID)
	}
	if sourceConv != nil {
		if sourceConv.id != row.SourceReplyID {
			return failRow(errors.New("source conversation identity changed during migration recovery"))
		}
		rec := sourceConv.record()
		if rec.ReplyID != row.SourceReplyID || rec.WSKey != frozen.Source.WSKey || rec.Root != frozen.Source.Root {
			return failRow(errors.New("source conversation identity changed during migration recovery"))
		}
	}
	job := newSessionMigrationJob(r, row.SourceReplyID, mode, row.TargetRoot)
	job.jobID = row.JobID
	job.targetID = row.TargetReplyID
	job.targetKey = row.TargetKey
	job.preallocatedKey = row.TargetKey
	job.label = row.Label
	job.phase = row.Phase
	job.restartResumeCount = row.RestartResumeCount
	job.fallback = row.Fallback
	job.continuity = continuity
	job.snapshot = frozen
	job.forcedMechanical = row.RestartResumeCount >= migrationRestartResumeMaxAttempts
	job.rehydrated = true
	if r.opts.LeadKeys != nil {
		if canonical, err := r.opts.LeadKeys.LeadRoot(row.TargetRoot); err == nil {
			job.canonicalRoot = canonical
		}
	}

	_, releaseAdmission := r.lockMigrationInputAdmission(row.SourceReplyID)
	gateHeld := true
	releaseGate := func() {
		if gateHeld {
			gateHeld = false
			releaseAdmission()
		}
	}
	defer releaseGate()
	if r.stopping.Load() {
		return nil, true, errMigrationJobShutdown
	}
	r.migrationJobsMu.Lock()
	shutting := r.migrationJobsShutdown
	r.migrationJobsMu.Unlock()
	if shutting {
		return nil, true, errors.New("session migration job manager is shutting down")
	}
	heldSrc, reserved := r.beginSessionMigrationOwned(row.SourceReplyID, mode == wsdashboard.MigrationMove, job)
	if !reserved {
		return nil, true, errors.New("source migration reservation is busy")
	}
	job.sourceConv = heldSrc
	cleanup := func(err error) (*sessionMigrationJob, bool, error) {
		r.releaseJobSourceOwned(job, true)
		job.mu.Lock()
		job.clearTerminalEvidenceLocked()
		job.mu.Unlock()
		return nil, true, err
	}
	if mode == wsdashboard.MigrationMove && sourceConv != nil && heldSrc != sourceConv {
		return cleanup(errors.New("source conversation changed during migration recovery"))
	}
	src := heldSrc
	if src == nil {
		src = sourceConv
	}
	// Startup rehydrates before source conversations exist: the reservation is
	// installed here and startStartupMigrationJobs binds the actor (and Move
	// hold) once the source has started.
	job.sourceConv = src
	if src != nil {
		job.turnSnap = src.migrationTurnSnapNow()
	}
	job.admitting = false
	r.migrationJobsMu.Lock()
	if existing := r.migrationJobs[job.jobID]; existing != nil {
		r.migrationJobsMu.Unlock()
		return cleanup(errors.New("session migration job already rehydrated"))
	}
	if existing := r.migrationJobsBySource[job.sourceID]; existing != nil {
		r.migrationJobsMu.Unlock()
		return cleanup(errors.New("source already has an active migration job"))
	}
	if r.migrationJobs == nil {
		r.migrationJobs = map[string]*sessionMigrationJob{}
	}
	if r.migrationJobsBySource == nil {
		r.migrationJobsBySource = map[string]*sessionMigrationJob{}
	}
	r.migrationJobs[job.jobID] = job
	r.migrationJobsBySource[job.sourceID] = job
	r.migrationJobsMu.Unlock()
	releaseGate()
	job.closeReady()
	r.recordJobView(job, false)
	return job, true, nil
}

// ResumeSessionMigrationJobWithSnapshot resumes an already rehydrated job using
// its existing pre-allocated key and frozen snapshot. maxAttempts caps durable
// restart resumes; once the cap is reached, forceMechanical runs the single
// deterministic fallback path without further LLM restart attempts.
func (r *Runner) ResumeSessionMigrationJobWithSnapshot(ctx context.Context, job *sessionMigrationJob, maxAttempts int) error {
	if job == nil {
		return errors.New("migration job is nil")
	}
	if r == nil || r.meta == nil {
		return errors.New("session migration jobs require the durable metadata store")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if maxAttempts <= 0 || maxAttempts > migrationRestartResumeMaxAttempts {
		maxAttempts = migrationRestartResumeMaxAttempts
	}
	job.opMu.Lock()
	if job.isCanceled() || job.isTerminal() {
		job.opMu.Unlock()
		return nil
	}
	job.mu.Lock()
	if job.started {
		job.mu.Unlock()
		job.opMu.Unlock()
		return errors.New("session migration job already started")
	}
	phase := job.phase
	mode := job.mode
	srcConv := job.sourceConv
	continuity := job.continuity
	job.mu.Unlock()
	if phase == wsmeta.SessionMigrationPhasePublishing || migrationPhaseTerminal(phase) {
		job.opMu.Unlock()
		return nil
	}
	job.opMu.Unlock()
	if mode == wsdashboard.MigrationMove {
		if srcConv == nil {
			err := errors.New("source conversation unavailable during migration recovery")
			r.failSessionMigrationJob(job, err, true)
			return err
		}
		// Continuity verification performs filesystem reads; keep it off
		// the publication lock so cancellation is never blocked behind I/O.
		if err := r.verifyMigrationContinuityValue(srcConv, continuity); err != nil {
			if job.isCanceled() {
				return nil
			}
			r.failSessionMigrationJob(job, err, true)
			return err
		}
	}
	job.opMu.Lock()
	if job.isCanceled() || job.isTerminal() {
		job.opMu.Unlock()
		return nil
	}
	job.mu.Lock()
	if job.started {
		job.mu.Unlock()
		job.opMu.Unlock()
		return errors.New("session migration job already started")
	}
	phase = job.phase
	count := job.restartResumeCount
	mode = job.mode
	srcConv = job.sourceConv
	job.mu.Unlock()
	if phase == wsmeta.SessionMigrationPhasePublishing || migrationPhaseTerminal(phase) {
		job.opMu.Unlock()
		return nil
	}
	if mode == wsdashboard.MigrationMove && srcConv == nil {
		job.opMu.Unlock()
		err := errors.New("source conversation unavailable during migration recovery")
		r.failSessionMigrationJob(job, err, true)
		return err
	}
	// Register the waitgroup work under migrationJobsMu before the durable
	// resume CAS, rejecting shutdown so Wait cannot race Add.
	r.migrationJobsMu.Lock()
	if r.migrationJobsShutdown || r.stopping.Load() {
		r.migrationJobsMu.Unlock()
		job.opMu.Unlock()
		return errMigrationJobShutdown
	}
	if r.migrationJobs[job.jobID] != job {
		r.migrationJobsMu.Unlock()
		job.opMu.Unlock()
		return errors.New("session migration job is not active")
	}
	r.migrationJobWG.Add(1)
	r.migrationJobsMu.Unlock()
	launched := false
	defer func() {
		if !launched {
			r.migrationJobWG.Done()
		}
	}()
	forceMechanical := false
	if count >= maxAttempts {
		forceMechanical = true
	} else {
		changed, err := r.meta.ResumeSessionMigrationJob(context.Background(), job.jobID, maxAttempts)
		if err != nil {
			job.opMu.Unlock()
			return err
		}
		if !changed {
			row, found, rerr := r.meta.SessionMigrationJob(context.Background(), job.jobID)
			if rerr != nil {
				job.opMu.Unlock()
				return rerr
			}
			if !found || row.Phase == wsmeta.SessionMigrationPhasePublishing || migrationPhaseTerminal(row.Phase) {
				job.opMu.Unlock()
				return nil
			}
			if row.RestartResumeCount >= maxAttempts {
				forceMechanical = true
				count = row.RestartResumeCount
				phase = row.Phase
			} else {
				job.opMu.Unlock()
				return errors.New("could not claim session migration restart resume")
			}
		} else {
			count++
			phase = wsmeta.SessionMigrationPhaseSummarizing
		}
	}
	job.mu.Lock()
	job.phase = phase
	job.restartResumeCount = count
	job.forcedMechanical = forceMechanical
	job.started = true
	job.mu.Unlock()
	job.opMu.Unlock()
	launched = true
	go func() {
		defer r.migrationJobWG.Done()
		r.runSessionMigrationJob(job)
	}()
	return nil
}

// migrationRestartResumeMaxAttempts is the persisted LLM restart cap.
const migrationRestartResumeMaxAttempts = 2
