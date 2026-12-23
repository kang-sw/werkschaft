package wsagent

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// A lead conversation moves between the dashboard daemon and a terminal
// harness in both directions, keeping its ws session key, and so its
// reply-id, page, agenda, todos, and board. The session's registration row
// says which side holds it (wsdashboard.Registration.Hosted), and each
// move is one step under the row's lock (wsdashboard.LockRegistration):
//
//   - TakeOver: a session a terminal harness ran becomes a hosted one,
//     resuming the harness conversation its key record names, once that
//     harness has exited.
//   - HandOff (Deprecated: see 261124-refactor-remove-terminal-handoff):
//     a hosted session's process ends and its row becomes a terminal's;
//     the state then carries the command that resumes it.
//   - Reopen: a closed hosted session is open again.
//
// A terminal login that finds a hosted session stopped takes its row by
// itself (conv.release); HandOff is the same move asked for from the page.

func conflict(format string, args ...any) error {
	return &requestError{status: http.StatusConflict, msg: fmt.Sprintf(format, args...)}
}

// TakeoverNoSession is why a session whose key record names no harness
// conversation cannot be taken over. The rail shows the same sentence on
// the disabled entry of such a row.
const TakeoverNoSession = "its harness reported no conversation to resume (it last ran with an older ws plugin)"

