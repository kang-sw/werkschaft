package execjob

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wskey"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Launch approves req for its owner, starts it under a new holder, and
// waits through the execution window, which starts with the process: an
// end inside it answers OutcomeDone, otherwise the job goes on as async and
// owes its owner one completion notice. ctx's end inside the window (the
// caller's interrupt) stops the job; drain's (a daemon replacement)
// converts it instead. Before a successful synchronous return, OnRunning
// observes the terminal transition even if its store write is still pending.
func (h *Hosted) Launch(ctx context.Context, drain <-chan struct{}, req HostedLaunch) (HostedView, error) {
	v, err := h.launchForPlatform(ctx, drain, req, goruntime.GOOS == "windows")
	if errors.Is(err, errClosedBeforeStart) && v.RaceOutcome == wsracegroup.OutcomeLost {
		// The race_group coordinator lost this sibling (OnLose) before
		// its process started: that is its recorded outcome, not an error.
		v.Outcome, err = OutcomeAsync, nil
	}
	if err == nil && v.Outcome == OutcomeDone && v.Terminal() && !v.Notify {
		// The caller can finish its turn as soon as Launch returns. Refresh
		// owner liveness now, leaving lock lifecycle work to the exit path.
		h.hudChanged()
	}
	return v, h.shownError(err)
}

