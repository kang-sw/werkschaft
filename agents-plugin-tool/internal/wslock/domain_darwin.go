//go:build darwin

package wslock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// macOS <sys/proc.h> SZOMB: process has exited and cannot execute code,
// awaiting waitpid collection by its parent or launchd.
const (
	darwinSZOMB            = 5
	darwinSnapshotInterval = 250 * time.Millisecond
	// darwinSnapshotTTL sits below the watcher tick interval so a lone
	// watcher whose ticks wake with scheduling jitter (< 50ms) never
	// re-consumes its own previous capture; only watchers with other phases
	// share. Steady-state process-wide watcher sysctls stay at <= 1/TTL
	// (5 Hz); creation-forced refreshes and post-error retries may exceed it.
	darwinSnapshotTTL             = darwinSnapshotInterval - 50*time.Millisecond
	darwinMaxTrackedDescendants   = 1024
	darwinMaxEmptySnapshotRetries = 16
)

func gateScans() int { return 2 }

func initializeSupervisor() error { return nil }

// monotonicNow uses CLOCK_UPTIME_RAW, which is monotonic, immune to wall-clock
// adjustments, and does not advance while the machine sleeps.
func monotonicNow() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Sec)*time.Second + time.Duration(ts.Nsec)
}

func readBootIdentity() (string, uint64, error) {
	if raw, err := unix.Sysctl("kern.bootsessionuuid"); err == nil && strings.TrimSpace(raw) != "" {
		boot, err := sanitizeBootID(raw)
		if err != nil {
			return "", 0, err
		}
		return boot, 0, nil
	}
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("boot%d%06d", tv.Sec, tv.Usec), 0, nil
}

func localFilesystemStat(existingPath, resolvedPath string) error {
	var st unix.Statfs_t
	if err := unix.Statfs(existingPath, &st); err != nil {
		return err
	}
	fsType := unix.ByteSliceToString(st.Fstypename[:])
	mountPoint := unix.ByteSliceToString(st.Mntonname[:])
	return validateDarwinFS(fsType, st.Flags, mountPoint, resolvedPath)
}

func validateDarwinFS(fsType string, flags uint32, mountPoint, resolvedPath string) error {
	kind := strings.ToLower(strings.TrimSpace(fsType))
	if flags&unix.MNT_LOCAL == 0 {
		return fmt.Errorf("wslock: refusing non-local filesystem %q at %q", kind, mountPoint)
	}
	if isCloudSyncPath(mountPoint) || isCloudSyncPath(resolvedPath) {
		return fmt.Errorf("wslock: refusing cloud-synced mount %q", mountPoint)
	}
	switch kind {
	case "apfs", "hfs":
		return nil
	default:
		return fmt.Errorf("wslock: refusing unsupported filesystem %q at %q", kind, mountPoint)
	}
}

func touchFile(file *os.File) error {
	if file == nil {
		return errors.New("wslock: nil file")
	}
	rc, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var sysErr error
	if err := rc.Control(func(fd uintptr) {
		for {
			sysErr = unix.Futimes(int(fd), nil)
			if !errors.Is(sysErr, unix.EINTR) {
				return
			}
		}
	}); err != nil {
		return err
	}
	return sysErr
}

