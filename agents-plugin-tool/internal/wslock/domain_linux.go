//go:build linux

package wslock

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	linuxGetdentsBufSize         = 64 * 1024
	linuxMaxEmptySnapshotRetries = 16
)

// Linux statfs magic numbers (32-bit unsigned values across 32/64-bit arches).
const (
	linuxMagicExtFS     uint32 = 0x0000EF53
	linuxMagicXFS       uint32 = 0x58465342
	linuxMagicBtrfs     uint32 = 0x9123683E
	linuxMagicTmpfs     uint32 = 0x01021994
	linuxMagicRamfs     uint32 = 0x858458F6
	linuxMagicZFS       uint32 = 0x2FC12FC1
	linuxMagicF2FS      uint32 = 0xF2F52010
	linuxMagicBcachefs  uint32 = 0xCA451A4E
	linuxMagicJFS       uint32 = 0x3153464A
	linuxMagicReiserFS  uint32 = 0x52654973
	linuxMagicOverlayFS uint32 = 0x794C7630
)

func gateScans() int { return 1 }

// initializeSupervisor configures the supervisor as a Linux child subreaper
// before it forks any workload processes.
func initializeSupervisor() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

// monotonicNow uses CLOCK_MONOTONIC, which is monotonic and does not advance
// while the system is suspended.
func monotonicNow() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Sec)*time.Second + time.Duration(ts.Nsec)
}

func readBootIdentity() (string, uint64, error) {
	var ns unix.Stat_t
	if err := unix.Stat("/proc/self/ns/pid", &ns); err != nil {
		return "", 0, fmt.Errorf("wslock: stat pid namespace: %w", err)
	}
	if data, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil {
		boot, err := sanitizeBootID(string(data))
		if err == nil {
			return boot, uint64(ns.Ino), nil
		}
	}
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return "", 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "btime ") {
			raw := strings.TrimSpace(strings.TrimPrefix(line, "btime "))
			if raw != "" {
				return "btime" + raw, uint64(ns.Ino), nil
			}
		}
	}
	return "", 0, errors.New("wslock: unable to determine Linux boot identity")
}

func localFilesystemStat(existingPath, resolvedPath string) error {
	var st unix.Statfs_t
	if err := unix.Statfs(existingPath, &st); err != nil {
		return err
	}
	return validateLinuxFS(uint32(st.Type), resolvedPath)
}

func validateLinuxFS(fsMagic uint32, resolvedPath string) error {
	if isCloudSyncPath(resolvedPath) {
		return fmt.Errorf("wslock: refusing cloud-synced path %q", resolvedPath)
	}
	switch fsMagic {
	case linuxMagicExtFS,
		linuxMagicXFS,
		linuxMagicBtrfs,
		linuxMagicTmpfs,
		linuxMagicRamfs,
		linuxMagicZFS,
		linuxMagicF2FS,
		linuxMagicBcachefs,
		linuxMagicJFS,
		linuxMagicReiserFS,
		linuxMagicOverlayFS:
		return nil
	default:
		return fmt.Errorf("wslock: refusing non-local or unsupported Linux filesystem magic 0x%x for %q", fsMagic, resolvedPath)
	}
}

// touchFile invokes utimensat(fd, NULL, NULL, 0) (Linux futimens) directly on
// the open descriptor without opening or resolving any path.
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
			_, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, fd, 0, 0, 0, 0, 0)
			if errno == unix.EINTR {
				continue
			}
			if errno != 0 {
				sysErr = errno
			}
			return
		}
	}); err != nil {
		return err
	}
	return sysErr
}

// directoryNames rewinds the held directory descriptor and enumerates entry
// names using raw unix.Getdents with a 64 KiB buffer.
func directoryNames(file *os.File) ([]string, error) {
	if file == nil {
		return nil, errors.New("wslock: nil directory file")
	}
	rc, err := file.SyscallConn()
	if err != nil {
		return nil, err
	}
	var (
		names  []string
		sysErr error
	)
	if err := rc.Control(func(fd uintptr) {
		names, sysErr = getdentsNames(int(fd))
	}); err != nil {
		return nil, err
	}
	if sysErr != nil {
		return nil, sysErr
	}
	return names, nil
}

