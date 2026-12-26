package execjob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// newLiveHostedFixture is newHostedFixture whose Hosted masks live's values.
func newLiveHostedFixture(t *testing.T, live wsredact.LiveLookup) *hostedFixture {
	t.Helper()
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: t.TempDir()}
	h, err := NewHosted(HostedOptions{Holders: fx.holders, Store: fx.store, Sessions: fx.sessions, ExitDir: fx.exitDir, Window: time.Hour, LiveTokens: live})
	if err != nil {
		t.Fatal(err)
	}
	fx.holders.mu.Lock()
	fx.holders.sink = h
	fx.holders.mu.Unlock()
	fx.h = h
	h.Start()
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	return fx
}

// wantHidden checks that text shows no token, and still shows every keep.
func wantHidden(t *testing.T, what, text, token string, keep ...string) {
	t.Helper()
	if strings.Contains(text, token) {
		t.Errorf("%s shows the value: %q", what, text)
	}
	for _, k := range keep {
		if !strings.Contains(text, k) {
			t.Errorf("%s = %q, without %q", what, text, k)
		}
	}
}

// TestLiveTokenHostedCommand: every view of a job shows its command with the
// value masked and the digest beside it whole, while the job runs, and the
// store keeps, the raw one.
func TestLiveTokenHostedCommand(t *testing.T) {
	token, digest := liveValue("command"), liveValue("digest")
	raw := "curl -H X:" + token + " " + digest + " " + token
	shown := "curl -H X:*** " + digest + " ***"
	output := "got " + token + " " + digest + "\n"
	masked := stars(output, 4, 68)
	for _, shell := range []bool{false, true} {
		name, req := "argv", HostedLaunch{Argv: strings.Fields(raw)}
		req.Argv[0] = "/bin/curl"
		wantCommand := "/bin/" + shown
		if shell {
			name, req = "shell", HostedLaunch{Tool: "exec.shell", Argv: []string{"/bin/sh", "-c", raw}, Command: raw, Shell: "/bin/sh"}
			wantCommand = shown
		}
		rawArgv := slices.Clone(req.Argv)
		t.Run(name, func(t *testing.T) {
			fx := newLiveHostedFixture(t, liveLookup(token))
			check := func(what string, v HostedView) {
				t.Helper()
				wantLive(t, what+" command", displayCommand(v.HostedJobRow), wantCommand)
				wantHidden(t, what, fmt.Sprintf("%+v", v), token, digest)
			}
			raws := func(v HostedView) {
				t.Helper()
				if argv := fx.holders.spawnOf(v.HolderID).Argv; !slices.Equal(argv, rawArgv) {
					t.Errorf("spawned argv = %q", argv)
				}
				row, ok := fx.store.row(v.ID)
				if !ok || !slices.Equal(row.Argv, rawArgv) || row.Command != req.Command {
					t.Errorf("stored command = %q, argv %q", row.Command, row.Argv)
				}
			}

			async := req
			async.Async = true
			v, err := fx.launch(context.Background(), nil, async)
			if err != nil {
				t.Fatal(err)
			}
			check("async launch", v)
			raws(v)
			fx.holders.out(v.HolderID, "stdout", output)

			list, _ := fx.h.List("lead")
			if len(list) != 1 {
				t.Fatalf("list = %d jobs", len(list))
			}
			check("list", list[0])
			got, err := fx.h.Get("lead", v.ID)
			if err != nil {
				t.Fatal(err)
			}
			check("get", got)
			got, tail, err := fx.h.Tail("lead", v.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			check("tail", got)
			wantLiveSlice(t, "tail output", tail, 0, len(output), masked)

			// The HUD's list, journal and output view.
			jobs := fx.h.Jobs("lead")
			delta := hudChangesRead(t, fx.h, HUDScope{Root: "lead"}, "")
			read, err := fx.h.ReadOutput("lead", v.ID, 0, 0)
			if err != nil || len(jobs) != 1 || len(delta.Upserts) != 1 {
				t.Fatalf("hud = %d jobs, %d upserts, %v", len(jobs), len(delta.Upserts), err)
			}
			for what, s := range map[string]HostedSummary{"hud list": jobs[0], "hud changes": delta.Upserts[0], "hud output": read.Job} {
				wantLive(t, what, s.Command, wantCommand)
			}
			wantLive(t, "hud output text", flatten(read.Segments), masked)

			recovered, err := fx.h.RecoverModelJob("lead", 3, v.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantHidden(t, "recovered running job", recovered, token, masked)

			// The end: the notice, the last views, the recovery and the store.
			fx.holders.exit(v.HolderID, 0)
			eventuallyExec(t, "the completion notice", func() bool { return len(fx.sessions.noticeList()) == 1 })
			wantHidden(t, "completion notice", fx.sessions.noticeList()[0].text, token, "command: "+wantCommand+"\n", masked)
			got, err = fx.h.Get("lead", v.ID)
			if err != nil || !got.Terminal() {
				t.Fatalf("ended job = %+v, %v", got.State, err)
			}
			check("ended get", got)
			wantLive(t, "ended preview", string(got.Tails[StreamCombined]), masked)
			recovered, err = fx.h.RecoverModelJob("lead", 3, v.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantHidden(t, "recovered ended job", recovered, token, masked)
			raws(v)
			row, _ := fx.store.row(v.ID)
			wantLive(t, "stored output", string(row.Tails[StreamCombined]), output)

			// A stop by the agent.
			v, err = fx.launch(context.Background(), nil, async)
			if err != nil {
				t.Fatal(err)
			}
			got, err = fx.h.Stop("lead", v.ID)
			if err != nil || got.State != HostedStopped {
				t.Fatalf("stop = %+v, %v", got.State, err)
			}
			check("stop", got)

			// A launch that ends in its window.
			fx.holders.onSpawn = func(id string) {
				fx.holders.out(id, "stdout", output)
				fx.holders.exit(id, 0)
			}
			got, err = fx.launch(context.Background(), nil, req)
			if err != nil || got.Outcome != OutcomeDone {
				t.Fatalf("sync launch = %v, %v", got.Outcome, err)
			}
			check("sync launch", got)
			wantLive(t, "sync output", string(got.Tails[StreamCombined]), masked)
			raws(got)

			// A launch that converts because the daemon drains.
			drain := make(chan struct{})
			fx.holders.onSpawn = func(string) { close(drain) }
			var converted []HostedView
			convert := req
			convert.OnConvert = func(v HostedView) error { converted = append(converted, v); return nil }
			got, err = fx.launch(context.Background(), drain, convert)
			if err != nil || got.Outcome != OutcomeConverted || len(converted) != 1 {
				t.Fatalf("converted launch = %v, %d calls, %v", got.Outcome, len(converted), err)
			}
			check("converted launch", got)
			check("OnConvert", converted[0])
			raws(got)
		})
	}
}

// TestLiveTokenHostedStopNotices: the user's stop tells the owner about an
// agent's job, or hands over the receipt of the user's own, masked.
func TestLiveTokenHostedStopNotices(t *testing.T) {
	token, digest := liveValue("stop"), liveValue("digest")
	fx := newLiveHostedFixture(t, liveLookup(token))
	output := token + " " + digest + "\n"
	for _, origin := range []string{OriginAgent, OriginUser} {
		v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true, Origin: origin, Command: "send " + token + " " + digest})
		if err != nil {
			t.Fatal(err)
		}
		fx.holders.out(v.HolderID, "stdout", output)
		sum, err := fx.h.StopByUser("lead", v.ID)
		if err != nil {
			t.Fatal(err)
		}
		wantLive(t, origin+" stop summary", sum.Command, "send *** "+digest)
		sent := fx.sessions.noticeList
		if origin == OriginUser {
			sent = fx.sessions.handList
		}
		eventuallyExec(t, origin+" stop message", func() bool { return len(sent()) == 1 })
		wantHidden(t, origin+" stop message", sent()[0].text, token, "command: send *** "+digest+"\n", stars(output, 0, 64))
	}
}

// TestLiveTokenHostedApproval: the approval shows the program, command,
// environment and input masked, also where the input preview cuts the value.
// The holder gets them raw.
func TestLiveTokenHostedApproval(t *testing.T) {
	token, digest := liveValue("approval"), liveValue("digest")
	fx := newLiveHostedFixture(t, liveLookup(token))
	program := "/opt/" + token + "/fake"
	for _, before := range []int{0, HostedStdinPreviewBytes - 64, HostedStdinPreviewBytes - 63, HostedStdinPreviewBytes - 20, HostedStdinPreviewBytes - 1, HostedStdinPreviewBytes} {
		stdin := strings.Repeat("s", before) + token + " " + digest + "\n"
		v, err := fx.launch(context.Background(), nil, HostedLaunch{
			Async: true, Argv: []string{program, token}, Display: "fake " + token + " " + digest,
			Env: map[string]string{"KEY": token, "SUM": digest}, Environ: []string{"KEY=" + token, "SUM=" + digest},
			Stdin: []byte(stdin), StdinSet: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("value at %d: ", before)
		fx.sessions.mu.Lock()
		call := fx.sessions.approvals[len(fx.sessions.approvals)-1]
		fx.sessions.mu.Unlock()
		wantLive(t, name+"command", call.Command, "fake *** "+digest)
		wantLive(t, name+"program", call.Program, "/opt/***/fake")
		wantLive(t, name+"env", strings.Join(call.Env, " "), "KEY=*** SUM="+digest)
		shown := stars(stdin, before, before+64)
		wantLive(t, name+"stdin", call.Stdin, shown[:min(len(shown), HostedStdinPreviewBytes)])
		if call.StdinBytes != len(stdin) {
			t.Errorf("%sstdin bytes = %d, want %d", name, call.StdinBytes, len(stdin))
		}
		spec := fx.holders.spawnOf(v.HolderID)
		if !slices.Equal(spec.Argv, []string{program, token}) || spec.Env["KEY"] != token || spec.Env["SUM"] != digest || string(spec.Input) != stdin {
			t.Errorf("%sthe holder did not get the raw launch: argv %q, %d input bytes", name, spec.Argv, len(spec.Input))
		}
	}
}

// TestLiveTokenHostedLock: the lock's metadata, its finish and its fence carry
// the masked command. The controller gets the raw one.
func TestLiveTokenHostedLock(t *testing.T) {
	token, digest := liveValue("lock"), liveValue("digest")
	fx := newLiveHostedFixture(t, liveLookup(token))
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	projector := &testLockProjector{}
	finished := make(chan LockFinish, 1)
	fx.h.opts.LockBinary, fx.h.opts.Locks = "/native/ws-mcp", projector
	fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
	fx.h.opts.LockFinished = func(f LockFinish) { finished <- f }
	v, err := fx.launch(context.Background(), nil, HostedLaunch{
		Tool: "exec.locked", Argv: []string{binary, token, digest}, Environ: os.Environ(), Async: true, Lock: &LockSpec{Lane: "build"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := binary + " *** " + digest
	wantLive(t, "locked view", displayCommand(v.HostedJobRow), want)
	projector.mu.Lock()
	meta, ok := projector.tracked[v.LockDomain]
	projector.mu.Unlock()
	if !ok {
		t.Fatal("the lock is not tracked")
	}
	wantLive(t, "lock metadata", meta.Command, want)
	if argv := fx.holders.spawnOf(v.HolderID).Argv; !slices.Contains(argv, token) || !slices.Contains(argv, digest) {
		t.Errorf("controller argv = %q", argv)
	}
	fx.holders.exit(v.HolderID, 0)
	eventuallyExec(t, "the lock finish", func() bool { return len(finished) == 1 })
	wantLive(t, "lock finish", (<-finished).Command, want)
	// The first fence settles the outcome, the second finds it settled.
	for _, what := range []string{"fence", "repeated fence"} {
		finish, err := fx.h.CommitLockFence(v.LockDomain)
		if err != nil || finish == nil {
			t.Fatalf("%s = %v, %v", what, finish, err)
		}
		wantLive(t, what, finish.Command, want)
	}
	row, _ := fx.store.row(v.ID)
	if !slices.Equal(row.Argv, []string{binary, token, digest}) {
		t.Errorf("stored argv = %q", row.Argv)
	}
}

// TestLiveTokenHostedRestart: a daemon that only has a job's stored row masks
// its command and its preview, also at the preview's cut start, and follows
// the values as they change.
func TestLiveTokenHostedRestart(t *testing.T) {
	token, digest := liveValue("restart"), liveValue("digest")
	store := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "jobs.db"))
	row := hostedStoreFullRow()
	row.Command = "send " + token + " " + digest
	row.Argv = []string{"sh", "-c", row.Command}
	preview := token[40:] + " " + token + " " + digest + "\n"
	row.Tails = [3][]byte{[]byte(preview), nil, []byte(preview)}
	row.Written = [3]int64{int64(len(preview)) + 40, 0, int64(len(preview)) + 40}
	if err := store.Put(row); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	values := []string{token}
	live := func() *wsredact.LiveTokens {
		mu.Lock()
		defer mu.Unlock()
		return wsredact.NewLiveTokens(values, nil, nil)
	}
	h, err := NewHosted(HostedOptions{Store: store, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), LiveTokens: live})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, known := range []bool{true, false} {
		command, tail := row.Command, preview
		if known {
			command, tail = "send *** "+digest, stars(preview, 0, 24, 25, 89)
		}
		v, err := h.Get(row.Owner, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		wantLive(t, "restored command", v.Command, command)
		wantLive(t, "restored argv", strings.Join(v.Argv, " "), "sh -c "+command)
		wantLive(t, "restored preview", string(v.Tails[StreamCombined]), tail)
		_, sl, err := h.Tail(row.Owner, row.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		wantLiveSlice(t, "restored tail", sl, 40, 40+len(preview), tail)
		mu.Lock()
		values = nil
		mu.Unlock()
	}
	tails, err := store.LoadTails(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantLive(t, "stored preview", string(tails[StreamCombined]), preview)
}

// TestLiveTokenHostedLaunchError: a launch error that quotes the program path
// shows the value masked in the reply and in every view of the row, keeps the
// error tree and the digest beside it, and stores the raw text.
func TestLiveTokenHostedLaunchError(t *testing.T) {
	token, digest := liveValue("launch"), liveValue("digest")
	program := "/opt/" + token + "/" + digest
	shownProgram := "/opt/***/" + digest
	for _, stuck := range []bool{false, true} {
		t.Run(fmt.Sprintf("holder stuck %v", stuck), func(t *testing.T) {
			fx := newLiveHostedFixture(t, liveLookup(token))
			cause := &os.PathError{Op: "fork/exec", Path: program, Err: syscall.ENOENT}
			fx.holders.mu.Lock()
			fx.holders.spawnErr = cause
			if stuck {
				fx.holders.stopErr = fmt.Errorf("holder of %s did not answer", program)
			}
			fx.holders.mu.Unlock()
			// Let Close stop the holder that was kept.
			t.Cleanup(func() {
				fx.holders.mu.Lock()
				fx.holders.stopErr = nil
				fx.holders.mu.Unlock()
			})

			v, err := fx.launch(context.Background(), nil, HostedLaunch{Argv: []string{program}, Legacy: true})
			if err == nil {
				t.Fatal("launch did not fail")
			}
			wantHidden(t, "launch error", err.Error(), token, shownProgram)
			var pathErr *os.PathError
			if !errors.Is(err, cause) || !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &pathErr) || pathErr != cause {
				t.Errorf("error tree lost: %#v", err)
			}
			if cause.Path != program {
				t.Errorf("cause changed: %q", cause.Path)
			}
			wantState := HostedFailed
			if stuck {
				wantState = HostedRunning
			}
			if v.State != wantState {
				t.Fatalf("state = %q, want %q", v.State, wantState)
			}

			list, _ := fx.h.List("lead")
			got, getErr := fx.h.Get("lead", v.ID)
			tailed, _, tailErr := fx.h.Tail("lead", v.ID, 0)
			jobs := fx.h.Jobs("lead")
			delta := hudChangesRead(t, fx.h, HUDScope{Root: "lead"}, "")
			if getErr != nil || tailErr != nil || len(list) != 1 || len(jobs) != 1 || len(delta.Upserts) != 1 {
				t.Fatalf("views = %d listed, %d jobs, %d upserts, %v, %v", len(list), len(jobs), len(delta.Upserts), getErr, tailErr)
			}
			recovered, err := fx.h.RecoverModelJob("lead", v.Gen, v.ID)
			if err != nil {
				t.Fatal(err)
			}
			texts := map[string]string{
				"launch view": v.Error, "list": list[0].Error, "get": got.Error, "tail": tailed.Error,
				"hud job": jobs[0].Error, "hud upsert": delta.Upserts[0].Error, "recovery": recovered,
				"legacy reply": fx.h.LegacyResponse(v, false).Error, "legacy reply with output": fx.h.LegacyResponse(v, true).Error,
			}
			status, ok := fx.h.LegacyStatus(v.Root, v.ID)
			if !ok {
				t.Fatal("no legacy status")
			}
			texts["legacy status"] = status.Error
			for what, text := range texts {
				wantHidden(t, what, text, token, shownProgram)
			}

			row, ok := fx.store.row(v.ID)
			if !ok || !strings.Contains(row.Error, program) || !slices.Equal(row.Argv, []string{program}) {
				t.Errorf("stored error = %q, argv %q", row.Error, row.Argv)
			}
		})
	}
}

// TestLiveTokenHostedLaunchErrorIdentity: an error that shows no value is
// returned as it is.
func TestLiveTokenHostedLaunchErrorIdentity(t *testing.T) {
	token := liveValue("identity")
	quoting, plain := errors.New("start "+token), errors.New("start "+liveValue("digest"))
	live := newLiveHostedFixture(t, liveLookup(token)).h
	if got := live.shownError(plain); got != plain {
		t.Errorf("unmatched error = %#v", got)
	}
	if got := live.shownError(nil); got != nil {
		t.Errorf("nil error = %#v", got)
	}
	if got := newLiveHostedFixture(t, nil).h.shownError(quoting); got != quoting {
		t.Errorf("error without a lookup = %#v", got)
	}
}

// TestLiveTokenHostedLaunchRaceSummary: a failed sibling's start error is
// masked in the summary a later notice quotes, and a holder's launch failure
// detail is masked in the job's own views.
func TestLiveTokenHostedLaunchRaceSummary(t *testing.T) {
	token, digest := liveValue("detail"), liveValue("digest")
	program, shown := "/opt/"+token+"/"+digest, "/opt/***/"+digest
	fx, _ := newRaceFixture(t)
	fx.h.opts.LiveTokens = liveLookup(token)
	b := mustRaceLaunch(t, fx, "fail")
	fx.holders.mu.Lock()
	fx.holders.spawnErr = &os.PathError{Op: "fork/exec", Path: program, Err: syscall.ENOENT}
	fx.holders.mu.Unlock()
	a, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: "fail"})
	if err == nil {
		t.Fatal("launch did not fail")
	}
	wantHidden(t, "launch error", err.Error(), token, shown)

	detail := "fork/exec " + program + ": no such file"
	fx.holders.emit(b.HolderID, wsholder.Event{Event: "exit", Reason: "launch_failed", Detail: detail})
	view := waitRaceTerminal(t, fx, b.ID)
	wantHidden(t, "view", view.Error, token, shown)
	recovered, err := fx.h.RecoverModelJob("lead", view.Gen, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantHidden(t, "recovery", recovered, token, shown)
	var notice execNotice
	wstestutil.Wait(t, "all-fail notice", func() (bool, string) {
		got := raceNoticeFor(fx, b.ID)
		if len(got) == 0 {
			return false, "no notice yet"
		}
		notice = got[0]
		return true, ""
	})
	wantHidden(t, "notice", notice.text, token, "race_failed: ", a.ID+" (failed to start: ", shown)
	row, ok := fx.store.row(b.ID)
	if !ok || !strings.Contains(row.Error, detail) {
		t.Errorf("stored error = %q", row.Error)
	}
}
