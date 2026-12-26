package wsdashboard

// Harness-scoped stop for the Windows harness update helper.
//
// Updating a harness CLI on Windows fails while any process still runs
// one of its executable images, so before an update the dashboard pauses
// only the selected harness's Werkschaft sessions, stops their holders
// and shard sessions, drains the harness's shard hosts, settles, and
// then proves with a process scan that nothing still runs the images.
// External processes (outside Werkschaft) are terminated only when the
// user confirmed their exact incarnation in a prior plan.
//
// Every primitive here is resumable: a paused session resumes on its
// next message. Durable conversations are never closed, no stop
// cascades to children on other harnesses, and no global stop (holder
// StopAll, daemon shutdown, all-harness pool eviction) is used.
//
// Ownership is fail-closed: holder and shard-host processes (including
// idle shard hosts without sessions) are Werkschaft-owned and only ever
// retire through holderhub; the image scan reports them as blocking but
// never terminates them. An incomplete holder inventory or an
// incomplete scan answers binary_locked instead of a partial proof.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

// Error codes of the harness stop helpers (the route envelope's
// error.code).
const (
	harnessStopCodeLocked   = "binary_locked"
	harnessStopCodeNotFound = "not_found"
)

// Fixed reason phrases for harnessStopError.Message. Raw errors stay in
// the cause for server logs only.
const (
	harnessStopMsgNoImages      = "harness executable images could not be identified"
	harnessStopMsgInventory     = "process inventory is incomplete"
	harnessStopMsgScan          = "harness processes could not be proven stopped"
	harnessStopMsgRunning       = "harness processes are still running"
	harnessStopMsgSessions      = "harness sessions are still running"
	harnessStopMsgPauseFailed   = "harness sessions could not be paused"
	harnessStopMsgUnknownTarget = "unknown harness"
)

// The holderhub capabilities the stop uses, satisfied by *holderhub.Hub.
// Each is optional on HolderHost; a missing read capability makes the
// inventory incomplete (fail closed).
type (
	harnessHolderSnapshotter interface {
		// Snapshot is the side-effect-free listing (List also retries
		// durable exit writes).
		Snapshot() wsholder.Listing
	}
	harnessHolderSharedPIDs interface {
		// SharedProcessPIDs are the holder generation and shard-host
		// processes, so idle shard hosts count as Werkschaft-owned.
		SharedProcessPIDs() []int
	}
	harnessShardStopper interface {
		StopShardSession(id string) error
	}
	harnessShardDrainer interface {
		DrainShards(harness, slot string, credGen uint64)
	}
)

// The production holder host provides every capability.
var (
	_ harnessHolderSnapshotter = (*holderhub.Hub)(nil)
	_ harnessHolderSharedPIDs  = (*holderhub.Hub)(nil)
	_ harnessShardStopper      = (*holderhub.Hub)(nil)
	_ harnessShardDrainer      = (*holderhub.Hub)(nil)
	_ HolderHost               = (*holderhub.Hub)(nil)
)

// harnessPoolInvalidator is the optional warm ephemeral pool capability
// that evicts one harness's idle slots. It must never be called with an
// empty harness (that evicts every harness).
type harnessPoolInvalidator interface {
	InvalidateHarness(harness string) int
}

// harnessSlotLister is the runner's resident account slot listing
// (AgentAccountSlotHost), used to find the slots to drain.
type harnessSlotLister interface {
	AccountSlotConversations(harness string) []AccountSlotConversation
}

// harnessStopError is a structured stop/preflight failure for the
// route envelope: {"code", "message", "details"}.
type harnessStopError struct {
	Code    string
	Message string
	// Details is set for binary_locked.
	Details *harnessLockDetails
	cause   error
}

// harnessLockDetails is binary_locked's error.details.
type harnessLockDetails struct {
	BinaryPath string `json:"binary_path"`
	// PIDs are the processes still running (or unproven) in the
	// harness image scope, sorted.
	PIDs []int `json:"pids"`
	// Sessions are the selected harness's Werkschaft sessions that are
	// still live (not paused, or relaunched).
	Sessions []HarnessUpdateSession `json:"sessions,omitempty"`
}

