package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/regexcache"
	"github.com/kang-sw/devenv/internal/textreader"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// execToolNames are every exec tool callExec dispatches.
var execToolNames = []string{
	"exec.spawn", "exec.shell", "exec.status", "exec.result", "exec.abort", "exec.raw.tail", "exec.raw.read", "exec.raw.grep",
	"exec.run", "exec.locked", "exec.stop", "exec.tail", "exec.list", "exec.write",
}

// errNoHostedExec refuses a hosted exec tool on a connection without the
// trusted binding of a hosted session, or on a daemon without hosted exec.
var errNoHostedExec = errors.New("this exec tool runs only in a session the dashboard hosts (its connection's own session token names the session that owns the job); here use exec.spawn or exec.shell with command")

// hostedExec reports whether this connection launches through the
// daemon's hosted exec jobs: the daemon runs them and the connection's
// trusted binding names the owning conversation. A supplied session_key
// never stands in for that binding; it only grants the root.
func (s *Server) hostedExec() bool {
	return s.execJobs() != nil && s.conversation != ""
}

// execLockedAdvisoryAvailable applies the existing listing gates for one
// tool without constructing or walking the inventory on every launch or tail.
func (s *Server) execLockedAdvisoryAvailable() bool {
	const name = "exec.locked"
	if !s.toolAllowed(name) || !s.cutoverListed(name) {
		return false
	}
	_, entry, _ := s.connectionSessionEntry()
	return s.companionMarkerAllowsTool(entry, name) == "" && s.boardDiscoveryFor(s.connectionSessionKey(), entry).visible(name)
}

// execJobs is the daemon's hosted exec jobs, nil when there are none.
func (s *Server) execJobs() *execjob.Hosted {
	if s.exec == nil {
		return nil
	}
	return s.exec()
}

// callExec dispatches every exec tool. The new tools and the new exec.shell
// form need the hosted exec jobs (hostedExec); the legacy launches go
// through them on a hosted connection and through the file-backed store
// elsewhere; the legacy readers find a hosted job by its key first.
func (s *Server) callExec(ctx context.Context, id json.RawMessage, name string, args, meta map[string]any) response {
	switch name {
	case "exec.run", "exec.locked", "exec.stop", "exec.tail", "exec.list", "exec.write":
		return s.callHostedExec(ctx, id, name, args, meta)
	case "exec.shell":
		if s.readOnlyAuthority() {
			if readOnlyRefusedExecForm(name, args) {
				return toolTextResponse(id, "", errors.New("exec.shell: permission denied: mixed forms or custom shell"))
			}

			return s.callHostedExec(ctx, id, name, args, meta)
		}
		if family, _ := execShellFamily(args); !family.legacy {
			return s.callHostedExec(ctx, id, name, args, meta)
		}
	}
	return s.callLegacyExec(ctx, id, name, args, meta)
}

