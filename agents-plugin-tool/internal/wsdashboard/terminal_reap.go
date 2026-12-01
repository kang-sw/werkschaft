package wsdashboard

import (
	"errors"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// A viewer gets this long to replay and write the final records. This bounds
// retention by a stalled socket without making healthy viewers wait a grace
// period. Holder shutdown uses Manager.Stop's existing bounded waits.
const terminalDrainWait = 2 * time.Second

// scheduleReap is also used for an exited child imported by the first scan.
// It never calls the holder on its reader goroutine. reaping stays set even
// after the bounded retry budget is exhausted, so replay and sync cannot
// accidentally create a periodic cleanup loop.
func (t *terminal) scheduleReap() {
	t.mu.Lock()
	if !t.exited || t.reaping || t.registry == nil {
		t.mu.Unlock()
		return
	}
	t.reaping = true
	t.mu.Unlock()
	go t.reap()
}

func (t *terminal) wakeReap() {
	select {
	case t.reapWake <- struct{}{}:
	default:
	}
}

// wroteExit runs only after the WebSocket writer successfully sent the
// sequenced exit, after all preceding output. Queuing exit alone is not enough:
// another viewer can still be waiting for the holder's replay.
func (t *terminal) wroteExit(v *termViewer) {
	t.mu.Lock()
	v.exitWritten = true
	t.mu.Unlock()
	t.wakeReap()
}

func (t *terminal) reap() {
	deadline := time.NewTimer(terminalDrainWait)
	defer deadline.Stop()
	expired := false
	for {
		t.mu.Lock()
		drained := true
		for v := range t.viewers {
			select {
			case <-v.gone:
				continue
			default:
			}
			if !v.exitWritten && !t.ended && !t.closing {
				drained = false
				if expired {
					v.drop()
				}
			}
		}
		if drained || expired {
			// Seal joins under the same lock as the drain check. A viewer cannot
			// join between deciding the stream is drained and stopping its ring.
			t.reaped = true
			t.mu.Unlock()
			break
		}
		t.mu.Unlock()
		select {
		case <-t.reapWake:
		case <-deadline.C:
			expired = true
		}
	}

	// Stop can fail transiently (e.g. exit persistence). Reuse its PID identity
	// guard and bound retries; neither viewer leave nor later sync touches disk.
	for attempt := 0; attempt < 3; attempt++ {
		if err := t.stop(); err == nil {
			t.end()
			t.registry.sync()
			return
		} else {
			fmt.Fprintf(t.registry.log, "dashboard: reap terminal %s (attempt %d): %v\n", t.id, attempt+1, err)
		}
		if attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
		}
	}
	t.end()
}

// stop single-flights explicit close and post-exit reap as well as replayed
// exits. Manager.opMu remains unchanged, including its launch serialization.
func (t *terminal) stop() error {
	t.stopMu.Lock()
	defer t.stopMu.Unlock()
	if t.stopped {
		return nil
	}
	err := t.host.Stop(t.id)
	if err == nil || errors.Is(err, wsholder.ErrUnknownHolder) {
		t.stopped = true
		return nil
	}
	return err
}
