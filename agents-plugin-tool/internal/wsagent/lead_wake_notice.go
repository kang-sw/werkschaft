package wsagent

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// A hosted lead is woken by the first ordinary turn accepted since it last had
// no process. That turn can carry one model-only notice, and from then until
// the process is gone Runner.LeadWoken reports true, so a scheduler mails the
// lead only while no wakeup notice can still be due. A process start alone, a
// compaction or a harness command wakes nobody.

// LeadWakeNotice is what the turn that wakes a lead carries in its
// <ws-ambient> block. An empty Text means nothing is due.
type LeadWakeNotice struct {
	Text string
	// Delivered records the delivery. It runs once, after the turn was
	// accepted and before the lead counts as woken.
	Delivered func(now time.Time) error
}

// leadWakeLimit bounds how long a turn waits for each of the notice's two
// calls, which may block on a store lock.
const leadWakeLimit = 2 * time.Second

var errLeadWakeLimit = errors.New("no answer within " + leadWakeLimit.String())

// LeadWoken reports whether id is a resident hosted lead that took an ordinary
// turn, or was rejoined with its live holder, since it last had no process.
//
// Lock-free like OwnsLive: callers hold store locks the loop may wait for.
func (r *Runner) LeadWoken(id string) bool {
	v, _ := r.liveOwners.Load(id)
	c, ok := v.(*conv)
	return ok && c != nil && !c.closedOrParked.Load() && c.leadWoken.Load()
}

// setLeadWoken marks the lead woken and reports the change. The caller holds no
// runner or conversation lock.
func (c *conv) setLeadWoken() {
	if !c.leadWoken.Swap(true) && c.r.opts.OnLeadWoken != nil {
		c.r.opts.OnLeadWoken(c.rec.ReplyID)
	}
}

// leadWakeRejoined marks a lead woken that entered its loop with a process:
// only reattach leaves one there. It runs in the loop, after the conversation
// is published, so what OnLeadWoken triggers already sees LeadWoken.
func (c *conv) leadWakeRejoined() {
	if c.rec.Lead && c.proc != nil {
		c.setLeadWoken()
	}
}

// expandsPlaybook reports whether the runner sends cmd as an ordinary turn
// carrying a playbook, instead of running it as the harness's own command.
func (c *conv) expandsPlaybook(cmd wsinbox.Command) bool {
	rec := c.record()
	return rec.Lead && slices.ContainsFunc(c.r.playbookCommands(rec.Backend), func(p wslive.SlashCommand) bool { return p.Name == cmd.Name })
}

// prepareLeadWake asks for the notice the turn about to be sent carries when
// that turn would wake the lead (cmd is nil for a message turn). A failed or
// late answer is logged and the turn goes without it. leadWakeSettled follows
// every call.
func (c *conv) prepareLeadWake(cmd *wsinbox.Command) {
	c.leadWake = LeadWakeNotice{}
	check := c.r.opts.LeadWakeNotice
	if check == nil || !c.rec.Lead || c.leadWoken.Load() || cmd != nil && !c.expandsPlaybook(*cmd) {
		return
	}
	id, now := c.rec.ReplyID, c.r.opts.Now()
	notice, err := leadWakeCall(c, func() (LeadWakeNotice, error) { return check(id, now) })
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: wake notice: %v\n", id, err)
		return
	}
	notice.Text = escapeLeadWake(strings.TrimSpace(notice.Text))
	c.leadWake = notice
}

// leadWakeSettled follows the send prepareLeadWake preceded. Only an accepted
// ordinary turn wakes the lead: its notice is recorded first and the lead
// counts as woken second, so no reader sees a woken lead whose delivered
// notice still looks due, unless recording it failed.
func (c *conv) leadWakeSettled(accepted bool) {
	notice := c.leadWake
	c.leadWake = LeadWakeNotice{}
	if !accepted || !c.rec.Lead {
		return
	}
	if notice.Text != "" && notice.Delivered != nil {
		now := c.r.opts.Now()
		if _, err := leadWakeCall(c, func() (struct{}, error) { return struct{}{}, notice.Delivered(now) }); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: wake notice receipt: %v\n", c.rec.ReplyID, err)
		}
	}
	c.setLeadWoken()
}

// leadWakeCall runs call off the loop and waits up to leadWakeLimit for it. A
// late answer is dropped, though the call itself still finishes.
func leadWakeCall[T any](c *conv, call func() (T, error)) (T, error) {
	type answer struct {
		value T
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		value, err := call()
		done <- answer{value, err}
	}()
	limit, stop := c.r.opts.Timer(leadWakeLimit)
	defer stop()
	select {
	case a := <-done:
		return a.value, a.err
	case <-limit:
		var none T
		return none, errLeadWakeLimit
	}
}

// leadWakeMarkup matches an angle bracket, or whole the self-closing snooze
// command a notice shows as an example. That element encloses nothing, so it
// stays readable wherever it stands, even inside a label.
var leadWakeMarkup = regexp.MustCompile(`<wb:snooze for="[0-9a-z]+"/>|[<>]`)

// escapeLeadWake keeps the user's words in a notice from opening or closing
// markup in the ambient block around it.
func escapeLeadWake(text string) string {
	return leadWakeMarkup.ReplaceAllStringFunc(text, func(m string) string {
		switch m {
		case "<":
			return "&lt;"
		case ">":
			return "&gt;"
		}
		return m
	})
}