// launchForPlatform keeps platform command preparation on the production path
// while allowing tests to exercise Windows argv limits on every host.
func (h *Hosted) launchForPlatform(ctx context.Context, drain <-chan struct{}, req HostedLaunch, windows bool) (HostedView, error) {
	if req.Timeout < 0 {
		return HostedView{}, errors.New("exec: timeout must not be negative")
	}
	if req.Timeout > 0 && (req.Lock != nil || req.Probe != nil) {
		return HostedView{}, errors.New("exec: local timeout cannot be combined with a lock or probe")
	}
	if len(req.Argv) == 0 || strings.TrimSpace(req.Argv[0]) == "" {
		return HostedView{}, errors.New("nothing to run")
	}
	if req.StdinOpen {
		if req.Legacy {
			return HostedView{}, errors.New("stdin_open requires exec.run or the cmd form of exec.shell")
		}
		if req.StdinSet || len(req.Stdin) != 0 {
			return HostedView{}, errors.New("stdin_open: true cannot be used with stdin. Omit stdin to send input with exec.write")
		}
	}
	if err := h.prepareProbe(&req); err != nil {
		return HostedView{}, err
	}
	domain, err := h.prepareLock(&req)
	if err != nil {
		return HostedView{}, err
	}
	owner, err := h.opts.Sessions.Owner(req.Owner)
	if err != nil {
		return HostedView{}, fmt.Errorf("exec: the owning session cannot take a job: %w", err)
	}
	if req.CheckGen && owner.Gen != req.ExpectGen {
		return HostedView{}, errors.New("exec: the owning session reopened since this request was made")
	}
	// The job's resolved places, so a worktree fence matches it however
	// its working directory was spelled and the process starts where
	// admission checked; once per launch, stored with the row. A place that
	// cannot be resolved refuses the launch (admittedPlaces), before
	// anything asks for approval.
	realRoot, realCwd, err := admittedPlaces(req.Root, req.Cwd)
	if err != nil {
		return HostedView{}, err
	}
	if (req.Probe != nil || req.Lock != nil && req.Lock.Profile != "") && !withinLaunchRoots(realRoot, realCwd, nil) {
		return HostedView{}, errors.New("exec.locked: remote cwd must be inside session root")
	}
	if req.ReadOnly && !withinLaunchRoots(realRoot, realCwd, req.ExtraRoots) {
		return HostedView{}, refuse("the resolved working directory %q is outside the worktree root %q; %s", realCwd, realRoot, ExternalCwdGuidance(realRoot, realCwd))
	}
	// The program resolves before the approval, so the prompt names the
	// binary that starts.
	argv := append([]string(nil), req.Argv...)
	remote := req.Probe != nil || req.Lock != nil && req.Lock.Profile != ""
	remotePayload := req.Probe != nil || remote && req.Lock.Mode != wslockremote.ModeHold
	if remotePayload {
		if err := preflightRemotePayload(req); err != nil {
			return HostedView{}, err
		}
	}
	bin := argv[0]
	var lookErr error
	if !remotePayload {
		bin, lookErr = lookProgram(argv[0], req.Environ)
	}
	if lookErr != nil && !req.Legacy {
		return HostedView{}, lookErr
	}
	// A race_group sibling joins its group before any approval wait, so a
	// cap or resolved-token rejection answers at once and a late sibling
	// is recorded race_lost without asking to run anything. Its exec id is
	// reserved for the admission below; a failure before that admission
	// abandons the sibling (raceAbandon) and frees its cap slot. After it,
	// every end reaches terminal settlement, which ends the sibling.
	var race *raceAdmission
	if req.Lock != nil && req.Lock.RaceGroup != "" {
		if race, err = h.raceAdmit(owner.ID, req.Lock); err != nil {
			return HostedView{}, err
		}
	}
	// A legacy launch of a missing program answers as the file-backed
	// launch does: a failed record under a durable key. Nothing runs, so
	// nothing asks for approval.
	var call HostedCall
	explicit := false
	modelApproval := req.ApproveModel != nil && req.BindJob != nil
	approve := func(requireExplicit bool) (bool, error) {
		if modelApproval {
			return req.ApproveModel(ctx, call, requireExplicit)
		}
		return h.opts.Sessions.Approve(ctx, owner.ID, call)
	}
	immediate := func() (bool, error) {
		if req.ModelAuthority != nil {
			return req.ModelAuthority()
		}
		return h.opts.Sessions.Immediate(owner.ID)
	}
	acquireSpawnAuthority := func() (func(), error) {
		for {
			release, err := h.opts.Sessions.LockExecAuthority(owner.ID)
			if err != nil {
				return nil, err
			}
			if req.CurrentReach != nil {
				reach := req.CurrentReach()
				if !withinLaunchRoots(realRoot, realCwd, reach.Roots) {
					release()
					return nil, fmt.Errorf("permission denied: the working directory is outside the session's current granted reach; %s", ExternalCwdGuidance(realRoot, realCwd))
				}
				for _, program := range req.requestedPrograms {
					if !ReadOnlyProgramAllowed(program) && !slices.Contains(reach.Programs, program) {
						release()
						return nil, refuse("program %q is no longer an allowed read command", program)
					}
				}
				// A path operand a since-revoked read root admitted
				// (confineOperands); the cache verdict does not depend on
				// grants and is not asked again. Names no path, like the
				// launch-time refusal it backs.
				if !admittedPathsStillGranted(req.admittedPaths, reach.Roots) {
					release()
					return nil, refuse("a path operand is outside the session's current granted reach")
				}
			}
			if explicit && req.ModelAuthority == nil {
				return release, nil
			}
			ok, err := immediate()
			if err == nil && (explicit || ok) {
				return release, nil
			}
			release()
			if err != nil {
				return nil, err
			}
			if explicit, err = approve(true); err != nil {
				return nil, err
			}
		}
	}
	if lookErr == nil {
		argv[0] = bin
		call = approvalCall(req, bin, h.opts.LiveTokens)
		if req.UserApproved || race != nil && race.late {
			// The user's own request is this invocation's approval. A late
			// race_group sibling runs nothing and asks for nothing.
			explicit = true
		} else if explicit, err = approve(false); err != nil {
			h.raceAbandon(race, err)
			return HostedView{}, err
		}
	}
	// A PATH-selected Bash is itself a launch. Apply the same live
	// permission checks through each Start, before allocating a job.
	late := func() bool {
		if race != nil && !race.late {
			if _, outcome, winner, ok := h.race.coord.Outcome(race.id); ok && outcome == wsracegroup.OutcomeLost {
				race.late, race.winner = true, winner
			}
		}
		return race != nil && race.late
	}
	// Revocation after approval is a failed launch, even when first
	// observed before a Bash probe. Preserve its failed job below.
	var revoked error
	if !remotePayload && lookErr == nil && req.Shell != "" && h.bash.applies(argv) && !late() {
		acquire := func() (func(), error) {
			unlock, err := acquireSpawnAuthority()
			if err != nil {
				revoked = err
				return nil, err
			}
			now, err := h.opts.Sessions.Owner(req.Owner)
			if err == nil && now.Gen != owner.Gen {
				err = errors.New("exec: the owning session reopened since this request was made")
			}
			if err == nil {
				select {
				case <-drain:
					err = errors.New("exec: the daemon is stopping")
				default:
					h.mu.Lock()
					err = h.launchFenceLocked(&hostedJob{origin: req.Origin, row: HostedJobRow{Owner: owner.ID, Root: req.Root, Cwd: req.Cwd, RealRoot: realRoot, RealCwd: realCwd}})
					h.mu.Unlock()
				}
			}
			if err == nil && late() {
				err = errClosedBeforeStart
			}
			if err != nil {
				unlock()
				return nil, err
			}
			return unlock, nil
		}
		if err := h.bash.check(ctx, argv, realCwd, req.Environ, acquire); err != nil && revoked == nil && !late() {
			if req.Legacy {
				err = fmt.Errorf("exec.shell: %w", err)
			}
			h.raceAbandon(race, err)
			return HostedView{}, err
		}
	}
	var id string
	var j *hostedJob
	for attempt := 1; ; attempt++ {
		if race != nil {
			id = race.id
		} else if id, err = h.newID(req.Legacy); err != nil {
			return HostedView{}, err
		}
		// A job that will launch a holder is pinned from its admission: a
		// stop that ends it before or while LaunchWith runs leaves a holder
		// this job does not record yet, and the job must not be pruned (nor
		// its id drawn again) until that holder is confirmed gone.
		j = &hostedJob{done: make(chan struct{}), out: h.rings.NewJob(id), stdinOpen: req.StdinOpen, starting: true, holderPinned: lookErr == nil, origin: req.Origin}
		j.row = HostedJobRow{ID: id, Legacy: req.Legacy, Owner: owner.ID, Gen: owner.Gen, Tool: req.Tool, Root: filepath.Clean(req.Root), Cwd: req.Cwd, RealRoot: realRoot, RealCwd: realCwd, Argv: argv, Command: req.Command, Shell: req.Shell, State: HostedRunning, StdinBytes: int64(len(req.Stdin)), Notify: req.Async, ExecLockedAvailable: req.ExecLockedAvailable}
		if req.Lock != nil {
			j.row.CallReason = req.Lock.CallReason
			j.row.RaceGroup = req.Lock.RaceGroup
			j.row.LockDomain, j.row.LockLane = domain, req.Lock.Lane
			j.row.LockMode = req.Lock.Mode
			j.row.LockTimeoutSec = req.Lock.TimeoutSec
			j.row.LockSync = append([]string(nil), req.Lock.Sync...)
			j.row.LockFetch = append([]string(nil), req.Lock.Fetch...)
			j.row.LockProfile, j.row.LockETA, j.row.LockNotice = req.Lock.Profile, req.Lock.ETA, req.Lock.Notice
			j.row.LockExclusive, j.row.LockPriority, j.row.LockJobBreakaway = req.Lock.Exclusive, req.Lock.Priority, req.Lock.JobBreakaway
		}
		if req.Probe != nil {
			j.row.ProbeID, j.row.ProbeProfile, j.row.ProbeLane = newProbeID(), req.Probe.Profile, req.Probe.Lane
		}
		err = h.admit(j)
		if race != nil {
			// The reserved id is the coordinator's: no second draw.
			if err != nil {
				h.rings.Release(j.out)
				h.raceAbandon(race, err)
				return HostedView{}, err
			}
			h.unreserveRaceID(id)
			break
		}
		if err == nil {
			break
		}
		h.rings.Release(j.out)
		// Another launch drew the same id and was admitted first.
		if !errors.Is(err, errIDTaken) || attempt == 16 {
			return HostedView{}, err
		}
	}
	// A sibling may have won during approval or precheck, before this
	// job was registered for the coordinator's OnLose stop.
	if late() {
		// Recorded at once: no holder, no process, no mail.
		if req.BindJob != nil {
			if err := req.BindJob(id); err != nil {
				h.mu.Lock()
				j.holderPinned = false
				h.mu.Unlock()
				return h.failStart(j, "", fmt.Errorf("record the model call's job: %w", err))
			}
		}
		return h.raceLateLost(j, race.winner), nil
	}
	// Registered: a close from here on stops this job (StopOwner). A close
	// and revival that completed between the owner read and the admission
	// (the fence lifted again) left the job on a generation nobody asked for:
	// read the live generation once more now, against the one the request was
	// made under (the owner read's, unless the request names its own).
	want := owner.Gen
	if req.CheckGen {
		want = req.ExpectGen
	}
	recheck := revoked
	if now, err := h.opts.Sessions.Owner(req.Owner); err != nil {
		recheck = fmt.Errorf("exec: the owning session cannot take a job: %w", err)
	} else if now.Gen != want {
		recheck = errors.New("exec: the owning session reopened since this request was made")
	}
	if recheck != nil {
		// No holder launched yet: nothing is left to retire.
		h.mu.Lock()
		j.holderPinned = false
		h.mu.Unlock()
		return h.failStart(j, "", recheck)
	}
	if lookErr != nil {
		return h.failStart(j, "", lookErr)
	}
	// A daemon replacement began: no new holder starts under it (a job already
	// started converts on the drain and goes on under its holder).
	select {
	case <-drain:
		h.mu.Lock()
		j.holderPinned = false
		h.mu.Unlock()
		return h.failStart(j, "", errors.New("exec: the daemon is stopping"))
	default:
	}
	if req.BindJob != nil {
		if modelApproval {
			release, err := acquireSpawnAuthority()
			if err != nil {
				h.mu.Lock()
				j.holderPinned = false
				h.mu.Unlock()
				return h.failStart(j, "", err)
			}
			release()
		}
		if err := req.BindJob(id); err != nil {
			h.mu.Lock()
			j.holderPinned = false
			h.mu.Unlock()
			return h.failStart(j, "", fmt.Errorf("record the model call's job: %w", err))
		}
	}
	if remote {
		address, token, err := newRemoteCancelEndpoint()
		if err != nil {
			h.mu.Lock()
			j.holderPinned = false
			h.mu.Unlock()
			return h.failStart(j, "", fmt.Errorf("prepare remote cancellation: %w", err))
		}
		h.mu.Lock()
		j.remoteCancelAddress, j.remoteCancelToken = address, token
		h.mu.Unlock()
	}
	if race != nil {
		if err := h.raceArm(j); err != nil {
			h.mu.Lock()
			j.holderPinned = false
			h.mu.Unlock()
			return h.failStart(j, "", err)
		}
	}
	session, _ := json.Marshal(hostedHolderSession{ProbeID: j.row.ProbeID, ProbeProfile: j.row.ProbeProfile, Kind: HolderKindExec, ExecID: id, Owner: owner.ID, LockDomain: j.row.LockDomain, LockLane: j.row.LockLane, LockProfile: j.row.LockProfile, CancelAddress: j.remoteCancelAddress, CancelToken: j.remoteCancelToken, LockExclusive: j.row.LockExclusive, LockPriority: j.row.LockPriority, LockJobBreakaway: j.row.LockJobBreakaway})
	exitCopy := h.exitCopyPath(id)
	if retained, ok := h.opts.Holders.(interface{ RetainsExits() bool }); ok && retained.RetainsExits() {
		exitCopy = ""
	}
	holder, err := h.opts.Holders.LaunchWith(wsholder.LaunchSpec{Session: session, RingBytes: hostedHolderRing, RingCeilingBytes: hostedHolderRingCeiling, ExitCopy: exitCopy})
	if err != nil {
		if holder != "" {
			// The holder registered but could not be attached: it runs, and
			// may write the exit copy at this job's id's path, so the job
			// stays pinned until that holder is confirmed gone.
			view, failed := h.failStart(j, "", fmt.Errorf("start the job's holder: %w", err))
			h.goBackground(func() { h.retireHolder(j, holder) })
			return view, failed
		}
		h.mu.Lock()
		j.holderPinned = false
		h.mu.Unlock()
		return h.failStart(j, "", fmt.Errorf("start the job's holder: %w", err))
	}
	h.mu.Lock()
	if j.row.Terminal() {
		// Stopped (its owner closing) while the holder launched: the
		// process never starts, and the job stays pinned until its holder
		// is gone.
		h.mu.Unlock()
		h.goBackground(func() { h.retireHolder(j, holder) })
		return h.view(j, OutcomeDone), errClosedBeforeStart
	}
	// The job records its holder now: its end and stop handle that holder.
	j.holderPinned = false
	j.row.HolderID = holder
	h.byHolder[holder] = j
	if req.BindJob != nil {
		// Publish the holder for recovery before the child can start. Leave
		// the job in its starting state so it can still be stopped while
		// the final permission check waits for an operator.
		j.row.StartedAt = h.opts.Now().UnixMilli()
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		if err := h.save(j, row, rev); err != nil {
			return h.failStart(j, holder, fmt.Errorf("save the job before start: %w", err))
		}
		select {
		case <-j.done:
			return h.view(j, OutcomeDone), errClosedBeforeStart
		default:
		}
	} else {
		h.mu.Unlock()
	}
	// Keep the posture stable from the final check through holder spawn.
	// A posture grant alone can expire. Await a new grant outside the guard.
	unlockAuthority, err := acquireSpawnAuthority()
	if err != nil {
		return h.failStart(j, holder, err)
	}
	unlockAuthority = sync.OnceFunc(unlockAuthority)
	defer unlockAuthority()
	h.mu.Lock()
	if j.row.Terminal() || j.stopping || h.ownerFences[owner.ID] ||
		(j.origin != OriginUser && h.agentFencedLocked(owner.ID)) {
		// Its owner closed (or the job was stopped) while it waited for
		// approval: the process never starts. A stop already ended the job
		// and its holder (stop); a fence alone fails the start here.
		if j.row.Terminal() {
			h.mu.Unlock()
			unlockAuthority()
			return h.view(j, OutcomeDone), errClosedBeforeStart
		}
		cause := errClosedBeforeStart
		if j.origin != OriginUser && h.agentFencedLocked(owner.ID) && !h.ownerFences[owner.ID] {
			cause = errAgentFencedBeforeStart
		}
		h.mu.Unlock()
		unlockAuthority()
		return h.failStart(j, holder, cause)
	}
	// From here a stop waits for the hand-over and then ends the process.
	// release opens that wait once, on every path out (a recovered panic in
	// Spawn or in the start's cleanup included), so it is armed before them.
	j.starting = false
	spawned := make(chan struct{})
	release := sync.OnceFunc(func() { close(spawned) })
	defer release()
	j.spawned = spawned
	j.row.StartedAt = h.opts.Now().UnixMilli()
	if req.Timeout > 0 {
		j.row.DeadlineAt = j.row.StartedAt + max(int64(1), req.Timeout.Milliseconds())
		h.armDeadlineLocked(j)
	}
	h.hudTouchLocked(j)
	h.mu.Unlock()
	if req.BindJob != nil {
		select {
		case <-drain:
			unlockAuthority()
			return h.failStart(j, holder, errors.New("exec: the daemon is stopping"))
		default:
		}
		if err := ctx.Err(); err != nil {
			unlockAuthority()
			return h.failStart(j, holder, err)
		}
	}
	// realCwd is in the ordinary spelling, never the extended-length form:
	// CreateProcess refuses \\?\ as a current directory. A Windows cwd past
	// MAX_PATH fails at process start, as it did before admission resolved
	// it (the path reached the same CreateProcess).
	if !remotePayload && windowsScriptIndex(argv, windows) >= 0 {
		// Serialize script creation with terminal cleanup. Stops already wait for
		// the spawn hand-over; a holder exit must not remove a half-written script.
		h.mu.Lock()
		if j.row.Terminal() {
			h.mu.Unlock()
			unlockAuthority()
			return h.view(j, OutcomeDone), errClosedBeforeStart
		}
		argv, err = spillWindowsScript(argv, true, h.scriptPath(id))
		if err == nil {
			j.scriptPath = h.scriptPath(id)
		}
		h.mu.Unlock()
		if err != nil {
			unlockAuthority()
			return h.failStart(j, holder, err)
		}
	}

	h.mu.Lock()
	launchRow := j.row
	raceAddress, raceToken := j.raceAddress, j.raceToken
	h.mu.Unlock()
	if argv, err = h.lockedArgv(launchRow, argv, req.Lock, raceAddress, raceToken); err != nil {
		// A race_group sibling without its grant endpoint never starts
		// ungated: a stop that ended it already (and cleared its token)
		// answers as closed, anything else fails the start.
		h.mu.Lock()
		closed := j.row.Terminal()
		h.mu.Unlock()
		unlockAuthority()
		if closed {
			return h.view(j, OutcomeDone), errClosedBeforeStart
		}
		return h.failStart(j, holder, err)
	}
	if req.Probe != nil {
		argv = h.probeArgv(launchRow, argv, req.Probe, j.remoteCancelAddress, j.remoteCancelToken)
	} else if remote {
		argv = append(argv[:2:2], append([]string{"--cancel-address", j.remoteCancelAddress, "--cancel-token", j.remoteCancelToken}, argv[2:]...)...)
	}
	if remotePayload && remoteControllerOversized(argv, windows) {
		h.mu.Lock()
		if j.row.Terminal() {
			h.mu.Unlock()
			unlockAuthority()
			return h.view(j, OutcomeDone), errClosedBeforeStart
		}
		argv, err = spillRemoteCommand(argv, true, h.scriptPath(id))
		if err == nil {
			j.scriptPath = h.scriptPath(id)
		}
		h.mu.Unlock()
		if err != nil {
			unlockAuthority()
			return h.failStart(j, holder, err)
		}
	}
	// A local payload (hold mode included) takes the build's Go launch env; a
	// remote payload's worker computes its own.
	spawnEnviron := req.Environ
	if !remotePayload {
		var closed bool
		if spawnEnviron, closed = h.devPrepareLaunch(j, id, req.Environ); closed {
			unlockAuthority()
			return h.view(j, OutcomeDone), errClosedBeforeStart
		}
	}
	// Environ comes from the caller, whichever way it was built.
	if wsharnessenv.IsWorker(spawnEnviron) {
		spawnEnviron = wsharnessenv.WorkerExec(spawnEnviron)
	}
	st, err := h.opts.Holders.Spawn(holder, wsholder.SpawnSpec{Argv: argv, Cwd: realCwd, Env: environMap(spawnEnviron), Mode: "pipe", Input: req.Stdin, InputEOF: !req.StdinOpen, MonitorCPU: monitorHostedCPU(req)})
	unlockAuthority()
	if err != nil {
		h.mu.Lock()
		metadataChanged := h.payloadPIDLocked(j, st.PayloadPID)
		metadataChanged = h.cpuAdvisoryLocked(j, st.CPUAdvisory) || metadataChanged
		if st.PID != 0 {
			// The child started and only its remaining input failed.
			j.row.PID = st.PID
		}
		if metadataChanged {
			row, rev := h.snapLocked(j)
			h.mu.Unlock()
			h.save(j, row, rev)
		} else {
			h.mu.Unlock()
		}
		// A missing reply PID does not prove non-admission: a disconnected
		// request can leave a controller still starting and waiting to read its
		// spill file. failStart retains that file until Stop confirms termination.
		// A stop waiting for the hand-over stays waiting until failStart has
		// settled the row (and its holder): it then finds the job ended and
		// returns, so one outcome stands instead of a second holder stop and
		// a second end racing the cleanup.
		return h.failStart(j, holder, fmt.Errorf("start %s: %w", argv[0], err))
	}
	release()
	if st.Reason == "launch_failed" {
		// The terminal Spawn reply is authoritative even if its live event
		// has not arrived (or the daemon reconnects before it does).
		h.endFromExit(j, wsholder.Exit{ExitCode: st.ExitCode, Signal: st.Signal, Reason: st.Reason, Detail: st.Detail, StoppedAt: st.StoppedAt})
		h.goBackground(func() { h.stopJobHolder(j, holder) })
	}
	h.mu.Lock()
	j.row.PID = st.PID
	metadataChanged := h.payloadPIDLocked(j, st.PayloadPID)
	metadataChanged = h.cpuAdvisoryLocked(j, st.CPUAdvisory) || metadataChanged
	if !j.row.Terminal() || metadataChanged {
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		h.save(j, row, rev)
	} else {
		h.mu.Unlock()
	}
	// The row now has its start time and process: a list read since the
	// admission holds neither, so the revision moves once more.
	h.runningChanged()
	if req.Async {
		return h.view(j, OutcomeAsync), nil
	}
	wait := h.opts.Window
	if req.Window > 0 {
		wait = req.Window
	}
	window := time.NewTimer(wait)
	defer window.Stop()
	select {
	case <-j.done:
		return h.view(j, OutcomeDone), nil
	case <-window.C:
		return h.convert(j, req.OnConvert), nil
	case <-drain:
		return h.convert(j, req.OnConvert), nil
	case <-ctx.Done():
		select {
		case <-drain:
			return h.convert(j, req.OnConvert), nil
		default:
			h.stop(j, stopByAgent)
			return h.view(j, OutcomeDone), ctx.Err()
		}
	}
}