// directoryNames rewinds the held directory descriptor and enumerates entry
// names without opening or stat'ing individual entries.
func directoryNames(file *os.File) ([]string, error) {
	if file == nil {
		return nil, errors.New("wslock: nil directory file")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return file.Readdirnames(-1)
}

func darwinStartTime(tv unix.Timeval) uint64 {
	if tv.Sec < 0 || tv.Usec < 0 {
		return 0
	}
	return uint64(tv.Sec)*1_000_000 + uint64(tv.Usec)
}

type darwinDomain struct {
	identity     Identity
	mu           sync.Mutex
	kq           int
	dead         bool
	uncertain    bool
	uncertainErr error
	closed       bool
	emptyProven  bool
	nonmembers   map[int]uint64 // exact identities for this session, guarded by mu
	scan         func(context.Context, *unixProofWindow) ([]unixProcMember, error)
	// unixSupervisorWaiter is non-nil only for domains started here (the
	// single cmd.Wait owner); peer domains from openDomain leave it nil.
	*unixSupervisorWaiter

	// tracked records exact raw (pid -> P_starttime) pairs observed in the
	// supervisor's descendant tree via periodic syscall-only kern.proc.all
	// snapshots. This catches descendants observed before a setsid(2) escape;
	// a descendant that forks and calls setsid(2) between observations can
	// still escape (inherent Unix session limitation). Watchers share one
	// process-wide snapshot that may be up to one TTL (200ms) old when a tick
	// consumes it, so the worst-case unobserved fork+setsid window is about
	// one tick interval plus one TTL (~450ms) rather than one interval
	// (~250ms); a lone watcher still observes a fresh capture every tick.
	// Fence/Empty re-verify tracked pids with an uncached scan but cannot
	// recover a descendant the watcher never observed.
	tracked map[int]uint64
	// snapshots is the shared watcher snapshot cache (nil selects
	// darwinWatchSnapshots). created is read from the same cache clock once
	// the supervisor is known to exist; the watcher never consumes a capture
	// that began before it.
	snapshots *darwinSnapshotCache
	created   time.Time
	watchStop chan struct{}
	watchDone chan struct{}
	watchOnce sync.Once
}

// currentProcessNice returns the calling process's signed Unix nice value.
// Darwin libc getpriority(2) returns signed nice directly.
func currentProcessNice() (int, error) {
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		return 0, err
	}
	return int(int32(raw)), nil
}

func startDomain(cmd *exec.Cmd, id string) (Domain, error) {
	d, _, err := startDomainWithOptions(cmd, id, StartDomainOptions{})
	return d, err
}

func startDomainWithOptions(cmd *exec.Cmd, id string, _ StartDomainOptions) (Domain, string, error) {
	if cmd == nil {
		return nil, "", errors.New("wslock: nil command")
	}
	if id == "" {
		return nil, "", errors.New("wslock: empty domain id")
	}
	boot, ns, err := bootIdentity()
	if err != nil {
		return nil, "", err
	}
	prepareSessionCmd(cmd, nil)
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	pid := cmd.Process.Pid
	kq, err := registerDarwinExitWatch(pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, "", fmt.Errorf("wslock: watch supervisor pid %d: %w", pid, err)
	}
	kp, err := queryDarwinProc(pid)
	if err != nil {
		_ = unix.Close(kq)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, "", fmt.Errorf("wslock: inspect supervisor pid %d: %w", pid, err)
	}
	start := darwinStartTime(kp.Proc.P_starttime)
	if start == 0 {
		_ = unix.Close(kq)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, "", fmt.Errorf("wslock: zero start time for supervisor pid %d", pid)
	}
	d := &darwinDomain{
		identity: Identity{
			PID:       pid,
			Start:     start,
			Boot:      boot,
			Namespace: ns,
			Domain:    id,
		},
		kq:                   kq,
		tracked:              make(map[int]uint64),
		snapshots:            darwinWatchSnapshots,
		created:              darwinWatchSnapshots.now(),
		unixSupervisorWaiter: newUnixSupervisorWaiter(cmd),
	}
	if kp.Proc.P_stat == darwinSZOMB {
		d.mu.Lock()
		d.markDeadLocked()
		d.mu.Unlock()
	} else {
		d.startDescendantWatcher()
	}
	return d, "", nil
}

