package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// notesInjectionCap bounds how many non-machine notes the workflow_manual
// "# Notes" block inlines with their body; notesKeyOnlyCap bounds how many
// more it lists key-only before the rest collapse into a "+N hidden" line.
// Visible machine notes are pinned and count against neither. Arbitrary,
// trivially-tunable implementation constants, not contract forks.
const (
	notesInjectionCap = 20
	notesKeyOnlyCap   = 30
)

// computeNotesBlock computes the ambient "# Notes" block for root, merging the
// machine, worktree, clone, and repo layers. Thin wrapper over
// wsnote.Compute, mirroring computeManuals's shape (see
// manuals_announcement.go): pure, root-in, and silent on any resolution error.
// opts carries the caller's config and cache homes; state resolves the
// worktree and clone layers under the caller's cache home and environment.
func computeNotesBlock(root string, opts wsconfig.Options, state wsstate.Options, machineOnly ...bool) wsnote.Block {
	return wsnote.ComputeIn(root, opts, state, notesInjectionCap, notesKeyOnlyCap, machineOnly...)
}

// sessionNotesBlock keeps manual, state and restore suffixes on one mode decision.
func (s *Server) sessionNotesBlock(key, root string) wsnote.Block {
	return computeNotesBlock(root, s.configOptions(), s.stateOptions(), s.effectivePrepareMode(key) == PrepareModeEnforce)
}

// computeNotes is computeNotesBlock's text, for renders that raise no warning.
func computeNotes(root string, opts wsconfig.Options, state wsstate.Options) string {
	return computeNotesBlock(root, opts, state).Text
}

// notesCleanupThrottleFile, in the git common dir, records when the
// hidden-notes cleanup warning last rendered, so it renders at most once per
// notesCleanupInterval per clone (the worktree pool nudge's throttle shape).
const (
	notesCleanupThrottleFile = "ws-notes-cleanup-nudge.json"
	notesCleanupInterval     = 24 * time.Hour
)

// notesCleanupNow is the injectable clock the cleanup throttle reads. Tests
// override it and restore it via t.Cleanup.
var notesCleanupNow = func() time.Time { return time.Now().UTC() }

// notesCleanupWarning computes the hidden-notes warning without spending the
// clone's daily slot. The returned callback writes the existing type-5 throttle
// only after delivery; discarded or retried renders leave it available.
func notesCleanupWarning(runner wsgit.Runner, root string, block wsnote.Block, now time.Time) (string, func()) {
	total := block.HiddenTotal()
	if total == 0 || strings.TrimSpace(root) == "" {
		return "", nil
	}
	out, err := runner.RunGit(context.Background(), root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", nil
	}
	throttlePath := filepath.Join(strings.TrimSpace(string(out)), notesCleanupThrottleFile)
	var last struct {
		ShownAt string `json:"shown_at"`
	}
	if data, err := os.ReadFile(throttlePath); err == nil {
		_ = json.Unmarshal(data, &last) // a corrupt file only loses the throttle
	}
	if at, err := time.Parse(time.RFC3339, last.ShownAt); err == nil && now.Sub(at) < notesCleanupInterval {
		return "", nil
	}

	var parts []string
	for _, layer := range []wsnote.Layer{wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo} {
		if n := block.Hidden[layer]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", layer, n))
		}
	}
	return fmt.Sprintf("> **Notes overflow: %d hidden notes** (%s) are past the Notes block's limits, so no session sees even their keys. Clean up now: `note.query` the hidden notes, `note.erase` every stale one, and move still-needed detail into a ticket or a manual. Muting does not fix this.", total, strings.Join(parts, ", ")), onceDelivered(func() {
		last.ShownAt = now.UTC().Format(time.RFC3339)
		if data, err := json.Marshal(last); err == nil {
			tmp := throttlePath + ".tmp"
			if os.WriteFile(tmp, data, 0o644) == nil {
				_ = os.Rename(tmp, throttlePath)
			}
		}

	})
}