// convert makes j async when it still runs; an end that won the race is an
// OutcomeDone. The outcome is committed once, under h.mu: a job found running
// there is converted for good (it owes its notice from that moment), whatever
// happens after, and one found ended is done and owes none. The caller's
// onConvert then publishes the job's id while the job is not yet eligible for
// a notice, live or stored (publishing: the store sees Notify unset and no
// pending notice, so a daemon that goes away in between restores a job that
// owes none), so an end that follows can only order its notice after the id.
// Only once onConvert returned is the conversion stored with its notice. A
// failed publication leaves the ordinary notice as the one delivery: the id
// then reaches the owner through it alone.
func (h *Hosted) convert(j *hostedJob, onConvert func(HostedView) error) HostedView {
	h.mu.Lock()
	if j.row.Terminal() {
		h.mu.Unlock()
		return h.view(j, OutcomeDone)
	}
	converted := !j.row.Notify
	j.row.Notify = true
	h.hudTouchLocked(j)
	j.publishing = onConvert != nil
	v := HostedView{HostedJobRow: h.shownRow(h.rowLocked(j)), Outcome: OutcomeConverted}
	if onConvert == nil {
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		if converted {
			h.hudChanged()
		}
		h.save(j, row, rev)
		return h.lockView(v)
	}
	h.mu.Unlock()
	if converted {
		h.hudChanged()
	}
	v = h.lockView(v)
	err := onConvert(v)
	h.mu.Lock()
	j.publishing = false
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	if err != nil {
		h.logf("publish the id of %s: %v", v.ID, err)
	}
	// An end that came while the id was being published left its notice
	// pending; the stored row now says so, and the notice goes.
	h.save(j, row, rev)
	h.deliver(j)
	// A user stop that ended it while the id was published waited for this.
	h.noticeStopped(j)
	return v
}

