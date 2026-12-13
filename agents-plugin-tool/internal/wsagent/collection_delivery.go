package wsagent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// prepareCollectionReports indexes a published notice before any parent
// admission. Exhaustion notices are indexed only after routing resolves.
func (c *conv) prepareCollectionReports(texts map[string]string) {
	for _, p := range c.rec.PendingReports {
		if _, needsRouting := c.exhausted[p.ID]; !needsRouting {
			c.queueCollectionReport(p, texts[p.ID])
		}
	}
}

func (c *conv) queueCollectionReport(p PendingReport, text string) bool {
	m := p.Result.collectionMember
	r := c.r
	key := collectionReport{c.rec.ReplyID, p.ID}
	return m.change(func() {
		if r.collectionReports[key] != nil {
			return
		}
		if r.collectionReports == nil {
			r.collectionReports = make(map[collectionReport]*spawnCollection)
		}
		r.collectionReports[key] = m.group
		m.group.reports[key] = text
		m.noticed, m.mailed = true, true
	})
}

func (c *conv) forgetCollectionReport(id string) {
	r := c.r
	key := collectionReport{c.rec.ReplyID, id}
	r.collectionMu.Lock()
	if g := r.collectionReports[key]; g != nil && r.collections[g.id] == g {
		delete(r.collectionReports, key)
		delete(g.reports, key)
	}
	r.collectionMu.Unlock()
}

func (r *Runner) collectionReportReady(child, id string) bool {
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	return r.collectionReports[collectionReport{child, id}] == nil
}

func (r *Runner) deliverCollectionLater(g *spawnCollection) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		g.markReady()
		g.mail, g.members, g.reports = nil, nil, nil
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		r.deliverCollection(g)
	}()
}

// Hold the children's loop steps through one parent step, as in ordinary
// deliver. This leaves each report in its durable queue until the parent
// can admit all available entries together.
func (r *Runner) deliverCollection(g *spawnCollection) {
	defer func() {
		r.collectionMu.Lock()
		for key := range g.reports {
			delete(r.collectionReports, key)
		}
		r.collectionMu.Unlock()
		if !g.markReady() && len(g.mail) > 0 {
			g.wakeMailbox()
		}
		g.mail, g.members, g.reports = nil, nil, nil
	}()
	// A close publishes its durable record to the closed index before we
	// select sources. The close cascade uses child loops in the same order.
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	parent := r.convKnown(g.parent.ReplyID)
	if parent == nil {
		return
	}
	type source struct {
		id    string
		child *conv
		nudge string
	}
	var sources []source
	for _, m := range g.members {
		if !hasCollectionReports(g, m.id) {
			continue
		}
		if rec, ok := r.memoryRecordOf(m.id); ok {
			sources = append(sources, source{m.id, r.resident(m.id), r.worktreeNudge(rec)})
		}
	}
	var locked []source
	var deliver func(int)
	deliver = func(i int) {
		if i < len(sources) {
			s := sources[i]
			if s.child == nil || !s.child.do(func() {
				locked = append(locked, s)
				deliver(i + 1)
			}) {
				s.child = nil
				locked = append(locked, s)
				deliver(i + 1)
			}
			return
		}
		parent.do(func() {
			if parent.closed {
				return
			}
			var texts []string
			for _, s := range locked {
				take := func(p PendingReport) bool {
					_, ok := g.reports[collectionReport{s.id, p.ID}]
					return ok
				}
				routed := func(id string) string { return g.reports[collectionReport{s.id, id}] }
				if s.child == nil {
					texts = append(texts, r.takeClosedCollectionReports(s.id, s.nudge, take, routed)...)
				} else {
					taken := s.child.takePendingReports(take)
					texts = append(texts, s.child.reportTexts(taken, s.nudge, routed)...)
				}
			}
			if g.timeoutNotice != "" {
				texts = append(texts, g.timeoutNotice)
			}
			parent.admitCollectionInputs(texts, g)
		})
	}
	deliver(0)
}

// A closed child can still own a queued report. The caller holds resumeMu
// so the close and its index update are finished before the handoff.
func (r *Runner) takeClosedCollectionReports(id, nudge string, take func(PendingReport) bool, routed func(string) string) []string {
	r.mu.Lock()
	summary, closed := r.closedIndex[id]
	child := cloneClosedState(summary.state)
	r.mu.Unlock()
	if !closed || !summary.hasPendingReports {
		return nil
	}
	rec, closed := r.loadClosedRecord(id)
	if !closed || rec.Parent == nil {
		return nil
	}
	var taken []PendingReport
	rec.PendingReports = slices.DeleteFunc(slices.Clone(rec.PendingReports), func(p PendingReport) bool {
		if take(p) {
			taken = append(taken, p)
			return true
		}
		return false
	})
	if len(taken) == 0 {
		return nil
	}
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: persist collected report handoff: %v\n", id, err)
		return nil
	}
	r.mu.Lock()
	r.storeClosedLocked(rec, child)
	r.bumpClosedRevLocked(id)
	r.mu.Unlock()
	r.pruneClosedBase()
	return reportTexts(*rec.Parent, child, taken, nudge, routed)
}

func hasCollectionReports(g *spawnCollection, child string) bool {
	for key := range g.reports {
		if key.child == child {
			return true
		}
	}
	return false
}

func (c *conv) admitCollectionInputs(texts []string, g *spawnCollection) {
	if len(texts) > 0 && !c.turn {
		// Stage reports before mail kicks a single turn with both inputs.
		c.parkedReports = 0
		c.update(func(rec *Record) { rec.Reports = append(rec.Reports, texts...) })
	} else if len(texts) > 0 {
		c.takeReport(strings.Join(texts, "\n\n"))
	}
	g.markReady()
	if len(g.mail) > 0 {
		c.mailChanged()
	}
	if len(texts) > 0 {
		c.kick()
		c.changed(false)
	}
}

func (c *conv) takePendingReports(take func(PendingReport) bool) []PendingReport {
	var taken []PendingReport
	if !slices.ContainsFunc(c.rec.PendingReports, take) {
		return nil
	}
	c.update(func(rec *Record) {
		rec.PendingReports = slices.DeleteFunc(slices.Clone(rec.PendingReports), func(p PendingReport) bool {
			if take(p) {
				taken = append(taken, p)
				return true
			}
			return false
		})
	})
	return taken
}

func (c *conv) reportTexts(taken []PendingReport, nudge string, routed func(id string) string) []string {
	return reportTexts(*c.rec.Parent, c.state(), taken, nudge, routed)
}

func reportTexts(parent ParentRef, child State, taken []PendingReport, nudge string, routed func(string) string) []string {
	texts := make([]string, 0, len(taken))
	for i, rep := range taken {
		text := routed(rep.ID)
		if text == "" {
			text = ReportText(TurnReport{Parent: parent, Child: child, Result: rep.Result})
		}
		if i == len(taken)-1 {
			text += nudge
		}
		texts = append(texts, text)
	}
	return texts
}
