package wschat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Host-driven resumable mail backfill.
//
// MailBackfillRunner is the single throttled worker that pages
// history/fetch (direction "older") per mail folder and checkpoints the
// opaque cursor into wsmailarchive's durable CAS rows. It is the public
// Go API the dashboard layer wires HTTP routes onto (no HTTP here):
//
//	runner := wschat.NewMailBackfillRunner(svc, archive, wschat.MailBackfillOptions{})
//	runner.ResumeRunning(ctx)                       // daemon startup: resume durable "running" rows only
//	runner.Start(ctx, folder) / runner.Resume(...)  // POST .../backfill/{start|resume}
//	runner.Pause(ctx, folder)                       // POST .../backfill/pause
//	runner.Status(ctx, folder)                      // GET  .../backfill
//	runner.ListStatus(ctx, pluginID, workspaceID)   // GET  .../backfill (scope)
//	runner.Close(ctx)                               // daemon shutdown: cancel + join the one worker
//
// folder is a wsmailarchive.Folder whose three IDs are opaque byte-exact
// identities (see wsmailarchive/identity.go): TrimSpace is used only to
// reject blank IDs, never to normalize them, so " folder" and "folder"
// stay distinct scopes and cursors keep any surrounding whitespace.
//
// Guarantees:
//   - Never fetches without an explicit Start/Resume or a durable
//     "running" row rediscovered by ResumeRunning. Construction, Status
//     and Close start no worker and launch no adapter.
//   - One bounded worker goroutine serves every folder round-robin (one
//     page per folder per turn, so no folder starves another); no
//     per-folder goroutine or timer exists. The worker is started lazily
//     by the first enqueue and blocks when idle — there is no polling
//     loop and no repeated metadata scan.
//   - Every page is validated (actual mail_folder scope, plugin enabled
//     and registered, "mail" + "sync_backfill" capabilities) and fetched
//     with no database or runner lock held; Service.HistoryFetch remains
//     the only adapter path, so the supervisor's post-fetch mail-ingest
//     fence applies unchanged. A failed or pending fetch never advances
//     the cursor: the row goes to durable "error" (or stays "paused" if
//     a pause landed first) at the last committed checkpoint.
//   - Pause is durable-first (the store CAS flips running -> paused
//     before the in-memory queue is touched), so a pause landing during
//     an in-flight fetch wins: the fetch's checkpoint/complete CAS then
//     conflicts on status+cursor, the page is not counted, and the
//     folder stays paused. Replaying the page after Resume is safe
//     because cache/upsert ingestion is idempotent and precedes any
//     cursor advance.
//   - Capabilities are checked from the supervisor snapshot without
//     pinging at Start/ResumeRunning time. An adapter whose capabilities
//     are not yet known (registered but never initialized) is only ever
//     started by its own fetch turn — never eagerly, and never for an
//     unrelated plugin.
//   - Close cancels the worker context and joins it. A fetch cancelled
//     by Close leaves the durable row "running" at its last checkpoint
//     (exactly like a crash before checkpoint), so the next daemon's
//     ResumeRunning replays the interrupted page.
type MailBackfillRunner struct {
	svc       *Service
	archive   *wsmailarchive.Store
	pageLimit int
	minDelay  time.Duration

	mu           sync.Mutex
	queue        []mailBackfillWork
	inFlight     *mailBackfillWork
	closed       bool
	workerCancel context.CancelFunc
	workerDone   chan struct{}
	// wake is a 1-buffered edge signal: enqueue sends non-blocking, the
	// worker drains it only when the queue runs dry. No timer per folder.
	wake chan struct{}
}

type mailBackfillWork struct {
	folder wsmailarchive.Folder
	cursor string // byte-exact expected oldest_cursor for the next fetch
}

var (
	// ErrMailBackfillClosed rejects Start/Resume/ResumeRunning on a
	// runner whose worker has been closed.
	ErrMailBackfillClosed = errors.New("wschat: mail backfill runner closed")
	// ErrMailBackfillUnavailable fails closed when the runner lacks a
	// live service, runtime, cache, or mail archive.
	ErrMailBackfillUnavailable = errors.New("wschat: mail backfill unavailable")
	// ErrMailBackfillNotMailFolder rejects a Folder that is not an
	// actual, non-tombstoned mail_folder conversation.
	ErrMailBackfillNotMailFolder = errors.New("wschat: folder is not a mail_folder")
)

