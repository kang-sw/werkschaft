package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The machine session registry: one directory per registered session under
// <state dir>/sessions/<reply-id>/, holding the session's registration file.
// A stdio ws-mcp writes the registration of every top-level lead session it
// serves while that session's dashboard key resolves on, and the daemon's
// agent runner writes one (Agent set) for each conversation it hosts; the
// daemon's index only reads them. Registering per session, not per project root, is what keeps a
// key-off session off the dashboard when another key-on ws-mcp serves the
// same root.
//
// The per-session directory is also where the session's other dashboard
// stores (its live snapshot and conversation ring) belong, so the daemon finds
// them from the reply-id alone.
const (
	sessionsDirName      = "sessions"
	registrationFileName = "registration.json"
	// registrationLockName is the row lock's file in the session directory
	// (LockRegistration).
	registrationLockName = "registration.json.lock"
	// registrationLockTimeout bounds one wait for the row lock.
	registrationLockTimeout = 2 * time.Second

	registrationSchemaVersion = 1

	// AgentRecordFileName is the agent runner's conversation record in a
	// session directory; its presence marks the directory as the runner's.
	AgentRecordFileName = "agent.json"
	// SessionPermissionFileName stores the session's explicit authority and provenance.
	SessionPermissionFileName = "permission.json"
	// SessionSystemPromptFileName stores the system prompt supplied at spawn.
	SessionSystemPromptFileName = "system_prompt.md"

	// HeartbeatInterval is how often a ws-mcp refreshes the heartbeat of each
	// session it still serves.
	HeartbeatInterval = 2 * time.Minute
	// LiveWindow is how recent a heartbeat must be for its session to count
	// as live: more than two heartbeats, so one late tick never reads as an
	// ended session.
	LiveWindow = 5 * time.Minute
	// RegistryRetention is the 180-day default for how long an ended session's
	// directory is kept before a ws-mcp prunes it.
	RegistryRetention = 180 * 24 * time.Hour
)

// replyIDPattern bounds which strings may become a registry path. A reply-id
// is lowercase words concatenated; the nudge body that carries one is
// untrusted input.
var replyIDPattern = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// ValidReplyID reports whether id is safe to use as a registry directory name.
func ValidReplyID(id string) bool { return replyIDPattern.MatchString(id) }

