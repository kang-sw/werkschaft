package wsdashboard

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// A stream subscribes atomically with its cached summary read, so a change
// between send and select closes precisely the channel that select observes.
type lockStream struct {
	projector *wslockview.Projector
	next      <-chan struct{}
	sent      bool
	revision  uint64
}

func (d *Daemon) newLockStream(localRail bool) *lockStream {
	s := &lockStream{}
	if localRail {
		if svc := d.LockService(); svc != nil {
			s.projector = svc.LockProjection()
		}
	}
	return s
}

func (s *lockStream) wake() <-chan struct{} { return s.next }

func (s *lockStream) send(sink streamSink) bool {
	if s.projector == nil {
		return true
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
