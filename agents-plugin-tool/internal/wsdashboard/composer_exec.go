// composer_exec.go is the dashboard side of the chat composer's `!` command:
// a user typing `!<bash line>` in an open hosted lead's chat runs the line as
// that lead's exec job (the command layer binds the service), and the result
// reaches the lead's context passively. The route owns the grammar, the
// submission-ID claims, the private result card and the output file; it
// never routes the line through the inbox.
package wsdashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Composer exec bounds (the product contract's fixed constants).
const (
	// ComposerWindow is how long a composer run is waited for before it
	// converts to async.
	ComposerWindow = 10 * time.Second
	// ComposerInlineMax is the largest raw combined output attached inline.
	ComposerInlineMax = 4096
	// composerFileMax, composerFileAge and composerFilesTotal bound the
	// output files: per run, by age, and across files.
	composerFileMax    = 1 << 20
	composerFileAge    = 7 * 24 * time.Hour
	composerFilesTotal = 100 << 20
	// composerOutputDir names the output files' directory under the state
	// directory.
	composerOutputDir = "composer-exec"
	// composerKeepCards bounds the cards one session keeps in memory.
	composerKeepCards = 64
	// composerBodyLimit bounds a composer-exec request body.
	composerBodyLimit = 256 << 10
	// composerFenceMax bounds the replay fence: the submission ids this
	// daemon remembers having admitted, whatever became of their cards.
	composerFenceMax = 4096
	// composerReceiptCommand bounds the command text a receipt repeats.
	composerReceiptCommand = 1024
)

// The background loop's default periods: settling the active async cards,
// and the output files' retention (first after the start, then on a period; a
// write also asks for one at once). A composerExec's own fields, when set
// before the service is bound, replace them (tests).
const (
	composerSettleEvery = time.Second
	composerSweepFirst  = time.Minute
	composerSweepEvery  = 30 * time.Minute
)

// ComposerLaunch is one `!` line's launch for an open hosted lead.
type ComposerLaunch struct {
	ReplyID string
	// Gen is the open generation the route read (Open) before it
	// acknowledged the submission: the launch is refused when the lead is on
	// another one by the time it is admitted.
	Gen uint64
	// Root, when set, is the worktree a user command's line was read for: the
	// launch is refused when the lead's bound worktree is another by then.
	Root string
	// Cwd, when set, is a worktree-fenced working directory inside Root.
	Cwd  string
	Line string
	// Window is the wait before conversion.
	Window time.Duration
	// OnConvert, when set (a call_user command run only), is called with the
	// job's id when the run converts to async, from the service's conversion
	// callback before its async receipt and before the job can owe its
	// completion notice, so the notice's enrichment already finds the id.
	// It must not block on the launch's caller and reports nothing back: a
	// failed publication is the hook's own to log and never refuses the
	// conversion receipt.
	OnConvert func(execID string)
}

// ComposerCompactionReader is an optional ComposerExecService reader of the
// lead's compaction count from the runner's resident memory; ok is false when
// the lead is not resident (parked or closed), which reads as outside any
// compaction window.
type ComposerCompactionReader interface {
	CompactionCount(replyID string) (count int, ok bool)
}

// ComposerWake is the outcome of a completion wake admission (the runner's
// AdmitCompletion outcomes).
type ComposerWake int

const (
	// ComposerWakeAccepted: the notice was admitted and wakes (or steers) the lead.
	ComposerWakeAccepted ComposerWake = iota
	// ComposerWakeDuplicate: the event id was admitted before; nothing more to do.
	ComposerWakeDuplicate
	// ComposerWakeSuppressed: the lead is closed or reopened since gen; the
	// notice is dropped for good.
	ComposerWakeSuppressed
	// ComposerWakeDeferred: the lead is handed off and may come back; try the
	// same event id again later.
	ComposerWakeDeferred
)

// ComposerWaker is an optional ComposerExecService seam that admits a
// call_user command run's completion as a trusted exec notice (eventID is
// daemon-minted, "exec:<execID>:alert-exit"), waking an idle or parked open
// lead of open generation gen once. A service without it leaves such a run on
// the passive receipt.
type ComposerWaker interface {
	Wake(replyID string, gen uint64, eventID, text string) (ComposerWake, error)
}

// ComposerJob is a composer run's job as the card and the receipt read it.
// Output is the whole retained combined output once the job ended (nil
// while it runs).
type ComposerJob struct {
	ExecID   string
	Gen      uint64
	State    string // running, exited, stopped, failed or lost
	ExitCode *int
	Signal   *int
	Error    string
	Command  string
	// Async: the job converted (or started) as an async job.
	Async     bool
	StartedAt int64
	EndedAt   int64
	// Written is the combined output's raw byte count; Start the offset the
	// retained Output begins at (nonzero once earlier output was evicted).
	Written int64
	Start   int64
	Output  []byte
}

// Terminal reports whether the job ended.
func (j ComposerJob) Terminal() bool { return j.State != "running" && j.State != "" }

// ComposerExecService is the dashboard's narrow dependency on the daemon's
// hosted exec jobs and the agent runner, bound by the command layer.
// Everything about owner, generation, worktree and environment comes from
// server-side runner state; none of it from the browser.
type ComposerExecService interface {
	// Open is the live authority check: the open generation of replyID when
	// it is an open hosted lead right now, an error otherwise. It reads
	// memory only; every private route asks it.
	Open(replyID string) (gen uint64, err error)
	// Root returns the open lead's bound worktree and generation from memory.
	Root(replyID string) (root string, gen uint64, err error)
	// Launch runs req.Line for lead req.ReplyID under that lead's own job
	// owner, bound worktree and environment, as the user's own one-use
	// approval, and waits through req.Window; drain ends the wait without
	// stopping the job (a daemon replacement). A job that converts hands its
	// id to the lead's pending input before it can owe a notice. The
	// returned job is empty when nothing was admitted.
	Launch(ctx context.Context, drain <-chan struct{}, req ComposerLaunch) (ComposerJob, error)
	// Job returns the lead's job execID (its output once ended), refusing
	// another owner's.
	Job(replyID, execID string) (ComposerJob, error)
	// Hand puts a receipt of job execID into the lead's pending input
	// under open generation gen, for its next accepted send; it starts no
	// turn.
	Hand(replyID string, gen uint64, execID, text string) error
}

// composerExec is the daemon's composer state: the bound service, the claims
// and the output files.
type composerExec struct {
	svc atomic.Pointer[ComposerExecService]

	mu   sync.Mutex
	subs map[string]*composerSub
	// order keeps each session's cards oldest first (composerKeepCards).
	order map[string][]string
	// fence is the replay fence: every submission id admitted, newest
	// composerFenceMax of them, independent of the cards. An id in it never
	// launches again in this daemon, whatever became of its card; an id it
	// does not hold (after a restart, or older than the bound) launches only
	// as a fresh submission, never as a retry.
	fence  map[string]struct{}
	fenceQ []composerFenceEntry
	// epoch names this daemon instance (random, issued at its start); seq
	// counts its admissions; horizon is the seq of the newest admission the
	// fence evicted. A page holds the token (epoch, seq) of the last response it
	// saw; a fresh submission carries it, and one whose epoch is another
	// daemon's, or whose seq precedes the horizon, may be a delayed copy of an
	// admission this daemon no longer remembers: it never launches (the user
	// sends again deliberately, with a new id and the token the refusal gives).
	epoch   string
	seq     uint64
	horizon uint64
	// closing: the daemon is stopping; no submission is admitted. It is set
	// under mu, the lock that also guards wg.Add, so Wait never races an Add.
	closing  bool
	initOnce sync.Once

	// wg counts the goroutines that run or finalize submissions and the
	// background loop; Close waits for them. loopOnce starts the loop; wake
	// asks it to settle active cards; kick asks it for a retention sweep.
	wg       sync.WaitGroup
	loopOnce sync.Once
	wake     chan struct{}
	kick     chan struct{}
	// settleEvery, sweepFirst and sweepEvery are the loop's periods; zero
	// takes the default.
	settleEvery, sweepFirst, sweepEvery time.Duration
}

// composerFenceEntry is one admitted submission in the replay fence, with the
// admission's sequence number.
type composerFenceEntry struct {
	key string
	seq uint64
}

// ensure initializes the composer's state once: channels, periods and the
// daemon-instance epoch. SetComposerExec runs it before it publishes the
// service, so nothing that reads the service meets uninitialized state.
func (c *composerExec) ensure() {
	c.initOnce.Do(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.wake, c.kick = make(chan struct{}, 1), make(chan struct{}, 1)
		for _, p := range []struct {
			v   *time.Duration
			def time.Duration
		}{{&c.settleEvery, composerSettleEvery}, {&c.sweepFirst, composerSweepFirst}, {&c.sweepEvery, composerSweepEvery}} {
			if *p.v <= 0 {
				*p.v = p.def
			}
		}
		var b [12]byte
		if _, err := rand.Read(b[:]); err != nil {
			// A clock-derived epoch still tells one daemon instance from the next.
			binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixNano()))
		}
		c.epoch = hex.EncodeToString(b[:])
		c.subs, c.order, c.fence = map[string]*composerSub{}, map[string][]string{}, map[string]struct{}{}
	})
}