// MailBackfillOptions tunes the runner. The zero value is the production
// default: pages of 50, at least 250ms between pages (one shared worker
// timer, politeness toward the adapter/server).
type MailBackfillOptions struct {
	// PageLimit bounds history/fetch limit per page. Values <= 0 use 50;
	// values above 200 are clamped to 200 (Service.HistoryFetch clamps
	// to the same ceiling).
	PageLimit int
	// MinInterval is the minimum delay between pages. Zero uses the
	// 250ms default; a negative value disables the delay (tests).
	MinInterval time.Duration
}

const (
	defaultMailBackfillPageLimit = 50
	maxMailBackfillPageLimit     = 200
	defaultMailBackfillMinDelay  = 250 * time.Millisecond
)

// NewMailBackfillRunner builds a runner over svc (HistoryFetch +
// capabilities + cache folder scope) and archive (durable CAS state).
// Either may be nil, in which case Start/Resume fail closed with
// ErrMailBackfillUnavailable and nothing is fetched. Construction starts
// no goroutine and launches no adapter; call ResumeRunning at daemon
// startup and Start/Resume per explicit user action.
func NewMailBackfillRunner(svc *Service, archive *wsmailarchive.Store, opts MailBackfillOptions) *MailBackfillRunner {
	limit := opts.PageLimit
	if limit <= 0 {
		limit = defaultMailBackfillPageLimit
	} else {
		limit = clampLimit(limit, defaultMailBackfillPageLimit, maxMailBackfillPageLimit)
	}
	delay := opts.MinInterval
	if delay == 0 {
		delay = defaultMailBackfillMinDelay
	} else if delay < 0 {
		delay = 0
	}
	return &MailBackfillRunner{
		svc: svc, archive: archive, pageLimit: limit, minDelay: delay,
		wake: make(chan struct{}, 1),
	}
}

func validMailBackfillFolder(f wsmailarchive.Folder) error {
	// Byte-exact identity: TrimSpace gates blankness only (identity.go).
	if strings.TrimSpace(f.PluginID) == "" || strings.TrimSpace(f.WorkspaceExtID) == "" || strings.TrimSpace(f.FolderExtID) == "" {
		return fmt.Errorf("%w: plugin_id, workspace_ext_id and folder_ext_id are required", wsmailarchive.ErrInvalidBackfillState)
	}
	return nil
}

func (r *MailBackfillRunner) depsReady() error {
	if r == nil || r.svc == nil || r.svc.runtime == nil || r.svc.cache == nil || r.archive == nil {
		return ErrMailBackfillUnavailable
	}
	return nil
}