// admit registers j, refusing a new job once the running ones and the
// dropped ones whose row delete keeps failing fill the active safety cap.
// Finished history has its own byte budget and count ceiling. It retries
// failed deletes first, retaining their ID reservations until success.
func (h *Hosted) admit(j *hostedJob) error {
	h.retryScripts()
	h.mu.Lock()
	var retry []string
	var claim uint64
	if !h.closed {
		retry, claim = h.claimRetriesLocked()
	}
	h.mu.Unlock()
	h.forget(nil, retry, claim)
	h.mu.Lock()
	if err := h.launchFenceLocked(j); err != nil {
		h.mu.Unlock()
		return err
	}
	// newID checked the id without holding h.mu through here: a launch
	// that drew the same id may have been admitted since.
	_, taken := h.jobs[j.row.ID]
	_, pending := h.deleting[j.row.ID]
	if taken || pending || h.retiring[j.row.ID] > 0 {
		h.mu.Unlock()
		return errIDTaken
	}
	running, held := 0, 0
	for _, have := range h.jobs {
		if !have.row.Terminal() {
			running++
		} else if have.holderPinned || h.retiring[have.row.ID] > 0 {
			held++
		}
	}
	if running >= HostedMaxJobs {
		h.mu.Unlock()
		return fmt.Errorf("exec: %d jobs already run; stop one first", running)
	}
	orphans := 0
	for id := range h.retiring {
		if _, ok := h.jobs[id]; !ok {
			// A predecessor's holder no job owns holds its id the same way.
			orphans++
		}
	}
	held += orphans
	// Every id that stays taken fills the cap together: the running jobs,
	// the dropped jobs whose row delete keeps failing, and the ended jobs
	// (or bare ids) whose holders are still being stopped.
	if pending := len(h.deleting); running+pending+held >= HostedMaxJobs {
		h.mu.Unlock()
		var waits []string
		if pending > 0 {
			waits = append(waits, fmt.Sprintf("%d finished jobs' records could not be deleted from the job store", pending))
		}
		if held > 0 {
			waits = append(waits, fmt.Sprintf("%d ended jobs wait for their holders to stop", held))
		}
		return fmt.Errorf("exec: %d jobs run and %s; retry later, or stop a job", running, strings.Join(waits, " and "))
	}
	// Guards can keep finished history above the ceiling. Decide admission
	// before replacing any eviction record or publishing a running job.
	dropped, ids, drop := h.pruneHistoryWithReserveLocked(residentJobMetadataBytes(j))
	historyFull := h.retention.finished > h.opts.MaxHistoryJobs
	if !historyFull {
		delete(h.evicted, j.row.ID)
		h.jobs[j.row.ID] = j
		h.retentionRefreshLocked(j)
		h.hudTouchLocked(j)
	}
	h.mu.Unlock()
	defer h.forget(dropped, ids, drop)
	if historyFull {
		h.publishHistoryDrops(dropped)
		return errors.New("exec: retained history is full; waiting for protected finished jobs to become eligible")
	}
	h.runningChanged()
	return nil
}