func getdentsNames(fd int) ([]string, error) {
	if _, err := unix.Seek(fd, 0, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, linuxGetdentsBufSize)
	var names []string
	for {
		n, err := unix.Getdents(fd, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return names, nil
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
	}
}

type linuxProcStat struct {
	state   byte
	pgrp    int
	sid     int
	threads int
	start   uint64
}

func (s linuxProcStat) isDead() bool {
	// A thread-group leader in Z/X/x still has live or exiting sibling threads
	// until num_threads drops to 1 (matching kernel thread_group_empty on pidfd).
	return (s.state == 'Z' || s.state == 'X' || s.state == 'x') && s.threads <= 1
}

func linuxReadProcStat(pid int) (linuxProcStat, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return linuxProcStat{}, err
	}
	return parseLinuxProcStat(data)
}

func parseLinuxProcStat(data []byte) (linuxProcStat, error) {
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return linuxProcStat{}, errors.New("wslock: malformed /proc stat")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) <= 19 || len(fields[0]) == 0 {
		return linuxProcStat{}, errors.New("wslock: truncated /proc stat")
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return linuxProcStat{}, err
	}
	sid, err := strconv.Atoi(fields[3])
	if err != nil {
		return linuxProcStat{}, err
	}
	threads, err := strconv.Atoi(fields[17])
	if err != nil {
		return linuxProcStat{}, err
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return linuxProcStat{}, err
	}
	return linuxProcStat{
		state:   fields[0][0],
		pgrp:    pgrp,
		sid:     sid,
		threads: threads,
		start:   start,
	}, nil
}

type linuxDomain struct {
	identity     Identity
	mu           sync.Mutex
	pidfd        int
	dead         bool
	uncertain    bool
	uncertainErr error
	closed       bool
	emptyProven  bool
	scan         func(context.Context, *unixProofWindow) ([]unixProcMember, error)
	// unixSupervisorWaiter is non-nil only for domains started here (the
	// single cmd.Wait owner); peer domains from openDomain leave it nil.
	*unixSupervisorWaiter
}

func linuxRawPriorityToNice(raw int) int {
	return 20 - raw
}

// currentProcessNice returns the calling thread's signed Unix nice value.
// Linux's raw getpriority(2) syscall returns kernel-biased (20 - nice) so
// negative nice values remain positive and distinct from -errno.
func currentProcessNice() (int, error) {
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		return 0, err
	}
	return linuxRawPriorityToNice(raw), nil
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
	prepareSessionCmd(cmd, func(attr *syscall.SysProcAttr) {
		attr.Pdeathsig = syscall.SIGKILL
	})
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	pid := cmd.Process.Pid
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, "", fmt.Errorf("wslock: pidfd_open(%d): %w", pid, err)
	}
	st, err := linuxReadProcStat(pid)
	if err != nil {
		_ = unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0)
		_ = unix.Close(pidfd)
		_ = cmd.Wait()
		return nil, "", fmt.Errorf("wslock: read /proc/%d/stat: %w", pid, err)
	}
	d := &linuxDomain{
		identity: Identity{
			PID:       pid,
			Start:     st.start,
			Boot:      boot,
			Namespace: ns,
			Domain:    id,
		},
		pidfd:                pidfd,
		unixSupervisorWaiter: newUnixSupervisorWaiter(cmd),
	}
	if st.isDead() {
		_ = d.Probe()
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
		return &linuxDomain{identity: identity, pidfd: -1, dead: true}, nil
	}

	// Open pidfd before reading /proc/<pid>/stat so the descriptor is bound to
	// the exact process instance verified immediately afterwards.
	pidfd, err := unix.PidfdOpen(identity.PID, 0)
	if errors.Is(err, unix.ESRCH) {
		return &linuxDomain{identity: identity, pidfd: -1, dead: true}, nil
	}
	if err != nil {
		return &linuxDomain{
			identity:     identity,
			pidfd:        -1,
			uncertain:    true,
			uncertainErr: fmt.Errorf("%w: pidfd_open(%d): %w", errDomainUnknown, identity.PID, err),
		}, nil
	}

	st, err := linuxReadProcStat(identity.PID)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
		_ = unix.Close(pidfd)
		return &linuxDomain{identity: identity, pidfd: -1, dead: true}, nil
	}
	if err != nil {
		_ = unix.Close(pidfd)
		return &linuxDomain{
			identity:     identity,
			pidfd:        -1,
			uncertain:    true,
			uncertainErr: fmt.Errorf("%w: %w", errDomainUnknown, err),
		}, nil
	}
	if st.start != identity.Start {
		// Fail closed on PID/SID reuse: never watch or fence an unrelated process.
		_ = unix.Close(pidfd)
		return &linuxDomain{
			identity:     identity,
			pidfd:        -1,
			uncertain:    true,
			uncertainErr: fmt.Errorf("%w (pid=%d want=%d got=%d)", errIdentityMismatch, identity.PID, identity.Start, st.start),
		}, nil
	}
	d := &linuxDomain{identity: identity, pidfd: pidfd}
	if st.isDead() {
		_ = d.Probe()
	}
	return d, nil
}