// tokenLocked is the admission token a page carries: this daemon's epoch and
// the admission count it has seen. mu is held.
func (c *composerExec) tokenLocked() string { return fmt.Sprintf("%s.%d", c.epoch, c.seq) }

func (c *composerExec) token() string {
	c.ensure()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tokenLocked()
}

// daemonEpoch is this daemon instance's random epoch (fixed once ensure ran).
func (c *composerExec) daemonEpoch() string {
	c.ensure()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch
}

// currentLocked reports whether token still proves a fresh submission was made
// after the fence's horizon, by this daemon's own epoch, from a count it issued.
// mu is held.
func (c *composerExec) currentLocked(token string) bool {
	epoch, seq, ok := strings.Cut(token, ".")
	if !ok || epoch != c.epoch {
		return false
	}
	n, err := strconv.ParseUint(seq, 10, 64)
	// Only a count this daemon has issued: from the eviction horizon through the
	// current sequence. A future count was never handed out, so it proves nothing
	// and could outlive the fence entry of its own admission.
	return err == nil && n >= c.horizon && n <= c.seq
}

// SetComposerExec binds the service the composer route runs on; before it
// the route answers unavailable.
func (d *Daemon) SetComposerExec(svc ComposerExecService) {
	if svc == nil {
		d.composer.svc.Store(nil)
		return
	}
	c := &d.composer
	// State first, then the service: whatever sees the service sees the
	// initialized composer. The loop is registered, and the service published,
	// under the lock that closes admission (composerWait), so a Close that has
	// begun waiting never races the loop's registration and a closed daemon
	// publishes nothing.
	c.ensure()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return
	}
	c.loopOnce.Do(func() {
		c.wg.Add(1)
		go d.composerLoop()
	})
	c.svc.Store(&svc)
}

