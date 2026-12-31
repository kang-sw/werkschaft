package wsdashboard

import (
	"context"
	"time"
)

// publishedPage copies the publication metadata while holding sharedPage.mu.
// Its render and every object reachable from it remain immutable.
type publishedPage struct {
	rendered           bool
	r                  pageRender
	at                 uint64
	completed, checked time.Time
	stamp              string
	stampOK            bool
	full               bool
}

func (p *sharedPage) published() publishedPage {
	return publishedPage{rendered: p.rendered, r: p.r, at: p.at, completed: p.completed, checked: p.checked, stamp: p.stamp, stampOK: p.stampOK}
}

func (c *pageCache) lockPage(p *sharedPage, timing *ServerTiming) {
	started := timing.Start()
	p.mu.Lock()
	timing.End("lock", started, "")
}

func (c *pageCache) waitRenderFlight(ctx context.Context, done <-chan struct{}, timing *ServerTiming) error {
	started := timing.Start()
	if c.onFlightWait != nil {
		c.onFlightWait()
	}
	select {
	case <-ctx.Done():
	case <-done:
	}
	timing.End("flight", started, "")
	// If both became ready, cancellation wins before another read.
	return ctx.Err()
}

// getSince joins the completed generation requested by a queued cohort. Wakes
// during that generation remain pending because its at precedes all reads;
// broker.follow re-arms subscribers for the next trailing pass.
func (c *pageCache) getSince(p *sharedPage, src pageSource, refresh bool, generation uint64) (pageRender, uint64) {
	src.timing.Add("render", 0, "hit")
	ctx := src.requestContext()
	var admissionErr error
	for {
		c.lockPage(p, src.timing)
		valid := src.fragmentCurrent()
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return pageRender{err: err}, 0
		}
		prev := p.published()
		// A tree hit compares with the current RAM registration without
		// awaiting demand; a pending row keeps its registration. After
		// admission, a racing publication must belong to the registration
		// we just checked.
		if !valid || (prev.rendered && !src.sameRegistration(prev.r.row)) {
			prev = publishedPage{}
		}
		if prev.rendered && p.generation.Load() != generation && (!refresh || p.fullGeneration > generation) {
			p.mu.Unlock()
			c.stats.Shared.Add(1)
			return prev.r, prev.at
		}
		current := prev.rendered && prev.r.err == nil && c.broker.unchangedSince(prev.r.deps, prev.at)
		if current && (!refresh || (!prev.checked.IsZero() && c.now().Sub(prev.checked) < pageStampInterval)) {
			p.mu.Unlock()
			c.stats.Shared.Add(1)
			return prev.r, prev.at
		}
		if done := p.flight; done != nil {
			p.mu.Unlock()
			if err := c.waitRenderFlight(ctx, done, src.timing); err != nil {
				return pageRender{err: err}, 0
			}
			continue
		}
		if src.fragment != nil {
			if src.admitted == nil || !valid {
				p.mu.Unlock()
				admissionErr = src.admitFragment()
				continue // even a failed wait may have acquired a usable publication
			}
			if admissionErr != nil {
				p.mu.Unlock()
				return lastGood(prev, pageRender{err: admissionErr}), prev.at
			}
			if src.admitted.entry == nil {
				p.mu.Unlock()
				r := src.renderUncached()
				if !src.fragmentCurrent() {
					continue
				}
				return r, 0
			}
		}
		p.flight = make(chan struct{})
		p.mu.Unlock()
		// A tree fragment can stop waiting, but once elected this is the
		// shared stream refresh. Complete it synchronously for all viewers.
		elected := src
		elected.requestCtx = nil
		r, at := c.refreshPage(p, elected, refresh, prev, current)
		if r.err == errFragmentChanged {
			continue
		}
		return r, at
	}
}