// TakeOver makes the terminal lead session id a hosted one: the daemon
// adopts its ws key, writes its row as a hosted row, and resumes the
// harness conversation its key record names, in the directory that
// harness ran in, on the session's next input or mail.
//
// It is refused while the session's terminal harness may still run
// (Registration.HarnessMayRun): two processes on one harness conversation
// corrupt it, and the daemon cannot end a terminal process. A session the
// daemon hosts, an agent conversation, a session of a harness other than
// claude and pi, one whose lead key is gone (which includes every session
// outside a git worktree), and one whose key record names no harness
// conversation are refused too.
// Retained name check: retained Pi records and handoff requests (TestRetiredPiHoldersKeepRunning).
func (r *Runner) TakeOver(id string) (State, error) {
	if !wsdashboard.ValidReplyID(id) {
		return State{}, errUnknown
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		return State{}, err
	}
	if _, err := r.promoteUnknown(id); err != nil {
		return State{}, err
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		return State{}, err
	}
	if r.opts.LeadKeys == nil || r.opts.Holders == nil {
		return State{}, badRequest("this daemon hosts no lead sessions")
	}
	r.mu.Lock()
	_, open := r.convs[id]
	r.mu.Unlock()
	if open {
		return State{}, conflict("the dashboard already hosts this session")
	}
	row, err := wsdashboard.ReadRegistration(r.opts.Dir, id)
	if err != nil {
		return State{}, errUnknown
	}
	if err := retiredByMoveRegistrationError(row); err != nil {
		return State{}, err
	}
	if err := r.checkStoredHarness(row.Harness); err != nil {
		return State{}, err
	}
	if row.Harness == BackendPi {
		return State{}, errPiRetired
	}
	if row.Agent {
		return State{}, badRequest("an agent conversation is not a lead session")
	}
	if row.Hosted {
		return State{}, conflict("the dashboard hosts this session already; reopen it if it is closed")
	}
	ls, ok := r.opts.LeadKeys.LeadSession(row.Project, id)
	if !ok {
		return State{}, conflict("the session has no lead key left at its root, so it cannot be taken over")
	}
	backend := ls.Harness
	if backend == "" {
		backend = row.Harness
	}
	if err := r.checkStoredHarness(backend); err != nil {
		return State{}, err
	}
	if backend == BackendPi {
		return State{}, errPiRetired
	}
	// A backend adopts terminal conversations only through terminalSession:
	// registering its lead profile does not implicitly grant that parity
	// (Codex's first hosted slice has none).
	terminal := r.terminalSessionOf(backend)
	if terminal == nil && r.opts.Backends[backend].Backend != nil {
		return State{}, badRequest("%s terminal takeover is not supported; create a hosted lead instead", backend)
	}
	profile := LeadProfileFor(backend, r.opts.Backends)
	if profile == "" || terminal == nil {
		return State{}, badRequest("terminal takeover is unavailable for harness %q", backend)
	}
	if ls.Session == "" {
		return State{}, conflict("the session cannot be taken over: %s", TakeoverNoSession)
	}
	if ls.Cwd != "" {
		if info, err := os.Stat(ls.Cwd); err != nil || !info.IsDir() {
			return State{}, conflict("the directory the session ran in is gone: %s", ls.Cwd)
		}
	}
	// The source harness decides whether its terminal session can be adopted.
	if err := terminal.checkTerminalSession(ls.Session); err != nil {
		return State{}, err
	}
	rp, err := r.resolve(profile, ls.Root)
	if err != nil {
		return State{}, err
	}
	if err := r.checkStoredHarness(rp.Definition.Backend); err != nil {
		return State{}, err
	}
	// The adopted session binds to its worktree like a created one: hold
	// the release reservation until it is registered (Runner.create). It is
	// taken before the first write, the key's, so a refusal writes nothing.
	unlockBound, err := reserveBoundWorktrees(ls.Root, ls.Cwd)
	if err != nil {
		return State{}, boundReservationRefusal(err)
	}
	defer unlockBound()
	if err := ensureLeadWithLaunchCwd(r.opts.LeadKeys, ls.Root, ls.Key, distinctLaunchCwd(ls.Root, ls.Cwd)); err != nil {
		return State{}, fmt.Errorf("ws session key: %w", err)
	}

	// From the check that the terminal harness is gone to the hosted row,
	// one step: a login that reads the row after it is refused or takes
	// the session back, and never runs beside the daemon's process.
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return State{}, err
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	if row, err = wsdashboard.ReadRegistration(r.opts.Dir, id); err != nil {
		return State{}, errUnknown
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		return State{}, err
	}
	if err := retiredByMoveRegistrationError(row); err != nil {
		return State{}, err
	}
	if row.Hosted {
		return State{}, conflict("the dashboard hosts this session already")
	}
	if row.HarnessMayRun(r.opts.Alive) {
		if row.HarnessPID > 0 {
			return State{}, conflict("the session's terminal process still runs (pid %d); exit it first", row.HarnessPID)
		}
		return State{}, conflict("the session did not end cleanly and its row names no process, so it cannot be told from one that still runs; resume it in its terminal and exit it first")
	}

	now := r.opts.Now()
	dir := wsdashboard.SessionDir(r.opts.Dir, id)
	rec := Record{
		ReplyID:        id,
		Model:          rp.Definition.Model,
		Effort:         rp.Definition.Effort,
		PermissionMode: rp.Definition.PermissionMode,
		CreatedAt:      row.RegisteredAt,
	}
	var old Record
	var oldErr error
	if r.meta != nil {
		if existing, ok := r.recordOf(id); ok {
			old = existing
		} else {
			oldErr = os.ErrNotExist
		}
	} else {
		old, oldErr = readRecord(dir)
	}
	if oldErr == nil {
		if err := r.retiredByMoveError(id, &old); err != nil {
			return State{}, err
		}
	}
	if oldErr == nil && old.Lead && old.WSKey == ls.Key && old.Backend == rp.Definition.Backend {
		// A session the daemon hosted before: its settings, what it still
		// holds for the session (undelivered mail), and a holder it could
		// not end carry over.
		rec = old
		rec.ClosedAt, rec.HandedOffAt = "", ""
		rec.NativeDiscardedAt = ""
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = now.UTC().Format(time.RFC3339)
	}
	rec.Profile, rec.Backend, rec.Root, rec.WSKey = rp.Name, rp.Definition.Backend, ls.Root, ls.Key
	rec.Lead, rec.Listed = true, rp.Definition.ListInIndex
	rec.Cwd, rec.SessionFile = "", ""
	if ls.Cwd != "" && ls.Cwd != ls.Root {
		rec.Cwd = ls.Cwd
	}
	// The target backend adopts the session, not the source harness: a profile
	// override may re-route the lead (see Runner.adoptTerminalSession).
	r.adoptTerminalSession(&rec, ls.Session)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return State{}, err
	}
	if err := r.persistAgentRecord(dir, rec); err != nil {
		return State{}, err
	}
	reg := registration(rec, now)
	reg.HostStopped = rec.HostPID == 0
	if err := wsdashboard.WriteRegistration(r.opts.Dir, reg); err != nil {
		return State{}, err
	}
	unlock()
	locked = false
	r.mu.Lock()
	r.removeClosedLocked(id)
	r.mu.Unlock()
	fmt.Fprintf(r.opts.Log, "agent %s: taken over from a terminal session\n", id)
	return r.startConv(rec, nil).state(), nil
}