func (e *harnessStopError) Error() string {
	if e.cause != nil {
		return e.Code + ": " + e.Message + ": " + e.cause.Error()
	}
	return e.Code + ": " + e.Message
}

func (e *harnessStopError) Unwrap() error { return e.cause }

func harnessLocked(msg, binaryPath string, pids []int, sessions []HarnessUpdateSession, cause error) *harnessStopError {
	if pids == nil {
		pids = []int{}
	}
	return &harnessStopError{
		Code:    harnessStopCodeLocked,
		Message: msg,
		Details: &harnessLockDetails{BinaryPath: binaryPath, PIDs: pids, Sessions: sessions},
		cause:   cause,
	}
}

// harnessExternalProcess is one process outside Werkschaft that the
// consent plan lists and a confirmation may name.
type harnessExternalProcess struct {
	PID       int    `json:"pid"`
	Birth     string `json:"birth"`
	ImagePath string `json:"image_path"`
}

// harnessStopPlan is the dry run's data.
type harnessStopPlan struct {
	Sessions          []HarnessUpdateSession   `json:"sessions"`
	ExternalProcesses []harnessExternalProcess `json:"external_processes"`
}

// harnessStopResult is the confirmed stop's data.
type harnessStopResult struct {
	// Stopped counts the affected sessions paused or stopped (deduped
	// by reply ID) plus the external processes terminated.
	Stopped int `json:"stopped"`
}

// harnessStopTiming bounds the settle waits; zero selects the
// wsproctree default (3s).
type harnessStopTiming struct {
	// settle bounds the wait for owned harness processes (session,
	// holder and shard-host children seen before the stop) to exit.
	settle time.Duration
	// terminate bounds each round's wait after terminating confirmed
	// external processes.
	terminate time.Duration
}

// harnessHolderSession is the part of a holder descriptor's session the
// harness stop reads. The harness key is "backend". Every other field
// (capability, cwd) is deliberately not decoded.
type harnessHolderSession struct {
	Kind    string `json:"kind"`
	Backend string `json:"backend"`
	ReplyID string `json:"reply_id"`
	Label   string `json:"label"`
}

// harnessHolderMatch is one live holder whose session runs the selected
// harness.
type harnessHolderMatch struct {
	holderID string
	// key dedupes against runner sessions: the reply ID, or the holder
	// ID when the descriptor names none.
	key     string
	session HarnessUpdateSession
}

func (d *Daemon) harnessUpdateRunner() harnessUpdateHost {
	host, _ := d.agents.(harnessUpdateHost)
	return host
}

// harnessHolderSnapshot answers the side-effect-free holder listing and
// whether it is a complete inventory. Without holders it is empty and
// complete; a holder host without Snapshot is incomplete.
func (d *Daemon) harnessHolderSnapshot() (wsholder.Listing, bool) {
	if d.holders == nil {
		return wsholder.Listing{}, true
	}
	snap, ok := d.holders.(harnessHolderSnapshotter)
	if !ok {
		return wsholder.Listing{}, false
	}
	listing := snap.Snapshot()
	return listing, !listing.Incomplete
}

// harnessOwnedPIDs lists every Werkschaft-owned process the holder layer
// knows: shared generation and shard-host processes plus every listed
// holder's process, child and payload. ok is false when the shared
// process inventory is unavailable.
func (d *Daemon) harnessOwnedPIDs(listing wsholder.Listing) ([]int, bool) {
	seen := map[int]bool{}
	var out []int
	add := func(pid int) {
		if pid > 0 && !seen[pid] {
			seen[pid] = true
			out = append(out, pid)
		}
	}
	if d.holders != nil {
		shared, ok := d.holders.(harnessHolderSharedPIDs)
		if !ok {
			return nil, false
		}
		for _, pid := range shared.SharedProcessPIDs() {
			add(pid)
		}
	}
	for _, h := range listing.Holders {
		add(h.PID)
		if h.Child != nil {
			add(h.Child.PID)
			add(h.Child.PayloadPID)
		}
	}
	sort.Ints(out)
	return out, true
}