// finishFlight publishes metadata and wakes waiters in one critical section.
// No timing collector is retained in the published state or flight.
func (c *pageCache) finishFlight(p *sharedPage, src pageSource, next publishedPage, publish, advance bool) error {
	c.lockPage(p, src.timing)
	// Cancellation while acquiring the publication lock must leave even
	// the last checked time of a reused render unchanged.
	valid := !publish || src.fragmentCurrent()
	err := src.requestContext().Err()
	if !valid && err == nil {
		err = errFragmentChanged
	}
	if publish && err == nil {
		p.r, p.at, p.rendered = next.r, next.at, next.rendered
		p.completed, p.checked = next.completed, next.checked
		p.stamp, p.stampOK = next.stamp, next.stampOK
		if advance {
			generation := p.generation.Add(1)
			if next.full {
				p.fullGeneration = generation
			}
		}
	}
	done := p.flight
	p.flight = nil
	close(done)
	p.mu.Unlock()
	return err
}

func (c *pageCache) stampPage(src pageSource, prev publishedPage) (string, bool) {
	if !prev.rendered {
		return "", false
	}
	started := src.timing.Start()
	stamp, ok := src.stamp(prev.r.inputs)
	src.timing.End("stamp", started, "")
	return stamp, ok
}

func (c *pageCache) refreshPage(p *sharedPage, src pageSource, refresh bool, prev publishedPage, current bool) (pageRender, uint64) {
	finished := false
	defer func() {
		// HTTP recovers source panics; release the flight on every abnormal
		// exit so a failed request cannot strand the page.
		if !finished {
			c.finishFlight(p, src, publishedPage{}, false, false)
		}
	}()
	if !src.onDemand && prev.rendered && (!current || src.minInterval > 0) {
		interval := src.minInterval
		if interval <= 0 {
			interval = sseMinInterval
		}
		if delay := interval - c.now().Sub(prev.completed); delay > 0 {
			started := src.timing.Start()
			c.wait(delay)
			src.timing.End("cadence", started, "")
		}
	}
	// Sample before classifying wakes as well as before stamp/render. A
	// non-live wake arriving while live-only eligibility is calculated must
	// remain pending even when this pass still reuses the old full reads.
	at := c.broker.current()
	// Re-evaluate after cadence to fold every intervening wake into this pass.
	current = prev.rendered && prev.r.err == nil && c.broker.unchangedSince(prev.r.deps, prev.at)
	liveOnly := !current && prev.rendered && prev.r.err == nil && prev.r.ok && prev.r.reads != nil && c.broker.liveOnlySince(prev.r.deps, prev.at)
	var stamp string
	var stampOK bool
	live := liveOnly && !refresh
	if !live {
		stamp, stampOK = c.stampPage(src, prev)
		unchanged := stampOK && prev.stampOK && stamp == prev.stamp
		if current && unchanged {
			prev.checked = c.now()
			err := c.finishFlight(p, src, prev, true, false)
			finished = true
			if err != nil {
				return pageRender{err: err}, 0
			}
			c.stats.RefreshSkips.Add(1)
			return prev.r, prev.at
		}
		live = liveOnly && unchanged
	}
	var previous *liveRender
	if live {
		previous = c.renderLive(prev)
	} else if src.compareReads && prev.rendered && prev.r.err == nil {
		previous = &liveRender{prev: prev.r}
	}
	if !src.fragmentCurrent() {
		return pageRender{err: errFragmentChanged}, 0
	}
	started := src.timing.Start()
	r := src.render(previous)
	src.timing.End("render", started, "refresh")
	completed := c.now()
	r = lastGood(prev, r).withSessionSplits(prev.r)
	next := publishedPage{rendered: true, r: r, at: at, completed: completed, stamp: stamp, full: !live || refresh}
	if live {
		next.stamp, next.stampOK = prev.stamp, prev.stampOK && r.err == nil && r.inputs.equal(prev.r.inputs) && (r.regions != nil || !r.ok)
		if refresh && next.stampOK {
			next.checked = completed
		}
	} else {
		next.stampOK = r.err == nil && stampOK && r.inputs.equal(prev.r.inputs) && (r.regions != nil || !r.ok)
		if next.stampOK {
			next.checked = completed
		}
	}
	err := c.finishFlight(p, src, next, true, true)
	finished = true
	if err != nil {
		return pageRender{err: err}, 0
	}
	return r, at
}

// The error is a new value. The last-good maps, view and reads stay
// immutable and available while a later refresh retries.
func lastGood(prev publishedPage, r pageRender) pageRender {
	if r.err != nil && prev.rendered && prev.r.ok {
		prev.r.err = r.err
		return prev.r
	}
	return r
}

