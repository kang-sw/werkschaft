//go:build browser && timing

package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// TestLocksTimelineDOMMeasureBrowser is an opt-in real browser measurement for
// Phase 1's 10,000-entry, 7-day history follow-up. It deliberately has no
// threshold assertion: the result is evidence for the ticket, not a gate.
func TestLocksTimelineDOMMeasureBrowser(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS browser measurement")
	}
	if testing.Short() {
		t.Skip("browser measurement")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil {
			for _, candidate := range []string{
				filepath.Join(home, "Library", "Caches", "ms-playwright"),
				filepath.Join(home, ".cache", "ms-playwright"),
			} {
				if _, err := os.Stat(candidate); err == nil {
					t.Setenv("PLAYWRIGHT_BROWSERS_PATH", candidate)
					break
				}
			}
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Holders = &stateFilterTerminalHost{newFakeHolders()}
	})

	root := t.TempDir()
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f.d.SetLockService(wakeLockService{p})

	storePath := filepath.Join(t.TempDir(), wslockhistory.StoreName)
	now := time.Now()
	seedLocksTimelineDOMHistory(t, storePath, 10000, now)
	h, err := wslockhistory.Open(storePath, wslockhistory.WithOnChange(f.d.LockHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	f.d.SetLockHistory(h)
	f.d.SetLockProfiles([]string{"remote"})
	f.d.localLockLanes.mu.Lock()
	f.d.localLockLanes.profilePath = func() (string, error) { return "/fixture/sys_lock_profile.json", nil }
	f.d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) {
		return wslock.Profile{Lanes: map[string]wslock.LaneProfile{
			"default": {MaxConcurrent: 4},
			"lite":    {MaxConcurrent: 6},
		}}, ""
	}
	f.d.localLockLanes.valid = false
	f.d.localLockLanes.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/locks-timeline-dom-measure.browser.cjs", f.base)
	cmd.Env = os.Environ()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "MEASURE ") {
			t.Logf("%s", strings.TrimPrefix(line, "MEASURE "))
		} else if line != "" {
			t.Logf("browser: %s", line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Chromium locks timeline DOM measurement: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
}

// Seed directly in one transaction so setup does not include Record's
// immutable-snapshot copy cost. The browser still reads the real store and
// production /api/locks projection after it opens the seeded database.
func seedLocksTimelineDOMHistory(t *testing.T, path string, size int, now time.Time) {
	t.Helper()
	h, err := wslockhistory.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT INTO lock_history(attempt_id,finished_at,release_timing,entry) VALUES(?,?,?,?)")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	span := 7 * 24 * time.Hour
	step := (span - 2*time.Minute) / time.Duration(size-1)
	for i := 0; i < size; i++ {
		host, lane, capacity := "local", "default", 4
		switch i % 10 {
		case 4, 5, 6:
			lane, capacity = "lite", 6
		case 7:
			lane, capacity = "parallel", 4
		case 8, 9:
			host, lane, capacity = "remote", "remote", 4
		}
		slot := i % capacity
		finished := now.Add(-span + time.Minute + time.Duration(i)*step)
		duration := 5*time.Second + time.Duration(i%1200)*(20*time.Minute-5*time.Second)/1199
		code := 0
		entry := wslockhistory.Entry{
			AttemptID:  fmt.Sprintf("dom-measure-%05d", i),
			HostID:     host,
			Lane:       lane,
			Owner:      "",
			Outcome:    wslock.OutcomePass,
			ExitCode:   &code,
			Command:    fmt.Sprintf("go test ./internal/wsdashboard/... --fixture=%05d", i),
			Cwd:        "agents-plugin-tool",
			StartedAt:  finished.Add(-duration).UnixMilli(),
			FinishedAt: finished.UnixMilli(),
			TimeoutSec: 1200,
			Capacity:   capacity,
			SlotIndex:  &slot,
			Slots:      []int{slot},
		}
		raw, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stmt.Exec(entry.AttemptID, entry.FinishedAt, false, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
