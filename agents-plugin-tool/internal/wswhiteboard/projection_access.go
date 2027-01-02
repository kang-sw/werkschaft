package wswhiteboard

import "slices"

// Metadata returns immutable non-entry metadata owned by the projection.
// Callers must not modify the returned state or its nested values.
func (p *BoardDisplayProjection) Metadata() *State { return &p.board }

// FileImagePaths includes dependencies from omitted historical entries.
func (p *BoardDisplayProjection) FileImagePaths() []string { return slices.Clone(p.imagePaths) }

// LookupEntries resolves only the requested IDs at this projection's generation.
func (p *BoardDisplayProjection) LookupEntries(ids []string) map[string]EntryTarget {
	if p.lookup == nil {
		return nil
	}
	return p.lookup(ids)
}

// LookupPanelPriorMeta resolves lightweight prior-revision metadata (EntryID,
// HasPrior, Mockup) without reading panel bodies from SQLite on cold boards.
func (p *BoardDisplayProjection) LookupPanelPriorMeta(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if p == nil || len(reqs) == 0 {
		return nil
	}
	if p.priorMetaLookup != nil {
		return p.priorMetaLookup(reqs)
	}
	if p.priorLookup == nil {
		return nil
	}
	full := p.priorLookup(reqs)
	if len(full) == 0 {
		return nil
	}
	out := make(map[PanelPriorRequest]PanelPriorRevision, len(full))
	for req, rev := range full {
		out[req] = PanelPriorRevision{
			EntryID:  rev.EntryID,
			HasPrior: rev.HasPrior,
			Mockup:   rev.Mockup,
		}
	}
	return out
}

// LookupPanelPriors resolves the immediately preceding immutable revision of
// each requested (Topic, PanelID, EntryID) tuple at this projection's
// generation.
func (p *BoardDisplayProjection) LookupPanelPriors(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if p == nil || len(reqs) == 0 || p.priorLookup == nil {
		return nil
	}
	return p.priorLookup(reqs)
}

// ReferenceLookup is the exact lookup consumed by BuildProjectedView.
func (p *BoardDisplayProjection) ReferenceLookup(in ViewInput) ReferenceLookup {
	return p.projectedReferences(p.board, in)
}

// ReferencesFor resolves references in arbitrary conversation sources without
// walking retained history. The returned lookup is immutable and may share the
// projection-owned base map; callers must never modify it.
func (p *BoardDisplayProjection) ReferencesFor(source string) ReferenceLookup {
	scan := projectionReferenceScan{projection: p}
	scan.scan(source)
	return scan.resolve()
}