// errClosedBeforeStart answers a launch whose owner closed (or whose job
// was stopped) before its process started.
var errClosedBeforeStart = errors.New("exec: the owning session closed before the job started")

// errAgentFencedBeforeStart answers a launch whose owner took a tree-stop
// agent fence before its process started: the fence alone, with no stop,
// fails the start while it stands.
var errAgentFencedBeforeStart = errors.New("exec: the owning session is stopping its agent jobs before the job started")

// failStart ends j, whose process did not start as asked, and its holder.
// The holder is stopped first, because a child may run under it (a spawn
// that failed only on its remaining input): until that stop is confirmed
// the job stays running, so its owner's close and the running counts still
// see it, and a later stop retries the holder. A job a stop already ended
// keeps that end.
func (h *Hosted) failStart(j *hostedJob, holder string, cause error) (HostedView, error) {
	h.mu.Lock()
	if j.row.Terminal() {
		if holder != "" {
			delete(h.byHolder, holder)
		}
		h.mu.Unlock()
		if holder != "" {
			h.goBackground(func() { h.stopJobHolder(j, holder) })
		}
		return h.view(j, OutcomeDone), cause
	}
	j.row.Notify = false
	h.hudTouchLocked(j)
	j.stopping = true
	h.mu.Unlock()
	if holder != "" {
		if err := h.opts.Holders.Stop(holder); err != nil &&
			(!errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrUnknownHolderIncomplete)) {
			h.mu.Lock()
			if !j.row.Terminal() {
				j.stopping = false
				j.row.Error = cause.Error() + "; its holder did not stop, so the job may still run: " + err.Error()
				row, rev := h.snapLocked(j)
				h.mu.Unlock()
				h.save(j, row, rev)
				h.hudChanged()
				return h.view(j, 0), fmt.Errorf("%w; its holder did not stop, so the job may still run: %v", cause, err)
			}
			h.mu.Unlock()
		}
	}
	h.mu.Lock()
	if holder != "" {
		delete(h.byHolder, holder)
	}
	// An exit record the stop brought ended the job as stopped; the start's
	// failure is still its story.
	wasEnded := j.row.Terminal()
	// An end a stop's exit record brought is already visible (stopped, maybe
	// marked stopped-by-user); making it failed changes what a list shows.
	visible := !wasEnded || j.row.State != HostedFailed || j.userStopped
	j.row.State, j.row.Error = HostedFailed, cause.Error()
	// Failed, whatever the stop that ended it first: not a user's stop.
	j.userStopped, j.stopOwed = false, false
	if j.row.StartedAt == 0 {
		j.row.StartedAt = h.opts.Now().UnixMilli()
	}
	if !wasEnded {
		defer h.finishScriptCleanup(h.endLocked(j))
	}
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	if visible {
		h.runningChanged()
	}
	h.save(j, row, rev)
	return h.view(j, OutcomeDone), cause
}