// HandOff hands the hosted lead session id to the terminal: its process
// ends, mail no longer resumes it, its row becomes a terminal's (ended, so
// a later takeover is not refused), and the returned state carries the
// command that resumes the conversation there (State.ResumeCommand). It is
// refused for a session with no harness conversation yet, and when the
// session's process could not be ended.
//
// Deprecated: Explicit terminal handoff is deprecated and scheduled for
// removal in 261124-refactor-remove-terminal-handoff. Retained in Phase 1
// for T0 compatibility. Implicit terminal re-login (conv.release) and
// reverse TakeOver remain active.
func (r *Runner) HandOff(id string) (State, error) {
	return r.act(id, func(c *conv) error { return c.handOff() })
}

func (c *conv) handOff() error {
	if !c.rec.Lead {
		return badRequest("hand to terminal applies to a lead session only")
	}
	if c.r.terminalSessionOf(c.rec.Backend) == nil {
		return badRequest("%s terminal handoff is not supported", c.rec.Backend)
	}
	if c.r.resumeCommand(c.record(), c.dir) == "" {
		return conflict("the session has no conversation to resume in a terminal. You can delete it from the dashboard")
	}
	c.requestStop("")
	// A holder an earlier stop could not end is tried once more: the
	// terminal must be the conversation's only process.
	if err := c.retireHolder(); err != nil {
		return fmt.Errorf("the session was not handed over: %w", err)
	}
	unlock, ok := c.lockRow()
	if !ok {
		if c.isForeign() {
			// A terminal login took the row meanwhile: the same outcome.
			c.release()
			return nil
		}
		return fmt.Errorf("the session's registration could not be locked; try again")
	}
	now := c.r.opts.Now()
	reg := registration(c.record(), now)
	reg.Hosted, reg.HostPID, reg.HostStopped = false, 0, false
	reg.SharedHolderID = ""
	reg.EndedAt = now.UTC().Format(time.RFC3339)
	err := wsdashboard.WriteRegistration(c.r.opts.Dir, reg)
	unlock()
	if err != nil {
		return fmt.Errorf("rewrite the session's registration: %w", err)
	}
	c.markForeign()
	c.release()
	return nil
}

// Reopen opens the closed hosted lead session id again as active (asleep),
// clearing any leftover hidden flag so it resumes on its next input or mail.
// It is refused once the session's row is a terminal's (a terminal login took
// the closed session); such a session comes back through TakeOver.
func (r *Runner) Reopen(id string) (State, error) {
	return r.reopen(id, false)
}

// ReopenHidden opens the closed hosted lead session id again while atomically
// setting its archived visibility before the conversation loop or mailbox watch
// starts, so reopen-to-archive cannot wake queued mail before hide takes effect.
func (r *Runner) ReopenHidden(id string, hidden bool) (State, error) {
	return r.reopen(id, hidden)
}