func (d *linuxDomain) Identity() Identity { return d.identity }

// Probe checks the held pidfd via non-blocking poll(2): zero /proc opens on
// every steady-state scan of a known peer.
func (d *linuxDomain) Probe() Liveness {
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
		return Dead
	}
	if d.closed || d.pidfd < 0 {
		return Unknown
	}
	fds := []unix.PollFd{{Fd: int32(d.pidfd), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return Unknown
		}
		if n == 0 {
			return Alive
		}
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0 {
			d.markDeadLocked()
			return Dead
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLNVAL) != 0 {
			return Unknown
		}
		return Alive
	}
}

func (d *linuxDomain) scanWindow(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
	if d.scan != nil {
		return d.scan(ctx, w)
	}
	return linuxSessionMembers(ctx, d.identity.PID, d.identity.Start, true, w)
}

func (d *linuxDomain) proveEmpty() {
	d.mu.Lock()
	d.emptyProven = true
	d.mu.Unlock()
}

func (d *linuxDomain) Empty() (bool, error) { return d.emptyContext(context.Background()) }

func (d *linuxDomain) emptyContext(ctx context.Context) (bool, error) {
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

func (d *linuxDomain) Fence(ctx context.Context) (result error) {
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
	if d.pidfd >= 0 {
		if err := unix.PidfdSendSignal(d.pidfd, unix.SIGKILL, nil, 0); errors.Is(err, unix.EPERM) {
			d.mu.Unlock()
			return err
		}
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
			return linuxKillVerifiedMember(d.identity.PID, m)
		}); err != nil {
			return err
		}
		if err := unixFenceBackoff(ctx, attempt); err != nil {
			return err
		}
	}
}

// linuxKillVerifiedMember opens a pidfd first, then verifies that /proc/<pid>/stat
// still matches the exact raw start time and target SID before signaling via
// pidfd_send_signal (kernel-atomic against PID and process-group reuse).
func linuxKillVerifiedMember(targetSID int, m unixProcMember) error {
	pfd, err := unix.PidfdOpen(m.pid, 0)
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		return err
	}
	defer unix.Close(pfd)
	st, err := linuxReadProcStat(m.pid)
	if errors.Is(err, unix.EPERM) {
		return err
	}
	if err != nil || st.isDead() || st.start != m.start || st.sid != targetSID {
		return nil
	}
	err = unix.PidfdSendSignal(pfd, unix.SIGKILL, nil, 0)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	return err
}

func (d *linuxDomain) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.uncertain && d.supervisorDone() {
		d.markDeadLocked()
	}
	d.closed = true
	if d.pidfd >= 0 {
		err := unix.Close(d.pidfd)
		d.pidfd = -1
		return err
	}
	return nil
}

// markDeadLocked is the idempotent death latch shared by the pidfd poll and
// the waiter paths. d.mu must be held.
func (d *linuxDomain) markDeadLocked() {
	if d.dead {
		return
	}
	d.dead = true
	if d.pidfd >= 0 {
		_ = unix.Close(d.pidfd)
		d.pidfd = -1
	}
}

func (d *linuxDomain) markDead() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.markDeadLocked()
}

func (d *linuxDomain) markUncertain(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.uncertain = true
	d.uncertainErr = err
	if d.pidfd >= 0 {
		_ = unix.Close(d.pidfd)
		d.pidfd = -1
	}
}

// linuxScanner keeps all /proc and syscall seams local to one check.
type linuxScanner struct {
	list    func(visit func(string) error) error
	getsid  func(int) (int, error)
	stat    func(int) (linuxProcStat, error)
	owner   func(string) (uint32, error)
	backoff func(context.Context, int) error
	now     func() time.Time
}

