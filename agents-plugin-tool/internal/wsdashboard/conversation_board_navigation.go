package wsdashboard

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func boardTopicTarget(topic string) string {
	if topic == "" {
		return ""
	}
	return "topic-" + hex.EncodeToString([]byte(topic))
}

// BoardNavigationTargets projects the already loaded board, including closed
// topics and retained entries. It performs no file reads or client lookups.
func BoardNavigationTargets(state *wswhiteboard.State) BoardTargetMap {
	targets := BoardTargetMap{}
	if state == nil {
		return targets
	}
	for _, item := range state.Items {
		targets["item-"+strconv.Itoa(item.ID)] = boardTopicTarget(item.Topic)
	}
	for _, topic := range state.Topics {
		for _, entry := range topic.Entries {
			targets[entry.ID] = boardTopicTarget(topic.Name)
			if entry.PanelID != "" {
				targets[entry.PanelID] = boardTopicTarget(topic.Name)
			}
		}
	}
	return targets
}

// These are presentation-only chips; the stored inbox/ring payload stays intact.
type conversationChip struct {
	IDs, Value, Note, Topic, Text string
	Target, TopicTarget           string
}

func answerChips(lines []wsinbox.AnswerLine, targets BoardTargetResolver) []conversationChip {
	var out []conversationChip
	for _, line := range lines {
		if line.Topic != "" {
			target := boardTopicTarget(line.Topic)
			out = append(out, conversationChip{Topic: line.Topic, Note: line.Note, Target: target, TopicTarget: target})
			continue
		}
		for _, group := range strings.Split(line.IDs, ",") {
			first, last, ranged := strings.Cut(group, "..")
			start, err := strconv.Atoi(first)
			end := start
			if ranged {
				end, err = strconv.Atoi(last)
			}
			// Invalid legacy IDs stay literal; valid ranges expose every item.
			if err != nil || start < 1 || end < start || end > 999999 {
				out = append(out, conversationChip{IDs: group, Value: line.Value, Note: line.Note})
				continue
			}
			for id := start; id <= end; id++ {
				label := strconv.Itoa(id)
				if !ranged {
					label = first
				}
				target := "item-" + strconv.Itoa(id)
				out = append(out, conversationChip{IDs: label, Value: line.Value, Note: line.Note, Target: target, TopicTarget: resolveBoardTarget(targets, target)})
			}
		}
	}
	return out
}

func mentionChips(mentions []wsinbox.Mention, targets BoardTargetResolver) []conversationChip {
	var out []conversationChip
	for _, m := range mentions {
		target, topic := boardTopicTarget(m.Topic), boardTopicTarget(m.Topic)
		if conversationEntryID.MatchString(m.Entry) {
			target = m.Entry
		} else if id, err := strconv.Atoi(m.ID); err == nil && id > 0 && id <= 999999 {
			target = "item-" + strconv.Itoa(id)
			// An item may have moved since the quoted selection was sent.
			topic = resolveBoardTarget(targets, target)
		}
		if current := resolveBoardTarget(targets, target); current != "" {
			topic = current
		}
		out = append(out, conversationChip{IDs: m.ID, Topic: m.Topic, Text: m.Text, Target: target, TopicTarget: topic})
	}
	return out
}

func (e ConvEntry) AnswerChips() []conversationChip  { return answerChips(e.Answers, e.BoardTargets) }
func (e ConvEntry) MentionChips() []conversationChip { return mentionChips(e.Mentions, e.BoardTargets) }
func (h HeldView) AnswerChips() []conversationChip   { return answerChips(h.Answers(), h.BoardTargets) }
func (h HeldView) MentionChips() []conversationChip  { return mentionChips(h.Mentions, h.BoardTargets) }

func attributeBoardNavigation(cv *ConversationView, targets BoardTargetResolver, pages ...PageContent) {
	var priors PanelPriorResolver
	if len(pages) > 0 && pages[0].PanelPriors != nil {
		var reqs []wswhiteboard.PanelPriorRequest
		var seen map[wswhiteboard.PanelPriorRequest]struct{}
		var collect func([]ConvEntry)
		collect = func(list []ConvEntry) {
			for i := range list {
				for _, effect := range list[i].WhiteboardChanges() {
					if effect.Kind != "panel" || effect.Field != "payload" {
						continue
					}
					if effect.Topic == "" || !conversationPanelID.MatchString(effect.PanelID) || !conversationEntryID.MatchString(effect.EntryID) {
						continue
					}
					req := wswhiteboard.PanelPriorRequest{
						Topic:   effect.Topic,
						PanelID: effect.PanelID,
						EntryID: effect.EntryID,
					}
					if seen == nil {
						seen = make(map[wswhiteboard.PanelPriorRequest]struct{})
					}
					if _, dup := seen[req]; dup {
						continue
					}
					seen[req] = struct{}{}
					reqs = append(reqs, req)
				}
				collect(list[i].UserBlocks)
			}
		}
		collect(cv.Entries)
		if len(reqs) > 0 {
			if mr, ok := pages[0].PanelPriors.(panelPriorMetaResolver); ok {
				priors = resolvedPanelPriors{
					meta:  mr.LookupMeta(reqs),
					full:  pages[0].PanelPriors,
					batch: new(panelPriorBatch),
				}
			} else {
				priors = PanelPriorMap(pages[0].PanelPriors.Lookup(reqs))
			}
		} else {
			priors = PanelPriorMap(nil)
		}
	}
	var entries func([]ConvEntry)
	entries = func(list []ConvEntry) {
		for i := range list {
			list[i].BoardTargets = targets
			if len(pages) > 0 {
				list[i].References = pages[0].References
				list[i].ResolveReferences = pages[0].ResolveReferences
				list[i].SystemEntries = pages[0].SystemEntries
				list[i].PanelPriors = priors
			}
			entries(list[i].UserBlocks)
		}
	}
	entries(cv.Entries)
	for i := range cv.Held {
		cv.Held[i].BoardTargets = targets
	}
}

