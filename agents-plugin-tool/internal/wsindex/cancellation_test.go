package wsindex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type ticketIndexRunner func(context.Context, string, Command) ([]byte, error)

func (f ticketIndexRunner) Run(ctx context.Context, dir string, cmd Command) ([]byte, error) {
	return f(ctx, dir, cmd)
}

// A controlled parent models expiry at an exact command boundary. Phase
// timeout timers remain covered by TestNeverSeen*: no scheduler race decides
// whether this matrix exercises parent expiry or a command's own timeout.
type ticketIndexParent struct {
	context.Context
	mu   sync.Mutex
	done chan struct{}
	err  error
}

type ticketIndexContextKey struct{}

func newTicketIndexParent(t *testing.T) *ticketIndexParent {
	t.Helper()
	p := &ticketIndexParent{Context: context.WithValue(context.Background(), ticketIndexContextKey{}, t.Name()), done: make(chan struct{})}
	t.Cleanup(func() { p.end(context.Canceled) })
	return p
}

func (p *ticketIndexParent) Done() <-chan struct{} { return p.done }
func (p *ticketIndexParent) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}
func (p *ticketIndexParent) end(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
		close(p.done)
	}
}

var ticketIndexCauses = []struct {
	name string
	err  error
}{{"parent-cancel", context.Canceled}, {"outer-deadline", context.DeadlineExceeded}}

func ticketIndexIsolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"WS_SHARD_LOG_DIR", "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_CONFIG_COUNT", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_ASKPASS", "SSH_ASKPASS", "SSH_AUTH_SOCK"} {
		t.Setenv(key, "")
		// Git distinguishes unset path variables from explicitly empty ones.
		// Setenv owns restoration; Unsetenv supplies the isolated child env.
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	// TestMain already pins Git config and identities; no real provider is used.
}

func ticketIndexLocalContext(t *testing.T, ctx context.Context) {
	t.Helper()
	deadline, ok := ctx.Deadline()
	if ctx.Err() != nil || !ok || time.Until(deadline) > 5*time.Second || ctx.Value(ticketIndexContextKey{}) != t.Name() {
		t.Errorf("local recovery context: err=%v deadline=%v bounded=%v value=%v", ctx.Err(), deadline, ok, ctx.Value(ticketIndexContextKey{}))
	}
}

func ticketIndexNoPending(t *testing.T, cl *Client) {
	t.Helper()
	if entries, err := cl.Pending(bg); err != nil || len(entries) != 0 {
		t.Fatalf("Pending = %+v, %v; want none", entries, err)
	}
}

func ticketIndexNoIdentity(t *testing.T, cl *Client) {
	t.Helper()
	if id, err := cl.configValue(bg, "--local", "--get", CloneIDConfigKey); err != nil || id != "" {
		t.Fatalf("clone identity = %q, %v; want absent", id, err)
	}
	if _, err := os.Stat(filepath.Join(cl.commonDir, stateDirName, "clone-id.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clone-id.lock stat = %v; want absent", err)
	}
	ticketIndexNoPending(t, cl)
}

func ticketIndexNoAbsence(t *testing.T, cl *Client) {
	t.Helper()
	if st := cl.loadState(); st.AbsentAt != nil || st.AbsentSource != "" || cl.absenceCached(false) || cl.absenceCached(true) {
		t.Fatalf("parent interruption poisoned absence state: %+v", st)
	}
}

