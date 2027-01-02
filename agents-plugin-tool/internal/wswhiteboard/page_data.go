package wswhiteboard

import "html/template"

func pageDataBase(view View, a *pageAssets) *pageData {
	p := &pageData{
		View:        view,
		assets:      a,
		icons:       a.icons,
		onPage:      map[int]bool{},
		panelOnPage: map[string]bool{},
		docs:        map[string]template.HTML{},
		entries:     map[string]template.HTML{},
		tmpl:        a.templateFor(view.Lang),
		topicUnits:  map[string]TopicUnit{},
	}
	for _, t := range view.Topics {
		for _, panel := range t.PanelRecaps {
			p.panelOnPage[panel.PanelID] = true
		}
		p.CountPolicy += t.UnheldAskCount()
		p.CountAcks += t.UnheldAckCount()
		for _, list := range [][]ItemView{t.Policy, t.Acks, t.Checks, t.Expanded, t.Collapsed} {
			for _, iv := range list {
				p.onPage[iv.ID] = true
			}
		}
	}
	for _, t := range view.DeferredTopics {
		for _, panel := range t.PanelRecaps {
			p.panelOnPage[panel.PanelID] = true
		}
		for _, pid := range t.deferredPanelIDs {
			p.panelOnPage[pid] = true
		}
	}
	p.CountBulk = p.CountAcks
	return p
}