func openDomain(identity Identity) (Domain, error) {
	if identity.PID <= 0 || identity.Domain == "" {
		return nil, ErrProtocol
	}
	boot, ns, err := bootIdentity()
	if err != nil {
		return nil, err
	}
	if identity.Namespace != ns {
		return nil, ErrNamespace
	}
	if identity.Boot != boot {
		return &darwinDomain{identity: identity, kq: -1, dead: true}, nil
	}

	// Register EVFILT_PROC NOTE_EXIT before checking process identity so an
	// exit between identity verification and watch setup cannot be missed.
	kq, err := registerDarwinExitWatch(identity.PID)
	if errors.Is(err, unix.ESRCH) {
		return &darwinDomain{identity: identity, kq: -1, dead: true}, nil
	}
	if err != nil {
		return &darwinDomain{
			identity:     identity,
			kq:           -1,
			uncertain:    true,
			uncertainErr: fmt.Errorf("%w: %w", errDomainUnknown, err),
		}, nil
	}

	kp, err := queryDarwinProc(identity.PID)
	if errors.Is(err, os.ErrNotExist) {
		_ = unix.Close(kq)
		return &darwinDomain{identity: identity, kq: -1, dead: true}, nil
	}
	if err != nil {
		_ = unix.Close(kq)
		return &darwinDomain{
			identity:     identity,
			kq:           -1,
			uncertain:    true,
			uncertainErr: fmt.Errorf("%w: %w", errDomainUnknown, err),
		}, nil
	}

	gotStart := darwinStartTime(kp.Proc.P_starttime)
	if gotStart != identity.Start {
		// Fail closed on PID/SID reuse: never watch or fence an unrelated process.
		_ = unix.Close(kq)
		return &darwinDomain{
			identity:     identity,
			kq:           -1,
			uncertain:    true,
			uncertainErr: fmt.Errorf("%w (pid=%d want=%d got=%d)", errIdentityMismatch, identity.PID, identity.Start, gotStart),
		}, nil
	}
	if kp.Proc.P_stat == darwinSZOMB {
		_ = unix.Close(kq)
		return &darwinDomain{identity: identity, kq: -1, dead: true}, nil
	}
	d := &darwinDomain{
		identity:  identity,
		kq:        kq,
		tracked:   make(map[int]uint64),
		snapshots: darwinWatchSnapshots,
		created:   darwinWatchSnapshots.now(),
	}
	d.startDescendantWatcher()
	return d, nil
}

func (d *darwinDomain) startDescendantWatcher() {
	ticker := time.NewTicker(darwinSnapshotInterval)
	d.startDescendantWatcherWith(ticker.C, ticker.Stop)
}

// startDescendantWatcherWith starts the watcher on an injected tick source;
// stopTicks runs when the watcher exits.
func (d *darwinDomain) startDescendantWatcherWith(ticks <-chan time.Time, stopTicks func()) {
	d.watchStop = make(chan struct{})
	d.watchDone = make(chan struct{})
	go d.descendantWatchLoop(ticks, stopTicks)
}

func (d *darwinDomain) stopWatcherAsync() {
	if d.watchStop == nil {
		return
	}
	d.watchOnce.Do(func() { close(d.watchStop) })
}

func (d *darwinDomain) descendantWatchLoop(ticks <-chan time.Time, stopTicks func()) {
	defer close(d.watchDone)
	if stopTicks != nil {
		defer stopTicks()
	}
	for {
		select {
		case <-d.watchStop:
			return
		case <-ticks:
			if !d.snapshotDescendants() {
				return
			}
		}
	}
}

func (d *darwinDomain) snapshotCache() *darwinSnapshotCache {
	if d.snapshots != nil {
		return d.snapshots
	}
	return darwinWatchSnapshots
}