// composerWait stops admitting and waits for the composer's goroutines (Close,
// after d.stop). The flag is set under the lock that guards every wg.Add, so no
// Add follows the Wait.
func (d *Daemon) composerWait() {
	c := &d.composer
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	c.wg.Wait()
}

// composerSub is one claimed submission: the submission ID maps to exactly
// one job. Guarded by mu.
type composerSub struct {
	alertID string // nonempty only for a durable one-shot alert command
	mu      sync.Mutex
	reply   string
	id      string
	line    string
	created time.Time

	phase string // running, async, done, refused
	job   ComposerJob
	// err is a refusal or a failed start's reason.
	err string
	// finalizing: a goroutine is classifying the ended job (and writing its
	// output file) outside mu; finalized: the result was classified once.
	finalizing bool
	finalized  bool
	inline     string
	replaced   bool
	file       string // the output file's path once it exists
	fileAt     time.Time
	fileErr    string
	// handed: receipt delivery settled (a wake may have been suppressed).
	handed bool
	// wakeOwed is published only after finalize's first Wake returns. Only
	// the loop retries it, so admission attempts for a sub never overlap.
	wakeOwed    bool
	wakeReceipt string
	// gen is the open generation the submission was admitted under.
	gen uint64
	// slot is the user command a click ran (nil for a typed line): the line is
	// the definition of that revision exactly as it was displayed.
	slot *composerSlot
	// root is the worktree the slot's line was read for (empty for a typed
	// line): the launch refuses to run it in another.
	root string
	// cwd is the validated working directory inside root (empty for root).
	cwd string
}