// harnessHolderMatches lists the live holders whose session runs name,
// deduped by reply ID (a shard session and its descriptor share one).
// Exited holders and holders without a decodable session are skipped.
func harnessHolderMatches(listing wsholder.Listing, name string) []harnessHolderMatch {
	var out []harnessHolderMatch
	seen := map[string]bool{}
	for _, h := range listing.Holders {
		if len(h.Session) == 0 || (h.Child != nil && h.Child.State == "exited") {
			continue
		}
		var s harnessHolderSession
		if err := json.Unmarshal(h.Session, &s); err != nil || s.Backend != name {
			continue
		}
		key := s.ReplyID
		id := s.ReplyID
		if key == "" {
			key, id = "holder:"+h.ID, h.ID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		title := s.Label
		if title == "" {
			title = id
		}
		out = append(out, harnessHolderMatch{holderID: h.ID, key: key, session: HarnessUpdateSession{ID: id, Title: title, Kind: harnessHolderKind(s.Kind)}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

func harnessHolderKind(kind string) string {
	switch {
	case kind == "lead":
		return "lead"
	case strings.HasSuffix(kind, "-worker"):
		return "worker"
	default:
		return "session"
	}
}

// mergeHarnessSessions lists runner sessions first (oldest first, with
// their precise kind), then holder-only sessions.
func mergeHarnessSessions(runner []HarnessUpdateSession, holders []harnessHolderMatch) []HarnessUpdateSession {
	out := make([]HarnessUpdateSession, 0, len(runner)+len(holders))
	seen := map[string]bool{}
	for _, s := range runner {
		if s.ID == "" || seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	for _, h := range holders {
		if seen[h.key] || seen[h.session.ID] {
			continue
		}
		seen[h.key] = true
		out = append(out, h.session)
	}
	return out
}

// harnessUpdateSessions lists the selected harness's live Werkschaft
// sessions for GET /api/updates and the dry run: resident runner
// sessions plus holder-only sessions from the side-effect-free holder
// snapshot, deduped by reply ID. It never scans processes.
func (d *Daemon) harnessUpdateSessions(name string) []HarnessUpdateSession {
	var runner []HarnessUpdateSession
	if host := d.harnessUpdateRunner(); host != nil && name != "" {
		runner = host.HarnessUpdateSessions(name)
	}
	listing, _ := d.harnessHolderSnapshot()
	return mergeHarnessSessions(runner, harnessHolderMatches(listing, name))
}

// harnessStopImages resolves the selected harness's binary and the
// unwrapped image set a lock scan matches.
func (d *Daemon) harnessStopImages(name string) (string, []string, error) {
	binary := d.harnessBinary(name)
	if name == "" || binary == nil {
		return "", nil, &harnessStopError{Code: harnessStopCodeNotFound, Message: harnessStopMsgUnknownTarget}
	}
	var binaryPath string
	if binary.Status != nil {
		binaryPath = binary.Status().BinaryPath
	}
	images, err := wsharnessupdate.ImagePaths(name, binaryPath, binary.Launch)
	if err != nil {
		return binaryPath, nil, harnessLocked(harnessStopMsgNoImages, binaryPath, nil, nil, err)
	}
	return binaryPath, images, nil
}

// harnessScanPIDs is every blocking PID of scan, sorted and unique.
func harnessScanPIDs(scan wsproctree.HarnessImageScan) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, list := range [][]wsproctree.HarnessImageProcess{scan.Processes, scan.Unproven} {
		for _, p := range list {
			if p.PID > 0 && !seen[p.PID] {
				seen[p.PID] = true
				out = append(out, p.PID)
			}
		}
	}
	sort.Ints(out)
	return out
}

// harnessScanInventory takes the holder snapshot and owned PIDs a scan
// scope needs, failing closed on an incomplete inventory.
func (d *Daemon) harnessScanInventory(binaryPath string) (wsholder.Listing, []int, error) {
	listing, complete := d.harnessHolderSnapshot()
	owned, ok := d.harnessOwnedPIDs(listing)
	if !complete || !ok {
		return listing, nil, harnessLocked(harnessStopMsgInventory, binaryPath, nil, nil, nil)
	}
	return listing, owned, nil
}

// planHarnessStop is the read-only dry run: the selected harness's live
// sessions and the external processes (pid, birth, image_path) a
// confirmed stop would terminate. It pauses, stops, drains and writes
// nothing.
func (d *Daemon) planHarnessStop(ctx context.Context, name string) (harnessStopPlan, error) {
	binaryPath, images, err := d.harnessStopImages(name)
	if err != nil {
		return harnessStopPlan{}, err
	}
	listing, owned, err := d.harnessScanInventory(binaryPath)
	if err != nil {
		return harnessStopPlan{}, err
	}
	scan, err := wsproctree.ScanHarnessImages(ctx, wsproctree.HarnessImageScope{ImagePaths: images, OwnedPIDs: owned})
	if err != nil {
		return harnessStopPlan{}, harnessLocked(harnessStopMsgScan, binaryPath, harnessScanPIDs(scan), nil, err)
	}
	var runner []HarnessUpdateSession
	if host := d.harnessUpdateRunner(); host != nil {
		runner = host.HarnessUpdateSessions(name)
	}
	plan := harnessStopPlan{
		Sessions:          mergeHarnessSessions(runner, harnessHolderMatches(listing, name)),
		ExternalProcesses: []harnessExternalProcess{},
	}
	for _, p := range scan.External() {
		plan.ExternalProcesses = append(plan.ExternalProcesses, harnessExternalProcess{PID: p.PID, Birth: p.Birth, ImagePath: p.ImagePath})
	}
	return plan, nil
}

// preflightHarnessUpdate is the read-only check immediately before an
// update runs: no live session of the harness and one image scan with
// zero blocking processes. It never retries, stops or signals.
func (d *Daemon) preflightHarnessUpdate(ctx context.Context, name string) error {
	binaryPath, images, err := d.harnessStopImages(name)
	if err != nil {
		return err
	}
	listing, owned, err := d.harnessScanInventory(binaryPath)
	if err != nil {
		return err
	}
	var runner []HarnessUpdateSession
	if host := d.harnessUpdateRunner(); host != nil {
		runner = host.HarnessUpdateSessions(name)
	}
	if sessions := mergeHarnessSessions(runner, harnessHolderMatches(listing, name)); len(sessions) > 0 {
		return harnessLocked(harnessStopMsgSessions, binaryPath, nil, sessions, nil)
	}
	scan, err := wsproctree.ScanHarnessImages(ctx, wsproctree.HarnessImageScope{ImagePaths: images, OwnedPIDs: owned})
	if err != nil {
		return harnessLocked(harnessStopMsgScan, binaryPath, harnessScanPIDs(scan), nil, err)
	}
	if scan.Blocking() {
		return harnessLocked(harnessStopMsgRunning, binaryPath, harnessScanPIDs(scan), nil, nil)
	}
	return nil
}

// harnessDrainSlots lists every account slot whose shard hosts the stop
// drains for name: the exact default "" (shards match slots exactly, so
// "" is never a wildcard), the normalized default, every configured slot
// and every slot (current or pending) a resident session is bound to.
func (d *Daemon) harnessDrainSlots(name string) []string {
	set := map[string]bool{"": true, wscred.NormalizeAccountSlotID(""): true}
	if d.accountSlots != nil {
		for _, slot := range d.accountSlots.Slots(name) {
			set[slot.ID] = true
		}
	}
	if lister, ok := d.agents.(harnessSlotLister); ok {
		for _, c := range lister.AccountSlotConversations(name) {
			if c.Backend != name {
				continue
			}
			for _, id := range []string{c.AccountSlotID, c.PendingAccountSlotID} {
				set[id] = true
				set[wscred.NormalizeAccountSlotID(id)] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for slot := range set {
		out = append(out, slot)
	}
	sort.Strings(out)
	return out
}

// stopHarness is the confirmed harness-scoped stop: confirmed names the
// external incarnations the user consented to (from a prior dry run).
func (d *Daemon) stopHarness(ctx context.Context, name string, confirmed []wsproctree.HarnessProcessRef) (harnessStopResult, error) {
	return d.stopHarnessWith(ctx, name, confirmed, harnessStopTiming{})
}

func (d *Daemon) stopHarnessWith(ctx context.Context, name string, confirmed []wsproctree.HarnessProcessRef, timing harnessStopTiming) (harnessStopResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	binaryPath, images, err := d.harnessStopImages(name)
	if err != nil {
		return harnessStopResult{}, err
	}
	// 1. Read-only pre-stop proof: nothing is touched when it fails.
	_, owned, err := d.harnessScanInventory(binaryPath)
	if err != nil {
		return harnessStopResult{}, err
	}
	pre, err := wsproctree.ScanHarnessImages(ctx, wsproctree.HarnessImageScope{ImagePaths: images, OwnedPIDs: owned})
	if err != nil {
		return harnessStopResult{}, harnessLocked(harnessStopMsgScan, binaryPath, harnessScanPIDs(pre), nil, err)
	}
	// Confirmations only filter the fresh external set: a caller naming
	// an owned, unseen or changed incarnation names nothing.
	external := map[wsproctree.HarnessProcessRef]bool{}
	for _, p := range pre.External() {
		external[p.Ref()] = true
	}
	var targets []wsproctree.HarnessProcessRef
	picked := map[wsproctree.HarnessProcessRef]bool{}
	for _, ref := range confirmed {
		if external[ref] && !picked[ref] {
			picked[ref] = true
			targets = append(targets, ref)
		}
	}
	// Owned harness processes seen now settle after the stop, and keep
	// counting as owned even once their holder is gone, so an orphan of
	// a stopped holder is never mistaken for an external process.
	ownedSet := map[int]bool{}
	for _, pid := range owned {
		ownedSet[pid] = true
	}
	var settle []wsproctree.HarnessProcessRef
	for _, p := range pre.Processes {
		if p.Owned {
			settle = append(settle, p.Ref())
			ownedSet[p.PID] = true
		}
	}
	slots := d.harnessDrainSlots(name)

	// 2. Pause the runner's sessions on this harness, one by one, each
	// rechecked in its loop. No cascade, no close.
	stopped := map[string]bool{}
	host := d.harnessUpdateRunner()
	var pauseErrs []error
	if host != nil {
		for _, s := range host.HarnessUpdateSessions(name) {
			if err := host.PauseHarnessSession(name, s.ID); err != nil {
				pauseErrs = append(pauseErrs, err)
				continue
			}
			stopped[s.ID] = true
		}
	}
	if pool, ok := d.director.pool.(harnessPoolInvalidator); ok && name != "" {
		pool.InvalidateHarness(name)
	}
	// Whatever the runner still lists on this harness failed to pause or
	// relaunched; a refused pause of a session that switched harness is
	// no longer listed. Its holder stays the runner's: never killed here,
	// and nothing further is stopped or signalled.
	if host != nil {
		if live := host.HarnessUpdateSessions(name); len(live) > 0 {
			msg := harnessStopMsgSessions
			if len(pauseErrs) > 0 {
				msg = harnessStopMsgPauseFailed
			}
			return harnessStopResult{Stopped: len(stopped)}, harnessLocked(msg, binaryPath, nil, live, errors.Join(pauseErrs...))
		}
	}

	// 3. Stop the holders and shard sessions left on this harness, from
	// a fresh snapshot so a holder its runner session already stopped is
	// not stopped twice.
	listing, complete := d.harnessHolderSnapshot()
	if !complete {
		return harnessStopResult{Stopped: len(stopped)}, harnessLocked(harnessStopMsgInventory, binaryPath, nil, nil, nil)
	}
	// A runner session that relaunched since owns its holder again: skip
	// it (the final check reports it as still running).
	live := map[string]bool{}
	if host != nil {
		for _, s := range host.HarnessUpdateSessions(name) {
			live[s.ID] = true
		}
	}
	var holderErrs []error
	for _, m := range harnessHolderMatches(listing, name) {
		if live[m.key] {
			continue
		}
		var err error
		if holderhub.IsShardID(m.holderID) {
			if stopper, ok := d.holders.(harnessShardStopper); ok {
				err = stopper.StopShardSession(m.holderID)
			} else {
				err = fmt.Errorf("holder %s: shard stop unsupported", m.holderID)
			}
		} else {
			err = d.holders.Stop(m.holderID)
		}
		if err != nil {
			holderErrs = append(holderErrs, err)
			continue
		}
		stopped[m.key] = true
	}

	// 4. Drain the harness's shard hosts (idle ones included) through
	// holderhub, then settle the owned processes seen before the stop.
	if drainer, ok := d.holders.(harnessShardDrainer); ok {
		for _, slot := range slots {
			drainer.DrainShards(name, slot, 0)
		}
	}
	if len(settle) > 0 {
		if _, err := wsproctree.WaitHarnessProcessesExited(ctx, settle, timing.settle); err != nil && !errors.Is(err, wsproctree.ErrSurvivorsRemain) {
			return harnessStopResult{Stopped: len(stopped)}, harnessLocked(harnessStopMsgScan, binaryPath, nil, nil, err)
		}
	}

	// 5. Terminate only the confirmed external incarnations and prove
	// zero survivors with a final rescan.
	listing, complete = d.harnessHolderSnapshot()
	fresh, ok := d.harnessOwnedPIDs(listing)
	if !complete || !ok {
		return harnessStopResult{Stopped: len(stopped)}, harnessLocked(harnessStopMsgInventory, binaryPath, nil, nil, nil)
	}
	for _, pid := range fresh {
		ownedSet[pid] = true
	}
	ownedPIDs := make([]int, 0, len(ownedSet))
	for pid := range ownedSet {
		ownedPIDs = append(ownedPIDs, pid)
	}
	sort.Ints(ownedPIDs)
	res, err := wsproctree.StopConfirmedHarnessImages(ctx, wsproctree.HarnessImageScope{ImagePaths: images, OwnedPIDs: ownedPIDs}, targets, wsproctree.HarnessImageStopOptions{SettleTimeout: timing.terminate})
	count := len(stopped) + len(res.Terminated)

	// 6. A session relaunched meanwhile (or a holder that did not stop)
	// re-locks the binary.
	var remaining []HarnessUpdateSession
	if host != nil {
		remaining = host.HarnessUpdateSessions(name)
	}
	listing, complete = d.harnessHolderSnapshot()
	remaining = mergeHarnessSessions(remaining, harnessHolderMatches(listing, name))
	if err != nil || res.Final.Blocking() || len(remaining) > 0 || !complete {
		msg := harnessStopMsgRunning
		switch {
		case !complete:
			msg = harnessStopMsgInventory
		case len(remaining) > 0:
			msg = harnessStopMsgSessions
		case err != nil && !errors.Is(err, wsproctree.ErrSurvivorsRemain):
			msg = harnessStopMsgScan
		}
		if len(remaining) == 0 {
			remaining = nil
		}
		return harnessStopResult{Stopped: count}, harnessLocked(msg, binaryPath, harnessScanPIDs(res.Final), remaining, errors.Join(append([]error{err}, holderErrs...)...))
	}
	return harnessStopResult{Stopped: count}, nil
}