// Registration is one session's registry entry. Readers ignore unknown fields
// and treat absent ones as empty, so a newer daemon reads what an older
// ws-mcp still writes and the reverse.
//
// Liveness rests on the heartbeat alone: a reused pid can never make an
// ended session look live. The two process ids a row may carry (HostPID,
// HarnessPID) only ever refuse a change of the session's holder
// (HostMayRun, HarnessMayRun), so a reused pid can at worst refuse one.
type Registration struct {
	SchemaVersion int `json:"schema_version"`
	// ReplyID is the session's reply-id, never its session key.
	ReplyID string `json:"reply_id"`
	// Project is the session's root path, as its session record holds it.
	Project string `json:"project"`
	// Harness names the host the session runs in (claude, codex, pi), when
	// the serving ws-mcp knows it.
	Harness string `json:"harness,omitempty"`
	// GitCommonDir is the session root's git common directory (git
	// rev-parse --git-common-dir, absolute), which the serving ws-mcp reads
	// once when it registers, so the session rail groups a linked worktree
	// under its repository without running git per session. Empty when the
	// root is not in a repository, and from an older ws-mcp; the rail then
	// reads the root's .git itself (railRepoRoot).
	GitCommonDir string `json:"git_common_dir,omitempty"`
	// Branch is optional display evidence captured by an existing in-memory reader.
	Detached     bool   `json:"detached,omitempty"`
	Branch       string `json:"branch,omitempty"`
	RegisteredAt string `json:"registered_at,omitempty"`
	// HeartbeatAt is refreshed every HeartbeatInterval while the serving
	// ws-mcp runs and the session made a keyed call recently.
	HeartbeatAt string `json:"heartbeat_at,omitempty"`
	// EndedAt is set when the serving ws-mcp exits cleanly.
	EndedAt string `json:"ended_at,omitempty"`
	// Agent marks a conversation the daemon's own agent runner hosts: no
	// ws-mcp serves it and it has no session record, so the daemon reads it
	// from its live stores alone (agentSessions).
	Agent bool `json:"agent,omitempty"`
	// Unlisted keeps the session out of the index page; its own page is
	// still served.
	Unlisted bool `json:"unlisted,omitempty"`
	// Hosted marks a lead session the daemon's agent runner spawned and
	// feeds (a headless harness under a session holder). The runner, not a
	// ws-mcp, writes this row; the session keeps its session record, so the
	// daemon reads it as any lead session.
	Hosted bool `json:"hosted,omitempty"`
	// HostPID names the harness process after spawn. Only a dedicated
	// process can identify a single lead by PID.
	HostPID int `json:"host_pid,omitempty"`
	// SharedHolderID is the virtual child's full gs- ID when siblings
	// share HostPID. The runner regenerates it from the record's HolderID.
	SharedHolderID string `json:"shared_holder_id,omitempty"`
	// HostStopped is set by the runner on a hosted row written while the
	// session has no harness process and none is starting. It tells a
	// stopped session (HostPID 0, HostStopped set) from a spawn under way
	// (HostPID 0 alone), which HostMayRun reads.
	HostStopped bool `json:"host_stopped,omitempty"`
	// Exit details are optional; a nil code means the runner did not record one.
	HostExitCode   *int   `json:"host_exit_code,omitempty"`
	HostExitSignal *int   `json:"host_exit_signal,omitempty"`
	HostExitReason string `json:"host_exit_reason,omitempty"`
	HostStoppedAt  string `json:"host_stopped_at,omitempty"`
	// HarnessPID is the harness process of the ws-mcp that wrote this row
	// (a session a terminal harness runs), when its launcher reported one.
	// It never makes the session live; HarnessMayRun reads it.
	HarnessPID int `json:"harness_pid,omitempty"`
	// MCPOwnerPID identifies the launcher whose proxy connection registered
	// this terminal session. A successor daemon uses an actual reconnect
	// from that launcher to resume heartbeats; the PID alone is not liveness.
	MCPOwnerPID int `json:"mcp_owner_pid,omitempty"`
	// LastCallAt is the latest keyed activity known to the serving ws-mcp,
	// persisted on registration/heartbeat/end. Reconnection resumes the idle
	// budget from this stamp rather than counting a restart as activity.
	LastCallAt string `json:"last_call_at,omitempty"`
	// ParentReplyID is the reply-id of the session that spawned this one
	// (the agent runner's record Parent, copied onto the row it writes), so
	// a page names its owner from the registration it already reads. Empty
	// for a session nobody spawned, and from an older runner; the page then
	// falls back to the rail layout's nesting.
	ParentReplyID string `json:"parent_reply_id,omitempty"`
	// RetiredNonRecoverable and RedirectTo mirror a Move-retired hosted
	// lead's record flags for display only. Registration does not preserve
	// unknown members, so an older writer may drop them; readers overlay the
	// authoritative wsmeta session_redirects tombstone (via AgentSessionMeta)
	// and never treat these as the sole source. Additive (T0 display).
	RetiredNonRecoverable bool   `json:"retired_non_recoverable,omitempty"`
	RedirectTo            string `json:"redirect_to,omitempty"`
}

// HostMayRun reports whether a hosted row's harness process may still run,
// or be starting: what refuses a terminal harness logging in with the
// session's key. A recorded process is asked of alive; a row that names
// none says it is stopped (HostStopped) or ended (EndedAt), and otherwise
// (a spawn under way, or a row from a runner that wrote no HostStopped)
// reads as running.
func (r Registration) HostMayRun(alive func(pid int) bool) bool {
	// A sibling can keep the shard alive after this child ended. Conversely,
	// a lost heartbeat alone cannot rule out a running orphan.
	if r.SharedHolderID != "" && (r.HostStopped || r.EndedAt != "") {
		return false
	}
	if r.HostPID > 0 {
		return alive(r.HostPID)
	}
	return !r.HostStopped && r.EndedAt == ""
}

// HarnessMayRun reports whether the terminal harness behind a row that is
// not hosted may still run: what refuses the daemon taking the session
// over. A recorded process is asked of alive; a row that names none (from
// a ws-mcp that recorded no harness process) reads as running unless the
// session ended cleanly (EndedAt), since a heartbeat also stops for a
// session that only went idle.
func (r Registration) HarnessMayRun(alive func(pid int) bool) bool {
	if r.HarnessPID > 0 {
		return alive(r.HarnessPID)
	}
	return r.EndedAt == ""
}