func TestTicketIndexCanceledEntryMatrix(t *testing.T) {
	for _, cause := range ticketIndexCauses {
		for _, method := range []string{"Read", "Write"} {
			for _, local := range []string{"no-origin", "never-seen", "seen"} {
				t.Run(cause.name+"/"+method+"/"+local, func(t *testing.T) {
					ticketIndexIsolate(t)
					h := newHarness(t)
					x := h.clone("x", "x@example.com")
					cl := x.client()
					if local == "seen" {
						h.initIndex(x)
					} else if local == "no-origin" {
						gitT(t, x.root, "remote", "remove", "origin")
					}
					before := cl.loadState()
					p := newTicketIndexParent(t)
					p.end(cause.err)
					inner := cl.runner
					originProbes, seenProbes, remote := 0, 0, 0
					cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
						if cmd.Remote {
							remote++
						}
						if strings.Join(cmd.Args, " ") == "config --get remote.origin.url" {
							originProbes++
							ticketIndexLocalContext(t, ctx)
						}
						if strings.Join(cmd.Args, " ") == "rev-parse --verify --quiet "+CacheRef+"^{commit}" {
							seenProbes++
							ticketIndexLocalContext(t, ctx)
						}
						return inner.Run(ctx, dir, cmd)
					})
					var err error
					if method == "Read" {
						view, rerr := cl.Read(p)
						err = rerr
						want := ViewUnknown
						if local == "no-origin" {
							want = ViewAbsent
						}
						if view.State != want || view.TimedOut != 0 {
							t.Fatalf("Read = %+v, %v; want %s without timeout", view, err, want)
						}
					} else {
						res, werr := cl.Write(p, WriteOp{Prepare: func(context.Context) error { t.Error("unexpected Prepare"); return nil }})
						err = werr
						want := WriteStatus("")
						if local == "no-origin" {
							want = WriteAbsent
						} else if local == "seen" {
							want = WriteUnreachable
						}
						if res.Status != want {
							t.Fatalf("Write = %+v, %v; want %s", res, err, want)
						}
					}
					if local == "no-origin" {
						if err != nil || seenProbes != 0 {
							t.Fatalf("no-origin error=%v seen probes=%d", err, seenProbes)
						}
					} else if !errors.Is(err, cause.err) || seenProbes != 1 {
						t.Fatalf("error=%v seen probes=%d; want %v and one probe", err, seenProbes, cause.err)
					}
					if originProbes != 1 || remote != 0 || !reflect.DeepEqual(before, cl.loadState()) {
						t.Fatalf("probes origin=%d remote=%d, state before=%+v after=%+v", originProbes, remote, before, cl.loadState())
					}
					cl.runner = inner
					ticketIndexNoIdentity(t, cl)
					ticketIndexNoAbsence(t, cl)
				})
			}
		}
	}
}

func TestTicketIndexCanceledProbeErrors(t *testing.T) {
	for _, method := range []string{"Read", "Write", "Submit"} {
		for _, probe := range []string{"origin", "seen"} {
			t.Run(method+"/"+probe, func(t *testing.T) {
				ticketIndexIsolate(t)
				h := newHarness(t)
				x := h.clone("x", "x@example.com")
				h.initIndex(x)
				cl := x.client()
				p := newTicketIndexParent(t)
				p.end(context.Canceled)
				fault := errors.New("local " + probe + " storage failure")
				inner := cl.runner
				matched := 0
				cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
					if (probe == "origin" && strings.Join(cmd.Args, " ") == "config --get remote.origin.url") ||
						(probe == "seen" && strings.Join(cmd.Args, " ") == "rev-parse --verify --quiet "+CacheRef+"^{commit}") {
						matched++
						ticketIndexLocalContext(t, ctx)
						return nil, fault
					}
					if cmd.Remote {
						t.Error("probe failure reached remote")
					}
					return inner.Run(ctx, dir, cmd)
				})
				var err error
				switch method {
				case "Read":
					_, err = cl.Read(p)
				case "Write":
					_, err = cl.Write(p, WriteOp{})
				case "Submit":
					_, _, err = cl.Submit(p, &Submission{Entry: registerEntry("261223-feat-probe"), Applier: &Applier{Now: h.clock.Now()}})
				}
				if !errors.Is(err, fault) || errors.Is(err, context.Canceled) || matched != 1 {
					t.Fatalf("probe result = %v, matched=%d; want original local error", err, matched)
				}
				cl.runner = inner
				ticketIndexNoIdentity(t, cl)
				ticketIndexNoAbsence(t, cl)
			})
		}
	}
}

