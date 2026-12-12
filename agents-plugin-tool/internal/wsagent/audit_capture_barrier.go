package wsagent

import "context"

type auditBarrier struct {
	ctx  context.Context
	done chan struct{}
}

// flushAudit fences everything already accepted by this process's capture
// queue. Producers remain nonblocking. A marker uses reserved/control capacity
// with a context-bounded send; it cannot be silently refused as a data line.
func (p *streamProcess) flushAudit(ctx context.Context) error {
	if p == nil || p.audit == nil {
		return nil
	}
	return p.audit.flushAccepted(ctx)
}

func (c *auditCapture) flushAccepted(ctx context.Context) error {
	done := make(chan struct{})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return nil
	case c.in <- &auditItem{kind: auditItemBarrier, barrier: &auditBarrier{ctx: ctx, done: done}}:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return nil
	case <-done:
		return nil
	}
}

// settleBarriers runs only on capture's goroutine, after mapping and pending
// loss accounting. Accepted tee records still awaiting a fence prevent success;
// the caller's budget degrades evidence instead of closing the live stream or
// finalizing partial tool assemblies as if they had ended.
func (c *auditCapture) settleBarriers() {
	ready := len(c.held) == 0 && len(c.ready) == 0 && len(c.pending) == 0
	live := c.barriers[:0]
	for _, b := range c.barriers {
		if ready {
			close(b.done)
		} else if b.ctx.Err() == nil {
			live = append(live, b)
		}
	}
	clear(c.barriers[len(live):])
	c.barriers = live
}

func (p *werkLoop) flushAudit(ctx context.Context) error {
	if p == nil || p.audit == nil {
		return nil
	}
	return p.audit.flushAccepted(ctx)
}
