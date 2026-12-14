package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestFSGrepDefaultCap(t *testing.T) {
	t.Parallel()

	if fsGrepScanBytes != 256<<20 {
		t.Fatalf("cap = %d", fsGrepScanBytes)
	}
}

func TestFSGrepIgnoreDefaultAndFrontier(t *testing.T) {
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, ".gitignore", "ignored/\n")
	mustWrite(t, fx.root, "ignored/a.txt", "needle\n")
	for _, args := range []map[string]any{
		{"path": ".", "pattern": "needle"},
		{"path": ".", "pattern": "needle", "format": "json"},
	} {
		text, _ := fx.call("fs.grep", args)
		if strings.Contains(text, "ignored/a.txt") {
			t.Fatalf("default searched ignored file: %s", text)
		}
		args["respect_gitignore"] = false
		text, _ = fx.call("fs.grep", args)
		if !strings.Contains(text, "ignored/a.txt") {
			t.Fatalf("explicit false skipped file: %s", text)
		}
	}
	mustWrite(t, fx.root, "scan/a.txt", "needle\nneedle\nneedle\n")
	setCap(t, &fsGrepScanBytes, 10)
	for _, pattern := range []string{"needle", "absent"} {
		for _, format := range []string{"", "text", "json"} {
			args := map[string]any{"path": "scan/a.txt", "pattern": pattern}
			if format != "" {
				args["format"] = format
			}
			text, err := fx.call("fs.grep", args)
			if err {
				t.Fatal(text)
			}
			if format == "json" {
				var r fsGrepResult
				if err := json.Unmarshal([]byte(text), &r); err != nil {
					t.Fatal(err)
				}
				if !r.ScanStopped || !r.Truncated || r.NextOffset != nil || r.ScanFrontier != "." || r.ScanStats == nil || r.ScanStats.BytesRead != 10 || r.ScanStats.StopReason != "bytes" {
					t.Fatalf("stop: %s", text)
				}
			} else if !strings.Contains(text, "partial search:") || !strings.Contains(text, "stopped at .") || !strings.Contains(text, "read 10 bytes") || strings.Contains(text, "git.search") || (pattern == "absent" && !strings.Contains(text, "no matches before")) {
				t.Fatalf("notice: %s", text)
			}
		}
	}
}

func TestFSGrepPaginationIsNotScanStop(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "hit\nhit\n")
	text, _ := fx.call("fs.grep", map[string]any{"path": "a.txt", "pattern": "hit", "limit": 1, "format": "json"})
	var r fsGrepResult
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Truncated || r.NextOffset == nil || r.ScanStopped || r.ScanStats != nil {
		t.Fatalf("pagination: %s", text)
	}
}

func TestFSGrepFileAndEntryFrontiers(t *testing.T) {
	for _, reason := range []string{"files", "entries"} {
		t.Run(reason, func(t *testing.T) {
			fx := newFSFixture(t, "codex")
			mustWrite(t, fx.root, "scan/a.txt", "hit\n")
			mustWrite(t, fx.root, "scan/b.txt", "hit\n")
			if reason == "files" {
				setCap(t, &fsGrepMaxFiles, 1)
			} else {
				setCap(t, &fsGrepScanEntries, 1)
			}
			text, failed := fx.call("fs.grep", map[string]any{"path": "scan", "pattern": "hit", "respect_gitignore": false, "format": "json"})
			var r fsGrepResult
			if err := json.Unmarshal([]byte(text), &r); err != nil || failed {
				t.Fatalf("response: %s (%v)", text, err)
			}
			if !r.ScanStopped || !r.Truncated || r.NextOffset != nil || r.ScanFrontier != "b.txt" || r.ScanStats == nil || r.ScanStats.StopReason != reason || r.ScanStats.FilesScanned != 1 || r.ScanStats.BytesRead != 4 || r.ScanStats.EntriesVisited != 2 {
				t.Fatalf("stop stats: %s", text)
			}
			if !strings.Contains(strings.Join(r.Notes, " "), "respect_gitignore: true") || strings.Contains(strings.Join(r.Notes, " "), "git.search") {
				t.Fatalf("missing explicit-false remedy or git.search steer: %s", text)
			}
		})
	}
}

func TestFSGrepStopNoticeSurvivesFullReply(t *testing.T) {
	fx := newFSFixture(t, "codex")
	line := strings.Repeat("x", 100) + "\n"
	mustWrite(t, fx.root, "a.txt", strings.Repeat(line, 90))
	setCap(t, &fsGrepScanBytes, int64(len(line)*80+10))
	text, failed := fx.call("fs.grep", map[string]any{"path": "a.txt", "pattern": "x", "limit": 1000})
	if failed || len(text) > fsResultBudget || !strings.Contains(text, "partial search:") || !strings.Contains(text, "stopped at .") || !strings.Contains(text, "narrow path or glob") || strings.Contains(text, "continue with offset=") {
		t.Fatalf("notice lost: %d bytes %s", len(text), text)
	}
	emitted := strings.Count(text, "a.txt:")
	want := fmt.Sprintf("reply truncated: showing %d of 80 collected records; use format: \"json\"", emitted)
	if emitted == 0 || emitted >= 80 || !strings.Contains(text, want) {
		t.Fatalf("missing reply truncation counts or remedy: %s", text)
	}
}

func TestFSFrontierNoticeVisibility(t *testing.T) {
	testFSNoticeVisibility(t, false)
}