// Complement the causally expired parent matrix with a real outer deadline:
// an already elapsed deadline must not be inherited by the fresh local probe.
func TestTicketIndexExpiredOuterDeadline(t *testing.T) {
	for _, method := range []string{"Read", "Write"} {
		for _, seen := range []bool{false, true} {
			name := method + "/never-seen"
			if seen {
				name = method + "/seen"
			}
			t.Run(name, func(t *testing.T) {
				ticketIndexIsolate(t)
				h := newHarness(t)
				x := h.clone("x", "x@example.com")
				if seen {
					h.initIndex(x)
				}
				cl := x.client()
				beforeRemote := x.runner.remoteCount()
				ctx, cancel := wstestutil.ShortTimeoutContext(t, time.Nanosecond)
				defer cancel()
				wstestutil.WaitSignal(t, "outer deadline elapsed before entry", ctx.Done())
				var err error
				if method == "Read" {
					view, rerr := cl.Read(ctx)
					err = rerr
					if view.State != ViewUnknown || view.TimedOut != 0 {
						t.Fatalf("Read = %+v, %v", view, err)
					}
				} else {
					res, werr := cl.Write(ctx, WriteOp{})
					err = werr
					want := WriteStatus("")
					if seen {
						want = WriteUnreachable
					}
					if res.Status != want {
						t.Fatalf("Write = %+v, %v; want %s", res, err, want)
					}
				}
				if !errors.Is(err, context.DeadlineExceeded) || x.runner.remoteCount() != beforeRemote {
					t.Fatalf("expired request error=%v remote calls=%d; before=%d", err, x.runner.remoteCount(), beforeRemote)
				}
				ticketIndexNoIdentity(t, cl)
				ticketIndexNoAbsence(t, cl)
			})
		}
	}
}

func TestTicketIndexParentCancellationDuringSync(t *testing.T) {
	for _, cause := range ticketIndexCauses {
		for _, method := range []string{"Read", "Write", "sync"} {
			for _, stage := range []string{"discovery", "never-seen-fetch", "seen-fetch", "reconcile"} {
				t.Run(cause.name+"/"+method+"/"+stage, func(t *testing.T) {
					ticketIndexIsolate(t)
					h := newHarness(t)
					seed := h.clone("seed-index", "seed@example.com")
					h.initIndex(seed)
					x := h.clone("x", "x@example.com")
					x.opts.ReadTimeout = DefaultWriteTimeout
					cl := x.client()
					seen := stage == "seen-fetch" || stage == "reconcile"
					if seen {
						if _, err := cl.Read(bg); err != nil {
							t.Fatal(err)
						}
						h.clock.Advance(DefaultReadTTL)
					}
					before := cl.loadState()
					p := newTicketIndexParent(t)
					inner := cl.runner
					fired, fetched, remote := false, false, 0
					cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
						match := false
						if cmd.Remote {
							remote++
							if fired {
								t.Error("remote command after cancellation")
							}
							sub := remoteSubcommand(cmd)
							match = stage == "discovery" && sub == "ls-remote" || strings.HasSuffix(stage, "fetch") && sub == "fetch"
							fetched = fetched || sub == "fetch"
						}
						match = match || stage == "reconcile" && fetched && strings.Join(cmd.Args, " ") == "rev-parse --verify --quiet "+CacheRef+"^{commit}"
						if match && !fired {
							fired = true
							p.end(cause.err)
							// Join propagation into the remote phase child before
							// returning its cancellation, rather than racing it.
							wstestutil.WaitSignal(t, "sync observes parent interruption", ctx.Done())
							return nil, ctx.Err()
						}
						return inner.Run(ctx, dir, cmd)
					})
					var err error
					if method == "Read" {
						view, rerr := cl.Read(p)
						err = rerr
						if view.State != ViewUnknown || view.TimedOut != 0 {
							t.Fatalf("Read = %+v, %v; parent interruption is not a phase timeout", view, err)
						}
					} else if method == "Write" {
						res, werr := cl.Write(p, WriteOp{})
						err = werr
						want := WriteStatus("")
						if seen {
							want = WriteUnreachable
						}
						if res.Status != want {
							t.Fatalf("Write = %+v, %v; want %s", res, err, want)
						}
					} else {
						out, serr := cl.sync(p, DefaultWriteTimeout, seen)
						err = serr
						if !out.canceled || out.timedOut || out.state != RemoteUnreachable {
							t.Fatalf("sync = %+v, %v; want parent cancellation without timeout", out, err)
						}
					}
					wantRemote := 1
					if stage == "never-seen-fetch" {
						wantRemote = 2
					}
					if !fired || !errors.Is(err, cause.err) || remote != wantRemote || !reflect.DeepEqual(before, cl.loadState()) {
						t.Fatalf("fired=%v error=%v remote=%d state=%+v; before=%+v", fired, err, remote, cl.loadState(), before)
					}
					cl.runner = inner
					ticketIndexNoIdentity(t, cl)
					ticketIndexNoAbsence(t, cl)
					if view, err := cl.Read(bg); err != nil || view.State != ViewFresh {
						t.Fatalf("fresh-context recovery Read = %+v, %v", view, err)
					}
				})
			}
		}
	}
}

