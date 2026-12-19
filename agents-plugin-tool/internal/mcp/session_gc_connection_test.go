package mcp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// This host exposes expired hosted children while counting even RAM-only
// cohort lookups, which file counters alone cannot detect.
type connectionGCHost struct {
	records  map[string]wsdashboard.AgentRecordSnapshot
	lookups  atomic.Int64
	proofs   atomic.Int64
	removals atomic.Int64
}

func (*connectionGCHost) Handler() http.Handler      { return http.NotFoundHandler() }
func (*connectionGCHost) Start(func(string, string)) {}
func (*connectionGCHost) InboxChanged(string)        {}
func (*connectionGCHost) Close()                     {}
func (h *connectionGCHost) AgentRecord(id string) (wsdashboard.AgentRecordSnapshot, bool) {
	if strings.HasPrefix(id, "retainedchild") {
		h.lookups.Add(1)
	}
	r, ok := h.records[id]
	return r, ok
}
func (h *connectionGCHost) CanForgetClosed(string) bool { h.proofs.Add(1); return false }
func (h *connectionGCHost) ForgetClosed(string) bool    { h.removals.Add(1); return false }

func TestSessionGCStandaloneConnectionSkipsRetainedCohort(t *testing.T) {
	for _, size := range []int{1, 512} {
		t.Run(fmt.Sprintf("children%d", size), func(t *testing.T) {
			dir := dashboardSessionEnv(t)
			root := dashboardGitRoot(t)
			old := time.Now().Add(-2 * wsdashboard.RegistryRetention).UTC().Format(time.RFC3339)
			host := &connectionGCHost{records: make(map[string]wsdashboard.AgentRecordSnapshot)}
			for i := 0; i < size; i++ {
				id := fmt.Sprintf("retainedchild%04d", i)
				host.records[id] = wsdashboard.AgentRecordSnapshot{
					ReplyID: id, ClosedAt: old,
					Parent: &wsdashboard.AgentRecordParent{Kind: "session", ReplyID: "retainedparent"},
				}
				if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
					ReplyID: id, Project: root, Agent: true, HeartbeatAt: old, EndedAt: old,
				}); err != nil {
					t.Fatal(err)
				}
			}
			var gcCalls atomic.Int64
			daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: dir, Home: root, Agents: host,
				CacheGC: &wsdashboard.CacheGCConfig{Enabled: false},
				OnSessionGC: func(context.Context, time.Time, time.Duration, wsdashboard.SessionGCCheck) error {
					gcCalls.Add(1)
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { daemon.Close() })
			// No SessionSource means no index/poll goroutine; cache GC is explicitly
			// disabled. Thus no background retention pass can contaminate this window.
			if daemon.Index() != nil {
				t.Fatal("fixture unexpectedly started index polling")
			}
			// Drain the independent startup insights backfill before counting
			// connection work; its handshake completes all retained-child reads.
			if err := daemon.FlushInsights(); err != nil {
				t.Fatal(err)
			}
			host.lookups.Store(0)
			for connection := 0; connection < 3; connection++ {
				// Match dashboardSessionServer setup, binding the daemon before login.
				t.Setenv(envConfigManifests, claudeManifestPath+";"+dashboardPackages[0].dashboard)
				s := NewServer(root, "test")
				registerDashboardServerCleanup(t, s)
				s.sessionHarness = "claude"
				s.live.host = daemon
				before := wsstate.FileIOCounters()
				key, _ := parseLoginResponse(t, dashCall(t, s, "ferrule", map[string]any{"root": root}))

				response := dashCall(t, s, "todo.list", map[string]any{"session_key": key})
				after := wsstate.FileIOCounters()
				s.dashboard.mu.Lock()
				pruned, pending := s.dashboard.pruned, s.dashboard.prunePending
				s.dashboard.mu.Unlock()
				if !pruned || pending {
					t.Fatal("first connection did not use daemon-owned prune hint")
				}
				if isToolError(response) {
					t.Fatalf("first request: %s", response)
				}
				if _, ok := readRegistration(t, dir, key); !ok {
					t.Fatal("first request did not register")
				}
				// Registration and configuration may read their own bounded files, but
				// must never walk or read the retained child cohort.
				for site, count := range after {
					if (strings.Contains(site, "/registry.go:") || strings.Contains(site, "/meta_routes.go:")) &&
						(strings.HasSuffix(site, ":read_dir") || strings.HasSuffix(site, ":read_file")) &&
						count != before[site] {
						t.Fatalf("connection %d scanned registry at %s: %d operations", connection, site, count-before[site])
					}
				}
				// Drain all queued work before the final zero-work check so a
				// fallback prune cannot escape on the last connection.
				s.Close()
				joinDashboardNudges(t, s)
				if host.lookups.Load() != 0 || host.proofs.Load() != 0 || host.removals.Load() != 0 || gcCalls.Load() != 0 {
					t.Fatalf("connection %d did retention work: lookups=%d proofs=%d removals=%d gc=%d",
						connection, host.lookups.Load(), host.proofs.Load(), host.removals.Load(), gcCalls.Load())
				}
			}
			for id := range host.records {
				if _, err := os.Stat(wsdashboard.SessionDir(dir, id)); err != nil {
					t.Fatalf("retained child %s: %v", id, err)
				}
			}
		})
	}
}