// snapshotDescendants consumes one shared syscall-only kern.proc.all index
// (zero file I/O) to record live descendant (pid, rawStart) identities in
// memory. Returns false once the supervisor is no longer live or has
// mismatched identity.
func (d *darwinDomain) snapshotDescendants() bool {
	idx, err := d.snapshotCache().get(d.created)
	if err != nil {
		return true
	}
	leaderAlive := false
	if start, zombie, ok := idx.lookup(d.identity.PID); ok {
		if start != d.identity.Start {
			d.markUncertain(fmt.Errorf("%w (pid=%d want=%d got=%d)", errIdentityMismatch, d.identity.PID, d.identity.Start, start))
			return false
		}
		leaderAlive = !zombie
	}
	// The leader itself is never a tracked descendant.
	liveStart := func(pid int) (uint64, bool) {
		if pid == d.identity.PID {
			return 0, false
		}
		start, ok := idx.live[pid]
		return start, ok
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.uncertain || d.dead {
		return false
	}
	if d.tracked == nil {
		d.tracked = make(map[int]uint64)
	}
	// Prune tracked entries that exited or whose PID was recycled to a new start time.
	queue := make([]int, 0, len(d.tracked)+1)
	if leaderAlive {
		queue = append(queue, d.identity.PID)
	}
	for pid, wantStart := range d.tracked {
		if curStart, ok := liveStart(pid); ok && curStart == wantStart {
			queue = append(queue, pid)
		} else {
			delete(d.tracked, pid)
		}
	}
	// BFS over atomic ppid edges inside the single kern.proc.all snapshot.
	visited := make(map[int]struct{}, len(queue))
	for _, root := range queue {
		visited[root] = struct{}{}
	}
	for len(queue) > 0 && len(d.tracked) < darwinMaxTrackedDescendants {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range idx.children[cur] {
			if _, seen := visited[child]; seen {
				continue
			}
			visited[child] = struct{}{}
			if start, ok := liveStart(child); ok && start != 0 {
				if len(d.tracked) < darwinMaxTrackedDescendants {
					d.tracked[child] = start
				}
				queue = append(queue, child)
			}
		}
	}
	return leaderAlive
}

func copyPIDStarts(src map[int]uint64) map[int]uint64 {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[int]uint64, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func prunePIDStarts(dst, live map[int]uint64) {
	for pid, wantStart := range dst {
		if curStart, ok := live[pid]; !ok || curStart != wantStart || wantStart == 0 {
			delete(dst, pid)
		}
	}
}

func (d *darwinDomain) trackedCopy() map[int]uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return copyPIDStarts(d.tracked)
}

func (d *darwinDomain) scanInputsCopy() (tracked, nonmembers map[int]uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return copyPIDStarts(d.tracked), copyPIDStarts(d.nonmembers)
}

func (d *darwinDomain) mergeNonmembers(cache *darwinProofCache) {
	if cache == nil || cache.lastS1 == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	prunePIDStarts(d.nonmembers, cache.lastS1)
	if len(cache.nonmembers) == 0 {
		return
	}
	if d.nonmembers == nil {
		d.nonmembers = make(map[int]uint64, len(cache.nonmembers))
	}
	for pid, start := range cache.nonmembers {
		if s1Start, ok := cache.lastS1[pid]; ok && s1Start == start && start != 0 {
			d.nonmembers[pid] = start
		}
	}
}

func registerDarwinExitWatch(pid int) (int, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return -1, err
	}
	unix.CloseOnExec(kq)
	change := unix.Kevent_t{
		Ident:  uint64(pid),
		Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ONESHOT,
		Fflags: unix.NOTE_EXIT,
	}
	for {
		_, err = unix.Kevent(kq, []unix.Kevent_t{change}, nil, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			_ = unix.Close(kq)
			return -1, err
		}
		return kq, nil
	}
}

func queryDarwinProc(pid int) (*unix.KinfoProc, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err == nil {
		return kp, nil
	}
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	// SysctlKinfoProc reports EIO when sysctl returns an empty buffer (n == 0).
	// Require the kernel's ESRCH proof before treating the process as absent.
	if errors.Is(err, unix.EIO) && errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
		return nil, os.ErrNotExist
	}
	return nil, err
}

func (d *darwinDomain) Identity() Identity { return d.identity }

func (d *darwinDomain) Probe() Liveness {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.uncertain {
		return Unknown
	}
	if d.dead {
		return Dead
	}
	if d.supervisorDone() {
		d.markDeadLocked()
		d.stopWatcherAsync()
		return Dead
	}
	if d.closed || d.kq < 0 {
		return Unknown
	}
	var ev [1]unix.Kevent_t
	var zero unix.Timespec
	for {
		n, err := unix.Kevent(d.kq, nil, ev[:], &zero)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return Unknown
		}
		if n == 0 {
			return Alive
		}
		if ev[0].Flags&unix.EV_ERROR != 0 {
			return Unknown
		}
		if ev[0].Filter == unix.EVFILT_PROC && ev[0].Fflags&unix.NOTE_EXIT != 0 {
			d.markDeadLocked()
			d.stopWatcherAsync()
			return Dead
		}
		return Alive
	}
}

func (d *darwinDomain) scanWindow(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
	if d.scan != nil {
		return d.scan(ctx, w)
	}
	return d.scanWindowFrom(ctx, w, darwinProcBuffers, unix.Getsid)
}

func (d *darwinDomain) scanWindowFrom(ctx context.Context, w *unixProofWindow, pool *darwinProcPool, getsid func(int) (int, error)) ([]unixProcMember, error) {
	lease := pool.acquire()
	defer lease.release()
	// Each capture is fresh; S1 derivation finishes before S2 reuses scratch.
	return d.scanWindowWith(ctx, w, lease.snapshot, getsid, unixFenceBackoff, time.Now)
}