func TestTicketIndexSubmitCanceledStages(t *testing.T) {
	for _, cause := range ticketIndexCauses {
		for _, stage := range []string{"entry", "Prepare", "LoadContext", "readIndexAt", "readPending", "writeIndexCommit", "push", "cas-lost", "retry", "first-reconcile"} {
			t.Run(cause.name+"/"+stage, func(t *testing.T) {
				ticketIndexIsolate(t)
				h := newHarness(t)
				x := h.clone("x", "x@example.com")
				if stage == "first-reconcile" {
					h.initIndex(h.clone("seed-index", "seed@example.com"))
				} else {
					h.initIndex(x)
				}
				cl := x.client()
				if stage == "first-reconcile" {
					if seen, err := cl.Seen(bg); err != nil || seen {
						t.Fatalf("first-reconcile fixture was already seen: %v, %v", seen, err)
					}
				}
				var peer *Client
				if stage == "cas-lost" || stage == "retry" {
					peer = h.clone("peer", "peer@example.com").client()
				}
				wantEntries := 1
				if stage == "readPending" {
					if _, err := cl.RecordPending(bg, registerEntry("261223-feat-prior")); err != nil {
						t.Fatal(err)
					}
					wantEntries++
				}
				p := newTicketIndexParent(t)
				fired, prepared, loading := false, false, false
				var prepares []bool
				sub := &Submission{Entry: registerEntry("261223-feat-landed"), Applier: &Applier{Now: h.clock.Now()}}
				sub.Entry.ID, sub.Entry.Worktree = "landed-entry", x.root
				sub.Prepare = func(ctx context.Context, online bool) error {
					prepares = append(prepares, online)
					if !online {
						ticketIndexLocalContext(t, ctx)
					}
					if stage == "Prepare" && online {
						fired = true
						p.end(cause.err)
						return ctx.Err()
					}
					loading = online
					if err := cl.LoadContext(ctx, sub, online, false); err != nil {
						loading = false
						return err
					}
					loading = false
					prepared = online
					return nil
				}
				inner := cl.runner
				pushes, fetches, fallbackWrites := 0, 0, 0
				cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
					args := strings.Join(cmd.Args, " ")
					isPush := cmd.Remote && remoteSubcommand(cmd) == "push"
					isFetch := cmd.Remote && remoteSubcommand(cmd) == "fetch"
					if isPush {
						pushes++
					}
					if isFetch {
						fetches++
					}
					if cmd.Remote && fired {
						t.Error("new remote command after parent ended")
					}
					match := stage == "LoadContext" && loading && args == "config --local --get "+CloneIDConfigKey ||
						stage == "readIndexAt" && prepared && strings.HasSuffix(args, ":"+indexFile) ||
						stage == "readPending" && prepared && strings.HasSuffix(args, ":"+pendingFile) ||
						stage == "writeIndexCommit" && prepared && args == "hash-object -w --stdin" ||
						stage == "push" && isPush || stage == "retry" && isFetch && pushes == 1
					if match && !fired {
						fired = true
						p.end(cause.err)
						wstestutil.WaitSignal(t, "phase observes parent interruption", ctx.Done())
						return nil, ctx.Err()
					}
					if isPush && pushes == 1 && peer != nil {
						// Advance the real remote after our read: the following
						// real push loses its force-with-lease comparison.
						h.submit(peer, "261223-feat-competitor")
					}
					if fired && !cmd.Remote && args == "update-ref --stdin" && strings.Contains(string(cmd.Stdin), PendingRef) {
						fallbackWrites++
						ticketIndexLocalContext(t, ctx)
					}
					out, err := inner.Run(ctx, dir, cmd)
					if !fired && stage == "cas-lost" && isPush {
						status, ok := porcelainStatus(string(out))
						if err == nil || !ok || !isCASLoss(status) {
							t.Errorf("fixture push did not lose CAS: %s, %v", out, err)
						}
						fired = true
						p.end(cause.err)
					}
					if !fired && stage == "first-reconcile" && args == "update-ref --stdin" && strings.HasPrefix(string(cmd.Stdin), "create "+CacheRef+" ") && err == nil {
						fired = true
						p.end(cause.err)
					}
					return out, err
				})
				if stage == "entry" {
					fired = true
					p.end(cause.err)
				}
				res, _, err := cl.Submit(p, sub)
				// Successfully recording the offline mutation consumes Write's
				// transport error: Submit's pending outcome is a success.
				if !fired || res.Status != WritePending || err != nil || fallbackWrites != 1 {
					t.Fatalf("Submit = %+v, %v; fired=%v fallback writes=%d", res, err, fired, fallbackWrites)
				}
				wantPrepares := []bool{true, false}
				if stage == "entry" || stage == "first-reconcile" {
					wantPrepares = []bool{false}
				}
				if !reflect.DeepEqual(prepares, wantPrepares) {
					t.Fatalf("Prepare online flags = %v, want %v", prepares, wantPrepares)
				}
				if pushes > 1 || fetches > 2 {
					t.Fatalf("cancellation did not stop retries: pushes=%d fetches=%d", pushes, fetches)
				}
				cl.runner = inner
				ticketIndexNoAbsence(t, cl)
				// Reopen to prove this was durable local pending storage,
				// rather than state retained in the interrupted Client.
				fresh := x.client()
				entries, err := fresh.Pending(bg)
				if err != nil || len(entries) != wantEntries {
					t.Fatalf("reopened Pending = %+v, %v", entries, err)
				}
				got := entries[len(entries)-1]
				if got.ID != sub.Entry.ID || got.Stem != sub.Entry.Stem || got.Worktree != x.root || got.Owner.CloneID == "" || got.Owner.Email != sub.Entry.Owner.Email || got.Owner.Track != sub.Entry.Owner.Track {
					t.Fatalf("pending mutation lost identity/attribution: %+v, want %+v", got, sub.Entry)
				}
				flush, err := fresh.Write(bg, WriteOp{Replay: Apply(h.clock.Now())})
				if err != nil || flush.Status != WriteWritten || flush.Flushed != wantEntries {
					t.Fatalf("fresh-context flush = %+v, %v", flush, err)
				}
				ticketIndexNoPending(t, fresh)
				wantRegistrations := wantEntries
				if peer != nil {
					wantRegistrations++
				}
				if idx := h.remoteIndex(); len(idx.Registrations) != wantRegistrations || idx.Registrations[sub.Entry.Stem] == nil {
					t.Fatalf("remote after flush = %+v; want %d registrations", idx, wantRegistrations)
				}
				tip := h.remoteTip()
				again, err := fresh.Write(bg, WriteOp{Replay: Apply(h.clock.Now())})
				if err != nil || again.Status != WriteNoChange || again.Flushed != 0 || h.remoteTip() != tip {
					t.Fatalf("repeat flush duplicated mutation: %+v, %v", again, err)
				}
			})
		}
	}
}