// callHostedExec runs the new exec tools.
func (s *Server) callHostedExec(ctx context.Context, id json.RawMessage, name string, args, meta map[string]any) response {
	if !s.hostedExec() {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, errNoHostedExec))
	}
	owner, jobs := s.conversation, s.execJobs()
	switch name {
	case "exec.list":
		views, more := jobs.List(owner)
		return toolTextResponse(id, formatHostedList(views, more, jobs.LockHosts()), nil)
	case "exec.stop":
		execID, _ := args["exec_id"].(string)
		v, err := jobs.Stop(owner, execID)
		if err != nil && !stopCleanupPendingOnly(err) {
			return toolTextResponse(id, "", err)
		}
		_, tail, _ := jobs.Tail(owner, execID, 0)
		if v.CPUAdvisory.CPUTime > 0 {
			v.ExecLockedAvailable = s.execLockedAdvisoryAvailable()
		}
		if err != nil {
			header, statusOverride := "", ""
			if !v.Terminal() {
				header, statusOverride = stopPendingHeader, "stopping"
			}
			return toolTextResponse(id, formatHostedViewWithStatus(v, tail, header, statusOverride), nil)
		}
		return toolTextResponse(id, formatHostedView(v, tail, ""), nil)
	case "exec.tail":
		execID, _ := args["exec_id"].(string)
		bytes := intFromArgument(args["bytes"], 0)
		// Inside ws/do an explicit bytes clamps to the call budget's ceiling
		// instead of textreader.MaxReadLimit; the 4 KiB default stays, as
		// every reply already reports its range and continuation.
		ceiling := 0
		if budget, inDo := wsdo.CallBudgetFrom(ctx); inDo {
			ceiling = budget.Max()
		}
		// Route on key presence, not value: an explicitly empty pattern is a
		// valid RE2 matching every line, while only an omitted pattern keeps
		// the legacy raw-tail path. Both dispatches (MCP tools/call and ws/do)
		// deliver the caller's JSON keys verbatim, so presence is exact.
		_, hasPattern := args["pattern"]
		pattern, _ := args["pattern"].(string)
		contextLines, hasContextLines := 0, false
		if _, present := args["context_lines"]; present {
			hasContextLines = true
			n, parseErr := exactIntegerArgument(args, "context_lines", 0)
			if parseErr != nil {
				return toolTextResponse(id, "", parseErr)
			}
			if n < 0 || n > execjob.SearchMaxContextLines {
				return toolTextResponse(id, "", fmt.Errorf("context_lines must be 0..%d", execjob.SearchMaxContextLines))
			}
			contextLines = n
		}
		if hasContextLines && !hasPattern {
			return toolTextResponse(id, "", errors.New("context_lines requires pattern"))
		}
		var re *regexp.Regexp
		if hasPattern {
			var compileErr error
			re, compileErr = regexcache.Compile(pattern)
			if compileErr != nil {
				return toolTextResponse(id, "", fmt.Errorf("bad pattern: %v", compileErr))
			}
		}
		from := int64(-1)
		if _, present := args["from_byte"]; present {
			n, parseErr := exactIntegerArgument(args, "from_byte", 0)
			if parseErr != nil {
				return toolTextResponse(id, "", parseErr)
			}
			if n < 0 {
				return toolTextResponse(id, "", errors.New("from_byte must be >= 0"))
			}
			from = int64(n)
		}
		if hasPattern {
			v, res, err := jobs.SearchWithin(owner, execID, re, from, contextLines, bytes, ceiling)
			if err != nil {
				return toolTextResponse(id, "", hostedExecError(err))
			}
			if v.CPUAdvisory.CPUTime > 0 {
				v.ExecLockedAvailable = s.execLockedAdvisoryAvailable()
			}
			return toolTextResponse(id, formatHostedSearch(v, res, pattern, contextLines), nil)
		}
		var v execjob.HostedView
		var tail execjob.Slice
		var err error
		if from >= 0 {
			v, tail, err = jobs.ReadSliceWithin(owner, execID, from, bytes, ceiling)
		} else {
			v, tail, err = jobs.TailWithin(owner, execID, bytes, ceiling)
		}
		if err != nil {
			return toolTextResponse(id, "", hostedExecError(err))
		}
		if v.CPUAdvisory.CPUTime > 0 {
			v.ExecLockedAvailable = s.execLockedAdvisoryAvailable()
		}
		return toolTextResponse(id, formatHostedView(v, tail, ""), nil)
	case "exec.write":
		execID, _ := args["exec_id"].(string)
		data, _ := args["data"].(string)
		v, err := jobs.Write(owner, execID, []byte(data), boolArgument(args["eof"]))
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		written := fmt.Sprintf("wrote %d bytes", len(data))
		if boolArgument(args["eof"]) {
			written += " and closed stdin"
		}
		return toolTextResponse(id, fmt.Sprintf("exec_id: %s\nstatus: %s\n%s\n", v.ID, hostedStatus(v), written), nil)
	}

	var timeout time.Duration
	var probe *execjob.ProbeSpec
	if name == "exec.shell" || name == "exec.run" {
		if _, present := args["timeout_sec"]; present {
			sec, parseErr := exactIntegerArgument(args, "timeout_sec", 0)
			if parseErr != nil {
				return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, parseErr))
			}
			if sec < 0 {
				return toolTextResponse(id, "", fmt.Errorf("%s: timeout_sec must be >= 0", name))
			}
			if int64(sec) > math.MaxInt64/int64(time.Second) {
				return toolTextResponse(id, "", fmt.Errorf("%s: timeout_sec exceeds the longest Go duration (9223372036 seconds)", name))
			}
			timeout = time.Duration(sec) * time.Second
		}
		if _, present := args["profile"]; !present {
			for _, field := range []string{"lane"} {
				if _, present := args[field]; present {
					return toolTextResponse(id, "", fmt.Errorf("%s: %s requires profile", name, field))
				}
			}
		} else {
			var err error
			probe, err = probeLaunchSpec(name, args)
			if err != nil {
				return toolTextResponse(id, "", err)
			}
		}
	}
	var lock *execjob.LockSpec
	if name == "exec.locked" {
		var err error
		lock, err = lockedLaunchSpec(args)
		if err != nil {
			return toolTextResponse(id, "", errors.New(toolArgumentsRefusalWithReason(name, toolInputSchema(name), err.Error(), s.runtimeNamespace())))
		}
	}
	// Build and authorize the payload before adding a controller.
	root, entry, err := s.resolveToolRootEntry(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	cwdArg, _ := args["cwd"].(string)
	overlay := stringMapArgument(args["env"])
	readOnly := s.readOnlyAuthority()
	family, _ := execShellFamily(args)
	legacyReadOnlyShell := name == "exec.shell" && readOnly && family.legacy
	if legacyReadOnlyShell {
		cwdArg, _ = args["working_dir"].(string)
	}
	grants := s.fileWrites.CurrentGrants()
	reach := execjob.Reach{Roots: grants.ReadRoots, Programs: grants.Programs}
	if readOnly && probe == nil && (lock == nil || lock.Profile == "") {
		key, _ := args["session_key"].(string)
		if entry.companionRole == CompanionRoleRigStudio {
			key = s.hostedSessionKey()
		}
		guard := sync.OnceValue(func() *fsCacheGuard {
			return s.newFSCacheGuard(key)
		})
		reach.Cache = func(path string) execjob.CacheVerdict {
			return guard().execVerdict(path)
		}
	}
	var req execjob.HostedLaunch
	if probe != nil {
		req, err = s.remoteProbeLaunch(owner, name, root, cwdArg, args, overlay, probe, readOnly, reach)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	} else if lock != nil && lock.Profile != "" {
		req, err = s.remoteLockedLaunch(owner, name, root, cwdArg, args, overlay, lock, readOnly, reach)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	} else if name == "exec.run" || name == "exec.locked" && args["exe"] != nil {
		cwd, err := execjob.ResolveWorkingDirRoots(root, reach.Roots, cwdArg)
		if err != nil {
			return toolTextResponse(id, "", execjob.WrapExternalCwd(err, root, cwdArg))
		}
		exe, _ := args["exe"].(string)
		if strings.TrimSpace(exe) == "" {
			return toolTextResponse(id, "", errors.New("exec.run: exe is required"))
		}
		argv := append([]string{exe}, stringList(args["args"])...)
		if readOnly {
			// A read-only worker's launch is checked and rebuilt, never
			// passed through (execjob.ReadOnlyArgvLaunch).
			req, err = execjob.ReadOnlyArgvLaunchReach(owner, name, root, cwd, argv, s.environ(), overlay, reach)
			var refusal *execjob.ErrReadOnlyLaunch
			if errors.As(err, &refusal) {
				err = fmt.Errorf("%s: %w", name, err)
			}
			if err != nil {
				return toolTextResponse(id, "", err)
			}
		} else {
			req = execjob.HostedLaunch{Owner: owner, Tool: name, Root: root, Cwd: cwd, Environ: execjob.OverlayEnv(s.environ(), overlay), Env: overlay, Argv: argv}
		}
		req.Display = displayArgv(argv)
	} else {
		// The dashboard composer prepares its launch the same way.
		line, _ := args["cmd"].(string)
		if legacyReadOnlyShell {
			// Normalize execution inputs only. Model-call binding below must
			// receive the caller's exact original argument map.
			line, _ = args["command"].(string)
		}
		if readOnly {
			req, err = execjob.ReadOnlyShellLaunchReach(owner, name, root, cwdArg, line, s.environ(), overlay, reach)
			var refusal *execjob.ErrReadOnlyLaunch
			if errors.As(err, &refusal) {
				err = fmt.Errorf("%s: %w", name, err)
			}
		} else {
			req, err = execjob.ShellLaunchReach(owner, name, root, cwdArg, line, s.environ(), overlay, reach)
		}
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	if probe == nil && name != "exec.locked" {
		req.Timeout = timeout
	}
	req.Lock = lockWithCallReason(ctx, lock)
	req.ExtraRoots = reach.Roots
	req.CurrentReach = func() execjob.Reach {
		grants := s.fileWrites.CurrentGrants()
		return execjob.Reach{Roots: grants.ReadRoots, Programs: grants.Programs}
	}
	req.ExecLockedAvailable = (name == "exec.shell" || name == "exec.run") && req.Lock == nil && req.Probe == nil && s.execLockedAdvisoryAvailable()
	req.Async = boolArgument(args["async"])
	req.StdinOpen = boolArgument(args["stdin_open"])
	if stdin, ok := args["stdin"].(string); ok {
		req.Stdin, req.StdinSet = []byte(stdin), true
	}
	if err := s.bindExecLaunch(ctx, &req, args, meta); err != nil {
		return toolTextResponse(id, "", err)
	}
	v, err := jobs.Launch(ctx, s.drainContext().Done(), req)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	previewBytes := 0
	if v.Outcome == execjob.OutcomeDone {
		// Match exec.tail's bytes argument: omitted, invalid, and non-positive
		// values use the 4 KiB default, while Hosted.Tail applies the 64 KiB
		// ceiling. Async launches have no completion preview yet.
		previewBytes = intFromArgument(args["max_bytes"], 0)
	}
	latest, tail, tailErr := jobs.Tail(owner, v.ID, previewBytes)
	// Admission or completion during the preview supersedes queued advice.
	// Retain the launch outcome for the async or conversion header.
	if tailErr == nil && v.QueuedNormalExclusive() && !latest.QueuedNormalExclusive() {
		latest.Outcome = v.Outcome
		v = latest
	}
	if tailErr == nil {
		v.CPUAdvisory = latest.CPUAdvisory
	}
	if v.CPUAdvisory.CPUTime > 0 {
		v.ExecLockedAvailable = s.execLockedAdvisoryAvailable()
	}
	if v.LockState == "queued" && v.LockDomain != "" {
		v.LockHosts = jobs.LockHosts()
	}
	return toolTextResponse(id, formatHostedLaunchView(v, tail, launchHeader(v)), nil)
}

// launchHeader is a launch reply's first line.
func launchHeader(v execjob.HostedView) string {
	switch v.Outcome {
	case execjob.OutcomeAsync:
		return fmt.Sprintf("started async, exec id %s; its completion arrives as a message. Do not call sleep or poll; end your turn immediately so the daemon puts this session to sleep and wakes it when the completion message arrives.", v.ID)
	case execjob.OutcomeConverted:
		return fmt.Sprintf("converted to async, exec id %s; it keeps running and its completion arrives as a message. Do not call sleep or poll; end your turn immediately so the daemon puts this session to sleep and wakes it when the completion message arrives.", v.ID)
	}
	return ""
}

// callLegacyExec runs the eight legacy exec tools with their original
// arguments and replies.
func (s *Server) callLegacyExec(ctx context.Context, id json.RawMessage, name string, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	jobs := s.execJobs()
	key, _ := args["exec_key"].(string)
	stream, _ := args["stream"].(string)
	switch name {
	case "exec.spawn", "exec.shell":
		if s.hostedExec() {
			return s.hostedLegacyLaunch(ctx, id, name, root, args, meta)
		}
		if s.recordExecLaunch != nil {
			return toolTextResponse(id, "", errNoHostedExec)
		}
		workingDir, _ := args["working_dir"].(string)
		stdin, _ := args["stdin"].(string)
		opts := execjob.LaunchOptions{Root: root, WorkingDir: workingDir, Env: stringMapArgument(args["env"]), Stdin: stdin, Environ: s.environ()}
		if name == "exec.spawn" {
			opts.Cmd, _ = args["cmd"].(string)
			opts.Args = stringList(args["args"])
		} else {
			opts.Command, _ = args["command"].(string)
			opts.Shell, _ = args["shell"].(string)
			opts.ShellMode = true
		}
		result, err := s.execStore().Launch(opts)
		return execResponse(id, result, err, true)
	case "exec.status":
		if jobs != nil {
			if r, ok := jobs.LegacyStatus(root, key); ok {
				return execResponse(id, r, nil, false)
			}
		}
		result, err := s.execStore().Status(root, key)
		return execResponse(id, result, err, false)
	case "exec.result":
		timeout := durationFromSeconds(args["timeout_seconds"])
		if jobs != nil {
			wait, cancel := mergeDone(ctx, s.drainContext())
			r, ok := jobs.LegacyResult(wait, root, key, timeout)
			cancel()
			if ok {
				return execResponse(id, r, nil, true)
			}
		}
		result, err := s.execStore().ResultWithContext(s.drainContext(), root, key, timeout)
		return execResponse(id, result, err, true)
	case "exec.abort":
		if jobs != nil {
			if r, ok := jobs.LegacyAbort(root, key); ok {
				return execResponse(id, r, nil, false)
			}
		}
		result, err := s.execStore().Abort(root, key)
		return execResponse(id, result, err, false)
	case "exec.raw.tail":
		if jobs != nil {
			if r, ok, err := jobs.LegacyTail(root, key, stream, intFromArgument(args["lines"], 0)); ok {
				return execRawTailResponse(id, r, err)
			}
		}
		result, err := s.execStore().Tail(root, key, stream, intFromArgument(args["lines"], 0))
		return execRawTailResponse(id, result, err)
	case "exec.raw.read":
		offset, limit := int64FromArgument(args["offset"], 0), int64FromArgument(args["limit"], 0)
		if jobs != nil {
			if r, ok, err := jobs.LegacyRead(root, key, stream, offset, limit); ok {
				return execRawReadResponse(id, r, err)
			}
		}
		result, err := s.execStore().Read(root, key, stream, offset, limit)
		return execRawReadResponse(id, result, err)
	case "exec.raw.grep":
		pattern, _ := args["pattern"].(string)
		before, after, maxMatches := intFromArgument(args["before"], 0), intFromArgument(args["after"], 0), intFromArgument(args["max_matches"], 0)
		regex := boolArgument(args["regex"])
		if jobs != nil {
			if r, ok, err := jobs.LegacyGrep(root, key, stream, pattern, before, after, maxMatches, regex); ok {
				return execRawGrepResponse(id, r, err)
			}
		}
		result, err := s.execStore().Grep(root, key, stream, pattern, before, after, maxMatches, regex)
		return execRawGrepResponse(id, result, err)
	}
	return toolTextResponse(id, "", fmt.Errorf("unknown exec tool %s", name))
}

// hostedLegacyLaunch runs a legacy exec.spawn or exec.shell launch as a
// hosted job: the daemon's approval and execution window, the legacy key
// and reply, and a finite stdin (closed after the given text, or at once).
func (s *Server) hostedLegacyLaunch(ctx context.Context, id json.RawMessage, name, root string, args, meta map[string]any) response {
	jobs := s.execJobs()
	workingDir, _ := args["working_dir"].(string)
	cwd, err := execjob.ResolveWorkingDir(root, workingDir)
	if err != nil {
		return execResponse(id, execjob.Response{}, err, true)
	}
	overlay := stringMapArgument(args["env"])
	req := execjob.HostedLaunch{Owner: s.conversation, Tool: name, Root: root, Cwd: cwd, Environ: execjob.OverlayEnv(s.environ(), overlay), Env: overlay, Legacy: true, ExecLockedAvailable: name == "exec.shell" && s.execLockedAdvisoryAvailable()}
	if stdin, _ := args["stdin"].(string); stdin != "" {
		req.Stdin, req.StdinSet = []byte(stdin), true
	}
	if name == "exec.spawn" {
		cmd, _ := args["cmd"].(string)
		if strings.TrimSpace(cmd) == "" {
			return execResponse(id, execjob.Response{}, errors.New("cmd is required"), true)
		}
		req.Argv = append([]string{cmd}, stringList(args["args"])...)
		req.Display = displayArgv(req.Argv)
	} else {
		command, _ := args["command"].(string)
		if command == "" {
			return execResponse(id, execjob.Response{}, errors.New("command is required"), true)
		}
		shell, _ := args["shell"].(string)
		req.Argv = execjob.LegacyShellArgv(shell, command)
		req.Display, req.Command, req.Shell = command, command, req.Argv[0]
	}
	if err := s.bindExecLaunch(ctx, &req, args, meta); err != nil {
		return execResponse(id, execjob.Response{}, err, true)
	}
	v, err := jobs.Launch(ctx, s.drainContext().Done(), req)
	if err != nil && v.ID == "" {
		return execResponse(id, execjob.Response{}, err, true)
	}
	if err != nil && v.State != execjob.HostedFailed {
		return execResponse(id, execjob.Response{}, err, true)
	}
	// A start failure answers as the legacy launch did: a failed record.
	r := jobs.LegacyResponse(v, v.Outcome == execjob.OutcomeDone)
	if name == "exec.shell" && v.CPUAdvisory.CPUTime > 0 {
		advisory := v.HostedJobRow.CPUAdvisoryText(s.execLockedAdvisoryAvailable())
		return toolTextResponse(id, formatExecResponseWithAdvisory(r, true, advisory), nil)
	}
	return execResponse(id, r, nil, true)
}

// bindExecLaunch takes call identity only from the authenticated model
// binding. The launch cannot proceed if it lacks a matching pending call.
func (s *Server) bindExecLaunch(ctx context.Context, req *execjob.HostedLaunch, args, meta map[string]any) error {
	if s.recordExecLaunch == nil {
		return nil
	}
	callID, _ := meta[mcpframe.ToolCallIDMeta].(string)
	if callID == "" {
		return errors.New("the exec launch requires a model call identity")
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	tool := req.Tool
	if s.fileWrites != nil && s.fileWrites.LiveAuthority {
		req.ApproveModel = func(ctx context.Context, preview execjob.HostedCall, requireExplicit bool) (bool, error) {
			if s.isNativeAuto() && s.fileWrites.AuthorityForCall() == wsfs.AuthorityWorkdirWrite {
				return false, nil
			}
			return s.recordExecLaunch(ctx, execjob.ModelLaunch{ID: callID, Tool: tool, Arguments: raw, Approval: &preview, RequireExplicit: requireExplicit})
		}
	}
	if s.fileWrites != nil {
		req.ModelAuthority = func() (bool, error) {
			level := s.fileWrites.AuthorityForCall()
			if level == wsfs.AuthorityReadOnly && !s.fileWrites.LiveAuthority && req.ReadOnly {
				return true, nil
			}
			if level != wsfs.AuthorityFull && level != wsfs.AuthorityWorkdirWrite {
				return false, errors.New("the session cannot launch exec jobs with its current authority")
			}
			return !s.fileWrites.LiveAuthority || level == wsfs.AuthorityFull || s.isNativeAuto(), nil
		}
	}
	req.BindJob = func(jobID string) error {
		_, err := s.recordExecLaunch(ctx, execjob.ModelLaunch{ID: callID, Tool: tool, Arguments: raw, JobID: jobID})
		return err
	}
	return nil
}

// mergeDone returns a context that ends when either a or b does.
func mergeDone(a, b context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(a)
	stop := context.AfterFunc(b, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// displayArgv is argv as one line a person reads, quoting arguments that
// carry spaces or quotes.
func displayArgv(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\n\"'\\") {
			parts[i] = strconv.Quote(a)
		} else {
			parts[i] = a
		}
	}
	return strings.Join(parts, " ")
}

// hostedStatus is a job's state as one phrase.
func hostedStatus(v execjob.HostedView) string {
	switch v.State {
	case execjob.HostedRunning:
		return "running"
	case execjob.HostedExited:
		switch {
		case v.ExitCode != nil:
			return "exited " + strconv.Itoa(*v.ExitCode)
		case v.Signal != nil:
			return "killed by signal " + strconv.Itoa(*v.Signal)
		}
		return "exited"
	case execjob.HostedTimedOut:
		return "timed out after " + execjob.TimeoutSeconds(v.Timeout()) + "s"
	case execjob.HostedStopped:
		return "stopped"
	case execjob.HostedFailed:
		return "failed to start"
	case execjob.HostedLost:
		return "lost"
	}
	return v.State
}

// hostedExecError maps a job error to its reply, keeping the eviction
// notice's established wording.
func hostedExecError(err error) error {
	if errors.Is(err, execjob.ErrExecEvicted) {
		return fmt.Errorf("%w; its output is no longer retained", err)
	}
	return err
}

const stopPendingHeader = "Stop accepted; the process tree is still draining. The job ends stopped once it drains: check exec.tail or exec.list (repeating exec.stop is safe)."

// stopCleanupPendingOnly reports whether err is a non-empty error tree whose
// every leaf is a wsholdergo cleanup_pending refusal. Joined fence or other
// errors keep the stop response an error.
func stopCleanupPendingOnly(err error) bool {
	if err == nil {
		return false
	}
	if refusal, ok := err.(*wsholdergo.Error); ok {
		return refusal != nil && refusal.Code == "cleanup_pending"
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !stopCleanupPendingOnly(child) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return stopCleanupPendingOnly(wrapped.Unwrap())
	}
	return false
}

const lockedEmptyReasonHint = "hint: pass reason with a brief explanation of why this job needs the lock.\n"

// formatHostedLaunchView formats a launch reply, attaching launch-only hints
// that must not appear on exec.tail, exec.stop, or exec.list responses.
func formatHostedLaunchView(v execjob.HostedView, tail execjob.Slice, header string) string {
	return formatHostedViewWithOptions(v, tail, header, "", true)
}

// formatHostedView is one job's reply: an optional header line, its
// fields, and its output tail with the offsets it covers.
func formatHostedView(v execjob.HostedView, tail execjob.Slice, header string) string {
	return formatHostedViewWithStatus(v, tail, header, "")
}

func formatHostedViewWithStatus(v execjob.HostedView, tail execjob.Slice, header, statusOverride string) string {
	return formatHostedViewWithOptions(v, tail, header, statusOverride, false)
}

func formatHostedViewWithOptions(v execjob.HostedView, tail execjob.Slice, header, statusOverride string, launch bool) string {
	var b strings.Builder
	if header != "" {
		b.WriteString(header + "\n")
	}
	writeHostedMetaWithOptions(&b, v, tail.Evicted, statusOverride, launch)
	written := v.Written[execjob.StreamCombined]
	var hints []string
	if tail.Below {
		hints = append(hints, fmt.Sprintf("head: exec.tail {exec_id: %q, from_byte: 0, bytes: %d}", v.ID, textreader.MaxReadLimit))
	}
	if tail.Start > tail.Evicted {
		hints = append(hints, fmt.Sprintf("earlier: exec.tail {exec_id: %q, from_byte: %d, bytes: %d}", v.ID, tail.Evicted, textreader.MaxReadLimit))
	}
	if tail.End < tail.Written {
		hints = append(hints, fmt.Sprintf("continue: exec.tail {exec_id: %q, from_byte: %d, bytes: %d}", v.ID, tail.End, textreader.MaxReadLimit))
	}
	if len(hints) > 0 {
		b.WriteString("Read retained output (" + strings.Join(hints, "; ") + ").\n")
	}
	if len(tail.Data) == 0 {
		if written == 0 {
			if v.Terminal() {
				b.WriteString("no output.\n")
			} else {
				b.WriteString("no output yet.\n")
			}
		}
		return b.String()
	}
	text, replaced := execjob.DecodeText(tail.Data)
	fmt.Fprintf(&b, "========== output [%d, %d) ==========\n", tail.Start, tail.End)
	b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	if replaced {
		b.WriteString("(invalid UTF-8 bytes shown as U+FFFD; the raw bytes are kept)\n")
	}
	return b.String()
}

// writeHostedMeta writes a job's identity and status fields — the part of a
// reply the raw tail view and the pattern search share. evicted is the
// offset below which the read window's output was evicted (0 when none).
func writeHostedMeta(b *strings.Builder, v execjob.HostedView, evicted int64) {
	writeHostedMetaWithStatus(b, v, evicted, "")
}

func writeHostedMetaWithStatus(b *strings.Builder, v execjob.HostedView, evicted int64, statusOverride string) {
	writeHostedMetaWithOptions(b, v, evicted, statusOverride, false)
}

func writeHostedMetaWithOptions(b *strings.Builder, v execjob.HostedView, evicted int64, statusOverride string, launch bool) {
	status := hostedStatus(v)
	if statusOverride != "" && !v.Terminal() {
		status = statusOverride
	}
	fmt.Fprintf(b, "exec_id: %s\n", v.ID)
	fmt.Fprintf(b, "status: %s\n", status)
	formatHostedProbe(b, v)
	formatHostedLock(b, v, launch)
	if advisory := v.HostedJobRow.CPUAdvisoryText(v.ExecLockedAvailable); advisory != "" {
		fmt.Fprintf(b, "cpu_advisory: %s\n", advisory)
	}
	if launch && v.LockDomain != "" && v.CallReason == "" {
		b.WriteString(lockedEmptyReasonHint)
	}
	if v.DeadlineAt != 0 {
		fmt.Fprintf(b, "timeout_sec: %s\n", execjob.TimeoutSeconds(v.Timeout()))
	}
	if v.Error != "" {
		fmt.Fprintf(b, "error: %s\n", v.Error)
	}
	if cmd := v.Command; cmd != "" {
		fmt.Fprintf(b, "command: %s\n", cmd)
	} else if len(v.Argv) > 0 {
		fmt.Fprintf(b, "command: %s\n", displayArgv(v.Argv))
	}
	fmt.Fprintf(b, "cwd: %s\n", v.Cwd)
	if v.LockDomain != "" {
		writeHostedLockedPIDs(b, v)
	} else if v.PID != 0 {
		fmt.Fprintf(b, "pid: %d\n", v.PID)
	}
	if v.StartedAt > 0 {
		end := time.Now()
		if v.EndedAt > 0 {
			end = time.UnixMilli(v.EndedAt)
		}
		fmt.Fprintf(b, "elapsed: %s\n", end.Sub(time.UnixMilli(v.StartedAt)).Round(100*time.Millisecond))
	}
	written := v.Written[execjob.StreamCombined]
	fmt.Fprintf(b, "output_bytes: %d (stdout %d, stderr %d)\n", written, v.Written[execjob.StreamStdout], v.Written[execjob.StreamStderr])
	if evicted > 0 {
		fmt.Fprintf(b, "evicted_before: %d\n", evicted)
	}
}

// formatHostedSearch is exec.tail's pattern-search reply: the job's fields,
// the filter and match counts, and the matching lines with their context,
// hunks separated by "--".
func formatHostedSearch(v execjob.HostedView, res execjob.SearchResult, pattern string, contextLines int) string {
	var b strings.Builder
	writeHostedMeta(&b, v, res.Evicted)
	fmt.Fprintf(&b, "filter_pattern: %s\n", pattern)
	if contextLines > 0 {
		fmt.Fprintf(&b, "context_lines: %d\n", contextLines)
	}
	if res.MatchesTotal > 0 {
		fmt.Fprintf(&b, "matches: %d of %d\n", res.MatchesShown, res.MatchesTotal)
	} else {
		b.WriteString("matches: 0\n")
	}
	if res.Truncated || res.NextFromByte < res.Written {
		hint := fmt.Sprintf("continue: exec.tail {exec_id: %q, from_byte: %d, pattern: %q", v.ID, res.NextFromByte, pattern)
		if contextLines > 0 {
			hint += fmt.Sprintf(", context_lines: %d", contextLines)
		}
		b.WriteString(hint + "}\n")
	}
	if res.MatchesTotal == 0 && len(res.Lines) == 0 {
		b.WriteString("(no matches)\n")
		return b.String()
	}
	fmt.Fprintf(&b, "========== matches [%d, %d) ==========\n", res.Start, res.End)
	for i, line := range res.Lines {
		if i > 0 && line.Hunk != res.Lines[i-1].Hunk {
			b.WriteString("--\n")
		}
		if line.Match {
			fmt.Fprintf(&b, "%d: %s\n", line.Line, line.Text)
		} else {
			fmt.Fprintf(&b, "%d- %s\n", line.Line, line.Text)
		}
	}
	if res.InvalidUTF8 {
		b.WriteString("(invalid UTF-8 bytes shown as U+FFFD; the raw bytes are kept)\n")
	}
	return b.String()
}

// formatHostedList is exec.list's reply.
func formatHostedList(views []execjob.HostedView, more int, hosts []execjob.LockHost) string {
	var b strings.Builder
	if len(views) == 0 {
		b.WriteString("no exec jobs.\n")
	}
	for _, v := range views {
		cmd := v.Command
		if cmd == "" {
			cmd = displayArgv(v.Argv)
		}
		if len([]rune(cmd)) > 80 {
			cmd = string([]rune(cmd)[:79]) + "…"
		}
		fmt.Fprintf(&b, "%s  %s  %d bytes  %s\n", v.ID, hostedStatus(v), v.Written[execjob.StreamCombined], cmd)
		formatHostedProbe(&b, v)
		formatHostedLock(&b, v, false)
		writeHostedLockedPIDs(&b, v)
	}
	if len(views) > 0 && more > 0 {
		fmt.Fprintf(&b, "(%d older jobs not shown)\n", more)
	}
	formatLockHosts(&b, hosts)
	return b.String()
}

// writeHostedLockedPIDs emits holder_pid and payload_pid for locked jobs when
// non-zero, leaving unlocked jobs and zero values omitted.
func writeHostedLockedPIDs(b *strings.Builder, v execjob.HostedView) {
	if v.LockDomain == "" {
		return
	}
	if v.PID != 0 {
		fmt.Fprintf(b, "holder_pid: %d\n", v.PID)
	}
	if v.PayloadPID != 0 {
		fmt.Fprintf(b, "payload_pid: %d\n", v.PayloadPID)
	}
}