// LockRegistration takes the row lock of session replyID under dir,
// creating its directory, and returns its release. The daemon's runner and
// a ws-mcp both rewrite a hosted session's row when the session changes
// hands (a terminal login taking a stopped hosted session, the daemon
// taking a terminal session over), and each decides from the row it reads:
// the lock makes that read, the decision, and the write one step. A
// terminal ws-mcp takes it for every row write too, so it never writes
// back a row the daemon took over meanwhile. A
// wait past registrationLockTimeout is an error, so a caller never acts on
// a row it could not lock.
func LockRegistration(dir, replyID string) (unlock func(), err error) {
	if !ValidReplyID(replyID) {
		return nil, fmt.Errorf("invalid reply-id %q", replyID)
	}
	sessionDir := SessionDir(dir, replyID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(sessionDir, registrationLockName)
	fl := flock.New(lockPath)
	ctx, cancel := context.WithTimeout(context.Background(), registrationLockTimeout)
	defer cancel()
	locked, err := fl.TryLockContext(ctx, 20*time.Millisecond)
	if errors.Is(err, context.DeadlineExceeded) || (err == nil && !locked) {
		return nil, fmt.Errorf("timed out after %s waiting for the registration lock %s", registrationLockTimeout, lockPath)
	}
	if err != nil {
		return nil, fmt.Errorf("acquire the registration lock: %w", err)
	}
	forgetRegistration(RegistrationPath(dir, replyID))
	return func() { forgetRegistration(RegistrationPath(dir, replyID)); _ = fl.Unlock() }, nil
}

// TryLockRegistration tries the row lock of session replyID under dir once,
// without waiting. A false locked result with no error means another writer
// holds the row; the caller leaves that session for a later attempt.
func TryLockRegistration(dir, replyID string) (unlock func(), locked bool, err error) {
	if !ValidReplyID(replyID) {
		return nil, false, fmt.Errorf("invalid reply-id %q", replyID)
	}
	sessionDir := SessionDir(dir, replyID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return nil, false, err
	}
	lockPath := filepath.Join(sessionDir, registrationLockName)
	fl := flock.New(lockPath)
	locked, err = fl.TryLock()
	if err != nil {
		return nil, false, fmt.Errorf("acquire the registration lock: %w", err)
	}
	if !locked {
		return nil, false, nil
	}
	forgetRegistration(RegistrationPath(dir, replyID))
	return func() { forgetRegistration(RegistrationPath(dir, replyID)); _ = fl.Unlock() }, true, nil
}

// RegistrationPath is the registration file of session replyID under dir:
// what a hosted session's harness reads to check HostPID.
func RegistrationPath(dir, replyID string) string {
	return filepath.Join(SessionDir(dir, replyID), registrationFileName)
}

// Live is the served-session liveness rule: a session is live while it has
// not ended and its heartbeat is within LiveWindow of now. A crashed ws-mcp
// stops heartbeating, so its sessions read as ended within LiveWindow.
func (r Registration) Live(now time.Time) bool {
	if r.EndedAt != "" {
		return false
	}
	beat, ok := parseRFC3339(r.HeartbeatAt)
	if !ok {
		return false
	}
	return now.Sub(beat) <= LiveWindow
}

// LastSeen is the latest of the registration's stamps; zero when none parses.
func (r Registration) LastSeen() time.Time {
	var last time.Time
	for _, stamp := range []string{r.RegisteredAt, r.HeartbeatAt, r.EndedAt} {
		if t, ok := parseRFC3339(stamp); ok && t.After(last) {
			last = t
		}
	}
	return last
}

// parseRFC3339 is time.Parse(time.RFC3339, s) without its allocations for the
// two stamps every index row holds: an absent one and the whole-second UTC form.
func parseRFC3339(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if len(s) == 20 && s[4] == '-' && s[7] == '-' && s[10] == 'T' && s[13] == ':' && s[16] == ':' && s[19] == 'Z' {
		century, ok0 := twoDigits(s[0:2])
		year, ok1 := twoDigits(s[2:4])
		month, ok2 := twoDigits(s[5:7])
		day, ok3 := twoDigits(s[8:10])
		hour, ok4 := twoDigits(s[11:13])
		minute, ok5 := twoDigits(s[14:16])
		second, ok6 := twoDigits(s[17:19])
		if ok0 && ok1 && ok2 && ok3 && ok4 && ok5 && ok6 {
			year += century * 100
			if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || second > 59 {
				return time.Time{}, false
			}
			t := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
			// time.Date normalizes a day past the month's end; time.Parse rejects it.
			if t.Year() != year || int(t.Month()) != month || t.Day() != day {
				return time.Time{}, false
			}
			return t, true
		}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// twoDigits reads a two-byte ASCII decimal number.
func twoDigits(s string) (int, bool) {
	hi, lo := s[0]-'0', s[1]-'0'
	return int(hi)*10 + int(lo), hi <= 9 && lo <= 9
}

// SessionDir is the registry directory of one session under the daemon state
// directory dir.
func SessionDir(dir, replyID string) string {
	return filepath.Join(dir, sessionsDirName, replyID)
}

var errRegistrationMismatch = errors.New("registration identity mismatch")

// registrationCache holds parsed registrations by file path. Index nudges,
// the rail, session hire and the hosted runner read the same unchanged rows
// several times a second; each read opened and parsed the file.
var registrationCache struct {
	mu      sync.Mutex
	entries map[string]registrationCacheEntry
	fills   map[string]*registrationFill
}

// registrationFill fences publication across a same-path forget. Tokens live
// only while reads are in flight; unrelated paths never invalidate them.
type registrationFill struct {
	readers int
}

type registrationCacheEntry struct {
	info      os.FileInfo
	reg       Registration
	checkedAt time.Time
	stable    bool
	// dirInfo and dirAt are the session directory's listing stamp and when it
	// last backed a full stat check; see readRegistrationListed.
	dirInfo  os.FileInfo
	dirStamp wsstate.DirStamp
	dirAt    time.Time
}

// forgetRegistration drops path's parsed row after this process replaced or
// removed the file, so the next read never trusts the old stamp.
func forgetRegistration(path string) {
	registrationCache.mu.Lock()
	delete(registrationCache.entries, path)
	delete(registrationCache.fills, path)
	registrationCache.mu.Unlock()
}

// pruneRegistrationCache bounds the cache to a full listing's membership: it
// drops rows and in-flight fill tokens under sessionsPath whose path is not in
// seen, so a stale concurrent read cannot repopulate one. Only full scans call
// it; a point read says nothing about other rows. Pure in-memory.
func pruneRegistrationCache(sessionsPath string, seen map[string]struct{}) {
	prefix := filepath.Clean(sessionsPath) + string(filepath.Separator)
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	for path := range registrationCache.entries {
		if _, ok := seen[path]; !ok && strings.HasPrefix(path, prefix) {
			delete(registrationCache.entries, path)
		}
	}
	for path := range registrationCache.fills {
		if _, ok := seen[path]; !ok && strings.HasPrefix(path, prefix) {
			delete(registrationCache.fills, path)
		}
	}
}

func beginRegistrationRead(path string, now time.Time, lease time.Duration) (registrationCacheEntry, bool, *registrationFill) {
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	cached, ok := registrationCache.entries[path]
	if ok && lease > 0 && now.Sub(cached.checkedAt) < lease {
		return cached, ok, nil
	}
	fill := registrationCache.fills[path]
	if fill == nil {
		fill = &registrationFill{}
		if registrationCache.fills == nil {
			registrationCache.fills = make(map[string]*registrationFill)
		}
		registrationCache.fills[path] = fill
	}
	fill.readers++
	return cached, ok, fill
}

func finishRegistrationRead(path string, fill *registrationFill) {
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	fill.readers--
	// An invalidated read must not remove a newer generation's token.
	if fill.readers == 0 && registrationCache.fills[path] == fill {
		delete(registrationCache.fills, path)
	}
}

// equal compares exit evidence by value because cache clones own fresh pointers.
func (r Registration) equal(other Registration) bool {
	if !equalIntPtr(r.HostExitCode, other.HostExitCode) || !equalIntPtr(r.HostExitSignal, other.HostExitSignal) {
		return false
	}
	r.HostExitCode, other.HostExitCode = nil, nil
	r.HostExitSignal, other.HostExitSignal = nil, nil
	return r == other
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// clone gives the caller its own copies of the row's pointer fields, so a
// caller's write never reaches the cached row.
func (r Registration) clone() Registration {
	if r.HostExitCode != nil {
		v := *r.HostExitCode
		r.HostExitCode = &v
	}
	if r.HostExitSignal != nil {
		v := *r.HostExitSignal
		r.HostExitSignal = &v
	}
	return r
}

// ReadRegistration reads one session with a two-second lease. Local writes,
// row locks and authoritative index refreshes invalidate or bypass the lease.
// External edits converge within two seconds on ordinary point reads.
func ReadRegistration(dir, replyID string) (Registration, error) {
	return readRegistration(dir, replyID, 2*time.Second)
}

// ReadRegistrationFresh reads one session without using the registration
// cache. Callers that are about to act on authorization or delivery state use
// this path for their final re-check; ordinary point reads should use
// ReadRegistration so they retain the two-second lease.
func ReadRegistrationFresh(dir, replyID string) (Registration, error) {
	return readRegistration(dir, replyID, 0)
}

func readRegistration(dir, replyID string, lease time.Duration) (Registration, error) {
	if !ValidReplyID(replyID) {
		return Registration{}, fmt.Errorf("invalid reply-id %q", replyID)
	}
	path := filepath.Join(SessionDir(dir, replyID), registrationFileName)
	now := time.Now()
	cached, ok, fill := beginRegistrationRead(path, now, lease)
	if fill == nil {
		return cached.reg.clone(), nil
	}
	defer finishRegistrationRead(path, fill)
	info, err := wsstate.Stat(path)
	if err != nil {
		forgetRegistration(path)
		return Registration{}, err
	}
	if ok && cached.stable && wsstate.SameFileMetadata(cached.info, info) {
		cached.checkedAt = now
		cacheRegistration(path, cached, fill)
		return cached.reg.clone(), nil
	}
	raw, err := wsstate.ReadFileOnce(path)
	if err != nil {
		forgetRegistration(path)
		return Registration{}, err
	}
	var reg Registration
	if err := json.Unmarshal(bytes.TrimSpace(raw), &reg); err != nil {
		forgetRegistration(path)
		return Registration{}, fmt.Errorf("parse registration %s: %w", replyID, err)
	}
	if reg.ReplyID == "" {
		forgetRegistration(path)
		return Registration{}, fmt.Errorf("registration %s has no reply-id", replyID)
	}
	if reg.ReplyID != replyID {
		forgetRegistration(path)
		return Registration{}, fmt.Errorf("%w: registration %s names reply-id %q", errRegistrationMismatch, replyID, reg.ReplyID)
	}
	cacheRegistration(path, registrationCacheEntry{info: info, reg: reg.clone(), checkedAt: now, stable: time.Since(info.ModTime()) >= fileCacheRacyWindow}, fill)
	return reg, nil
}

func cacheRegistration(path string, entry registrationCacheEntry, fill *registrationFill) {
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	if fill == nil || fill != registrationCache.fills[path] {
		return
	}
	if registrationCache.entries == nil {
		registrationCache.entries = map[string]registrationCacheEntry{}
	}
	registrationCache.entries[path] = entry
}

// ReadRegistrations reads every readable registration, skipping a directory
// whose file is missing, unreadable, or does not parse. A missing registry
// is empty.
func ReadRegistrations(dir string) ([]Registration, error) {
	return readRegistrations(dir, nil)
}

// failed reports uncertainty without changing the public best-effort listing.
// Consumers needing admission authority must not treat unreadable as absent.
func readRegistrations(dir string, failed func(string, error)) ([]Registration, error) {
	return readRegistrationsDetailed(dir, failed, nil)
}

func readRegistrationsDetailed(dir string, failed func(string, error), listed func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error) {
	return readRegistrationsDetailedNames(dir, failed, listed, nil)
}

func readRegistrationsDetailedNames(dir string, failed func(string, error), listed func(Registration, wsstate.DirStamp, bool, bool), names func([]string)) ([]Registration, error) {
	sessionsPath := filepath.Join(dir, sessionsDirName)
	entries, err := wsstate.ReadDir(sessionsPath)
	if errors.Is(err, os.ErrNotExist) {
		// On Windows (Go 1.23), os.ReadDir on a non-directory path can fail
		// with ERROR_PATH_NOT_FOUND/ERROR_FILE_NOT_FOUND, which satisfies
		// os.ErrNotExist. Disambiguate only on the error path so steady-state
		// listings pay zero extra I/O.
		if runtime.GOOS == "windows" {
			info, statErr := wsstate.Stat(sessionsPath)
			if statErr == nil && !info.IsDir() {
				return nil, &os.PathError{Op: "readdir", Path: sessionsPath, Err: syscall.ENOTDIR}
			}
			// Absence is unconfirmed: keep the cached rows.
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return nil, nil
			}
		}
		pruneRegistrationCache(sessionsPath, nil)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 && runtime.GOOS == "windows" {
		// On Windows with Go 1.23 (before O_DIRECTORY in openDirNolog),
		// GetFileInformationByHandleEx(FileIdBothDirectoryRestartInfo) on a
		// regular file can hit ERROR_FILE_NOT_FOUND and return an empty slice
		// with nil error. Verify only on an empty listing on Windows so
		// non-empty steady-state listings pay zero extra I/O.
		if info, statErr := wsstate.Stat(sessionsPath); statErr != nil {
			if !errors.Is(statErr, os.ErrNotExist) {
				return nil, statErr
			}
		} else if !info.IsDir() {
			return nil, &os.PathError{Op: "readdir", Path: sessionsPath, Err: syscall.ENOTDIR}
		}
	}
	if names != nil {
		var ids []string
		for _, entry := range entries {
			if entry.IsDir() && ValidReplyID(entry.Name()) {
				ids = append(ids, entry.Name())
			}
		}
		names(ids)
	}
	var out []Registration
	var seen map[string]struct{}
	if len(entries) > 0 {
		seen = make(map[string]struct{}, len(entries))
	}
	for _, entry := range entries {
		if !entry.IsDir() || !ValidReplyID(entry.Name()) {
			continue
		}
		seen[filepath.Join(sessionsPath, entry.Name(), registrationFileName)] = struct{}{}
		if reg, stamp, changed, revalidated, err := readRegistrationListedDetail(dir, entry); err == nil {
			if listed != nil {
				listed(reg, stamp, changed, revalidated)
			}
			out = append(out, reg)
		} else if failed != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errRegistrationMismatch) {
			failed(entry.Name(), err)
		}
	}
	pruneRegistrationCache(sessionsPath, seen)
	return out, nil
}

// WriteRegistration replaces a session's registration atomically (temp file
// + rename), creating its directory.
func WriteRegistration(dir string, reg Registration) error {
	if !ValidReplyID(reg.ReplyID) {
		return fmt.Errorf("invalid reply-id %q", reg.ReplyID)
	}
	if reg.SchemaVersion == 0 {
		reg.SchemaVersion = registrationSchemaVersion
	}
	sessionDir := SessionDir(dir, reg.ReplyID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := wsstate.CreateTemp(sessionDir, registrationFileName+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	path := filepath.Join(sessionDir, registrationFileName)
	err = wsstate.AtomicReplaceFile(name, path)
	// Forget either way: a failed replace leaves the file's state unknown.
	forgetRegistration(path)
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	notifyRegistration(dir, reg.ReplyID, &reg)
	return nil
}

// RemoveRegistration deletes a session's registration file, which takes the
// session off the dashboard. A missing file is not an error.
func RemoveRegistration(dir, replyID string) error {
	if !ValidReplyID(replyID) {
		return fmt.Errorf("invalid reply-id %q", replyID)
	}
	path := filepath.Join(SessionDir(dir, replyID), registrationFileName)
	err := os.Remove(path)
	forgetRegistration(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		notifyRegistration(dir, replyID, nil)
		return nil
	}
	return err
}

// PruneRegistrations deletes the directory of every session last seen more
// than retention before now, and of every directory without a readable
// registration that has not changed for as long. It returns how many it
// deleted.
//
// A conversation the daemon's agent runner hosts (registration Agent, or a
// directory holding AgentRecordFileName) is not pruned while the runner may
// serve it: it heartbeats only while the daemon runs, so a daemon down past
// retention would otherwise lose its record, held sends, and backend
// session before the runner re-registers it. The exception is a lead
// session the runner no longer serves (its record is closed, or handed to
// a terminal), or a closed spawned child: its row is no longer the
// runner's to refresh, so it ages as any ended session's, measured from the
// row the close wrote last. Pi history keeps its session directory across
// retirement, including the copy restored after a rollback. Every other
// agent record (the tracker's support agent among them) keeps the runner's
// lifetime.
func PruneRegistrations(dir string, now time.Time, retention time.Duration) int {
	entries, err := wsstate.ReadDir(filepath.Join(dir, sessionsDirName))
	if err != nil {
		return 0
	}
	pruned := 0
	for _, entry := range entries {
		if !entry.IsDir() || !ValidReplyID(entry.Name()) {
			continue
		}
		sessionDir := SessionDir(dir, entry.Name())
		record, hosted := readAgentRecordEnd(sessionDir)
		if hosted && (retainsPiHistory(record.Backend) || !record.retired()) {
			continue
		}
		last := time.Time{}
		// Retention is deletion authority: bypass ordinary point-read leases.
		if reg, err := readRegistration(dir, entry.Name(), 0); err == nil {
			if reg.Agent && !hosted {
				continue
			}
			last = reg.LastSeen()
		} else if hosted {
			// A retired lead with no readable row to age it by is left to
			// the runner.
			continue
		}
		if last.IsZero() {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			last = info.ModTime()
		}
		if now.Sub(last) <= retention {
			continue
		}
		wslive.DropRing(wslive.RingDir(sessionDir))
		err := os.RemoveAll(sessionDir)
		forgetRegistration(filepath.Join(sessionDir, registrationFileName))
		if err == nil {
			pruned++
		}
	}
	return pruned
}

// retainsPiHistory shares the retirement exemption between the registry and rail.
// Retained name check: legacy history records and registrations
// (TestPruneRegistrationsAgesRetiredLeadsByTheirRow, TestRailRetiredPiHasNoDeletionCountdown).
func retainsPiHistory(harness string) bool {
	return harness == "pi"
}

// agentRecordEnd is what the registry reads of the agent runner's record
// (AgentRecordFileName, written by internal/wsagent): whether it is a lead
// session's, and whether the runner still serves it.
type agentRecordEnd struct {
	TierBundle           string `json:"tier_bundle,omitempty"`
	TierBundleTier       string `json:"tier_bundle_tier,omitempty"`
	Lead                 bool   `json:"lead"`
	CompanionRole        string `json:"companion_role"`
	WhiteboardOnly       bool   `json:"whiteboard_only"`
	UserMessagePreRouter bool   `json:"user_message_pre_router"`
	ClosedAt             string `json:"closed_at"`
	HandedOffAt          string `json:"handed_off_at"`
	HolderID             string `json:"holder_id"`
	Backend              string `json:"backend"`
	Model                string `json:"model"`
	Effort               string `json:"effort"`
	Parent               *struct {
		Kind    string `json:"kind"`
		ReplyID string `json:"reply_id"`
	} `json:"parent"`
}

// retired reports a lead session the runner serves no more (closed, or
// handed to a terminal), or a closed spawned child.
func (r agentRecordEnd) retired() bool {
	return (r.Lead || r.Parent != nil) && (r.ClosedAt != "" || (r.HandedOffAt != "" && !HeldAgentWorker(r.Lead, r.HolderID, r.HandedOffAt)))
}

// readAgentRecordEnd reads sessionDir's agent record; hosted is false when
// the directory holds none. An unreadable record is hosted and not
// retired, so it is never pruned.
func readAgentRecordEnd(sessionDir string) (record agentRecordEnd, hosted bool) {
	raw, err := wsstate.ReadFileOnce(filepath.Join(sessionDir, AgentRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return agentRecordEnd{}, false
	}
	if err != nil || json.Unmarshal(raw, &record) != nil {
		return agentRecordEnd{}, true
	}
	return record, true
}

// HeldAgentWorker distinguishes a live worker's downgrade fence from a lead
// handed to a terminal. Shared by registry retention and runner projections.
func HeldAgentWorker(lead bool, holderID, handedOffAt string) bool {
	return !lead && holderID != "" && handedOffAt != ""
}