func TestTicketIndexCommittedCancellationCleanup(t *testing.T) {
	for _, cause := range ticketIndexCauses {
		for _, status := range []WriteStatus{WriteWritten, WriteNoChange} {
			for _, failure := range []string{"none", "cache", "pending"} {
				if status == WriteNoChange && failure == "cache" {
					continue // No-change has no cache advancement to finalize.
				}
				t.Run(cause.name+"/"+string(status)+"/"+failure, func(t *testing.T) {
					ticketIndexIsolate(t)
					h := newHarness(t)
					x := h.clone("x", "x@example.com")
					h.initIndex(x)
					cl := x.client()
					entry := registerEntry("261223-feat-current")
					entry.ID = "current-entry"
					pending := registerEntry("261223-feat-pending")
					pending.ID = "old-pending"
					if status == WriteNoChange {
						h.submit(cl, entry.Stem)
						pending = entry
						pending.ID = "old-pending"
					}
					if _, err := cl.RecordPending(bg, pending); err != nil {
						t.Fatal(err)
					}
					oldTip := h.remoteTip()
					p := newTicketIndexParent(t)
					inner := cl.runner
					fault := errors.New("injected " + failure + " cleanup failure")
					fired, failed := false, false
					cleanupCalls, pushes := 0, 0
					cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
						args := strings.Join(cmd.Args, " ")
						isPush := cmd.Remote && remoteSubcommand(cmd) == "push"
						if isPush {
							pushes++
						}
						if fired && cmd.Remote {
							t.Error("committed cancellation retried remote work")
						}
						if fired && !cmd.Remote {
							cleanupCalls++
							ticketIndexLocalContext(t, ctx)
							if !failed && (failure == "cache" && args == "rev-parse --verify --quiet "+CacheRef+"^{commit}" ||
								failure == "pending" && args == "update-ref --stdin" && strings.Contains(string(cmd.Stdin), PendingRef)) {
								failed = true
								return nil, fault
							}
						}
						out, err := inner.Run(ctx, dir, cmd)
						if !fired && err == nil && (status == WriteWritten && isPush ||
							status == WriteNoChange && strings.HasSuffix(args, ":"+pendingFile)) {
							fired = true
							p.end(cause.err)
						}
						return out, err
					})
					res, _, err := cl.Submit(p, &Submission{Entry: entry, Applier: &Applier{Now: h.clock.Now()}})
					if !fired || err != nil || res.Status != status || cleanupCalls == 0 || res.Tip != h.remoteTip() {
						t.Fatalf("Submit = %+v, %v; canceled=%v cleanup calls=%d", res, err, fired, cleanupCalls)
					}
					wantPushes := 0
					if status == WriteWritten {
						wantPushes = 1
					}
					if pushes != wantPushes || status == WriteNoChange && h.remoteTip() != oldTip {
						t.Fatalf("pushes=%d old=%s new=%s", pushes, oldTip, h.remoteTip())
					}
					cl.runner = inner
					left, err := x.client().Pending(bg)
					if err != nil {
						t.Fatal(err)
					}
					if failure == "none" {
						if failed || len(res.Reports) != 0 || res.Flushed != 1 || len(left) != 0 {
							t.Fatalf("successful cleanup = %+v; pending=%+v", res, left)
						}
					} else {
						fragment := "local cache reconciliation failed"
						if failure == "pending" {
							fragment = "pending cleanup failed"
						}
						if !failed || len(res.Reports) != 1 || !strings.Contains(res.Reports[0], fragment) || !strings.Contains(res.Reports[0], fault.Error()) || res.Flushed != 0 || len(left) != 1 || left[0].ID != pending.ID {
							t.Fatalf("cleanup failure = %+v; failed=%v pending=%+v", res, failed, left)
						}
					}
					// A retained log must flush idempotently; Submit must never
					// append the accepted current-entry as another offline entry.
					tip := h.remoteTip()
					fresh := x.client()
					again, err := fresh.Write(bg, WriteOp{Replay: Apply(h.clock.Now())})
					if err != nil || again.Status != WriteNoChange || again.Flushed != len(left) || len(again.Reports) != 0 || h.remoteTip() != tip {
						t.Fatalf("cleanup recovery = %+v, %v", again, err)
					}
					ticketIndexNoPending(t, fresh)
					wantRecords := 2
					if status == WriteNoChange {
						wantRecords = 1
					}
					if idx := h.remoteIndex(); len(idx.Registrations) != wantRecords || idx.Registrations[entry.Stem] == nil {
						t.Fatalf("accepted mutation duplicated/lost: %+v", idx)
					}
				})
			}
		}
	}
}