// validateMailFolder reports whether the exact Folder is a live
// mail_folder conversation. The read transaction closes before any
// adapter call, so no database lock is ever held across a fetch.
func (r *MailBackfillRunner) validateMailFolder(ctx context.Context, folder wsmailarchive.Folder) error {
	var kind string
	var tombstone int64
	err := r.svc.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT kind, tombstone FROM chat_conversations WHERE plugin_id = ? AND workspace_ext_id = ? AND conversation_ext_id = ?`,
			folder.PluginID, folder.WorkspaceExtID, folder.FolderExtID).Scan(&kind, &tombstone)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s/%s/%s", ErrMailBackfillNotMailFolder, folder.PluginID, folder.WorkspaceExtID, folder.FolderExtID)
	}
	if err != nil {
		return err
	}
	if tombstone != 0 || kind != "mail_folder" {
		return fmt.Errorf("%w: %s/%s/%s", ErrMailBackfillNotMailFolder, folder.PluginID, folder.WorkspaceExtID, folder.FolderExtID)
	}
	return nil
}

// validatePluginSnapshot checks registered+enabled (and, when the
// adapter's capabilities are already known, mail+sync_backfill) from the
// supervisor snapshot only. It never pings or starts an adapter: unknown
// capabilities (nil) defer to the fetch-time check in Service, which may
// initialize that one target plugin on its own fetch turn.
func (r *MailBackfillRunner) validatePluginSnapshot(folder wsmailarchive.Folder) error {
	if r.svc == nil || r.svc.runtime == nil {
		return ErrMailBackfillUnavailable
	}
	snap, ok := r.svc.runtime.Snapshot(folder.PluginID)
	if !ok {
		return fmt.Errorf("%w: plugin %q is not registered", ErrMailBackfillUnavailable, folder.PluginID)
	}
	if !snap.Enabled {
		return fmt.Errorf("%w: plugin %q is disabled", ErrMailBackfillUnavailable, folder.PluginID)
	}
	if snap.Capabilities == nil {
		return nil // deferred to fetch time; never pinged here
	}
	caps, err := ParseCapabilities(snap.Capabilities, snap.Limits)
	if err != nil {
		return err
	}
	if err := caps.Require("mail", "sync_backfill"); err != nil {
		return fmt.Errorf("%w: plugin %q: %v", ErrMailBackfillUnavailable, folder.PluginID, err)
	}
	return nil
}

// Start durably transitions folder to running (from idle, paused, or
// error) and enqueues its next page at the stored cursor. Validation
// (exact mail_folder scope, registered+enabled plugin, mail+
// sync_backfill when already known) happens before any durable
// transition, so a rejected Start leaves no running row and fetches
// nothing. Starting an already-running folder is idempotent: it returns
// the running state and ensures the folder is queued exactly once.
func (r *MailBackfillRunner) Start(ctx context.Context, folder wsmailarchive.Folder) (wsmailarchive.MailBackfillState, error) {
	return r.startOrResume(ctx, folder)
}

// Resume is Start for a paused or errored folder: the durable CAS moves
// it back to running at its last committed checkpoint and the failed or
// paused page is re-fetched (never skipped).
func (r *MailBackfillRunner) Resume(ctx context.Context, folder wsmailarchive.Folder) (wsmailarchive.MailBackfillState, error) {
	return r.startOrResume(ctx, folder)
}

func (r *MailBackfillRunner) startOrResume(ctx context.Context, folder wsmailarchive.Folder) (wsmailarchive.MailBackfillState, error) {
	if err := r.depsReady(); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return wsmailarchive.MailBackfillState{}, ErrMailBackfillClosed
	}
	if err := validMailBackfillFolder(folder); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	if err := r.validateMailFolder(ctx, folder); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	if err := r.validatePluginSnapshot(folder); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	st, err := r.archive.StartBackfill(ctx, folder)
	if err != nil {
		if errors.Is(err, wsmailarchive.ErrBackfillStateConflict) {
			// Already running (or completed). Running is the
			// idempotent success case; anything else propagates.
			if got, found, getErr := r.archive.GetBackfillState(ctx, folder); getErr == nil && found && got.Status == wsmailarchive.BackfillStatusRunning {
				if enqueueErr := r.enqueue(got.Folder(), got.OldestCursor); enqueueErr != nil {
					return wsmailarchive.MailBackfillState{}, enqueueErr
				}
				return got, nil
			}
		}
		return wsmailarchive.MailBackfillState{}, err
	}
	if err := r.enqueue(st.Folder(), st.OldestCursor); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	return st, nil
}

// Pause durably CAS-transitions running -> paused first, then drops the
// folder from the in-memory queue. A page already in flight keeps its
// fetch, but its checkpoint/complete CAS will conflict against the
// paused row, so the pause is preserved and nothing is counted. Pausing
// a folder that is not running returns the store's conflict/not-found
// error unchanged.
func (r *MailBackfillRunner) Pause(ctx context.Context, folder wsmailarchive.Folder) (wsmailarchive.MailBackfillState, error) {
	if err := r.depsReady(); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	if err := validMailBackfillFolder(folder); err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	st, err := r.archive.PauseBackfill(ctx, folder)
	if err != nil {
		return wsmailarchive.MailBackfillState{}, err
	}
	r.mu.Lock()
	kept := r.queue[:0]
	for _, work := range r.queue {
		if work.folder != folder {
			kept = append(kept, work)
		}
	}
	r.queue = kept
	r.mu.Unlock()
	return st, nil
}

// Status reads the durable row for one exact Folder (found=false when no
// backfill was ever started). It never enqueues or fetches.
func (r *MailBackfillRunner) Status(ctx context.Context, folder wsmailarchive.Folder) (wsmailarchive.MailBackfillState, bool, error) {
	if r == nil || r.archive == nil {
		return wsmailarchive.MailBackfillState{}, false, ErrMailBackfillUnavailable
	}
	if err := validMailBackfillFolder(folder); err != nil {
		return wsmailarchive.MailBackfillState{}, false, err
	}
	return r.archive.GetBackfillState(ctx, folder)
}

// ListStatus reads every durable backfill row in one exact
// plugin/workspace scope, ordered by folder.
func (r *MailBackfillRunner) ListStatus(ctx context.Context, pluginID, workspaceExtID string) ([]wsmailarchive.MailBackfillState, error) {
	if r == nil || r.archive == nil {
		return nil, ErrMailBackfillUnavailable
	}
	return r.archive.ListBackfillStates(ctx, pluginID, workspaceExtID)
}

// ResumeRunning is the daemon-restart entry point: it discovers durable
// "running" rows (one metadata scan, never message rows), revalidates
// each exact mail_folder scope and plugin registration snapshot-only,
// enqueues the valid ones at their stored cursors, and durably fails
// the rest (folder gone/tombstoned, plugin disabled or unregistered,
// known capabilities missing mail/sync_backfill) without advancing
// their cursors. It launches no adapter and performs no fetch itself;
// each resumed folder is initialized, if at all, on its own fetch turn.
// Rows in idle/paused/completed/error are left untouched — resuming
// those always requires an explicit Start/Resume.
func (r *MailBackfillRunner) ResumeRunning(ctx context.Context) ([]wsmailarchive.MailBackfillState, error) {
	if err := r.depsReady(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return nil, ErrMailBackfillClosed
	}
	rows, err := r.archive.ListRunningBackfills(ctx)
	if err != nil {
		return nil, err
	}
	resumed := []wsmailarchive.MailBackfillState{}
	for _, row := range rows {
		folder := row.Folder()
		if err := r.validateMailFolder(ctx, folder); err != nil {
			r.failRunning(ctx, folder, row.OldestCursor, err)
			continue
		}
		if err := r.validatePluginSnapshot(folder); err != nil {
			r.failRunning(ctx, folder, row.OldestCursor, err)
			continue
		}
		if err := r.enqueue(folder, row.OldestCursor); err != nil {
			return resumed, err
		}
		resumed = append(resumed, row)
	}
	return resumed, nil
}

// Close cancels the single worker and joins it. It is idempotent.
// In-flight fetches observe the cancelled context; an interrupted page
// orphans no cursor advance (the durable row stays running for the next
// ResumeRunning). Close does not close the archive store or the service.
func (r *MailBackfillRunner) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.closed = true
	cancel := r.workerCancel
	done := r.workerDone
	r.queue = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *MailBackfillRunner) failRunning(ctx context.Context, folder wsmailarchive.Folder, expectedCursor string, cause error) {
	reason := strings.TrimSpace(cause.Error())
	if reason == "" {
		reason = "mail backfill validation failed"
	}
	_, _ = r.archive.FailBackfill(context.WithoutCancel(ctx), folder, expectedCursor, reason)
}

// enqueue appends work exactly once (queue + in-flight dedupe by exact
// Folder) and lazily starts the single worker.
func (r *MailBackfillRunner) enqueue(folder wsmailarchive.Folder, cursor string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrMailBackfillClosed
	}
	if r.inFlight != nil && r.inFlight.folder == folder {
		return nil
	}
	for _, work := range r.queue {
		if work.folder == folder {
			return nil
		}
	}
	r.queue = append(r.queue, mailBackfillWork{folder: folder, cursor: cursor})
	r.ensureWorkerLocked()
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return nil
}

// ensureWorkerLocked starts the one worker goroutine on first use.
// Caller holds r.mu; the worker blocks on r.mu until the caller unlocks.
func (r *MailBackfillRunner) ensureWorkerLocked() {
	if r.workerDone != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.workerCancel = cancel
	r.workerDone = done
	go r.run(ctx, done)
}

func (r *MailBackfillRunner) run(ctx context.Context, done chan struct{}) {
	defer close(done)
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
				continue
			}
		}
		work := r.queue[0]
		r.queue = r.queue[1:]
		current := work
		r.inFlight = &current
		r.mu.Unlock()

		nextCursor, requeue := r.processPage(ctx, work)

		r.mu.Lock()
		r.inFlight = nil
		if requeue {
			// Round-robin: this folder's next page goes behind every
			// other queued folder, so turns stay fair.
			r.queue = append(r.queue, mailBackfillWork{folder: work.folder, cursor: nextCursor})
		}
		pending := len(r.queue)
		r.mu.Unlock()

		if ctx.Err() != nil {
			return
		}
		if pending > 0 && r.minDelay > 0 {
			timer := time.NewTimer(r.minDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

// processPage executes exactly one history/fetch page for work. It
// returns the next cursor and true only when the page was fetched,
// ingested without pending failure (enforced by Service.HistoryFetch's
// supervisor fence), and checkpointed durably — the caller then
// requeues it at the back. Every other outcome drops the folder from
// the queue: completed, paused (CAS lost), errored (durable error row),
// or superseded by a newer durable cursor.
func (r *MailBackfillRunner) processPage(ctx context.Context, work mailBackfillWork) (string, bool) {
	folder := work.folder
	expected := work.cursor

	// Re-read the durable row before spending a fetch: a pause, reset,
	// or competing runner that landed while this work sat in the queue
	// must not be fetched over. One metadata row, outside any lock.
	st, found, err := r.archive.GetBackfillState(ctx, folder)
	if err != nil {
		if ctx.Err() != nil {
			return "", false
		}
		r.failRunning(ctx, folder, expected, err)
		return "", false
	}
	if !found || st.Status != wsmailarchive.BackfillStatusRunning || st.OldestCursor != expected {
		return "", false
	}
	if err := r.validateMailFolder(ctx, folder); err != nil {
		r.failRunning(ctx, folder, expected, err)
		return "", false
	}
	// Fetch-time capability gate. Service.capabilities checks
	// registered+enabled and, only when the target adapter's
	// capabilities are still unknown, initializes that one plugin —
	// the fetch the operator explicitly started, never an eager launch
	// of an unrelated adapter. HistoryFetch re-checks sync_backfill;
	// the runner additionally requires mail.
	caps, _, err := r.svc.capabilities(ctx, folder.PluginID)
	if err != nil {
		if ctx.Err() != nil {
			return "", false
		}
		r.failRunning(ctx, folder, expected, err)
		return "", false
	}
	if err := caps.Require("mail", "sync_backfill"); err != nil {
		r.failRunning(ctx, folder, expected, err)
		return "", false
	}

	// No runner lock and no database transaction is held across this
	// adapter call. The cursor is passed byte-exact.
	res, err := r.svc.HistoryFetch(ctx, folder.PluginID, wsext.HistoryFetchParams{
		WorkspaceID:       folder.WorkspaceExtID,
		ConversationExtID: folder.FolderExtID,
		Cursor:            expected,
		Limit:             r.pageLimit,
		Direction:         "older",
	})
	if err != nil {
		if ctx.Err() != nil {
			// Shutdown interrupted the fetch: leave the row running
			// at the last checkpoint for restart replay.
			return "", false
		}
		// Pending/failed mail ingestion (supervisor fence), transport
		// errors, and adapter errors alike: never advance.
		r.failRunning(ctx, folder, expected, err)
		return "", false
	}
	if res.Fetched < 0 {
		r.failRunning(ctx, folder, expected, fmt.Errorf("adapter returned negative fetched count %d", res.Fetched))
		return "", false
	}
	if ctx.Err() != nil {
		// Cancelled after the fetch landed but before its CAS: replay
		// on resume is idempotent, so leave the checkpoint untouched.
		return "", false
	}
	if res.NextCursor == nil {
		// Terminal page: completion and its fetched count in one CAS.
		if _, err := r.archive.CompleteBackfillPage(context.WithoutCancel(ctx), folder, expected, expected, int64(res.Fetched)); err != nil {
			if errors.Is(err, wsmailarchive.ErrBackfillStateConflict) {
				return "", false // paused (or otherwise superseded) wins
			}
			r.failRunning(ctx, folder, expected, err)
		}
		return "", false
	}

	next := *res.NextCursor // opaque: stored byte-exact, never normalized
	if strings.TrimSpace(next) == "" {
		r.failRunning(ctx, folder, expected, errors.New("adapter returned a blank next_cursor"))
		return "", false
	}
	if next == expected {
		// Repeated cursor: stop instead of paging forever on a stuck
		// adapter. The page is not checkpointed or counted.
		r.failRunning(ctx, folder, expected, errors.New("adapter repeated the current cursor"))
		return "", false
	}
	if _, err := r.archive.CheckpointBackfill(context.WithoutCancel(ctx), folder, expected, next, int64(res.Fetched)); err != nil {
		if errors.Is(err, wsmailarchive.ErrBackfillStateConflict) {
			return "", false // pause landed during the fetch; preserved
		}
		r.failRunning(ctx, folder, expected, err)
		return "", false
	}
	return next, true
}
