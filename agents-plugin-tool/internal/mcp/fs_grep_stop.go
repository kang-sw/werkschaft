package mcp

import (
	"fmt"
	"path/filepath"
)

type fsGrepScanStats struct {
	BytesRead      int64  `json:"bytes_read"`
	FilesScanned   int    `json:"files_scanned"`
	EntriesVisited int    `json:"entries_visited"`
	StopReason     string `json:"stop_reason,omitempty"`
}

func (o *fsWalkOptions) halt(reason, path string) {
	o.reason, o.frontier = reason, path
	switch reason {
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

func (o *fsWalkOptions) grepNotice(base string, respectIgnore bool) string {
	hint := "narrow path or glob"
	if !respectIgnore {
		hint += ", or use respect_gitignore: true"
	}
	return fmt.Sprintf("partial search: %s; stopped at %s; read %s, scanned %d files, visited %d entries; files past this point were not searched; %s", o.stop, fsScanFrontier(base, o.frontier), fsSize(o.bytes), o.files, o.entries, hint)
}

// Reserve the frontier as well as counts and other closing notes, even for long paths.
func fsGrepReserve(o *fsWalkOptions, base string) int {
	return 768 + len(base) + len(o.frontier)
}
