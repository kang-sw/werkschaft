package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remoteGuardPollInterval = 30 * time.Second

type ProcessLister interface{ ListProcesses() ([]string, error) }
type osProcessLister struct{}

func (osProcessLister) ListProcesses() ([]string, error) { return listHostProcesses() }

type guardProcess struct {
	PID, ParentPID uint32
	Name           string
}

func guardDomainDeps(deps remoteGuardDeps, domain any) remoteGuardDeps {
	if d, ok := domain.(interface{ JobProcessIDs() ([]uint32, error) }); ok {
		deps.SelfPIDs = d.JobProcessIDs
	}
	return deps
}

type remoteGuardDeps struct {
	SelfPIDs func() ([]uint32, error)
	Snapshot func() ([]guardProcess, error)
	Lister   ProcessLister
	Clock    wslockremote.Clock
}
type remoteGuardBlockedError struct{ process string }

func (e remoteGuardBlockedError) Error() string {
	return formatGuardNotice(wslock.GuardReasonBlocked, e.process)
}

func normalizeGuardProcessName(name string) string {
	return wslockremote.NormalizeGuardProcessName(name)
}

type guardGlob struct {
	raw, pattern string
}

func normalizeGuardGlobs(globs []string) []guardGlob {
	if len(globs) == 0 {
		return nil
	}
	normalized := make([]guardGlob, 0, len(globs))
	for _, g := range globs {
		if pattern := normalizeGuardProcessName(g); pattern != "" {
			normalized = append(normalized, guardGlob{raw: g, pattern: pattern})
		}
	}
	return normalized
}

func matchGuardProcess(configured, globs, running []string) (string, error) {
	normalizedGlobs := normalizeGuardGlobs(globs)
	normalizedRunning := make([]string, 0, len(running))
	for _, r := range running {
		if n := normalizeGuardProcessName(r); n != "" {
			normalizedRunning = append(normalizedRunning, n)
		}
	}
	for _, c := range configured {
		n := normalizeGuardProcessName(c)
		if n == "" {
			continue
		}
		for _, r := range normalizedRunning {
			if n == r {
				return strings.TrimSpace(c), nil
			}
		}
	}
	for _, g := range normalizedGlobs {
		for _, r := range normalizedRunning {
			matched, err := path.Match(g.pattern, r)
			if err != nil {
				return "", fmt.Errorf("guard process glob %q: %w", g.raw, err)
			}
			if matched {
				return strings.TrimSpace(g.raw), nil
			}
		}
	}
	return "", nil
}

func matchGuardProcessName(configured []string, globs []guardGlob, name string) (string, error) {
	n := normalizeGuardProcessName(name)
	if n == "" {
		return "", nil
	}
	for _, c := range configured {
		if normalizeGuardProcessName(c) == n {
			return strings.TrimSpace(c), nil
		}
	}
	for _, g := range globs {
		matched, err := path.Match(g.pattern, n)
		if err != nil {
			return "", fmt.Errorf("guard process glob %q: %w", g.raw, err)
		}
		if matched {
			return strings.TrimSpace(g.raw), nil
		}
	}
	return "", nil
}

