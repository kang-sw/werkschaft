package wssplash

import (
	"bufio"
	"io"
	"time"
)

// Timer is the minimal timer interface used by RunController so tests can
// inject deterministic fake timers without wall-clock sleeps.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

// TimerFactory constructs a Timer that fires after d.
type TimerFactory func(time.Duration) Timer

// Session creates the presentation surface once the grace period elapses.
type Session interface {
	Start(initial Event) (SessionHandle, error)
}

// SessionHandle updates and closes an active splash presentation surface.
type SessionHandle interface {
	Update(ev Event)
	Close()
}

// ControllerOptions configures RunController.
type ControllerOptions struct {
	Grace    time.Duration
	NewTimer TimerFactory
	Session  Session
	// CanShow, when non-nil, is re-evaluated right after Grace elapses and
	// before calling Session.Start so a secure-desktop switch or session change
	// during the grace delay suppresses the window.
	CanShow func() bool
}

type stdTimer struct {
	t *time.Timer
}

func (s stdTimer) C() <-chan time.Time { return s.t.C }
func (s stdTimer) Stop() bool          { return s.t.Stop() }

func defaultNewTimer(d time.Duration) Timer {
	return stdTimer{t: time.NewTimer(d)}
}

// RunController drives the splash lifecycle from newline-delimited stage events
// read from r.
//
// During Phase A (Grace), it records the latest non-ready stage without calling
// Session.Start. If StageReady or EOF arrives before Grace elapses, it returns
// nil without showing a window.
//
// During Phase B (Active), once Grace fires (or immediately when Grace <= 0 and
// the stream is not already at StageReady or EOF), it starts the session with
// the latest stage, forwards subsequent non-ready events to Update, and closes
// the handle on StageReady or EOF. Session.Start errors fail open.
func RunController(r io.Reader, opts ControllerOptions) error {
	if r == nil || opts.Session == nil {
		return nil
	}

	events := make(chan Event)
	done := make(chan struct{})
	defer close(done)

	go func() {
		defer close(events)
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			ev, err := DecodeEvent(scanner.Bytes())
			if err != nil {
				continue
			}
			select {
			case events <- ev:
			case <-done:
				return
			}
		}
	}()

	var latest Event
	if opts.Grace > 0 {
		newTimer := opts.NewTimer
		if newTimer == nil {
			newTimer = defaultNewTimer
		}
		timer := newTimer(opts.Grace)
		timerCh := timer.C()
		graceElapsed := false
		for !graceElapsed {
			select {
			case ev, ok := <-events:
				if !ok {
					timer.Stop()
					return nil
				}
				if ev.Stage == StageReady {
					timer.Stop()
					return nil
				}
				latest = ev
			case <-timerCh:
				timer.Stop()
				graceElapsed = true
			}
		}
	}

	// Drain any already-ready event or EOF before constructing the window.
	for draining := true; draining; {
		select {
		case ev, ok := <-events:
			if !ok || ev.Stage == StageReady {
				return nil
			}
			latest = ev
		default:
			draining = false
		}
	}

	if opts.CanShow != nil && !opts.CanShow() {
		return nil
	}

	handle, err := opts.Session.Start(latest)
	if err != nil || handle == nil {
		return nil
	}
	defer handle.Close()

	for ev := range events {
		if ev.Stage == StageReady {
			return nil
		}
		handle.Update(ev)
	}
	return nil
}
