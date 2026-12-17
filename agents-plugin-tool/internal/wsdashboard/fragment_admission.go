package wsdashboard

import "errors"

var errFragmentChanged = errors.New("fragment registration changed")

// Explicit historical copies are selected before consulting the hot cache.
// Ordinary tree requests defer archive lookup until a cache miss.
func (d *Daemon) fragmentReader(id, lang string, archiveCopy bool) pageReader {
	pages := d.pagesIn(lang)
	pages.fragment = true
	if archiveCopy {
		pages.archiveCopy = true
		pages = pages.coldReader(id)
		pages.archiveCopy = false
	}
	return pages
}

// Resolve the archive at most once per read, including for a missing ID.
// Keep that choice local to this invocation through entry rendering.
func (r pageReader) forFragmentRead(id string) pageReader {
	if r.fragment {
		r = r.coldReader(id)
		if r.coldID == "" {
			r.archive = nil
		}
	}
	return r
}

func (src pageSource) renderUncached() pageRender {
	if err := src.requestContext().Err(); err != nil {
		return pageRender{err: err}
	}
	started := src.timing.Start()
	r := src.render(nil)
	src.timing.End("render", started, "fresh")
	return r
}

func (src *pageSource) admitFragment() error {
	if src.fragment == nil {
		return nil
	}
	started := src.timing.Start()
	row, err := src.fragment.awaitFragment(src.requestContext(), src.key.replyID)
	src.timing.End("meta", started, "")
	src.admitted = &row
	return err
}

// Under sharedPage.mu only sample the in-memory token. Index callbacks
// never acquire a shared page. Admission and all reads run unlocked.
func (src pageSource) fragmentCurrent() bool {
	return src.admitted == nil || *src.admitted == src.fragment.fragmentRow(src.key.replyID)
}

// Pending can change without replacement. Only the same registration can
// supply a last-good tree or the inputs to a live-only refresh. Before a
// tree admits, compare with the current RAM token so an eligible
// same-registration hit still skips demand while pending.
func (src pageSource) sameRegistration(row fragmentRow) bool {
	if src.admitted != nil {
		row.pending = src.admitted.pending
		return row.entry != nil && row == *src.admitted
	}
	if src.fragment == nil {
		return true
	}
	if row.entry == nil {
		return false
	}
	current := src.fragment.fragmentRow(src.key.replyID)
	row.pending = current.pending
	return row == current
}
