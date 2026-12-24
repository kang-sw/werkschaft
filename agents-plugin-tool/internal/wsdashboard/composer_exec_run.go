package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/execjob"
)

// composerAdmission is how a submission id met the daemon.
type composerAdmission int

const (
	// composerFresh: admitted now; its command runs.
	composerFresh composerAdmission = iota
	// composerKnown: an earlier admission's card is returned.
	composerKnown
	// composerUnknown: the id cannot be admitted again and has no card (a
	// retry of an unknown attempt, or an id the fence holds whose card was
	// evicted).
	composerUnknown
	// composerClosing: the daemon is stopping; nothing is admitted.
	composerClosing
	// composerRefused: the slot's resolve declined at the admission point (the
	// command changed or was withdrawn); nothing was claimed.
	composerRefused
)

// composerAdmit admits submission id of session replyID for line under open
// generation gen. Fresh and retry differ: only a fresh submission, whose id
// neither a card nor the replay fence holds and whose token proves it was made
// after everything this daemon forgot (its epoch, and a sequence at or after
// the fence's horizon), is admitted and runs. A retry maps to its card, or
// reports the outcome unknown, and never launches; so does a request this
// daemon cannot tell from a delayed copy of a forgotten admission (an
// unchanged original request after a restart or after the fence evicted its
// id). An admitted submission is counted in the wait group under the same lock
// that closes admission, so shutdown never waits past a request it accepted.
func (d *Daemon) composerAdmit(replyID, id, line string, gen uint64, retry bool, token string) (*composerSub, composerAdmission) {
	return d.composerAdmitSlot(replyID, id, line, gen, retry, token, nil, nil)
}

// composerAdmitSlot is composerAdmit for a click on a user command: slot names
// the command revision whose line is being run (nil for a typed line). resolve,
// when set, reads the registry for the displayed revision and returns the line
// (and the worktree it was read for), or false to refuse. That registry read is
// the ordering point against a withdrawal or replacement: one published in the
// registry before the read refuses the click and claims nothing; one published
// after it follows the click, which runs the line the user saw. Admission holds its lock across
// the read and the claim, which does not exclude registry writers; it makes a
// second request with the same id wait for the first and get the first one's
// card instead of its own refusal.
func (d *Daemon) composerAdmitSlot(replyID, id, line string, gen uint64, retry bool, token string, slot *composerSlot, resolve func() (line, root, cwd string, ok bool)) (*composerSub, composerAdmission) {
	key := replyID + "\x00" + id
	c := &d.composer
	c.ensure()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return nil, composerClosing
	}
	if sub, ok := c.subs[key]; ok {
		return sub, composerKnown
	}
	if _, ok := c.fence[key]; ok || retry || !c.currentLocked(token) {
		return nil, composerUnknown
	}
	var root, cwd string
	if resolve != nil {
		var ok bool
		if line, root, cwd, ok = resolve(); !ok {
			return nil, composerRefused
		}
	}
	c.seq++
	c.fence[key] = struct{}{}
	c.fenceQ = append(c.fenceQ, composerFenceEntry{key, c.seq})
	if len(c.fenceQ) > composerFenceMax {
		delete(c.fence, c.fenceQ[0].key)
		c.horizon = c.fenceQ[0].seq
		c.fenceQ = c.fenceQ[1:]
	}
	c.wg.Add(1)
	sub := &composerSub{reply: replyID, id: id, line: line, created: time.Now(), phase: "running", gen: gen, slot: slot, root: root, cwd: cwd}
	c.subs[key] = sub
	c.order[replyID] = append(c.order[replyID], key)
	// Keep the newest cards; the fence outlives the card.
	c.trimLocked(replyID)
	return sub, composerFresh
}

// trimLocked drops the oldest finished cards of replyID over the bound; an
// unfinished card is never dropped, and one still active does not hold the
// finished ones behind it. mu is held.
func (c *composerExec) trimLocked(replyID string) {
	for len(c.order[replyID]) > composerKeepCards {
		drop := -1
		for i, key := range c.order[replyID][:len(c.order[replyID])-composerKeepCards] {
			old := c.subs[key]
			old.mu.Lock()
			active := old.phase == "running" || old.finalizing || (old.phase == "async" && !old.finalized)
			old.mu.Unlock()
			if !active {
				drop = i
				break
			}
		}
		if drop < 0 {
			return
		}
		delete(c.subs, c.order[replyID][drop])
		c.order[replyID] = append(c.order[replyID][:drop:drop], c.order[replyID][drop+1:]...)
	}
}

