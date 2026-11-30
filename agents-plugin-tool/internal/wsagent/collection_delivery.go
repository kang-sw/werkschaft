package wsagent

import (
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wswake"
)

// prepareCollectionReports indexes a published notice before any parent
// admission. Exhaustion notices are indexed only after routing resolves.
func (c *conv) prepareCollectionReports(texts map[string]string) {
	r := c.r
	for _, p := range c.rec.PendingReports {
		m := p.Result.collectionMember
		if m == nil {
			continue
		}
		key := collectionReport{c.rec.ReplyID, p.ID}
		m.change(func() {
			if r.collectionReports[key] != nil {
				return
			}
			if r.collectionReports == nil {
				r.collectionReports = make(map[collectionReport]*spawnCollection)
			}
			r.collectionReports[key] = m.group
			m.group.reports[key] = texts[p.ID]
			m.noticed, m.mailed = true, true
		})
	}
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
		g.ready.Store(true)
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
		if !g.ready.Swap(true) && len(g.mail) > 0 {
			wswake.Mailbox.Wake()
		}
		g.mail, g.members, g.reports = nil, nil, nil
	}()
	parent := r.conv(g.parent.ReplyID)
	if parent == nil {
		return
	}
	type source struct {
		child *conv
		nudge string
	}
	var sources []source
	for _, m := range g.members {
		if !hasCollectionReports(g, m.id) {
			continue
		}
		if child := r.resident(m.id); child != nil {
			sources = append(sources, source{child, r.worktreeNudge(child.record())})
		}
	}
	var locked []source
	var deliver func(int)
	deliver = func(i int) {
		if i < len(sources) {
			s := sources[i]
			if !s.child.do(func() {
				if !s.child.closed {
					locked = append(locked, s)
				}
				deliver(i + 1)
			}) {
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
				child := s.child
				taken := child.takePendingReports(func(p PendingReport) bool {
					_, ok := g.reports[collectionReport{child.rec.ReplyID, p.ID}]
					return ok
				})
				texts = append(texts, child.reportTexts(taken, s.nudge, func(id string) string {
					return g.reports[collectionReport{child.rec.ReplyID, id}]
				})...)
			}
			parent.admitCollectionInputs(texts, g)
		})
	}
	deliver(0)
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
	g.ready.Store(true)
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
	texts := make([]string, 0, len(taken))
	for i, rep := range taken {
		text := routed(rep.ID)
		if text == "" {
			text = ReportText(TurnReport{Parent: *c.rec.Parent, Child: c.state(), Result: rep.Result})
		}
		if i == len(taken)-1 {
			text += nudge
		}
		texts = append(texts, text)
	}
	return texts
}