// Retained name check: retained Pi records and handoff requests (TestRetiredPiHoldersKeepRunning).
func (r *Runner) reopen(id string, hidden bool) (State, error) {
	if err := r.retiredByMoveError(id, nil); err != nil {
		return State{}, err
	}
	if _, err := r.promoteUnknown(id); err != nil {
		return State{}, err
	}
	r.mu.Lock()
	_, open := r.convs[id]
	historical := !open && r.historicalLocked(id)
	r.mu.Unlock()
	rec, closed := r.loadClosedRecord(id)
	if closed {
		if err := r.retiredByMoveError(id, &rec); err != nil {
			return State{}, err
		}
	} else if err := r.retiredByMoveError(id, nil); err != nil {
		return State{}, err
	}
	switch {
	case open || historical:
		return State{}, conflict("the session is open")
	case !closed:
		return State{}, errUnknown
	case rec.Backend == BackendPi:
		return State{}, errPiRetired
	case !rec.Lead:
		return State{}, badRequest("reopen applies to a lead session only")
	case rec.ClosedAt == "":
		return State{}, errHandedOff
	}
	if r.opts.LeadKeys == nil || r.opts.Holders == nil {
		return State{}, badRequest("this daemon hosts no lead sessions")
	}
	if _, err := r.resolve(rec.Profile, rec.Root); err != nil {
		return State{}, err
	}
	// A reopened session binds to its worktree again: hold the release
	// reservation until it is registered (Runner.create).
	unlockBound, err := reserveBoundWorktrees(rec.Root, rec.Cwd)
	if err != nil {
		return State{}, boundReservationRefusal(err)
	}
	defer unlockBound()
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return State{}, err
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		unlock()
		return State{}, err
	}
	if rowForeign(r.opts.Dir, id) {
		unlock()
		return State{}, conflict("the session runs in a terminal now. Use Take over on its rail row after the terminal session exits")
	}
	// Reload the closed payload after taking LockRegistration so a concurrent
	// SweepClosedNativeDiscards stamp/deletion or Move retirement is observed
	// before removing the closed index entry and persisting the reopened record.
	freshRec, ok := r.loadClosedRecord(id)
	if !ok {
		if err := r.retiredByMoveError(id, nil); err != nil {
			unlock()
			return State{}, err
		}
		r.mu.Lock()
		_, openNow := r.convs[id]
		_, still := r.closedIndex[id]
		r.mu.Unlock()
		unlock()
		if openNow || !still {
			return State{}, conflict("the session is open")
		}
		return State{}, errUnknown
	}
	rec = freshRec
	if err := r.retiredByMoveError(id, &rec); err != nil {
		unlock()
		return State{}, err
	}
	switch {
	case !rec.Lead:
		unlock()
		return State{}, badRequest("reopen applies to a lead session only")
	case rec.ClosedAt == "":
		unlock()
		return State{}, errHandedOff
	}
	durable := r.durableProcess(rec.Backend)
	if durable {
		release, err := r.admitDurableTransition()
		if err != nil {
			unlock()
			return State{}, err
		}
		defer release()
	}
	r.mu.Lock()
	if _, still := r.closedIndex[id]; !still {
		r.mu.Unlock()
		unlock()
		return State{}, conflict("the session is open")
	}
	previous := r.closedIndex[id]
	rec.ExtChatAccess = slices.Clone(previous.state.ExtChatAccess)
	if previous.nativeDiscardedAt != "" && rec.NativeDiscardedAt == "" {
		rec.NativeDiscardedAt = previous.nativeDiscardedAt
	}
	r.removeClosedLocked(id)
	r.mu.Unlock()
	closedRec := rec
	rec.ClosedAt = ""
	if closedRec.nativeDiscardedForClose() {
		rec.SessionID, rec.SessionFile = "", ""
	} else if rec.NativeDiscardedAt != "" {
		rec.NativeDiscardedAt = ""
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, id)
	prevHidden, visErr := wsdashboard.ReadSessionHidden(r.opts.Dir, id)
	visChanged := false
	if visErr != nil {
		err = fmt.Errorf("read session visibility: %w", visErr)
	}
	if err == nil && durable {
		// The previous daemon may have stopped after committing close but
		// before discarding its staged, undelivered inbox claims.
		if discardErr := wsinbox.DiscardClaims(wsinbox.Dir(dir)); discardErr != nil {
			err = fmt.Errorf("discard closed inbox claims: %w", discardErr)
		}
	}
	if err == nil && prevHidden != hidden {
		if writeErr := wsdashboard.WriteSessionHidden(r.opts.Dir, id, hidden); writeErr != nil {
			err = writeErr
		} else {
			visChanged = true
		}
	}
	if err == nil {
		if persistErr := r.persistAgentRecord(dir, rec); persistErr != nil {
			err = persistErr
			if visChanged {
				_ = wsdashboard.WriteSessionHidden(r.opts.Dir, id, prevHidden)
			}
		}
	}
	r.mu.Lock()
	if err != nil {
		if previous.hydrated {
			r.storeHydratedClosedLocked(closedRec, previous.state)
		} else {
			r.storeClosedLocked(closedRec, previous.state)
		}
		r.setClosedCommandsLocked(id, previous.commands, previous.commandsLoaded)
		r.indexChildLocked(closedRec)
	} else {
		r.removeClosedLocked(id)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	unlock()
	if err != nil {
		return State{}, err
	}
	r.unfenceExec(id)
	st := r.startConv(rec, nil).state()
	r.notify(rec.ReplyID, rec.Root)
	return st, nil
}

