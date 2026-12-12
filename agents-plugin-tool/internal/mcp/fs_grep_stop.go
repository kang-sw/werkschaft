package mcp

import (
	"fmt"
	"path/filepath"
	"time"
)

type fsGrepScanStats struct {
	BytesRead      int64  `json:"bytes_read"`
	FilesScanned   int    `json:"files_scanned"`
	EntriesVisited int    `json:"entries_visited"`
	StopReason     string `json:"stop_reason,omitempty"`
}

const fsScanDuration = 25 * time.Second

// Each scan captures its clock; tests can advance it without real-time waits.
var fsScanNow = time.Now

func (o *fsWalkOptions) checkTime(path string) bool {
	if o.now == nil {
		o.now = fsScanNow
		o.deadline = o.now().Add(fsScanDuration)
	}
	if o.stop != "" {
		return true
	}
	if !o.now().Before(o.deadline) {
		o.halt("time", path)
		return true
	}
	return false
}

func (o *fsWalkOptions) halt(reason, path string) {
	o.reason, o.frontier = reason, path
	switch reason {
	case "time":
		o.stop = "reached the 25-second time limit"
	case "files":
		o.stop = fmt.Sprintf("stopped after %d files", o.files)
	case "entries":
		o.stop = fmt.Sprintf("stopped after visiting %d directory entries", fsGrepScanEntries)
	case "bytes":
		o.stop = fmt.Sprintf("stopped after reading %s", fsSize(fsGrepScanBytes))
	}
}

func fsScanFrontier(base, path string) string {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return "."
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

func (o *fsWalkOptions) grepNotice(base string, respectIgnore, allowGitSearch bool) string {
	hint := "narrow path or glob"
	if !respectIgnore {
		hint += ", or use respect_gitignore: true"
	}
	if allowGitSearch {
		hint += ", or use git.search for large Git-tracked trees"
	}
	return fmt.Sprintf("partial search: %s; stopped at %s; read %s, scanned %d files, visited %d entries; files past this point were not searched; %s", o.stop, fsScanFrontier(base, o.frontier), fsSize(o.bytes), o.files, o.entries, hint)
}

// Reserve the frontier as well as counts and other closing notes, even for long paths.
func fsGrepReserve(o *fsWalkOptions, base string) int {
	return 768 + len(base) + len(o.frontier)
}