// composerTrimReply applies the card bound to one session.
func (d *Daemon) composerTrimReply(replyID string) {
	c := &d.composer
	c.mu.Lock()
	defer c.mu.Unlock()
	c.trimLocked(replyID)
}

// composerTrim applies the card bound to every session: what a burst of
// conversions left over it once its cards finished.
func (d *Daemon) composerTrim() {
	c := &d.composer
	c.mu.Lock()
	defer c.mu.Unlock()
	for replyID := range c.order {
		c.trimLocked(replyID)
	}
}

// composerPeek reports the card of submission id, and whether the replay fence
// holds an id that has no card (an admitted submission whose card was evicted).
func (d *Daemon) composerPeek(replyID, id string) (sub *composerSub, fenced bool) {
	c := &d.composer
	c.ensure()
	c.mu.Lock()
	defer c.mu.Unlock()
	key := replyID + "\x00" + id
	if sub = c.subs[key]; sub != nil {
		return sub, false
	}
	_, fenced = c.fence[key]
	return nil, fenced
}

func (d *Daemon) composerFind(replyID, id string) *composerSub {
	c := &d.composer
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.subs[replyID+"\x00"+id]
}

// composerRun launches the admitted submission and settles its card; a run
// that ended inside the window is classified and handed to the lead. A run
// that converted is the ordinary exec notice's from then on: its card settles
// in the background and the dashboard hands nothing more, whatever state the
// job reached since.
func (d *Daemon) composerRun(svc ComposerExecService, sub *composerSub) {
	req := ComposerLaunch{ReplyID: sub.reply, Gen: sub.gen, Root: sub.root, Cwd: sub.cwd, Line: sub.line, Window: ComposerWindow}
	if sub.alertID != "" {
		req.OnConvert = func(execID string) { d.alertCommandConverted(sub.alertID, execID) }
	}
	job, err := svc.Launch(context.Background(), d.stop, req)
	sub.mu.Lock()
	if job.ExecID == "" {
		sub.phase, sub.err = "refused", composerErrorText(err)
		sub.mu.Unlock()
		d.alertCommandRefused(sub, err)
		return
	}
	sub.job = job
	if err != nil {
		sub.err = composerErrorText(err)
	}
	if job.Async || !job.Terminal() {
		sub.phase, sub.job.Async = "async", true
		sub.job.Output = nil
		d.alertCommandJob(sub, job)
		sub.mu.Unlock()
		select {
		case d.composer.wake <- struct{}{}:
		default:
		}
		return
	}
	sub.finalizing = true
	sub.mu.Unlock()
	// This is the submission's own goroutine; polls of the card do not wait
	// for the file write (the card reads as running until it lands).
	d.composerFinalize(sub, job, true, svc)
}

func composerErrorText(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimPrefix(err.Error(), "exec: ")
}

// composerFileHook, when set, sees every file operation the composer makes
// by name (a test seam: the interactive paths must show none, the
// finalization and the sweep exactly the ones documented).
var composerFileHook atomic.Pointer[func(op string)]

func composerFileOp(op string) {
	if p := composerFileHook.Load(); p != nil {
		(*p)(op)
	}
}

// composerText is output bytes as the card, the receipt and the file show
// them: UTF-8 text, each invalid byte as U+FFFD (the exec reply's decoding)
// and each NUL byte as U+2400, so a harness's text reader (it refuses a file
// with a NUL in its head as binary) takes the artifact. replaced reports any
// substitution.
func composerText(b []byte) (string, bool) {
	text, replaced := execjob.DecodeText(b)
	if strings.IndexByte(text, 0) >= 0 {
		text, replaced = strings.ReplaceAll(text, "\x00", "\u2400"), true
	}
	return text, replaced
}

// composerArtifactBytes is what composerText will make of raw, in bytes: a
// valid rune its own width, an invalid byte or a NUL three.
func composerArtifactBytes(raw []byte) int {
	n := 0
	for len(raw) > 0 {
		r, size := utf8.DecodeRune(raw)
		switch {
		case r == utf8.RuneError && size == 1, r == 0:
			n += 3
		default:
			n += size
		}
		raw = raw[size:]
	}
	return n
}