// composerSlot names the user command revision and any one-off overrides a
// submission ran.
type composerSlot struct {
	source       string
	id, label    string
	revision     int64
	hasLine      bool
	lineOverride string
	hasCwd       bool
	cwdOverride  string
	// persist and the prompt override are an instance run's request to write
	// its line (and prompt) back to the template; persisted says the write
	// landed (written under the submission lock).
	persist        bool
	hasPrompt      bool
	promptOverride string
	persisted      bool
}

var composerSubmissionID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// composerCard is a submission's private projection for its page.
type composerCard struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	// SlotID and Label name the user command a click ran.
	SlotID string `json:"slot_id,omitempty"`
	Label  string `json:"label,omitempty"`
	// Persisted: the click asked to save its instance edits to the template
	// and the write landed (an additive member; older pages ignore it).
	Persisted bool `json:"persisted,omitempty"`
	// Phase is running, async (converted; still running or ended since),
	// done or refused.
	Phase       string `json:"phase"`
	ExecID      string `json:"exec_id,omitempty"`
	State       string `json:"state,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Signal      *int   `json:"signal,omitempty"`
	Error       string `json:"error,omitempty"`
	Async       bool   `json:"async,omitempty"`
	Output      string `json:"output,omitempty"`
	OutputBytes int64  `json:"output_bytes"`
	// Replaced: invalid UTF-8 bytes were decoded as U+FFFD.
	Replaced bool `json:"replaced,omitempty"`
	// File is the output file's path and FileURL its owner-checked route,
	// shown only once the file exists; FileError says why a large result
	// has none.
	File      string `json:"file,omitempty"`
	FileURL   string `json:"file_url,omitempty"`
	FileError string `json:"file_error,omitempty"`
	// Truncated is how many leading bytes the retention dropped.
	Truncated int64 `json:"truncated,omitempty"`
	// Unknown: this daemon cannot say what became of the submission (it
	// restarted, or forgot it); nothing was or will be run for it.
	Unknown bool `json:"unknown,omitempty"`
	// Token is the admission token the page keeps for its next fresh
	// submission (submit responses only; the list read carries it as well).
	Token     string `json:"token,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
	EndedAt   int64  `json:"ended_at,omitempty"`
}

func (s *composerSub) cardLocked() composerCard {
	c := composerCard{ID: s.id, Command: s.line, Phase: s.phase, Error: s.err, Async: s.job.Async, OutputBytes: s.job.Written}
	if s.slot != nil {
		c.SlotID, c.Label, c.Persisted = s.slot.id, s.slot.label, s.slot.persisted
	}
	c.ExecID, c.State, c.ExitCode, c.Signal = s.job.ExecID, s.job.State, s.job.ExitCode, s.job.Signal
	c.StartedAt, c.EndedAt = s.job.StartedAt, s.job.EndedAt
	if s.job.Error != "" && c.Error == "" {
		c.Error = s.job.Error
	}
	if s.finalized {
		c.Output, c.Replaced, c.File, c.FileError = s.inline, s.replaced, s.file, s.fileErr
		if s.file != "" {
			c.FileURL = "/s/" + s.reply + "/composer-exec/" + s.id + "/output"
		}
		c.Truncated = s.job.Start
	}
	return c
}

