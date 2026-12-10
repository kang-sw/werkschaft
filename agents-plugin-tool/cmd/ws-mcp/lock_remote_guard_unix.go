//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func listHostProcesses() ([]string, error) {
	var names []string
	if runtime.GOOS != "linux" {
		raw, err := exec.Command("ps", "-A", "-o", "comm=").Output()
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if name := strings.TrimSpace(line); name != "" {
				names = append(names, name)
			}
		}
		return names, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	vanished := func(err error) bool {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ESRCH)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.ParseUint(entry.Name(), 10, 64); err != nil {
			continue
		}
		dir := filepath.Join("/proc", entry.Name())
		exe, err := os.Readlink(filepath.Join(dir, "exe"))
		if err == nil {
			names = append(names, filepath.Base(strings.TrimSuffix(exe, " (deleted)")))
			continue
		}
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil {
			if vanished(err) {
				continue
			}
			return nil, err
		}
		if name := strings.TrimSpace(string(comm)); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func listHostProcessSnapshot() ([]guardProcess, error) {
	names, err := listHostProcesses()
	entries := make([]guardProcess, 0, len(names))
	for _, name := range names {
		entries = append(entries, guardProcess{Name: name})
	}
	return entries, err
}