// visitLinuxProcNames classifies each bounded batch before reading the next,
// limiting both transient listing memory and the listing-to-getsid race window.
func visitLinuxProcNames(dir *os.File, visit func(string) error) error {
	for {
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if visitErr := visit(name); visitErr != nil {
				return visitErr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// linuxSessionMembers lists live (non-zombie) processes in session targetSID.
// If targetSID currently exists with a different raw start time, it fails closed
// with errIdentityMismatch so an unrelated reused session is never signaled.
// Because Linux /proc enumeration is not kernel-atomic (pidfd alone does not
// provide an atomic session snapshot), requireStableEmpty performs a bounded
// double /proc pass. Unclassified mid-scan vanishes force retries; verified
// non-member exits do not. Sustained unclassified churn fails closed.
func linuxSessionMembers(ctx context.Context, targetSID int, leaderStart uint64, requireStableEmpty bool, w *unixProofWindow) ([]unixProcMember, error) {
	return linuxSessionMembersWith(ctx, targetSID, leaderStart, requireStableEmpty, w, linuxScanner{
		list: func(visit func(string) error) error {
			dir, err := os.Open("/proc")
			if err != nil {
				return err
			}
			defer dir.Close()
			return visitLinuxProcNames(dir, visit)
		}, getsid: unix.Getsid, stat: linuxReadProcStat,
		owner: func(name string) (uint32, error) {
			var st unix.Stat_t
			err := unix.Stat("/proc/"+name, &st)
			return st.Uid, err
		},
		backoff: unixFenceBackoff, now: time.Now,
	})
}

func linuxSessionMembersWith(ctx context.Context, targetSID int, leaderStart uint64, requireStableEmpty bool, w *unixProofWindow, scan linuxScanner) ([]unixProcMember, error) {
	// PID plus last observation, revalidated by getsid each pass. Reading stat
	// for non-members adds I/O without resolving a vanish after PID reuse.
	nonmembers := make(map[int]bool)
	var elapsed time.Duration
	for attempt := 0; attempt < linuxMaxEmptySnapshotRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if attempt > 0 {
			if !unixProofRetryFits(ctx, scan.now(), elapsed, attempt-1) {
				break
			}
			if err := scan.backoff(ctx, attempt-1); err != nil {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		started := scan.now()
		w.attempts++
		members, vanished, err := scanLinuxProcPass(targetSID, leaderStart, uint32(os.Getuid()), uint32(os.Geteuid()), nonmembers, scan, w)
		w.memberSeen = w.memberSeen || len(members) > 0
		if err != nil {
			return nil, err
		}
		if len(members) > 0 || !requireStableEmpty {
			return members, nil
		}
		if !vanished {
			members, vanished, err = scanLinuxProcPass(targetSID, leaderStart, uint32(os.Getuid()), uint32(os.Geteuid()), nonmembers, scan, w)
			w.memberSeen = w.memberSeen || len(members) > 0
			if err != nil {
				return nil, err
			}
			if len(members) > 0 {
				return members, nil
			}
			if !vanished {
				return nil, ctx.Err()
			}
		}
		elapsed = scan.now().Sub(started)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errUnstableSnapshot
}

func scanLinuxProcPass(targetSID int, leaderStart uint64, selfUID, selfEUID uint32, nonmembers map[int]bool, scan linuxScanner, w *unixProofWindow) (members []unixProcMember, sawVanished bool, err error) {
	st, err := scan.stat(targetSID)
	if err == nil {
		if st.start != leaderStart {
			return members, false, fmt.Errorf("%w (pid=%d want=%d got=%d)", errIdentityMismatch, targetSID, leaderStart, st.start)
		}
		if !st.isDead() {
			members = append(members, unixProcMember{
				pid:   targetSID,
				pgid:  st.pgrp,
				start: st.start,
			})
		}
	} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, unix.ESRCH) {
		return members, false, err
	}

	err = scan.list(func(name string) error {
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 || pid == targetSID {
			return nil
		}
		sid, err := scan.getsid(pid)
		if errors.Is(err, unix.ESRCH) {
			if !nonmembers[pid] {
				sawVanished = true
			}
			return nil
		}
		if errors.Is(err, unix.EPERM) {
			delete(nonmembers, pid)
			uid, ownerErr := scan.owner(name)
			if selfEUID != 0 && ownerErr == nil && uid != selfUID && uid != selfEUID {
				return nil
			}
			return fmt.Errorf("wslock: getsid(%d): %w", pid, err)
		}
		if err != nil {
			return fmt.Errorf("wslock: getsid(%d): %w", pid, err)
		}
		if sid != targetSID {
			nonmembers[pid] = true
			return nil
		}
		delete(nonmembers, pid)
		childStat, err := scan.stat(pid)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
			// Target session observed, but liveness is unknown after the vanish.
			w.memberSeen = true
			sawVanished = true
			return nil
		}
		if err != nil {
			return err
		}
		if childStat.sid != targetSID || childStat.isDead() {
			return nil
		}
		// Only a stat-confirmed live target member supplies member evidence.
		w.memberSeen = true
		members = append(members, unixProcMember{
			pid:   pid,
			pgid:  childStat.pgrp,
			start: childStat.start,
		})
		return nil
	})
	return members, sawVanished, err
}