// composerFileWindow is the newest part of raw whose artifact text fits max
// bytes (so the file stays within the cap after the substitutions), cut on a
// rune boundary, and how many leading raw bytes it dropped.
func composerFileWindow(raw []byte, max int) ([]byte, int) {
	size := composerArtifactBytes(raw)
	i := 0
	for size > max && i < len(raw) {
		r, n := utf8.DecodeRune(raw[i:])
		w := n
		if (r == utf8.RuneError && n == 1) || r == 0 {
			w = 3
		}
		size -= w
		i += n
	}
	return raw[i:], i
}

// ComposerArtifact is the output file's content for raw combined output: the
// newest range of raw whose text fits the per-file cap, as composerText shows
// it, with how many leading raw bytes it dropped and whether any byte was
// substituted. Exported so the harness-side reader's limits can be checked
// against the real representation.
func ComposerArtifact(raw []byte) (text []byte, dropped int, replaced bool) {
	window, dropped := composerFileWindow(raw, composerFileMax)
	s, replaced := composerText(window)
	return []byte(s), dropped, replaced
}

// composerFinalize classifies an ended job's retained output once: 4096 raw
// combined bytes or fewer inline, more as a private file. The file write runs
// here, with no lock held, so a card poll or another submission never waits
// on it; the result is then applied under sub.mu, and the whole snapshot is
// dropped (the hosted ring is the one retained copy). hand sends the receipt
// to the lead (a run that ended inside its window; a converted job's end is
// the ordinary exec notice's). sub.finalizing was set by the caller.
func (d *Daemon) composerFinalize(sub *composerSub, job ComposerJob, hand bool, svc ComposerExecService) {
	var inline, file, fileErr string
	var replaced bool
	var fileAt time.Time
	start := job.Start
	// The count is the raw combined bytes the job wrote, never a decoded or
	// tail length.
	if job.Written > 0 && len(job.Output) == 0 {
		// The retained output could not be read back: no empty file stands in
		// for it.
		fileErr = "the output is no longer retained"
	} else if job.Written <= ComposerInlineMax {
		inline, replaced = composerText(job.Output)
	} else {
		// The file holds the newest raw range whose text fits the cap; Start
		// says how many leading bytes of the output it lacks.
		text, dropped, rep := ComposerArtifact(job.Output)
		start += int64(dropped)
		replaced = rep
		path, err := d.composerWriteFile(sub.reply, sub.id, text)
		fileAt = time.Now()
		if err != nil {
			fileErr = "the output file could not be written: " + err.Error()
			// The card still shows the tail, as the exec result does.
			tail := job.Output
			if len(tail) > ComposerInlineMax {
				tail = tail[len(tail)-ComposerInlineMax:]
			}
			inline, _ = composerText(tail)
		} else {
			file = path
			// Retention is the background loop's: this write only asks.
			select {
			case d.composer.kick <- struct{}{}:
			default:
			}
		}
	}
	sub.mu.Lock()
	if sub.finalized {
		sub.mu.Unlock()
		return
	}
	async := sub.job.Async
	sub.job = job
	sub.job.Async, sub.job.Start, sub.job.Output = async, start, nil
	sub.inline, sub.replaced, sub.file, sub.fileErr = inline, replaced, file, fileErr
	if file != "" {
		sub.fileAt = fileAt
	}
	sub.phase, sub.finalized, sub.finalizing = "done", true, false
	receipt, doHand := "", hand && !sub.handed
	if doHand {
		receipt = composerReceipt(sub)
	}
	execID, gen := sub.job.ExecID, sub.gen
	sub.mu.Unlock()
	d.alertCommandJob(sub, job)
	if !doHand {
		return
	}
	if waker, ok := svc.(ComposerWaker); ok && sub.alertID != "" {
		owed := d.composerAlertWake(waker, sub, execID, receipt)
		sub.mu.Lock()
		sub.wakeOwed, sub.wakeReceipt, sub.handed = owed, receipt, !owed
		sub.mu.Unlock()
		if owed {
			select {
			case d.composer.wake <- struct{}{}:
			default:
			}
		}
		return
	}
	if err := svc.Hand(sub.reply, gen, execID, receipt); err != nil {
		fmt.Fprintf(d.log, "dashboard: composer result for %s not handed: %v\n", sub.reply, err)
		return
	}
	sub.mu.Lock()
	sub.handed = true
	sub.mu.Unlock()
}

// composerAlertWake attempts admission outside sub.mu. Rebuild the nudge on
// every attempt because compaction or residency can change while deferred.
func (d *Daemon) composerAlertWake(waker ComposerWaker, sub *composerSub, execID, receipt string) bool {
	outcome, err := waker.Wake(sub.reply, sub.gen, "exec:"+execID+":alert-exit", d.alertWakeText(sub.alertID, receipt))
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: composer result for %s not woken: %v\n", sub.reply, err)
		return true
	}
	return outcome == ComposerWakeDeferred
}