// renderLive supplies reusable reads for the flight reserved by getSince.
func (c *pageCache) renderLive(prev publishedPage) *liveRender {
	return &liveRender{prev: prev.r, changed: func(token string) bool {
		return !c.broker.unchangedSince([]string{token}, prev.at)
	}}
}

// renderFresh always performs its own full read. In particular, waiting for a
// live-only flight cannot satisfy fresh=true snapshot invalidation semantics.
// Failure or confirmed absence leaves the previous publication untouched.
func (c *pageCache) renderFresh(p *sharedPage, src pageSource) pageRender {
	return c.renderSwitch(p, src, false)
}

// renderSwitch always reads afresh. Only switches with stable assets may
// reuse a full publication after validation. Preserve the old watermark on
// reuse so concurrent wakes remain pending.
func (c *pageCache) renderSwitch(p *sharedPage, src pageSource, allowReuse bool) pageRender {
	ctx := src.requestContext()
	for {
		admissionErr := src.admitFragment()
		c.lockPage(p, src.timing)
		valid := src.fragmentCurrent()
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return pageRender{err: err}
		}
		if !valid {
			p.mu.Unlock()
			continue
		}
		if admissionErr != nil {
			p.mu.Unlock()
			return pageRender{err: admissionErr}
		}
		if done := p.flight; done != nil {
			p.mu.Unlock()
			if err := c.waitRenderFlight(ctx, done, src.timing); err != nil {
				return pageRender{err: err}
			}
			continue
		}
		if src.admitted != nil && src.admitted.entry == nil {
			p.mu.Unlock()
			r := src.renderUncached()
			if !src.fragmentCurrent() {
				continue
			}
			return r
		}
		prev := p.published()
		prev.full = p.fullGeneration == p.generation.Load()
		if !src.sameRegistration(prev.r.row) {
			prev = publishedPage{}
		}
		p.flight = make(chan struct{})
		p.mu.Unlock()
		r := c.switchFlight(p, src, allowReuse, prev)
		if r.err != errFragmentChanged && src.fragmentCurrent() {
			return r
		}
	}
}

func (c *pageCache) switchFlight(p *sharedPage, src pageSource, allowReuse bool, prev publishedPage) pageRender {
	ctx := src.requestContext()
	finished := false
	defer func() {
		// HTTP recovers source panics; release the flight on every abnormal
		// exit so a failed request cannot strand the page.
		if !finished {
			c.finishFlight(p, src, publishedPage{}, false, false)
		}
	}()
	at := c.broker.current()
	stamp, stampOK := c.stampPage(src, prev)
	if err := ctx.Err(); err != nil {
		return pageRender{err: err}
	}
	var previous *liveRender
	if allowReuse && prev.rendered && prev.r.err == nil && prev.r.ok && prev.r.regions != nil && prev.r.view != nil && prev.r.reads != nil && prev.full && c.broker.unchangedSince(prev.r.deps, prev.at) && stampOK && prev.stampOK && stamp == prev.stamp {
		previous = &liveRender{prev: prev.r}
	}
	if !src.fragmentCurrent() {
		return pageRender{err: errFragmentChanged}
	}
	started := src.timing.Start()
	r := src.render(previous)
	if src.admitted != nil {
		r.row = *src.admitted
	}
	reused := previous != nil && r.view == prev.r.view
	desc := "fresh"
	if reused {
		desc = "reuse"
	}
	src.timing.End("render", started, desc)
	if err := ctx.Err(); err != nil {
		return pageRender{err: err}
	}
	if r.err != nil || !r.ok || (src.requestCtx != nil && r.regions == nil) {
		return r
	}
	r = r.withSessionSplits(prev.r)
	completed := c.now()
	next := prev
	if !reused {
		next = publishedPage{
			rendered: true, r: r, at: at, completed: completed, stamp: stamp, full: true,
			stampOK: stampOK && r.inputs.equal(prev.r.inputs) && r.regions != nil,
		}
	}
	if next.stampOK {
		next.checked = completed
	}
	err := c.finishFlight(p, src, next, true, !reused)
	finished = true
	if err != nil {
		return pageRender{err: err}
	}
	return next.r
}
