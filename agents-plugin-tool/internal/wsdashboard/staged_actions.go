package wsdashboard

import (
	"fmt"
	"sync"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// StagedActionSource replays the board changes a session's delivered messages
// left in the staged-action journal (wsinbox.HasStagedActions). It must tolerate
// a call with nothing to replay.
type StagedActionSource interface {
	ReplayStagedActions(reg Registration) error
}

// stagedReplays runs one replay for each indexed session of this daemon's life:
// it finishes what a crash cut off, for sessions without a runner too. Later
// deliveries replay on their own, and a board that opens replays first.
type stagedReplays struct {
	mu     sync.Mutex
	seen   map[string]bool // indexed sessions already looked at
	closed bool
	wg     sync.WaitGroup
}

func (r *stagedReplays) begin(replyID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.seen[replyID] {
		return false
	}
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	r.seen[replyID] = true
	r.wg.Add(1)
	return true
}

func (r *stagedReplays) forget(replyID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.seen, replyID)
}

// close refuses new replays and waits for the running ones.
func (r *stagedReplays) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wg.Wait()
}

// scheduleStagedReplay looks once for accepted actions of reg's session and
// replays them off the caller, which is an index hook and holds no inbox lock.
// It never retries and leaves prepared markers alone: their messages may still
// be on their way to the harness.
func (d *Daemon) scheduleStagedReplay(reg Registration) {
	source, ok := d.source.(StagedActionSource)
	if !ok || reg.Agent || !d.stagedReplays.begin(reg.ReplyID) {
		return
	}
	if !wsinbox.HasStagedActions(sessionInbox(d.dir, reg.ReplyID)) {
		d.stagedReplays.wg.Done()
		return
	}
	go func() {
		defer d.stagedReplays.wg.Done()
		if err := source.ReplayStagedActions(reg); err != nil {
			fmt.Fprintf(d.log, "dashboard: replay staged actions of %s: %v\n", reg.ReplyID, err)
		}
	}()
}
