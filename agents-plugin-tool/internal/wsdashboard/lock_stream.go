package wsdashboard

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// A stream subscribes atomically with its cached summary read, so a change
// between send and select closes precisely the channel that select observes.
type lockStream struct {
	daemon    *Daemon
	localRail bool
	projector *wslockview.Projector
	next      <-chan struct{}
	sent      bool
	revision  uint64
}

func (d *Daemon) newLockStream(localRail bool) *lockStream {
	s := &lockStream{daemon: d, localRail: localRail}
	if localRail {
		if svc := d.LockService(); svc != nil {
			s.projector = svc.LockProjection()
		}
	}
	return s
}

func (s *lockStream) wake() <-chan struct{} { return s.next }

func (s *lockStream) send(sink streamSink) bool {
	if !s.localRail {
		return true
	}
	if s.projector == nil {
		if s.daemon == nil {
			return true
		}
		svc, svcWake := s.daemon.lockServiceWatch()
		if svc == nil {
			s.next = svcWake
			return true
		}
		p := svc.LockProjection()
		if p == nil {
			s.next = svcWake
			return true
		}
		s.projector = p
	}
	v, wake := s.projector.Watch()
	s.next = wake
	if s.sent && v.Revision == s.revision {
		return true
	}
	s.sent, s.revision = true, v.Revision
	data := fmt.Appendf(nil, `{"rev":%d,"held":%d,"live":%d,"queued":%d,"remote":%d}`, v.Revision, v.Held, v.Live, v.Queued, v.Remote)
	return sink.event("locks", data) == nil && sink.flush() == nil
}
