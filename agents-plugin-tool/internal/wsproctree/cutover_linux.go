//go:build linux

package wsproctree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type linuxCutoverBackend struct{}

func newProductionCutoverBackend() CutoverBackend { return linuxCutoverBackend{} }

const cutoverUserHZ = 100

func (linuxCutoverBackend) SelfPID() int { return os.Getpid() }

func (linuxCutoverBackend) CurrentUser(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("uid:%d", syscall.Geteuid()), nil
}

func (linuxCutoverBackend) List(ctx context.Context) ([]ProcInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return nil, err
	}
	boot, _ := linuxBootTime()
	out := make([]ProcInfo, 0, len(names))
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		p, ok := readLinuxProc(pid, boot, false)
		if ok {
			out = append(out, p)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (linuxCutoverBackend) Inspect(ctx context.Context, pid int) (ProcInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return ProcInfo{}, false, err
	}
	if pid <= 0 {
		return ProcInfo{}, false, nil
	}
	boot, _ := linuxBootTime()
	p, ok := readLinuxProc(pid, boot, true)
	if !ok || p.Zombie {
		return ProcInfo{}, false, nil
	}
	return p, true, nil
}

// readLinuxProc reads one /proc/<pid> row. A process that ends
// mid-read is reported not-ok (gone), matching snapshot behavior.
// comm is truncated to 15 bytes by the kernel, so candidate images get
// their full name from /proc/<pid>/exe. Command lines are read for
// Python images (legacy-holder root proof), canonical ws-mcp family
// images (cache-root attribution of Go holders), and any image on
// Inspect (full). Only a failed Python read is a blocking hint: a
// family image is a root without argv, so its failed read just leaves
// attribution to the image path and target records.
func readLinuxProc(pid int, boot int64, full bool) (ProcInfo, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ProcInfo{}, false
	}
	comm, state, ppid, ticks, err := parseLinuxProcStat(string(raw))
	if err != nil {
		return ProcInfo{}, false
	}
	p := ProcInfo{
		PID:    pid,
		PPID:   ppid,
		Image:  comm,
		Birth:  strconv.FormatUint(ticks, 10),
		Zombie: state == 'Z' || state == 'X',
	}
	if boot > 0 {
		p.BirthTime = time.Unix(boot+int64(ticks/cutoverUserHZ), int64(ticks%cutoverUserHZ)*int64(time.Second)/cutoverUserHZ).UTC()
	}
	if status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status"); err == nil {
		if uid := parseLinuxStatusUID(string(status)); uid != "" {
			p.UID = uid
		}
	}
	candidate := full || isPythonImageName(comm) || strings.HasPrefix(comm, "ws-mcp")
	if candidate {
		if exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil {
			exe = strings.TrimSuffix(exe, " (deleted)")
			p.ImagePath = exe
			if base := baseName(exe); base != "" {
				p.Image = base
			}
		}
	}
	if full || isPythonImageName(p.Image) || canonicalFamilyImage(p) {
		if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); err == nil {
			p.Cmdline = parseProcCmdlineBytes(b)
			p.CmdlineKnown = true
		} else if isPythonImageName(p.Image) {
			p.CmdlineAccessDenied = true // non-authorizing hint: block, never authorize
		}
	}
	return p, true
}

// parseLinuxProcStat reads /proc/<pid>/stat: comm sits in the outermost
// parentheses; the fields after it start at field 3 (state), so ppid is
// index 1 and starttime (field 22) is index 19.
func parseLinuxProcStat(line string) (comm string, state byte, ppid int, startTicks uint64, err error) {
	open, closeIdx := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')')
	if open < 1 || closeIdx < open {
		return "", 0, 0, 0, errors.New("malformed stat")
	}
	comm = line[open+1 : closeIdx]
	f := strings.Fields(line[closeIdx+1:])
	if len(f) <= 19 || len(f[0]) == 0 {
		return "", 0, 0, 0, errors.New("short stat")
	}
	state = f[0][0]
	ppid, err = strconv.Atoi(f[1])
	if err != nil {
		return "", 0, 0, 0, fmt.Errorf("malformed ppid: %w", err)
	}
	startTicks, err = strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return "", 0, 0, 0, fmt.Errorf("malformed starttime: %w", err)
	}
	return comm, state, ppid, startTicks, nil
}

// parseLinuxStatusUID returns the canonical owner from the status Uid
// line's effective-uid field (real, effective, saved, fs).
func parseLinuxStatusUID(status string) string {
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, "Uid:") {
			f := strings.Fields(line)
			if len(f) >= 3 {
				return "uid:" + f[2]
			}
			return ""
		}
	}
	return ""
}

func linuxBootTime() (int64, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "btime ") {
			return strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
		}
	}
	return 0, errors.New("missing Linux boot time")
}

func (linuxCutoverBackend) Terminate(ctx context.Context, p ProcInfo, force bool) error {
	return terminateCutoverPosix(ctx, p, force, verifyLinuxProcess)
}

// verifyLinuxProcess re-reads one process and proves it is still the
// expected incarnation (start ticks) owned by the expected user.
func verifyLinuxProcess(pid int, expectBirth, expectUID string) (gone bool, err error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	_, state, _, ticks, err := parseLinuxProcStat(string(raw))
	if err != nil {
		return false, err
	}
	if state == 'Z' || state == 'X' {
		return true, nil
	}
	if expectBirth == "" {
		return false, fmt.Errorf("pid %d birth proof is missing", pid)
	}
	if strconv.FormatUint(ticks, 10) != expectBirth {
		return true, nil // reused: expected incarnation is gone
	}
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	uid := parseLinuxStatusUID(string(status))
	if expectUID == "" || uid != expectUID {
		return false, fmt.Errorf("pid %d owner %q is not proven same-user %q", pid, uid, expectUID)
	}
	return false, nil
}
