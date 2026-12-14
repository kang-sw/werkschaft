package wssplash

import "time"

const defaultCloseWaitTimeout = time.Second

type closeFallbackOps struct {
	markClosed  func() (already bool, active bool)
	signalWake  func() bool
	postClose   func() bool
	done        <-chan struct{}
	waitTimeout time.Duration
	newTimer    TimerFactory
	onTimeout   func()
}

// closeWithFallback marks a UI handle closed, wakes the UI thread via both a
// reliable kernel/channel wake and the Win32 close message, and waits for done
// up to waitTimeout so a failed PostMessageW or wedged UI thread can never hang
// helper exit indefinitely.
func closeWithFallback(ops closeFallbackOps) (timedOut bool) {
	if ops.markClosed != nil {
		already, active := ops.markClosed()
		if !already && active {
			if ops.signalWake != nil {
				_ = ops.signalWake()
			}
			if ops.postClose != nil {
				_ = ops.postClose()
			}
		}
	}
	if ops.done == nil {
		return false
	}
	select {
	case <-ops.done:
		return false
	default:
	}
	timeout := ops.waitTimeout
	if timeout <= 0 {
		timeout = defaultCloseWaitTimeout
	}
	newTimer := ops.newTimer
	if newTimer == nil {
		newTimer = defaultNewTimer
	}
	timer := newTimer(timeout)
	defer timer.Stop()
	select {
	case <-ops.done:
		return false
	case <-timer.C():
		if ops.onTimeout != nil {
			ops.onTimeout()
		}
		return true
	}
}