// resumeLine renders "change to dir, then run harness name with flag arg"
// for the host's terminal shell. On Windows that is PowerShell, which the
// daemon's own pickShell prefers and Windows Terminal opens by default;
// Windows PowerShell 5.1 rejects "&&", so the line uses Set-Location and
// ";" and a failed Set-Location stops it. cmd.exe cannot run this line.
// An arg PowerShell cannot hand the harness intact (psNativeArgSafe) gets
// the steps as comments instead of a line that would run it mangled.
func resumeLine(dir, name, flag, arg string) string {
	if !hostWindows {
		return "cd " + shellQuote(dir) + " && " + name + " " + flag + " " + shellQuote(arg)
	}
	if psNativeArgSafe(arg) {
		return "Set-Location -LiteralPath " + psQuote(dir) + " -ErrorAction Stop; " + name + " " + flag + " " + psQuote(arg)
	}
	return "# PowerShell cannot pass this session's " + flag + " value to " + name + " intact; resume it by hand:\n" +
		"# 1. Change to the directory: " + resumeShown(dir) + "\n" +
		"# 2. Run " + name + " " + flag + " with exactly this value: " + resumeShown(arg)
}

// psNativeArgSafe reports whether PowerShell hands arg to a native harness
// unchanged, whichever way the harness resolves. Windows PowerShell 5.1
// quotes an argument holding whitespace without escaping a double quote
// in it or a trailing backslash before its closing quote, so the program's
// argv splits it differently. A harness that resolves to an npm .cmd/.bat
// shim runs through cmd.exe, which re-reads & | < > ^ outside quotes and
// %...% anywhere. Session ids and file paths almost never hold these.
func psNativeArgSafe(arg string) bool {
	if arg == "" || strings.HasSuffix(arg, `\`) || strings.ContainsAny(arg, "\"&|<>^%") {
		return false
	}
	for _, r := range arg {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// resumeShown is s as a step shows it: as is, or Go-quoted when it holds a
// control character (a line break would end the comment).
func resumeShown(s string) string {
	for _, r := range s {
		if unicode.IsControl(r) {
			return strconv.Quote(s)
		}
	}
	return s
}

// psQuote single-quotes s as a PowerShell verbatim string, where only a
// single quote needs escaping, by doubling it. PowerShell also reads the
// typographic single quotes U+2018-U+201B as quote marks, so those double
// too.
func psQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		if r == '\'' || r >= '\u2018' && r <= '\u201b' {
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// shellQuote quotes s for a POSIX shell when it holds anything but plain
// path characters.
func shellQuote(s string) string {
	plain := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+:@%,=", r)) {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