func (h *Hosted) launchFenceLocked(j *hostedJob) error {
	if h.closed {
		return errors.New("exec: the daemon is shutting down")
	}
	if h.ownerFences[j.row.Owner] {
		return errors.New("exec: the owning session is closing")
	}
	if j.origin != OriginUser && h.agentFencedLocked(j.row.Owner) {
		return errors.New("exec: the owning session is stopping its agent jobs")
	}
	if root, reason := h.fencedRootLocked(j); root != "" {
		return fmt.Errorf("exec: the worktree %s is %s", root, reason)
	}
	return nil
}

// errIDTaken: admit found the job's id taken; the launch draws again.
var errIDTaken = errors.New("exec: the drawn exec id is taken")

// newExecKey draws a three-word exec key (a test seam).
var newExecKey = wskey.Generate

// newID draws an unused exec id: three words for the new tools; for a
// legacy launch the long legacy key form, whose 64 random bits keep it
// apart from the file-backed jobs' keys without opening their store.
func (h *Hosted) newID(legacy bool) (string, error) {
	for i := 0; i < 16; i++ {
		var id string
		if legacy {
			var b [8]byte
			if _, err := rand.Read(b[:]); err != nil {
				return "", err
			}
			id = "exec-" + strconv.FormatInt(h.opts.Now().UnixMilli(), 10) + "-" + hex.EncodeToString(b[:])
		} else {
			key, err := newExecKey()
			if err != nil {
				return "", err
			}
			id = "exec_" + key
		}
		// An id whose dropped row is still being deleted stays reserved:
		// reusing it would overwrite that row and its exit copy. So does
		// one a predecessor's holder still being stopped runs under.
		h.mu.Lock()
		_, taken := h.jobs[id]
		_, pending := h.deleting[id]
		retiring := h.retiring[id] > 0
		// A race_group launch reserved it before its approval wait.
		_, reserved := h.race.reserved[id]
		h.mu.Unlock()
		taken = taken || pending || retiring || reserved
		if !taken {
			return id, nil
		}
	}
	return "", errors.New("exec: could not draw an unused exec id")
}