func TestTicketIndexHardFailuresWinCancellation(t *testing.T) {
	for _, stage := range []string{"Prepare-validation", "Mutate-validation", "readIndexAt-storage", "push-refused", "packed-fetch", "packed-write"} {
		t.Run(stage, func(t *testing.T) {
			ticketIndexIsolate(t)
			h := newHarness(t)
			x := h.clone("x", "x@example.com")
			h.initIndex(x)
			cl := x.client()
			p := newTicketIndexParent(t)
			fault := errors.New("original validation/storage error")
			inner := cl.runner
			fired := false
			prepareCalls := 0
			sub := &Submission{Entry: registerEntry("261223-feat-failure"), Applier: &Applier{Now: h.clock.Now()}}
			sub.Prepare = func(ctx context.Context, online bool) error {
				prepareCalls++
				if !online {
					t.Error("hard failure entered offline fallback")
				}
				if stage == "Prepare-validation" {
					fired = true
					p.end(context.Canceled)
					return fault
				}
				return nil
			}
			lock := ""
			if stage == "packed-fetch" {
				lock = createLockWithAge(t, cl.commonDir, h.clock.Now(), 2*time.Minute)
				cl.runner = &packedRefsLockRunner{inner: inner, commonDir: cl.commonDir, failFetch: -1}
				cl.wait = func(ctx context.Context, _ time.Duration) error {
					fired = true
					p.end(context.Canceled)
					wstestutil.WaitSignal(t, "packed lock backoff canceled", ctx.Done())
					return ctx.Err()
				}
			} else {
				cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
					args := strings.Join(cmd.Args, " ")
					match := stage == "readIndexAt-storage" && strings.HasSuffix(args, ":"+indexFile) ||
						stage == "push-refused" && cmd.Remote && remoteSubcommand(cmd) == "push" ||
						stage == "packed-write" && args == "hash-object -w --stdin"
					if match {
						fired = true
						p.end(context.Canceled)
						switch stage {
						case "push-refused":
							out := "!\tHEAD:" + RemoteRef + "\t[remote rejected] (permission denied)\n"
							return []byte(out), &GitError{Args: cmd.Args, Stdout: out, Err: fault}
						case "packed-write":
							return nil, &GitError{Args: cmd.Args, Stderr: "cannot create packed-refs.lock", Err: errors.Join(fault, context.Canceled)}
						default:
							return nil, fault
						}
					}
					return inner.Run(ctx, dir, cmd)
				})
			}
			oldTip := h.remoteTip()
			var res WriteResult
			var err error
			if stage == "Mutate-validation" {
				res, err = cl.Write(p, WriteOp{Mutate: func(*Index) ([]string, error) {
					fired = true
					p.end(context.Canceled)
					return nil, fault
				}})
			} else {
				res, _, err = cl.Submit(p, sub)
			}
			if !fired || err == nil || res.Status != "" || h.remoteTip() != oldTip || prepareCalls > 1 {
				t.Fatalf("hard failure = %+v, %v; fired=%v Prepare calls=%d", res, err, fired, prepareCalls)
			}
			if strings.HasPrefix(stage, "packed-") {
				if !isPackedRefsLock(err) || !errors.Is(err, context.Canceled) {
					t.Fatalf("packed lock identity/cancellation lost: %v", err)
				}
				if lock != "" {
					if _, err := os.Stat(lock); err != nil {
						t.Fatalf("Git-owned lock changed: %v", err)
					}
				}
			} else if stage == "push-refused" {
				if !strings.Contains(err.Error(), "remote refused") || !strings.Contains(err.Error(), "permission denied") {
					t.Fatalf("push refusal lost: %v", err)
				}
			} else if !errors.Is(err, fault) || errors.Is(err, context.Canceled) {
				t.Fatalf("validation/storage error converted to cancellation: %v", err)
			}
			cl.runner = inner
			ticketIndexNoPending(t, cl)
			ticketIndexNoAbsence(t, cl)
		})
	}
}

