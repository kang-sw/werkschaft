package wswhiteboard

import (
	"slices"
	"strings"
)

// A scan collects only missing entry targets. The immutable base already owns
// topic, item and panel references and can be shared when no lookup is needed.
type projectionReferenceScan struct {
	projection *BoardDisplayProjection
	missing    map[string]bool
}

func (s *projectionReferenceScan) scan(source string) {
	scanReferenceEntryIDs(source, func(id string) bool {
		if _, exists := s.projection.references[referenceKey("e", id)]; !exists {
			if s.missing == nil {
				s.missing = make(map[string]bool)
			}
			s.missing[id] = true
		}
		return true
	})
}

func scanReferenceEntryIDs(source string, visit func(string) bool) {
	for {
		at := strings.Index(source, "<ws:wref")
		if at < 0 {
			return
		}
		source = source[at:]
		token, used := ParseReference(source)
		if used == 0 {
			source = source[len("<ws:wref"):]
			continue
		}
		if token.Valid && token.Kind == "e" {
			if !visit(token.ID) {
				return
			}
		}
		source = source[used:]
	}
}

// ReferenceDependencyKey resolves only key-bearing targets from an immutable
// source plan. Unlike display lookups, it never renders target summaries or
// copies the projection's complete reference map.
func (p *BoardDisplayProjection) ReferenceDependencyKey(source string) string {
	if !strings.Contains(source, "<ws:wref") {
		return ""
	}
	plan := referencePlans.get(source)
	var missing map[string]bool
	if p.lookup != nil {
		for _, token := range plan.tokens {
			if token.historicalEligible {
				id := token.token.ID
				if _, exists := p.references[referenceKey("e", id)]; !exists {
					if missing == nil {
						missing = make(map[string]bool)
					}
					missing[id] = true
				}
			}
		}
	}
	var historical ReferenceLookup
	if len(missing) > 0 {
		ids := make([]string, 0, len(missing))
		for id := range missing {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for id, target := range p.lookup(ids) {
			if !missing[id] {
				continue
			}
			if historical == nil {
				historical = make(ReferenceLookup)
			}
			historical[referenceKey("e", id)] = Reference{Kind: "e", ID: id, Label: id, Anchor: id, Topic: referenceTopic(target.Topic), Resolved: true}
		}
	}
	return plan.dependencyKey(p.references, historical)
}

func (s *projectionReferenceScan) resolve() ReferenceLookup {
	p := s.projection
	if len(s.missing) == 0 || p.lookup == nil {
		return p.references
	}
	keys := make([]string, 0, len(s.missing))
	for id := range s.missing {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	targets := p.lookup(keys)
	if len(targets) == 0 {
		return p.references
	}
	refs := make(ReferenceLookup, len(p.references)+len(targets))
	for key, ref := range p.references {
		refs[key] = ref
	}
	for id, target := range targets {
		status := "open"
		if p.board.topicClosed(target.Topic) {
			status = "closed"
		}
		refs[referenceKey("e", id)] = Reference{Kind: "e", ID: id, Label: id, Anchor: id, Topic: referenceTopic(target.Topic), Resolved: true, Summary: referenceSummary(target.Entry.Recap + " " + target.Entry.Text), Status: status}
	}
	return refs
}
