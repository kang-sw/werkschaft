package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type recoverySessions struct{}

func (recoverySessions) Owner(id string) (execjob.HostedOwner, error) {
	return execjob.HostedOwner{ID: id, Gen: 1, Lead: true}, nil
}
func (recoverySessions) Approve(context.Context, string, execjob.HostedCall) (bool, error) {
	return false, nil
}
func (recoverySessions) LockExecAuthority(string) (func(), error) { return func() {}, nil }
func (recoverySessions) Immediate(string) (bool, error)           { return true, nil }
func (recoverySessions) Notify(string, uint64, string, string) (execjob.NoticeOutcome, error) {
	return execjob.NoticeAccepted, nil
}
func (recoverySessions) StopNote(string) string                    { return "" }
func (recoverySessions) Hand(string, uint64, string, string) error { return nil }

type recoverySink struct {
	hosted *atomic.Pointer[execjob.Hosted]
}

func (s recoverySink) HolderEvent(id string, ev wsholder.Event) {
	if h := s.hosted.Load(); h != nil {
		h.HolderEvent(id, ev)
	}
}

// The same pre-store sink and durable-hook ordering as hostedExecLink: initial
// records disappear, but a failed exit hook keeps Core's output alive for Start.
func TestHostedExecRecoveryBeforeDurableAck(t *testing.T) {
	for _, exitedBeforeStore := range []bool{true, false} {
		t.Run(fmt.Sprint(exitedBeforeStore), func(t *testing.T) {
			var bound atomic.Pointer[execjob.Hosted]
			preStoreExit := make(chan struct{}, 16)
			settled := make(chan struct{}, 16)
			hub, _, client, g, processes, _ := fixture(t, func(d wsholder.Descriptor, e wsholder.Exit) error {
				if h := bound.Load(); h != nil {
					err := h.HolderGoneDurable(d, e)
					if err == nil {
						settled <- struct{}{}
					}
					return err
				}
				preStoreExit <- struct{}{}
				return errors.New("hosted exec store is not ready")
			})
			hub.AddSink(recoverySink{&bound})
			id := reserve(t, hub, g, "exec")
			session := json.RawMessage(`{"kind":"exec","exec_id":"exec_recovery-fixture-job"}`)
			hub.mu.Lock()
			entry := hub.entries[id]
			entry.launch.Session = session
			hub.mu.Unlock()
			spawn(t, hub, id)
			p := <-processes
			if _, err := p.write.Write([]byte("retained stdout\n")); err != nil {
				t.Fatal(err)
			}
			if _, err := p.errWrite.Write([]byte("retained stderr\n")); err != nil {
				t.Fatal(err)
			}
			if exitedBeforeStore {
				p.finish()
				wstestutil.WaitSignal(t, "pre-store exit refused", preStoreExit)
			}
			// Census retries precisely the unacknowledged exit that Start's Scan/List
			// would encounter. It must not settle a restored row before replay.
			hub.census(context.Background(), g, client)
			state := t.TempDir()
			store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
			if err != nil {
				t.Fatal(err)
			}
			row := execjob.HostedJobRow{ID: "exec_recovery-fixture-job", Owner: "lead", HolderID: id, State: execjob.HostedRunning}
			if err = store.Put(row); err != nil {
				t.Fatal(err)
			}
			hosted, err := execjob.NewHosted(execjob.HostedOptions{Store: store, Holders: hub, Sessions: recoverySessions{}, ExitDir: filepath.Join(state, "exits")})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hosted.Close() })
			bound.Store(hosted)
			// The fixture's generation is already authenticated and adopted; disable
			// filesystem rediscovery of its deliberately synthetic PID.
			hub.opts.Core = nil
			hosted.Start()
			if !exitedBeforeStore {
				p.finish()
				wstestutil.WaitSignal(t, "live exit durably settled", settled)
				wstestutil.WaitSignal(t, "live exit Ack worker joined", entry.workerDone)
			}
			view, tail, err := hosted.Tail("lead", row.ID, 4096)
			if err != nil || view.State != execjob.HostedExited || view.ExitCode == nil || *view.ExitCode != 7 {
				t.Fatalf("terminal view=%+v err=%v", view, err)
			}
			if !strings.Contains(string(tail.Data), "retained stdout\n") || !strings.Contains(string(tail.Data), "retained stderr\n") {
				t.Fatalf("tail=%+v", tail)
			}
			if string(view.Tails[execjob.StreamStdout]) != "retained stdout\n" || string(view.Tails[execjob.StreamStderr]) != "retained stderr\n" {
				t.Fatalf("per-stream tails = %q / %q", view.Tails[execjob.StreamStdout], view.Tails[execjob.StreamStderr])
			}
			if view.Written[execjob.StreamStdout] != int64(len("retained stdout\n")) || view.Written[execjob.StreamStderr] != int64(len("retained stderr\n")) {
				t.Fatalf("written=%v", view.Written)
			}
			// Join settlement (which owns Ack) rather than triggering another List retry.
			hub.mu.Lock()
			acked := entry.status.Acked
			retained := hub.entries[id] != nil
			hub.mu.Unlock()
			if !acked || retained {
				t.Fatalf("acked=%v retained=%v", acked, retained)
			}
		})
	}
}
