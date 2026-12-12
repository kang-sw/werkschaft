package wsdashboard

import "time"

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

func (c *pageCache) waitRenderFlight(done <-chan struct{}, timing *ServerTiming) {
	started := timing.Start()
	if c.onFlightWait != nil {
		c.onFlightWait()
	}
	<-done
	timing.End("flight", started, "")
}

// getSince joins the completed generation requested by a queued cohort. Wakes
// during that generation remain pending because its at precedes all reads;
// broker.follow re-arms subscribers for the next trailing pass.
func (c *pageCache) getSince(p *sharedPage, src pageSource, refresh bool, generation uint64) (pageRender, uint64) {
	src.timing.Add("render", 0, "hit")
	for {
		c.lockPage(p, src.timing)
		prev := p.published()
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
			c.waitRenderFlight(done, src.timing)
			continue
		}
		p.flight = make(chan struct{})
		p.mu.Unlock()
		return c.refreshPage(p, src, refresh, prev, current)
	}
}

// finishFlight publishes metadata and wakes waiters in one critical section.
// No timing collector is retained in the published state or flight.
func (c *pageCache) finishFlight(p *sharedPage, src pageSource, next publishedPage, publish, advance bool) {
	c.lockPage(p, src.timing)
	if publish {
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
	if prev.rendered && (!current || src.minInterval > 0) {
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
			c.finishFlight(p, src, prev, true, false)
			finished = true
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
	started := src.timing.Start()
	r := src.render(previous)
	src.timing.End("render", started, "refresh")
	completed := c.now()
	if r.err != nil && prev.rendered && prev.r.ok {
		// The error is a new value; the last-good maps, view and reads stay
		// immutable and available while a later refresh retries.
		err := r.err
		r = prev.r
		r.err = err
	}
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
	c.finishFlight(p, src, next, true, true)
	finished = true
	return r, at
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
	var prev publishedPage
	for {
		c.lockPage(p, src.timing)
		if done := p.flight; done != nil {
			p.mu.Unlock()
			c.waitRenderFlight(done, src.timing)
			continue
		}
		prev = p.published()
		p.flight = make(chan struct{})
		p.mu.Unlock()
		break
	}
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
	started := src.timing.Start()
	r := src.render(nil)
	src.timing.End("render", started, "fresh")
	if r.err != nil || !r.ok {
		c.finishFlight(p, src, publishedPage{}, false, false)
		finished = true
		return r
	}
	completed := c.now()
	next := publishedPage{
		rendered: true, r: r, at: at, completed: completed, stamp: stamp, full: true,
		stampOK: stampOK && r.inputs.equal(prev.r.inputs) && r.regions != nil,
	}
	if next.stampOK {
		next.checked = completed
	}
	c.finishFlight(p, src, next, true, true)
	finished = true
	return r
}

// renderSwitch validates a fresh read before reusing a full publication.
// Preserve the old watermark on reuse so concurrent wakes remain pending.
func (c *pageCache) renderSwitch(p *sharedPage, src pageSource, assetsStable bool) pageRender {
	var prev publishedPage
	for {
		c.lockPage(p, src.timing)
		if done := p.flight; done != nil {
			p.mu.Unlock()
			c.waitRenderFlight(done, src.timing)
			continue
		}
		prev = p.published()
		prev.full = p.fullGeneration == p.generation.Load()
		p.flight = make(chan struct{})
		p.mu.Unlock()
		break
	}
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
	var previous *liveRender
	if assetsStable && prev.rendered && prev.r.err == nil && prev.r.ok && prev.r.regions != nil && prev.r.view != nil && prev.r.reads != nil && prev.full && c.broker.unchangedSince(prev.r.deps, prev.at) && stampOK && prev.stampOK && stamp == prev.stamp {
		previous = &liveRender{prev: prev.r}
	}
	started := src.timing.Start()
	r := src.render(previous)
	reused := previous != nil && r.view == prev.r.view
	desc := "fresh"
	if reused {
		desc = "reuse"
	}
	src.timing.End("render", started, desc)
	if r.err != nil || !r.ok {
		c.finishFlight(p, src, publishedPage{}, false, false)
		finished = true
		return r
	}
	completed := c.now()
	if reused {
		prev.checked = completed
		c.finishFlight(p, src, prev, true, false)
		finished = true
		return prev.r
	}
	next := publishedPage{
		rendered: true, r: r, at: at, completed: completed, stamp: stamp, full: true,
		stampOK: stampOK && r.inputs.equal(prev.r.inputs) && r.regions != nil,
	}
	if next.stampOK {
		next.checked = completed
	}
	c.finishFlight(p, src, next, true, true)
	finished = true
	return r
}