// composerRoute serves /s/<reply-id>/composer-exec and its children. It is
// localhost-only: the same gate as every write that carries execution
// authority (TrustedWrite), plus the daemon's own Origin for writes, and a
// non-cross-site fetch for reads. An unknown daemon route would fail closed
// in the client; this one never falls back to the message route.
func (d *Daemon) handleComposerExec(w http.ResponseWriter, r *http.Request, replyID, rest string) {
	svc, gen, write, ok := d.composerGate(w, r, replyID)
	if !ok {
		return
	}
	rest = strings.TrimPrefix(rest, "/")
	switch {
	case rest == "" && write:
		d.composerSubmit(w, r, svc, replyID, gen)
	case rest == "" && !write:
		d.composerList(w, replyID)
	case !write:
		id, tail, _ := strings.Cut(rest, "/")
		switch tail {
		case "":
			d.composerShow(w, replyID, id)
		case "output":
			d.composerOutput(w, r, replyID, id)
		default:
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

// composerGate is the gate every private command route passes (composer-exec
// and the user commands): localhost-only, the daemon's own Origin for writes,
// a non-cross-site fetch for reads, a hosted session, a bound service, and the
// live open-lead authority. It answers the refusal itself and returns ok false.
func (d *Daemon) composerGate(w http.ResponseWriter, r *http.Request, replyID string) (svc ComposerExecService, gen uint64, write, ok bool) {
	return d.composerGateMethod(w, r, replyID, false)
}

func (d *Daemon) composerGateMethod(w http.ResponseWriter, r *http.Request, replyID string, allowPut bool) (svc ComposerExecService, gen uint64, write, ok bool) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return nil, 0, false, false
	}
	write = r.Method == http.MethodPost || (allowPut && r.Method == http.MethodPut)
	if write && !own {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return nil, 0, false, false
	}
	if !write && (r.Method != http.MethodGet && r.Method != http.MethodHead || crossSiteFetch(r) || (r.Header.Get("Origin") != "" && !own)) {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, 0, false, false
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return nil, 0, false, false
	}
	s, found := d.index.Session(replyID)
	if !found || !s.Hosted {
		http.Error(w, "unknown session", http.StatusNotFound)
		return nil, 0, false, false
	}
	svcp := d.composer.svc.Load()
	if svcp == nil {
		http.Error(w, "dashboard commands are unavailable", http.StatusServiceUnavailable)
		return nil, 0, false, false
	}
	svc = *svcp
	// The live authority, for reads as for writes: a closed lead keeps its
	// registration (and its index flag), but its commands, results and files
	// are no longer served.
	gen, err := svc.Open(replyID)
	if err != nil {
		http.Error(w, "unknown session", http.StatusNotFound)
		return nil, 0, false, false
	}
	return svc, gen, write, true
}

// composerRequest is the composer-exec body: the raw first-character
// candidate text, its submission ID and the admission token the page last saw.
// A command carries nothing else: composerSubmit refuses any other field (an
// attachment of the regular composer, or one this daemon does not know).
type composerRequest struct {
	SubmissionID string `json:"submission_id"`
	Text         string `json:"text"`
	// Retry marks a resend of an attempt whose outcome the browser never
	// learned (it recorded the attempt before sending). A retry never starts
	// a command: it maps to the card of the one admission, or reports the
	// outcome unknown.
	Retry bool `json:"retry"`
	// Token is the admission token of the last response the page saw; a fresh
	// submission needs a current one (composerExec.currentLocked).
	Token string `json:"token"`
}

// composerLine applies the `!` grammar to a raw composer text: the first
// byte only (a leading space is an ordinary prompt), exactly one byte
// stripped, a payload that is not blank.
func composerLine(text string) (line string, status int, msg string) {
	if !strings.HasPrefix(text, "!") {
		return "", http.StatusBadRequest, "not a command: a command starts with ! as its first character"
	}
	line = text[1:]
	if strings.TrimSpace(line) == "" {
		return "", http.StatusBadRequest, "nothing to run after !"
	}
	if !utf8.ValidString(line) {
		return "", http.StatusBadRequest, "the command is not valid text"
	}
	return line, 0, ""
}

func (d *Daemon) composerSubmit(w http.ResponseWriter, r *http.Request, svc ComposerExecService, replyID string, gen uint64) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, composerBodyLimit+1))
	if err != nil || len(raw) > composerBodyLimit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req composerRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if strings.Contains(err.Error(), "unknown field") {
			// The regular composer's attachments (picks, chips, references,
			// images, notes ...) and anything else this route does not take:
			// the whole command is refused and the client keeps the draft.
			http.Error(w, "a command takes no attachments or other fields: remove them or send it as a message", http.StatusBadRequest)
			return
		}
		http.Error(w, "malformed request", http.StatusBadRequest)
		return
	}
	// One object and nothing after it: a second decode must meet the end of the
	// input (More only checks a container, so it passes trailing garbage).
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "malformed request", http.StatusBadRequest)
		return
	}
	if !composerSubmissionID.MatchString(req.SubmissionID) {
		http.Error(w, "a submission id is required", http.StatusBadRequest)
		return
	}
	line, status, msg := composerLine(req.Text)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	sub, admission := d.composerAdmit(replyID, req.SubmissionID, line, gen, req.Retry, req.Token)
	d.composerAnswer(w, svc, sub, admission, req.SubmissionID, line, nil)
}

