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
			if _, exists := s.projection.references[referenceKey("e", token.ID)]; !exists {
				if s.missing == nil {
					s.missing = make(map[string]bool)
				}
				s.missing[token.ID] = true
			}
		}
		source = source[used:]
	}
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
