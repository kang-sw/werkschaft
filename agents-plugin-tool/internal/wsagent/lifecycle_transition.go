package wsagent

import "time"

// LifecycleTransition captures durable event identity before observers can queue it.
type LifecycleTransition struct {
	Kind, HolderID        string
	TurnStartSeq, OpenGen uint64
	At                    time.Time
}

func (c *conv) transition(kind string) *LifecycleTransition {
	c.mu.Lock()
	rec := c.rec
	holder := c.lifecycleHolderID
	c.mu.Unlock()
	if rec.HolderID != "" {
		holder = rec.HolderID
	}
	return &LifecycleTransition{Kind: kind, HolderID: holder, TurnStartSeq: rec.TurnStartSeq, OpenGen: rec.OpenGen, At: c.r.opts.Now()}
}

func (c *conv) lifecycle(kind string) {
	if c.record().Parent == nil || c.replaying {
		return
	}
	st := c.state()
	st.Transition = c.transition(kind)
	c.r.emit(st)
}

func (c *conv) started() { c.lifecycle("started") }