func panelPriorRequestFor(effect wswhiteboard.Effect) (wswhiteboard.PanelPriorRequest, bool) {
	if effect.Topic == "" || !conversationPanelID.MatchString(effect.PanelID) || !conversationEntryID.MatchString(effect.EntryID) {
		return wswhiteboard.PanelPriorRequest{}, false
	}
	return wswhiteboard.PanelPriorRequest{
		Topic:   effect.Topic,
		PanelID: effect.PanelID,
		EntryID: effect.EntryID,
	}, true
}

func (e ConvEntry) panelPriorMetaFor(effect wswhiteboard.Effect) (wswhiteboard.PanelPriorRevision, bool) {
	if e.PanelPriors == nil {
		return wswhiteboard.PanelPriorRevision{}, false
	}
	req, ok := panelPriorRequestFor(effect)
	if !ok {
		return wswhiteboard.PanelPriorRevision{}, false
	}
	if rp, ok := e.PanelPriors.(resolvedPanelPriors); ok {
		rev, found := rp.meta[req]
		return rev, found
	}
	if m, ok := e.PanelPriors.(PanelPriorMap); ok {
		rev, found := m[req]
		return rev, found
	}
	resolved := e.PanelPriors.Lookup([]wswhiteboard.PanelPriorRequest{req})
	rev, found := resolved[req]
	return rev, found
}

func (e ConvEntry) panelPriorFor(effect wswhiteboard.Effect) (wswhiteboard.PanelPriorRevision, bool) {
	if e.PanelPriors == nil {
		return wswhiteboard.PanelPriorRevision{}, false
	}
	req, ok := panelPriorRequestFor(effect)
	if !ok {
		return wswhiteboard.PanelPriorRevision{}, false
	}
	if m, ok := e.PanelPriors.(PanelPriorMap); ok {
		rev, found := m[req]
		return rev, found
	}
	resolved := e.PanelPriors.Lookup([]wswhiteboard.PanelPriorRequest{req})
	rev, found := resolved[req]
	return rev, found
}

// Historical system projection requires both retained identity and exact source.
// A producer-looking authored log never gains authority from its text alone.
func (e ConvEntry) effectReferenceSource(effect wswhiteboard.Effect) string {
	if effect.Kind == "log" && e.SystemEntries != nil {
		if actual, ok := e.SystemEntries.Lookup(effect.EntryID); ok && actual.Kind == wswhiteboard.EntrySystem && actual.Text == effect.After {
			return wswhiteboard.EntryReferenceSource(actual)
		}
	}
	return effect.After
}

// Only referenced destinations enter the entry cache key. Unrelated board
// updates must not invalidate every conversation row.
func boardNavigationKey(e ConvEntry) string {
	var b strings.Builder
	for _, chip := range append(e.AnswerChips(), e.MentionChips()...) {
		b.WriteString("\x00" + chip.Target + "\x00" + chip.TopicTarget)
	}
	b.WriteString(e.referenceDependencyKey(e.Text))
	for _, effect := range e.WhiteboardChanges() {
		if effect.Kind == "log" || effect.Kind == "panel" {
			source := e.effectReferenceSource(effect)
			// Include provenance even if its item is currently missing.
			b.WriteString("\x00system:" + strconv.FormatBool(source != effect.After))
			b.WriteString(e.referenceDependencyKey(source))
			if effect.Kind == "panel" && effect.Field == "payload" {
				if prior, ok := e.panelPriorMetaFor(effect); ok && prior.HasPrior && prior.EntryID != "" && !prior.Mockup {
					b.WriteString("\x00rev:" + prior.EntryID)
				} else {
					b.WriteString("\x00rev:fallback")
				}
			}
		}
	}
	for _, block := range e.UserBlocks {
		b.WriteString(boardNavigationKey(block))
	}
	return b.String()
}
