package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fsDeadlineClock(t *testing.T, liveChecks int) {
	t.Helper()
	old := fsScanNow
	t.Cleanup(func() { fsScanNow = old })
	calls := 0
	start := time.Unix(0, 0)
	fsScanNow = func() time.Time {
		calls++
		if calls > liveChecks {
			return start.Add(fsScanDuration)
		}
		return start
	}
}

func TestFSDeadlineGrepPartial(t *testing.T) {
	for _, mode := range []string{"legacy", "text", "json"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "a.txt")
			if err := os.WriteFile(path, []byte("hit first\nhit second\n"), 0600); err != nil {
				t.Fatal(err)
			}
			// Initialization, pre-open check, first line; expire before the second line.
			fsDeadlineClock(t, 3)
			var out string
			var err error
			if mode == "legacy" {
				out, err = fsGrep(root, path, "hit", "")
			} else {
				out, err = fsGrepWithOptions(root, path, "hit", "", fsGrepOptions{mode: "content", limit: 100, jsonFormat: mode == "json"})
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"hit first", "25-second time limit", "stopped at .", "narrow path or glob"} {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q: %s", want, out)
				}
			}
			if strings.Contains(out, "git.search") {
				t.Fatal(out)
			}
			if strings.Contains(out, "hit second") {
				t.Fatal(out)
			}
			if mode == "json" {
				var r fsGrepResult
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatal(err)
				}
				if !r.ScanStopped || !r.Truncated || r.ScanFrontier != "." || r.ScanStats.StopReason != "time" || len(*r.Matches) != 1 {
					t.Fatalf("%+v", r)
				}
			}
		})
	}
}

func TestFSDeadlineGlobPartial(t *testing.T) {
	for _, jsonFormat := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[jsonFormat], func(t *testing.T) {
			root := t.TempDir()
			for _, name := range []string{"a.txt", "b.txt"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte("hit"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// Initialization, directory, batch, first entry; expire at the next entry.
			fsDeadlineClock(t, 4)
			out, err := fsGlob(fsLimits{}, nil, root, "*.txt", false, 0, 100, jsonFormat)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"a.txt", "25-second time limit", "b.txt", "narrow path or glob"} {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q: %s", want, out)
				}
			}
			if strings.Contains(out, "git.search") {
				t.Fatal(out)
			}
			if jsonFormat {
				var r struct {
					Entries      []fsGlobEntry
					ScanStopped  bool            `json:"scan_stopped"`
					ScanFrontier string          `json:"scan_frontier"`
					ScanStats    fsGrepScanStats `json:"scan_stats"`
				}
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatal(err)
				}
				if !r.ScanStopped || r.ScanFrontier != "b.txt" || r.ScanStats.StopReason != "time" || len(r.Entries) != 1 {
					t.Fatalf("%+v", r)
				}
			}
		})
	}
}

func TestFSDeadlineExpired(t *testing.T) {
	root := t.TempDir()
	o := &fsWalkOptions{now: func() time.Time { return time.Unix(30, 0) }, deadline: time.Unix(0, 0)}
	if !o.checkTime(root) || o.reason != "time" || o.frontier != root {
		t.Fatalf("%+v", o)
	}
	fsDeadlineClock(t, 1)
	out, err := fsGrep(root, root, "hit", "")
	if err != nil || !strings.Contains(out, "no matches before the scan stopped") || !strings.Contains(out, "time limit") {
		t.Fatalf("%s: %v", out, err)
	}
}

func TestFSDeadlineNoticeVisibility(t *testing.T) {
	testFSNoticeVisibility(t, true)
}

func testFSNoticeVisibility(t *testing.T, deadline bool) {
	t.Helper()
	for _, allowed := range []bool{false, true} {
		for _, tool := range []string{"fs.grep", "fs.glob"} {
			for _, format := range []string{"", "text", "json"} {
				t.Run(fmt.Sprintf("allowed=%t/%s/%s", allowed, tool, format), func(t *testing.T) {
					fx := newFSFixture(t, "codex")
					allowlist := "fs.grep,fs.glob"
					if allowed {
						allowlist += ",git.search"
					}
					t.Setenv("WS_MCP_ALLOWED_TOOLS", allowlist)
					if fx.s.toolAllowed(gitSearchTool) != allowed {
						t.Fatal("unexpected tool visibility")
					}
					mustWrite(t, fx.root, "scan/a.txt", "hit\nhit\n")
					mustWrite(t, fx.root, "scan/b.txt", "hit\n")
					if deadline {
						fsDeadlineClock(t, 4)
					} else {
						setCap(t, &fsGrepScanEntries, 1)
					}
					args := map[string]any{"path": "scan", "pattern": "hit"}
					if tool == "fs.glob" {
						args["pattern"] = "*.txt"
					}
					if format != "" {
						args["format"] = format
						args["respect_gitignore"] = false
					}
					out, failed := fx.call(tool, args)
					if failed || !strings.Contains(out, "partial search:") || !strings.Contains(out, "narrow path or glob") || strings.Contains(out, "git.search") != allowed {
						t.Fatalf("notice visibility: %s", out)
					}
					if format != "" && !strings.Contains(out, "respect_gitignore: true") {
						t.Fatal(out)
					}
				})
			}
		}
	}
}
