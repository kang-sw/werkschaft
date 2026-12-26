package wscompact

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// MaskRing returns records with live credentials masked in the text a
// checkpoint can render. Dialog and fallback prose are cut while they are
// built, so their ring source is masked first: a value cut in half no longer
// matches. records itself is never changed, and identities (record names, call
// IDs) are kept.
func MaskRing(records []wslive.RingRecord, live wsredact.LiveLookup) []wslive.RingRecord {
	if !live.Enabled() {
		return records
	}
	out := slices.Clone(records)
	for i := range out {
		e := &out[i].RingEntry
		for _, field := range []*string{&e.Text, &e.Peer, &e.Title, &e.Cause, &e.Source, &e.Caption, &e.Command} {
			*field = live.Mask(*field)
		}
		if e.Tools == nil {
			continue
		}
		tools := *e.Tools
		tools.Tools = slices.Clone(tools.Tools)
		for t := range tools.Tools {
			tools.Tools[t].Name = live.Mask(tools.Tools[t].Name)
		}
		tools.Batches = slices.Clone(tools.Batches)
		for b := range tools.Batches {
			calls := slices.Clone(tools.Batches[b].CallArgs)
			for c := range calls {
				calls[c].Name = live.Mask(calls[c].Name)
				calls[c].ArgsPreview = live.Mask(calls[c].ArgsPreview)
			}
			tools.Batches[b].CallArgs = calls
		}
		e.Tools = &tools
	}
	return out
}

// MaskAll returns texts with live credentials masked, leaving texts unchanged.
func MaskAll(texts []string, live wsredact.LiveLookup) []string {
	if len(texts) == 0 || !live.Enabled() {
		return texts
	}
	out := make([]string, len(texts))
	for i, text := range texts {
		out[i] = live.Mask(text)
	}
	return out
}