// lookProgram resolves a bare program name on the job's PATH, not the
// daemon's.
func lookProgram(name string, environ []string) (string, error) {
	if strings.ContainsAny(name, `/\`) {
		return name, nil
	}
	bin, err := wsgit.LookPathEnv(name, environ)
	if err != nil {
		return "", fmt.Errorf("exec: %s is not on the job's PATH: %w", name, err)
	}
	return bin, nil
}

// approvalCall is req as its approval shows it, starting program, with live's
// values masked. The launch itself keeps req.
func approvalCall(req HostedLaunch, program string, live wsredact.LiveLookup) HostedCall {
	call := HostedCall{Tool: req.Tool, Command: live.Mask(req.Display), Cwd: req.Cwd, Program: live.Mask(program), StdinBytes: len(req.Stdin)}
	if req.Lock != nil && req.Lock.Profile != "" && req.Lock.Mode != wslockremote.ModeHold {
		call.Command = "[remote profile: " + req.Lock.Profile + "] " + call.Command
	}
	for name, value := range req.Env {
		call.Env = append(call.Env, live.Mask(name+"="+value))
	}
	sort.Strings(call.Env)
	head := req.Stdin
	if live.Enabled() {
		// Masked with what follows the cut, so a value across it is found.
		head = bytes.Clone(head[:min(len(head), HostedStdinPreviewBytes+liveContext)])
		live.MaskOutput(head, false, false)
	}
	if len(head) > HostedStdinPreviewBytes {
		head = head[:HostedStdinPreviewBytes]
		// Cut at a character's start, not inside one.
		for i := len(head) - 1; i >= 0 && i >= len(head)-utf8.UTFMax; i-- {
			if utf8.RuneStart(head[i]) {
				if !utf8.FullRune(head[i:]) {
					head = head[:i]
				}
				break
			}
		}
	}
	call.Stdin = strings.ToValidUTF8(string(head), "�")
	return call
}

// environMap is environ as the holder's whole child environment; a later
// entry of a name wins, as in an overlay.
func environMap(environ []string) map[string]string {
	out := make(map[string]string, len(environ))
	for _, kv := range environ {
		if name, value, ok := strings.Cut(kv, "="); ok && name != "" {
			if goruntime.GOOS == "windows" {
				for have := range out {
					if strings.EqualFold(have, name) && have != name {
						delete(out, have)
					}
				}
			}
			out[name] = value
		}
	}
	return out
}

// ShellLaunch prepares the hosted launch of one bash line: cwd resolved
// inside root (cwdArg empty is root itself), environ overlaid with overlay,
// and the shell chosen by ShellArgv. exec.shell and the dashboard composer
// both build their launch here, so the shell, the working directory and the
// environment are one decision. The caller sets what is its own (Async,
// Stdin, Window, approval).
func ShellLaunch(owner, tool, root, cwdArg, line string, environ []string, overlay map[string]string) (HostedLaunch, error) {
	return ShellLaunchReach(owner, tool, root, cwdArg, line, environ, overlay, Reach{})
}

// ShellLaunchReach prepares a shell launch with parent-granted cwd roots.
func ShellLaunchReach(owner, tool, root, cwdArg, line string, environ []string, overlay map[string]string, reach Reach) (HostedLaunch, error) {
	cwd, err := ResolveWorkingDirRoots(root, reach.Roots, cwdArg)
	if err != nil {
		return HostedLaunch{}, WrapExternalCwd(err, root, cwdArg)
	}
	if strings.TrimSpace(line) == "" {
		return HostedLaunch{}, errors.New(tool + ": cmd is required")
	}
	environ = OverlayEnv(environ, overlay)
	argv, err := ShellArgv(line, environ)
	if err != nil {
		return HostedLaunch{}, err
	}
	return HostedLaunch{Owner: owner, Tool: tool, Root: root, Cwd: cwd, ExtraRoots: reach.Roots, Environ: environ, Env: overlay, Argv: argv, Display: line, Command: line, Shell: argv[0]}, nil
}

// ShellArgv is the new exec.shell form's argv for line: Bash on the job's
// PATH (Git for Windows' bash on Windows), else /bin/sh on POSIX.
func ShellArgv(line string, environ []string) ([]string, error) {
	if goruntime.GOOS == "windows" {
		if git, err := wsgit.LookPathEnv("git", environ); err == nil {
			// <Git>\cmd\git.exe or <Git>\bin\git.exe -> <Git>\bin\bash.exe.
			// Keep bin\bash.exe rather than jumping directly to usr\bin\bash.exe:
			// Git for Windows' bin\bash.exe launcher prepends <Git>\mingw64\bin and
			// <Git>\usr\bin to PATH and sets MSYSTEM; invoking usr\bin\bash.exe
			// directly under a default Windows PATH (only <Git>\cmd) drops Unix
			// tools (ls, cygpath, awk, sed) and resolves find to System32\find.exe.
			// Descendant EcoQoS opt-out is handled by holder.py's Job Object + IOCP
			// watcher across the full process tree.
			bash := filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe")
			if info, statErr := os.Stat(bash); statErr == nil && !info.IsDir() {
				return []string{bash, "-c", line}, nil
			}
		}
		if bash, err := wsgit.LookPathEnv("bash", environ); err == nil {
			return []string{bash, "-c", line}, nil
		}
		return nil, errors.New("exec.shell: no Git Bash found (install Git for Windows, or use exec.run with another shell)")
	}
	if bash, err := wsgit.LookPathEnv("bash", environ); err == nil {
		return []string{bash, "-c", line}, nil
	}
	return []string{"/bin/sh", "-c", line}, nil
}