// composerAnswer writes the answer to an admitted (or refused) submission, for
// a typed line and a user command's click alike: slot is nil for a typed line,
// else the command revision the click named.
func (d *Daemon) composerAnswer(w http.ResponseWriter, svc ComposerExecService, sub *composerSub, admission composerAdmission, submissionID, line string, slot *composerSlot) {
	w.Header().Set("Cache-Control", "no-store")
	token := d.composer.token()
	switch admission {
	case composerFresh:
		// The run happens after the acknowledgement, under the daemon's own
		// lifetime (composerAdmit counted it): closing the tab does not cancel a
		// submitted command. It carries the generation read at the route, not
		// whatever is open later.
		go func() {
			defer d.composer.wg.Done()
			d.composerRun(svc, sub)
			// A run that ended in its own goroutine never reaches the settle
			// tick; the card bound is applied as it ends, so an all-fast burst
			// trims without another request.
			d.composerTrimReply(sub.reply)
		}()
		sub.mu.Lock()
		card := sub.cardLocked()
		sub.mu.Unlock()
		card.Token = token
		writeJSON(w, http.StatusAccepted, card)
	case composerKnown:
		// A resend after a lost response, or a duplicate: the admission maps
		// to its one job.
		sub.mu.Lock()
		same := sub.line == line
		if slot != nil {
			// A click maps to its card by the exact scope, command revision,
			// and one-off overrides it named, not by the command's current text
			// (the command may have changed since).
			same = sub.slot != nil &&
				sub.slot.source == slot.source &&
				sub.slot.id == slot.id &&
				sub.slot.revision == slot.revision &&
				sub.slot.hasLine == slot.hasLine &&
				sub.slot.lineOverride == slot.lineOverride &&
				sub.slot.hasCwd == slot.hasCwd &&
				sub.slot.cwdOverride == slot.cwdOverride &&
				sub.slot.persist == slot.persist &&
				sub.slot.hasPrompt == slot.hasPrompt &&
				sub.slot.promptOverride == slot.promptOverride
		} else if sub.slot != nil {
			same = false
		}
		card := sub.cardLocked()
		sub.mu.Unlock()
		if !same {
			http.Error(w, "this submission id was used for another command", http.StatusConflict)
			return
		}
		card.Token = token
		writeJSON(w, http.StatusOK, card)
	case composerClosing:
		http.Error(w, "the daemon is stopping", http.StatusServiceUnavailable)
	default:
		// Not known to this daemon, or not provably fresh (a restart, a fence
		// that forgot the id, a page whose token predates either): nothing is
		// run; the card says so, carries the current token, and the user sends
		// again deliberately.
		card := composerCard{ID: submissionID, Command: line, Phase: "done", Unknown: true, Token: token}
		if slot != nil {
			card.SlotID, card.Label = slot.id, slot.label
		}
		writeJSON(w, http.StatusOK, card)
	}
}