// composerReceipt is the text the lead's next turn carries for a finished
// composer run: the command, how it ended, and its output inline or as a
// file path.
func composerReceipt(sub *composerSub) string {
	job := sub.job
	var b strings.Builder
	fmt.Fprintf(&b, "[user ran from the dashboard] exec_id %s %s", job.ExecID, composerEnd(job))
	if job.StartedAt > 0 && job.EndedAt >= job.StartedAt {
		fmt.Fprintf(&b, " after %s", (time.Duration(job.EndedAt-job.StartedAt) * time.Millisecond).Round(100*time.Millisecond))
	}
	b.WriteString(".\ncommand: " + composerCut(sub.line, composerReceiptCommand) + "\n")
	switch {
	case sub.file != "":
		fmt.Fprintf(&b, "output (%d bytes) is in the file: %s\n", job.Written, sub.file)
		// How to read it: fs.read counts lines (offset and limit) and cuts a line
		// at 512 bytes, so a file of long or single lines is read by byte range
		// through the exec shell instead.
		b.WriteString("read it with the ws fs read tool (offset and limit count lines; a line over 512 bytes is cut), or for long or single-line output by byte range through exec: head -c N FILE, tail -c N FILE, or tail -c +START FILE.\n")
		if job.Start > 0 {
			fmt.Fprintf(&b, "the file starts at byte %d of the output; earlier bytes were not retained.\n", job.Start)
		}
		if sub.replaced {
			b.WriteString("the file is UTF-8 text: invalid bytes appear as U+FFFD and NUL bytes as U+2400.\n")
		}
	case sub.fileErr != "":
		fmt.Fprintf(&b, "%s; output tail (%d bytes of %d):\n%s\n", sub.fileErr, len(sub.inline), job.Written, sub.inline)
	case job.Written == 0:
		b.WriteString("no output.\n")
	default:
		fmt.Fprintf(&b, "output:\n%s", sub.inline)
		if !strings.HasSuffix(sub.inline, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// composerCut is text cut to max bytes on a rune boundary, marked.
func composerCut(text string, max int) string {
	if len(text) <= max {
		return text
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return fmt.Sprintf("%s …[command cut at %d of %d bytes]", text[:cut], cut, len(text))
}

// ComposerAsyncReceipt is the receipt of a composer run that converted to
// async: the job's id only (its completion arrives as the ordinary exec
// notice, which carries the command).
func ComposerAsyncReceipt(execID string) string {
	return fmt.Sprintf("[user ran from the dashboard] exec_id %s ran past %s and continues as an async job; its completion arrives as a message (exec.tail exec_id %s reads its output).", execID, ComposerWindow, execID)
}

func composerEnd(job ComposerJob) string {
	switch job.State {
	case "stopped":
		return "was stopped"
	case "failed":
		return "failed to start: " + job.Error
	case "lost":
		return "was lost: " + job.Error
	}
	switch {
	case job.ExitCode != nil:
		return fmt.Sprintf("exited with code %d", *job.ExitCode)
	case job.Signal != nil:
		return fmt.Sprintf("was ended by signal %d", *job.Signal)
	}
	return "ended"
}

// composerSettle brings every active converted submission's card up to date
// from its job and finalizes the ones that ended, whether or not a page
// polls; a job its service no longer knows (pruned) retires its card as
// finished. It also retries owed alert wakes, keeping the timer active until
// admission settles or the card is trimmed. Memory reads only
// (the file write of a finalization runs on its own goroutine).
func (d *Daemon) composerSettle() bool {
	svcp := d.composer.svc.Load()
	if svcp == nil {
		return false
	}
	svc := *svcp
	c := &d.composer
	c.mu.Lock()
	var active []*composerSub
	for _, subs := range c.order {
		for _, key := range subs {
			active = append(active, c.subs[key])
		}
	}
	c.mu.Unlock()
	more := false
	for _, sub := range active {
		sub.mu.Lock()
		skip := sub.phase != "async" || sub.finalized || sub.finalizing || sub.job.ExecID == ""
		reply, execID := sub.reply, sub.job.ExecID
		owed, receipt := sub.wakeOwed, sub.wakeReceipt
		sub.mu.Unlock()
		if owed {
			if waker, ok := svc.(ComposerWaker); ok {
				owed = d.composerAlertWake(waker, sub, execID, receipt)
				sub.mu.Lock()
				sub.wakeOwed, sub.handed = owed, !owed
				sub.mu.Unlock()
			}
			more = more || owed
		}
		if skip {
			sub.mu.Lock()
			more = more || sub.phase == "running" || sub.finalizing
			sub.mu.Unlock()
			continue
		}
		job, err := svc.Job(reply, execID)
		sub.mu.Lock()
		switch {
		case sub.finalized || sub.finalizing:
		case err != nil:
			// Pruned or no longer ours: the card ends here, unfinalized
			// output and all (nothing is left to read it from).
			sub.err = "the job is no longer queryable: " + composerErrorText(err)
			sub.phase, sub.finalized = "done", true
			d.alertCommandJob(sub, ComposerJob{ExecID: execID, State: "lost", Error: sub.err})
		case !job.Terminal():
			job.Async = true
			sub.job = job
			more = true
		default:
			job.Async = true
			sub.finalizing = true
			c.wg.Add(1)
			go func() {
				defer c.wg.Done()
				d.composerFinalize(sub, job, false, svc)
			}()
			more = true
		}
		sub.mu.Unlock()
	}
	return more
}

// composerShow and composerList answer from memory only: the background loop
// keeps the cards current, so a page poll never queries a job, writes or
// reads a file.
func (d *Daemon) composerShow(w http.ResponseWriter, replyID, id string) {
	sub := d.composerFind(replyID, id)
	if sub == nil {
		// Unknown to this daemon (a restart, or an id it never saw): the
		// card says so and nothing re-runs.
		http.Error(w, "unknown submission", http.StatusNotFound)
		return
	}
	sub.mu.Lock()
	card := sub.cardLocked()
	sub.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, card)
}

func (d *Daemon) composerList(w http.ResponseWriter, replyID string) {
	c := &d.composer
	c.mu.Lock()
	var subs []*composerSub
	for _, key := range c.order[replyID] {
		subs = append(subs, c.subs[key])
	}
	token := c.tokenLocked()
	c.mu.Unlock()
	cards := make([]composerCard, 0, len(subs))
	for _, sub := range subs {
		sub.mu.Lock()
		cards = append(cards, sub.cardLocked())
		sub.mu.Unlock()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"cards": cards, "token": token})
}

// composerOutput serves a submission's output file. The submission ID is the
// key; the browser never names a path, and a claim of another session is not
// found.
func (d *Daemon) composerOutput(w http.ResponseWriter, r *http.Request, replyID, id string) {
	sub := d.composerFind(replyID, id)
	if sub == nil {
		http.Error(w, "unknown submission", http.StatusNotFound)
		return
	}
	sub.mu.Lock()
	path := sub.file
	sub.mu.Unlock()
	if path == "" {
		http.Error(w, "no output file", http.StatusNotFound)
		return
	}
	composerFileOp("open")
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "the output file is gone (retention removed it)", http.StatusGone)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", "inline")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, f)
}

// composerFilePath is the output file of a submission: derived from the
// session and submission ids, never from browser input.
func (d *Daemon) composerFilePath(replyID, id string) string {
	sum := sha256.Sum256([]byte(replyID + "\x00" + id))
	return filepath.Join(d.dir, composerOutputDir, hex.EncodeToString(sum[:12])+".out")
}

// composerWriteFile writes data as the submission's output file, atomically.
// It runs on the finalizing goroutine, off the page and send paths; the
// retention is the background loop's.
func (d *Daemon) composerWriteFile(replyID, id string, data []byte) (string, error) {
	path := d.composerFilePath(replyID, id)
	dir := filepath.Dir(path)
	composerFileOp("mkdir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	composerFileOp("createtemp")
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	composerFileOp("write")
	_, werr := tmp.Write(data)
	composerFileOp("close")
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	composerFileOp("chmod")
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	composerFileOp("rename")
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return path, nil
}

// composerLoop is the composer's one background goroutine: it settles active
// converted cards, and it runs the output files' retention (at start, on a
// period, and when a write asks), so neither depends on a page being open
// and both stay off the card, acknowledgement and send paths. It idles with
// no timer running while no card is active.
func (d *Daemon) composerLoop() {
	c := &d.composer
	defer c.wg.Done()
	sweep := time.NewTimer(c.sweepFirst)
	defer sweep.Stop()
	settle := time.NewTimer(time.Hour)
	settle.Stop()
	defer settle.Stop()
	// armed: the settle timer runs. A wake arms it only when it is not armed,
	// so a stream of conversions never postpones a tick already due.
	armed := false
	for {
		select {
		case <-d.stop:
			return
		case <-c.wake:
			if !armed {
				settle.Reset(c.settleEvery)
				armed = true
			}
		case <-settle.C:
			armed = false
			more := d.composerSettle()
			// What a burst left over the card bound goes once its cards ended.
			d.composerTrim()
			if more {
				settle.Reset(c.settleEvery)
				armed = true
			}
		case <-c.kick:
			d.composerSweep()
		case <-sweep.C:
			d.composerSweep()
			sweep.Reset(c.sweepEvery)
		}
	}
}

// composerSweep applies the retention to the output directory and publishes
// the absence of every file a card still shows that is no longer there
// (removed by the retention, or by anyone else), so the card stops offering
// it. Only the loop calls it, so two sweeps never race.
func (d *Daemon) composerSweep() {
	dir := filepath.Join(d.dir, composerOutputDir)
	scanned := time.Now()
	present, ok := composerPruneWith(dir, scanned, os.Remove, func(path string, err error) {
		fmt.Fprintf(d.log, "dashboard: composer output %s not removed: %v\n", filepath.Base(path), err)
	})
	if !ok {
		return
	}
	c := &d.composer
	c.mu.Lock()
	var subs []*composerSub
	for _, sub := range c.subs {
		subs = append(subs, sub)
	}
	c.mu.Unlock()
	for _, sub := range subs {
		sub.mu.Lock()
		// A file written after the scan began is not judged by it.
		if sub.file != "" && sub.fileAt.Before(scanned) {
			if _, ok := present[filepath.Base(sub.file)]; !ok {
				sub.file, sub.fileErr = "", "the output file was removed (retention keeps 7 days and 100 MiB)"
			}
		}
		sub.mu.Unlock()
	}
}

// composerPruneMu serializes retention sweeps: two sweeps never both count and
// remove the same files.
var composerPruneMu sync.Mutex

// composerRemoved reports whether a removal that returned err left the file
// gone: it succeeded, the file was already absent (a lost race with another
// remover), or on Windows it is delete-pending (the name goes when an open
// handle closes). Every other error, access denied and a sharing violation
// included, means the file is still there: its size stays counted and its card
// keeps its link.
func composerRemoved(err error) bool {
	return err == nil || errors.Is(err, os.ErrNotExist) || composerDeletePending(err)
}

// composerPrune deletes whole output files: those older than the age bound,
// then the oldest until the total fits. It returns the names that remain. A
// file that is already gone, or delete-pending, counts as removed, never as
// still taking room; sweeps run one at a time.
func composerPrune(dir string, now time.Time) (map[string]struct{}, bool) {
	return composerPruneWith(dir, now, os.Remove, nil)
}

// composerPruneWith is composerPrune with the removal (a test seam) and a
// report of each removal failure, a file that stays, to fail.
func composerPruneWith(dir string, now time.Time, remove func(string) error, fail func(path string, err error)) (map[string]struct{}, bool) {
	composerPruneMu.Lock()
	defer composerPruneMu.Unlock()
	present := map[string]struct{}{}
	composerFileOp("readdir")
	entries, err := os.ReadDir(dir)
	if err != nil {
		// No directory yet holds no file; any other failure says nothing.
		return present, errors.Is(err, os.ErrNotExist)
	}
	type file struct {
		name string
		mod  time.Time
		size int64
	}
	var files []file
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".out") {
			continue
		}
		composerFileOp("stat")
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > composerFileAge {
			composerFileOp("remove")
			path := filepath.Join(dir, e.Name())
			rerr := remove(path)
			if composerRemoved(rerr) {
				continue
			}
			if fail != nil {
				fail(path, rerr)
			}
		}
		files = append(files, file{e.Name(), info.ModTime(), info.Size()})
		total += info.Size()
	}
	sort.Slice(files, func(a, b int) bool { return files[a].mod.Before(files[b].mod) })
	for i := range files {
		if total <= composerFilesTotal {
			break
		}
		composerFileOp("remove")
		path := filepath.Join(dir, files[i].name)
		rerr := remove(path)
		if composerRemoved(rerr) {
			total -= files[i].size
			files[i].size = -1
		} else if fail != nil {
			fail(path, rerr)
		}
	}
	for _, f := range files {
		if f.size >= 0 {
			present[f.name] = struct{}{}
		}
	}
	return present, true
}