func guardOverrideActive(remoteRoot, overrideFile string) (bool, string) {
	if overrideFile == "" {
		return false, ""
	}
	if err := wslockremote.ValidateGuardOverrideFile(overrideFile); err != nil {
		return false, fmt.Sprintf("guard_override_file rejected: %v", err)
	}
	target := overrideFile
	if !filepath.IsAbs(target) {
		if remoteRoot == "" {
			return false, "guard_override_file ignored: remote_root is empty"
		}
		target = filepath.Join(remoteRoot, filepath.FromSlash(strings.ReplaceAll(target, `\`, "/")))
	}
	target = filepath.Clean(target)
	// Absolute forms within the root obey the same ancestor checks as relative forms.
	if filepath.IsAbs(remoteRoot) {
		root := filepath.Clean(remoteRoot)
		rel, err := filepath.Rel(root, target)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			cur := root
			parents := []string{root}
			parts := strings.Split(rel, string(filepath.Separator))
			for _, part := range parts[:len(parts)-1] {
				cur = filepath.Join(cur, part)
				parents = append(parents, cur)
			}
			for _, cur := range parents {
				info, err := os.Lstat(cur)
				if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) {
					return false, ""
				}
				if err != nil {
					return false, fmt.Sprintf("guard_override_file %q ignored: %v", overrideFile, err)
				}
				if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
					return false, fmt.Sprintf("guard_override_file %q ignored: unsafe symlink or reparse ancestor %q", overrideFile, cur)
				}
			}
		}
	}
	info, err := os.Lstat(target)
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) {
		return false, ""
	}
	if err != nil {
		return false, fmt.Sprintf("guard_override_file %q ignored: %v", overrideFile, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(target, info) || !info.Mode().IsRegular() {
		return false, fmt.Sprintf("guard_override_file %q ignored: must be a regular non-link file", overrideFile)
	}
	return true, ""
}

func checkRemoteGuard(remoteRoot string, procs, globs []string, overrideFile string, deps remoteGuardDeps) (matched, notice string, err error) {
	if err := wslockremote.ValidateProcessGuards(procs, globs); err != nil {
		return "", "", err
	}
	if len(procs) == 0 && len(globs) == 0 {
		return "", "", nil
	}
	active, notice := guardOverrideActive(remoteRoot, overrideFile)
	if active {
		return "", "", nil
	}
	if deps.SelfPIDs != nil {
		matched, err := checkGuardSnapshot(procs, globs, deps)
		return matched, notice, err
	}
	lister := deps.Lister
	if lister == nil {
		lister = osProcessLister{}
	}
	running, err := lister.ListProcesses()
	if err != nil {
		return "", notice, fmt.Errorf("list guard processes: %w", err)
	}
	matched, err = matchGuardProcess(procs, globs, running)
	if err != nil {
		return "", notice, err
	}
	return matched, notice, nil
}
func formatGuardNotice(reason, process string) string {
	return fmt.Sprintf("%s: guarded process %q is active", reason, process)
}

func startRemoteGuardWatcher(ctx context.Context, remoteRoot string, procs, globs []string, overrideFile string, deps remoteGuardDeps, onNotice func(string)) (<-chan string, func()) {
	if len(procs) == 0 && len(globs) == 0 {
		return nil, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	triggered, done := make(chan string, 1), make(chan struct{})
	timer := wslockremote.NewTimer(deps.Clock, remoteGuardPollInterval)
	go func() {
		defer close(done)
		defer timer.Stop()
		lastNotice := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C():
			}
			matched, notice, err := checkRemoteGuard(remoteRoot, procs, globs, overrideFile, deps)
			if err != nil {
				if notice != "" {
					notice += "; "
				}
				notice += err.Error()
			}
			if notice != "" && notice != lastNotice && onNotice != nil {
				onNotice(notice)
			}
			lastNotice = notice
			if matched != "" {
				triggered <- matched
				return
			}
			timer.Reset(remoteGuardPollInterval)
		}
	}()
	return triggered, func() { cancel(); <-done }
}

func guardNoticeControl(reason, process string) wslockremote.Control {
	return wslockremote.Control{Type: wslockremote.ControlNotice, Text: formatGuardNotice(reason, process), GuardReason: reason, GuardProcess: process}
}
func sendGuardBlocked(c *wslockremote.Conn, r *remoteRun, process string) {
	_ = c.SendControl(guardNoticeControl(wslock.GuardReasonBlocked, process))
	result := wslockremote.Control{Type: wslockremote.ControlExit, Code: wslock.GuardBlockedExitCode, Outcome: wslock.OutcomeFail}
	if r != nil {
		result = r.exitControl(wslock.GuardBlockedExitCode)
	}
	result.GuardReason, result.GuardProcess = wslock.GuardReasonBlocked, process
	_ = c.SendControl(result)
}

// Bracket the host snapshot with job membership queries. A stable job parent
// covers children that exit before the second query without trusting stale PIDs.
func checkGuardSnapshot(procs, globs []string, deps remoteGuardDeps) (string, error) {
	pre, err := deps.SelfPIDs()
	if errors.Is(err, os.ErrClosed) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	snapshot := deps.Snapshot
	if snapshot == nil {
		snapshot = listHostProcessSnapshot
		if deps.Lister != nil {
			snapshot = func() ([]guardProcess, error) {
				names, err := deps.Lister.ListProcesses()
				entries := make([]guardProcess, 0, len(names))
				for _, name := range names {
					entries = append(entries, guardProcess{Name: name})
				}
				return entries, err
			}
		}
	}
	entries, err := snapshot()
	if err != nil {
		return "", err
	}
	contains := func(ids []uint32, pid uint32) bool {
		for _, id := range ids {
			if id == pid {
				return true
			}
		}
		return false
	}
	normalizedGlobs := normalizeGuardGlobs(globs)
	var candidates []guardProcess
	for _, entry := range entries {
		if contains(pre, entry.PID) {
			continue
		}
		matched, err := matchGuardProcessName(procs, normalizedGlobs, entry.Name)
		if err != nil {
			return "", err
		}
		if matched != "" {
			candidates = append(candidates, entry)
		}
	}
	if len(candidates) == 0 {
		return "", nil
	}
	post, err := deps.SelfPIDs()
	if errors.Is(err, os.ErrClosed) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	eligible := make([]string, 0, len(candidates))
	for _, entry := range candidates {
		if contains(post, entry.PID) || (entry.ParentPID != 0 && contains(pre, entry.ParentPID) && contains(post, entry.ParentPID)) {
			continue
		}
		eligible = append(eligible, entry.Name)
	}
	if len(eligible) == 0 {
		return "", nil
	}
	return matchGuardProcess(procs, globs, eligible)
}