func (d *darwinDomain) scanWindowWith(
	ctx context.Context,
	w *unixProofWindow,
	snapshot func() ([]unix.KinfoProc, error),
	getsid func(int) (int, error),
	backoff func(context.Context, int) error,
	now func() time.Time,
) ([]unixProcMember, error) {
	tracked, nonmembers := d.scanInputsCopy()
	cache := &darwinProofCache{nonmembers: nonmembers}
	members, err := darwinSessionWindow(ctx, d.identity.PID, d.identity.Start, tracked, true, w, cache, snapshot, getsid, backoff, now)
	d.mergeNonmembers(cache)
	return members, err
}

func (d *darwinDomain) proveEmpty() {
	d.mu.Lock()
	d.emptyProven = true
	d.mu.Unlock()
}

func (d *darwinDomain) Empty() (bool, error) { return d.emptyContext(context.Background()) }

func (d *darwinDomain) emptyContext(ctx context.Context) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	if d.uncertain {
		err := d.uncertainErr
		d.mu.Unlock()
		return false, err
	}
	proven := d.emptyProven
	d.mu.Unlock()
	if proven {
		return true, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	switch d.Probe() {
	case Alive:
		return false, nil
	case Unknown:
		return false, errDomainUnknown
	}
	w := &unixProofWindow{}
	members, err := d.scanWindow(ctx, w)
	if err != nil {
		if errors.Is(err, errIdentityMismatch) {
			d.markUncertain(err)
		}
		return false, w.classify(ctx, d.Probe(), err)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(members) != 0 {
		return false, nil
	}
	if d.Probe() != Dead {
		return false, errDomainUnknown
	}
	d.proveEmpty()
	return true, nil
}

func (d *darwinDomain) Fence(ctx context.Context) (result error) {
	defer func() { result = classifyAccessDenied(result) }()
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	if d.uncertain {
		err := d.uncertainErr
		d.mu.Unlock()
		return err
	}

	d.mu.Unlock()

	for attempt := 0; ; attempt++ {
		w := &unixProofWindow{}
		members, err := d.scanWindow(ctx, w)
		if err != nil {
			if errors.Is(err, errIdentityMismatch) {
				d.markUncertain(err)
			}
			return w.classify(ctx, d.Probe(), err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		leaderState := d.Probe()
		if leaderState == Unknown {
			d.mu.Lock()
			uncertain := d.uncertain
			uErr := d.uncertainErr
			d.mu.Unlock()
			if uncertain && uErr != nil {
				return uErr
			}
			return errDomainUnknown
		}
		if len(members) == 0 && leaderState == Dead {
			d.markDead()
			d.proveEmpty()
			return nil
		}
		if err := signalUnixMembers(members, func(m unixProcMember) error {
			return darwinKillVerifiedMember(d.identity.PID, m)
		}); err != nil {
			return err
		}
		if err := unixFenceBackoff(ctx, attempt); err != nil {
			return err
		}
	}
}

// darwinKillVerifiedMember re-verifies the target process's exact raw start
// time (and session membership for non-cached session members) immediately
// before sending SIGKILL so a recycled PID or process group is never signaled.
// Because macOS has no pidfd_send_signal, a narrow userspace window remains
// between sysctl verification and kill(2).
func darwinKillVerifiedMember(targetSID int, m unixProcMember) error {
	kp, err := queryDarwinProc(m.pid)
	if errors.Is(err, unix.EPERM) {
		return err
	}
	if err != nil || kp.Proc.P_stat == darwinSZOMB {
		return nil
	}
	if darwinStartTime(kp.Proc.P_starttime) != m.start {
		return nil
	}
	if !m.fromCache {
		sid, err := unix.Getsid(m.pid)
		if errors.Is(err, unix.EPERM) {
			return err
		}
		if err != nil || sid != targetSID {
			return nil
		}
	}
	err = unix.Kill(m.pid, unix.SIGKILL)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	return err
}

func (d *darwinDomain) Close() error {
	d.stopWatcherAsync()
	if d.watchDone != nil {
		<-d.watchDone
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.uncertain && d.supervisorDone() {
		d.markDeadLocked()
	}
	d.closed = true
	if d.kq >= 0 {
		err := unix.Close(d.kq)
		d.kq = -1
		return err
	}
	return nil
}

// markDeadLocked is the single idempotent death latch shared by the kqueue
// NOTE_EXIT path, the waiter-done path in Probe, and Close's non-blocking
// drain. d.mu must be held. An uncertain domain keeps reporting Unknown
// (Probe checks uncertain first), so this latch never overrides fail-closed
// uncertainty.
func (d *darwinDomain) markDeadLocked() {
	if d.dead {
		return
	}
	d.dead = true
	if d.kq >= 0 {
		_ = unix.Close(d.kq)
		d.kq = -1
	}
}

func (d *darwinDomain) markDead() {
	d.mu.Lock()
	d.markDeadLocked()
	d.mu.Unlock()
	d.stopWatcherAsync()
}

func (d *darwinDomain) markUncertain(err error) {
	d.mu.Lock()
	d.uncertain = true
	d.uncertainErr = err
	if d.kq >= 0 {
		_ = unix.Close(d.kq)
		d.kq = -1
	}
	d.mu.Unlock()
	d.stopWatcherAsync()
}

// darwinSessionMembers enumerates live (non-zombie) processes in session
// targetSID plus any still-live exact (pid, rawStart) entries from tracked.
//
// On modern macOS XNU, KinfoProc.Eproc.Sess is redacted to 0x0 for KASLR and
// KERN_PROC_SESSION returns ENOENT, leaving getsid(2) as the sole kernel SID
// query. To prevent a process P in snapshot S1 from forking C and exiting before
// getsid(P) runs (causing ESRCH to mask C), requireStableEmpty demands that no
// same-UID candidate process vanishes (ESRCH) and confirms via a second atomic
// kern.proc.all snapshot S2 that no checked same-UID process suffered PID reuse
// (different P_starttime) across the getsid pass, caching surviving S1->S2
// verified (pid, P_starttime) nonmembers and retrying up to a bound if the
// process table does not stabilize.
func darwinSessionMembers(ctx context.Context, targetSID int, leaderStart uint64, tracked map[int]uint64, requireStableEmpty bool) ([]unixProcMember, error) {
	lease := darwinProcBuffers.acquire()
	defer lease.release()
	return darwinSessionMembersWith(ctx, targetSID, leaderStart, tracked, requireStableEmpty,
		lease.snapshot, unixFenceBackoff)
}

func darwinSessionMembersWith(ctx context.Context, targetSID int, leaderStart uint64, tracked map[int]uint64, requireStableEmpty bool,
	snapshot func() ([]unix.KinfoProc, error), backoff func(context.Context, int) error,
) ([]unixProcMember, error) {
	return darwinSessionWindow(ctx, targetSID, leaderStart, tracked, requireStableEmpty, &unixProofWindow{}, &darwinProofCache{}, snapshot, unix.Getsid, backoff, time.Now)
}

// darwinProofCache belongs to one scan window, seeded from and merged back
// into darwinDomain.nonmembers. lastS1 bounds what can survive a merge with
// concurrently updated domain nonmembers.
type darwinProofCache struct {
	nonmembers map[int]uint64
	lastS1     map[int]uint64
}

func darwinSameUID(kp *unix.KinfoProc, selfUID, selfEUID int) bool {
	return selfEUID == 0 || int(kp.Eproc.Pcred.P_ruid) == selfUID || int(kp.Eproc.Ucred.Uid) == selfEUID
}

func darwinKnownNonmember(pid int, start uint64, checkedStarts, checkedForeign, nonmembers map[int]uint64) bool {
	if start == 0 {
		return false
	}
	if s, ok := checkedStarts[pid]; ok && s == start {
		return true
	}
	if s, ok := checkedForeign[pid]; ok && s == start {
		return true
	}
	if s, ok := nonmembers[pid]; ok && s == start {
		return true
	}
	return false
}

func darwinSessionWindow(ctx context.Context, targetSID int, leaderStart uint64, tracked map[int]uint64, requireStableEmpty bool, w *unixProofWindow, cache *darwinProofCache,
	snapshot func() ([]unix.KinfoProc, error), getsid func(int) (int, error), backoff func(context.Context, int) error, now func() time.Time,
) ([]unixProcMember, error) {
	if cache == nil {
		cache = &darwinProofCache{}
	}
	if cache.nonmembers == nil {
		cache.nonmembers = make(map[int]uint64)
	}
	nonmembers := cache.nonmembers
	var elapsed time.Duration
	selfUID := os.Getuid()
	selfEUID := os.Geteuid()

	for attempt := 0; attempt < darwinMaxEmptySnapshotRetries; attempt++ {
		// Immediate rescans can exhaust every attempt during one process-exit
		// burst. Space retries while retaining the bound and stable-empty proof.
		if attempt > 0 {
			if !unixProofRetryFits(ctx, now(), elapsed, attempt-1) {
				break
			}
			if err := backoff(ctx, attempt-1); err != nil {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		started := now()
		w.attempts++
		s1, err := snapshot()
		if err != nil {
			return nil, err
		}
		members, s1Starts, checkedStarts, checkedForeign, sawVanished, err := scanDarwinSnapshot(s1, targetSID, leaderStart, tracked, selfUID, selfEUID, nonmembers, getsid)
		w.memberSeen = w.memberSeen || len(members) > 0
		if err != nil {
			return nil, err
		}
		cache.lastS1 = s1Starts
		prunePIDStarts(nonmembers, s1Starts)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(members) > 0 || !requireStableEmpty {
			return members, nil
		}
		// Preserve the drain budget when only foreign checks succeeded.
		// Their cache entries can wait for a pass that needs S2.
		if sawVanished && len(checkedStarts) == 0 {
			elapsed = now().Sub(started)
			continue
		}

		// Confirm via a second atomic kern.proc.all snapshot S2 that no checked
		// same-UID process suffered PID reuse between S1 and getsid, confirm
		// surviving (pid, P_starttime) nonmembers into nonmembers, and check
		// that no newly visible process belongs to targetSID or tracked.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s2, err := snapshot()
		if err != nil {
			return nil, err
		}
		s2Starts := make(map[int]uint64, len(s2))
		s2Restart := false
		for i := range s2 {
			kp := &s2[i]
			pid := int(kp.Proc.P_pid)
			if pid <= 0 {
				continue
			}
			start := darwinStartTime(kp.Proc.P_starttime)
			if pid == targetSID {
				if start != leaderStart {
					return nil, fmt.Errorf("%w (pid=%d want=%d got=%d)", errIdentityMismatch, targetSID, leaderStart, start)
				}
				if kp.Proc.P_stat != darwinSZOMB {
					w.memberSeen = true
					s2Restart = true
					continue
				}
				continue
			}
			if kp.Proc.P_stat == darwinSZOMB {
				// Even an exited replacement may have been classified by getsid
				// after S1; its changed identity still invalidates that proof.
				if start1, ok := checkedStarts[pid]; ok && start1 != start {
					s2Restart = true
				}
				continue
			}
			s2Starts[pid] = start
			if int(kp.Eproc.Pgid) == targetSID {
				w.memberSeen = true
				s2Restart = true
				continue
			}
			if wantStart, ok := tracked[pid]; ok && wantStart == start {
				w.memberSeen = true
				s2Restart = true
				continue
			}
			if !darwinKnownNonmember(pid, start, checkedStarts, checkedForeign, nonmembers) {
				// Process appeared after S1 (or has start == 0 / reused PID):
				// check if it belongs to targetSID. Verified S2 newcomers are not
				// cached in nonmembers until confirmed S1->S2 on a later pass.
				sameUID := darwinSameUID(kp, selfUID, selfEUID)
				sid, err := getsid(pid)
				if errors.Is(err, unix.ESRCH) {
					// S2 has no later snapshot to backstop a vanished foreign
					// process, but a target-session S2 newcomer requires an S1
					// ancestor member that slipped through; without a same-UID
					// S1 vanish, that slip must itself be a foreign-UID
					// ESRCH/EPERM already inside the foreign-UID exemption.
					if sameUID {
						s2Restart = true
					}
					continue
				}
				if errors.Is(err, unix.EPERM) {
					if !sameUID {
						continue
					}
					return nil, fmt.Errorf("wslock: getsid(%d): %w", pid, err)
				}
				if err != nil {
					return nil, fmt.Errorf("wslock: getsid(%d): %w", pid, err)
				}
				if sid == targetSID {
					w.memberSeen = true
					s2Restart = true
					continue
				}
			}
		}
		stable := true
		for pid, start1 := range checkedStarts {
			start2, ok := s2Starts[pid]
			if !ok {
				continue
			}
			if start2 != start1 {
				stable = false
				continue
			}
			if start1 != 0 {
				nonmembers[pid] = start1
			}
		}
		for pid, start1 := range checkedForeign {
			if start1 == 0 {
				continue
			}
			if start2, ok := s2Starts[pid]; ok && start2 == start1 {
				nonmembers[pid] = start1
			}
		}
		elapsed = now().Sub(started)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if stable && !s2Restart && !sawVanished {
			return nil, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errUnstableSnapshot
}

func scanDarwinSnapshot(procs []unix.KinfoProc, targetSID int, leaderStart uint64, tracked map[int]uint64, selfUID, selfEUID int, nonmembers map[int]uint64, getsid func(int) (int, error)) (members []unixProcMember, s1Starts, checkedSameUID, checkedForeign map[int]uint64, sawVanished bool, err error) {
	s1Starts = make(map[int]uint64, len(procs))
	checkedSameUID = make(map[int]uint64, len(procs))
	checkedForeign = make(map[int]uint64)
	seen := make(map[int]struct{})
	for i := range procs {
		kp := &procs[i]
		pid := int(kp.Proc.P_pid)
		if pid <= 0 {
			continue
		}
		start := darwinStartTime(kp.Proc.P_starttime)
		if pid == targetSID {
			if start != leaderStart {
				return members, nil, nil, nil, false, fmt.Errorf("%w (pid=%d want=%d got=%d)", errIdentityMismatch, targetSID, leaderStart, start)
			}
			if kp.Proc.P_stat == darwinSZOMB {
				continue
			}
			s1Starts[pid] = start
			seen[pid] = struct{}{}
			members = append(members, unixProcMember{
				pid:   pid,
				pgid:  int(kp.Eproc.Pgid),
				start: start,
			})
			continue
		}
		if kp.Proc.P_stat == darwinSZOMB {
			continue
		}
		s1Starts[pid] = start
		// Fast atomic membership check inside kern.proc.all for primary pgrp
		// and exact tracked descendant identities.
		if int(kp.Eproc.Pgid) == targetSID {
			if _, dup := seen[pid]; !dup {
				seen[pid] = struct{}{}
				members = append(members, unixProcMember{
					pid:   pid,
					pgid:  int(kp.Eproc.Pgid),
					start: start,
				})
			}
			continue
		}
		if wantStart, ok := tracked[pid]; ok && wantStart == start {
			if _, dup := seen[pid]; !dup {
				seen[pid] = struct{}{}
				members = append(members, unixProcMember{
					pid:       pid,
					pgid:      int(kp.Eproc.Pgid),
					start:     start,
					fromCache: true,
				})
			}
			continue
		}

		if nmStart, ok := nonmembers[pid]; ok && nmStart == start && start != 0 {
			continue
		}
		sameUID := darwinSameUID(kp, selfUID, selfEUID)
		sid, sidErr := getsid(pid)
		if errors.Is(sidErr, unix.ESRCH) {
			if sameUID {
				sawVanished = true
			}
			continue
		}
		if errors.Is(sidErr, unix.EPERM) {
			if !sameUID {
				continue
			}
			return members, nil, nil, nil, false, fmt.Errorf("wslock: getsid(%d): %w", pid, sidErr)
		}
		if sidErr != nil {
			return members, nil, nil, nil, false, fmt.Errorf("wslock: getsid(%d): %w", pid, sidErr)
		}
		if sid == targetSID {
			if _, dup := seen[pid]; !dup {
				seen[pid] = struct{}{}
				members = append(members, unixProcMember{
					pid:   pid,
					pgid:  int(kp.Eproc.Pgid),
					start: start,
				})
			}
			continue
		}
		if sameUID {
			checkedSameUID[pid] = start
		} else if start != 0 {
			checkedForeign[pid] = start
		}
	}
	return members, s1Starts, checkedSameUID, checkedForeign, sawVanished, nil
}