func TestTicketIndexRefusalsWithCancellation(t *testing.T) {
	for _, cause := range ticketIndexCauses {
		for _, mode := range []string{"hard-live", "hard-offline", "soft-offline"} {
			t.Run(cause.name+"/"+mode, func(t *testing.T) {
				ticketIndexIsolate(t)
				h, _, cl, _, entry := softCloseFixture(t)
				if mode != "soft-offline" {
					entry.Op = OpRegister // Moving against another owner is hard.
				}
				p := newTicketIndexParent(t)
				inner := cl.runner
				fired := mode != "hard-live"
				if fired {
					p.end(cause.err)
				} else {
					cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
						out, err := inner.Run(ctx, dir, cmd)
						if strings.Join(cmd.Args, " ") == "rev-parse --verify --quiet "+PendingRef+"^{commit}" {
							// This completed absence probe is the last local
							// read before Live evaluates the real refusal.
							fired = true
							p.end(cause.err)
						}
						return out, err
					})
				}
				tip := h.remoteTip()
				res, out, err := cl.Submit(p, &Submission{Entry: entry, Applier: &Applier{Now: h.clock.Now()}})
				if !fired || res.Status == WritePending || h.remoteTip() != tip {
					t.Fatalf("refusal changed state: %+v, %+v, %v; fired=%v", res, out, err, fired)
				}
				if mode == "soft-offline" {
					if err != nil || res.Status != WriteUnreachable || !out.Declined || out.Refusal != nil || !strings.Contains(out.Warning, entry.Stem) {
						t.Fatalf("soft refusal = %+v, %+v, %v", res, out, err)
					}
				} else {
					var refusal *RefusalError
					if !errors.As(err, &refusal) || refusal.Soft || !strings.Contains(err.Error(), entry.Stem) || errors.Is(err, cause.err) {
						t.Fatalf("hard refusal converted to cancellation: %+v, %+v, %v", res, out, err)
					}
				}
				cl.runner = inner
				ticketIndexNoPending(t, cl)
			})
		}
	}
}

type ticketIndexObservedDone struct {
	context.Context
	once    sync.Once
	entered chan struct{}
}

func (c *ticketIndexObservedDone) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestTicketIndexCloneIDCancellation(t *testing.T) {
	for _, cause := range ticketIndexCauses {
		for _, stage := range []string{"entry", "after-config", "lock-spin"} {
			t.Run(cause.name+"/"+stage, func(t *testing.T) {
				ticketIndexIsolate(t)
				h := newHarness(t)
				x := h.clone("x", "x@example.com")
				cl := x.client()
				p := newTicketIndexParent(t)
				lock := filepath.Join(cl.commonDir, stateDirName, "clone-id.lock")
				inner := cl.runner
				configReads := 0
				cl.runner = ticketIndexRunner(func(ctx context.Context, dir string, cmd Command) ([]byte, error) {
					if strings.Join(cmd.Args, " ") != "config --local --get "+CloneIDConfigKey {
						t.Errorf("unexpected CloneID write/command: %v", cmd.Args)
						return nil, errors.New("unexpected command")
					}
					configReads++
					if stage == "after-config" {
						p.end(cause.err)
					}
					return nil, nil // No existing ID; isolate the lock algorithm.
				})
				var id string
				var err error
				if stage == "lock-spin" {
					writeFile(t, lock, "other caller owns this lock\n")
					observed := &ticketIndexObservedDone{Context: p, entered: make(chan struct{})}
					joined := make(chan struct{})
					go func() {
						defer close(joined)
						id, err = cl.CloneID(observed)
					}()
					t.Cleanup(func() {
						p.end(cause.err)
						wstestutil.WaitSignal(t, "CloneID worker joined", joined)
					})
					wstestutil.WaitSignal(t, "CloneID entered lock-spin wait", observed.entered)
					p.end(cause.err)
					wstestutil.WaitSignal(t, "CloneID interrupted during lock spin", joined)
					if data, err := os.ReadFile(lock); err != nil || string(data) != "other caller owns this lock\n" {
						t.Fatalf("competing lock changed: %q, %v", data, err)
					}
				} else {
					if stage == "entry" {
						p.end(cause.err)
					}
					id, err = cl.CloneID(p)
					if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("canceled CloneID created a lock: %v", err)
					}
				}
				if id != "" || !errors.Is(err, cause.err) || configReads > 1 || stage == "entry" && configReads != 0 {
					t.Fatalf("CloneID = %q, %v; config reads=%d", id, err, configReads)
				}
				cl.runner = inner
				if id := cl.ExistingCloneID(bg); id != "" {
					t.Fatalf("cancellation persisted clone ID %q", id)
				}
				ticketIndexNoPending(t, cl)
			})
		}
	}
}
