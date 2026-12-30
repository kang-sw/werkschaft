package wswhiteboard

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsxmlcmd"
)

// Apply commits delimited commands independently; uncertain boundaries refuse the batch.
func Apply(state *State, commands string, env Env) (Outcome, []string) {
	work, out, problems := applyWork(state, commands, env)
	if work != nil {
		// work is a private copy, including when state is a shared cache read.
		// Commit only to this caller's header, never the cache's.
		*state = *work
	}
	return out, problems
}

// applyWork is Apply without the commit: it never writes state and returns the
// candidate board, or nil when nothing is committable (an unpartitioned input,
// or problems with no accepted command). The candidate shares state's existing
// entry backing read-only (capacity-clipped) unless state is a shared cache
// read; every topic it appended to owns its backing.
func applyWork(state *State, commands string, env Env) (*State, Outcome, []string) {
	p := &problems{}
	cmds, complete := wsxmlcmd.ParseOrdered(p, grammar, commands)
	if !complete {
		// Diagnose the identifiable prefix on a private copy, never granting
		// permission to commit it when a later boundary is uncertain.
		validation := &problems{}
		// The outcome is discarded: skip the ticket-status lookups.
		validationEnv := env
		validationEnv.Tickets = nil
		applyCommands(state, cmds, validationEnv, validation, nil, nil)
		for _, problem := range validation.List {
			if !slices.Contains(p.List, problem) {
				p.List = append(p.List, problem)
			}
		}
		return nil, Outcome{Unpartitioned: true}, p.List
	}
	p = &problems{}
	var replay panelChartReplay
	work, out, updates := applyCommands(state, cmds, env, p, nil, &replay)
	// Plan on the ordinary ordered transaction first: a same-batch explicit
	// declaration suppresses the default, without making state-before-creation
	// valid. Replay only batches needing defaults, before committing either
	// copy, so close/reset history observes the default at creation time.
	if defaults := updates.defaults(); len(defaults) > 0 {
		p = &problems{}
		work, out, updates = applyCommands(state, cmds, env, p, defaults, &replay)
	}
	if out.Accepted == 0 && len(p.List) > 0 {
		return nil, out, p.List
	}
	out.Summaries = updates.summaries(state, work)
	for _, item := range work.Items {
		if item.Class == ClassPolicy && item.Status == StatusCommented && item.Changed == work.Seq {
			out.Info = joinInfo(out.Info, fmt.Sprintf("Policy %s recorded as commented; answer the note, then use <wb:patch id=%q status=\"open\"/> or add a follow-up ask if still waiting on the owner.", FormatID(item.ID), strconv.Itoa(item.ID)))
		}
	}
	out.Warnings = append(out.Warnings, changedViewWarnings(state, work)...)
	out.Warnings = append(out.Warnings, changedReplyWarnings(state, work)...)
	out.Warnings = append(out.Warnings, out.recap.warnings(work)...)
	return work, out, p.List
}

func applyCommands(state *State, cmds []command, env Env, p *problems, defaults map[int]bool, replay *panelChartReplay) (*State, Outcome, *topicUpdates) {
	var work *State
	if state.shared {
		// Preserve FolderCache's detached-copy contract when state aliases cached backing.
		work = state.clone()
	} else {
		work = state.cloneCoW()
	}
	work.migrateLegacyContent()
	statesBefore := state.TopicStates()
	updates := newTopicUpdates(state)
	origins := bodyOrigins{}
	for _, doc := range state.Topics {
		origins[doc.Name] = doc
	}
	work.Seq++
	mark := work.Seq
	var out Outcome
	var pendingBundles []MockupBundle
	preOpen := map[int]OpenAsk{}
	for _, item := range work.Items {
		if item.Status == StatusOpen {
			preOpen[item.ID] = OpenAsk{ID: item.ID, Title: item.Title}
		}
	}
	triggered := map[string]bool{}
	touched := map[int]bool{}
	created := map[string]Item{} // only this Apply knows these entries' batch membership
	previous := effectSnapshot(work)
	embedDir := false
	// closedBy names, per item a close in this batch withdrew, that close.
	closedBy := map[int]string{}
	// keys holds each wb:topic group's resolved topic key, resolved once
	// when the batch reaches the group so all its commands act on one
	// topic; "" when the group's name or label was refused.
	keys := map[*wsxmlcmd.Scope]string{}
	blocked := map[*wsxmlcmd.Scope]bool{}
	failedTopics := map[string]bool{}
	var failed []command
	boardChange := false // an accepted command other than wb:snooze
	topicOf := func(cmd command) (string, bool) {
		name, ok := cmd.Scoped()
		if !ok {
			return "", false
		}
		key, seen := keys[cmd.Scope]
		if !seen {
			key = work.resolveTopic(name)
			keys[cmd.Scope] = key
		}
		return key, key != ""
	}

	for index, cmd := range cmds {
		// Helpers replace entry payloads rather than mutating them; copy the
		// mutable containers, not every large body/panel, for command rollback.
		before := effectSnapshot(work)
		beforeUpdates := updates.clone()
		beforeOrigins := cloneOrigins(origins)
		beforeBundles := len(pendingBundles)
		cp := &problems{List: append([]string(nil), cmd.Problems...)}
		if cmd.IsGroup() {
			cp.List = append(cp.List, cmd.Scope.Problems...)
		} else if blocked[cmd.Scope] {
			cp.Add("%s: topic metadata/scope failed; correct the group first", cmd.Label())
		}
		topics := commandTopics(work, cmd, topicOf)
		id, withdrawn, snooze := 0, []int(nil), ""
		var linkedTopic string
		key := ""
		if len(cp.List) == 0 && env.StatusAuthor != "" {
			statusProblems(cp, work, cmd, topicOf)
		}
		if len(cp.List) == 0 && cmd.Tag == "wb:close" {
			for _, topic := range topics {
				if failedTopics[topic] {
					cp.Add("%s: an earlier command for topic %q failed; close it in a later call after correction", cmd.Label(), topic)
				}
			}
		}
		if len(cp.List) == 0 && cmd.IsGroup() {
			key = applyGroup(cp, work, origins, cmd, mark)
			keys[cmd.Scope] = key
			updates.group(previous, work, cmd, key)
			updates.created(previous, work, key, index, defaults[index], env.Now, cp)
		} else if len(cp.List) == 0 {
			p := cp
			switch cmd.Tag {
			case "wb:add":
				id = applyAdd(p, work, cmd, topicOf, mark, env.Now)
			case "wb:answer":
				applyAnswer(p, work, cmd, mark, env.Now, closedBy)
			case "wb:patch":
				id = applyPatch(p, work, cmd, mark, env.Now)
			case "wb:body":
				applyBody(p, work, origins, cmd, topicOf, mark, env.Now)
			case "wb:edit":
				applyEdit(p, work, origins, cmd, topicOf, mark, env.Now)
			case "wb:panel":
				applyPanel(p, work, origins, statusCommand(cmd, env), topicOf, mark, env.Now, env, &pendingBundles, replay, index)
			case "wb:log":
				applyLog(p, work, statusCommand(cmd, env), topicOf, env.Now)
			case "wb:reply":
				applyReply(p, work, cmd, topicOf, env.Now)
			case "wb:state":
				applyTopicState(p, work, cmd, topicOf, env.Now)
			case "wb:relate", "wb:unrelate":
				linkedTopic = applyRelate(p, work, cmd, topicOf, env)
			case "wb:eta":
				applyTopicETA(p, work, cmd, topicOf, env.Now)
			case "wb:snooze":
				snooze = applySnooze(p, work, cmd, topicOf, env.Now)
			case "wb:close":
				withdrawn = applyClose(p, work, cmd, topicOf, mark, env.Now)
			case "wb:floor":
				if floor, ok := wsxmlcmd.IntAttr(p, cmd, "id", true); ok && floor > work.Counter {
					work.Counter = floor
				}
			case "wb:embed-dir":
				embedDir = true
			}
		}
		if !cmd.IsGroup() && len(cp.List) == 0 {
			updates.touchCommand(before, cmd, topicOf)
			for _, topic := range topics {
				updates.created(previous, work, topic, index, defaults[index], env.Now, cp)
				if cmd.Tag == "wb:state" {
					updates.byKey[topic].explicit = true
				}
			}
		}
		if len(cp.List) > 0 {
			work, updates, origins = before, beforeUpdates, beforeOrigins
			pendingBundles = pendingBundles[:beforeBundles]
			if cmd.IsGroup() {
				blocked[cmd.Scope] = true
			}
			for _, topic := range topics {
				failedTopics[topic] = true
			}
			p.List = append(p.List, cp.List...)
			failed = append(failed, cmd)
			continue
		}
		if cmd.IsGroup() {
			// Adoption moves guards and edit participation with the topic identity.
			if label, ok := cmd.Scope.Extra("label"); ok && before.topicKnown(label) && !work.topicKnown(label) {
				if failedTopics[label] {
					failedTopics[key] = true
				}
				if triggered[label] {
					triggered[key] = true
					delete(triggered, label)
				}
				out.snoozes.rename(label, key)
			}
			if !cmd.Scope.HasExtra() {
				continue
			}
		}
		if linkedTopic != "" {
			out.AgentLinkTopics = append(out.AgentLinkTopics, linkedTopic)
		}
		out.Accepted++
		boardChange = boardChange || cmd.Tag != "wb:snooze"
		switch cmd.Tag {
		case "wb:snooze":
			for _, topic := range topics {
				out.snoozes.set(topic, snooze)
			}
		case "wb:panel", "wb:add":
			for _, topic := range topics {
				triggered[topic] = true
			}
		case "wb:close":
			for _, topic := range topics {
				// A reopen later in the batch must not bring it back.
				out.snoozes.set(topic, "")
				for _, item := range before.Items {
					if item.Topic == topic {
						touched[item.ID] = true
					}
				}
			}
		}
		switch cmd.Tag {
		case "wb:add", "wb:patch":
			touched[id] = true
			out.SeenIDs = append(out.SeenIDs, id)
			if cmd.Tag == "wb:patch" {
				out.patched = append(out.patched, id)
			}
		case "wb:answer":
			for _, answerID := range answerIDs(&problems{}, cmd) {
				touched[answerID] = true
				out.SeenIDs = append(out.SeenIDs, answerID)
			}
		}
		if cmd.Tag == "wb:add" {
			out.IDs = append(out.IDs, id)
			item := work.Items[len(work.Items)-1]
			entries := work.topicDoc(item.Topic).Entries
			for j := len(entries) - 1; j >= 0; j-- {
				entry := entries[j]
				if entry.ItemID == id && strings.HasPrefix(entry.Text, fmt.Sprintf("Item {{%d}} added [", id)) {
					created[entry.ID] = item
					break
				}
			}
		}
		for _, id := range withdrawn {
			closedBy[id] = cmd.Label()
		}
		out.Withdrawn = append(out.Withdrawn, withdrawn...)
		effects := semanticEffects(previous, work)
		if env.StatusAuthor == "" { // a sub-lead cannot set a topic recap, so the advice would be unactionable
			out.recap.note(cmd, key, effects, topics, work.EntrySeq != before.EntrySeq)
		}
		if w := panelRecapAliasWarning(cmd); w != "" && len(out.Warnings) < panelAliasWarningCap {
			out.Warnings = append(out.Warnings, w)
		}
		updates.recordKinds(cmd, effects)
		out.Effects = append(out.Effects, effects...)
		previous = effectSnapshot(work)
	}
	out.Failed = failedCommands(failed, keys)
	out.snoozeOnly = out.Accepted > 0 && !boardChange
	if out.Accepted == 0 && len(p.List) > 0 {
		return work, out, updates
	}
	coalesceCreated(work, created)
	// Capture command/coalescing changes before archive maintenance: eviction
	// still changes the authoritative board, but is not a user-command effect.
	out.Effects = append(out.Effects, semanticEffects(previous, work)...)
	// All command comparisons are complete before pairing edits entry values.
	starting := state.Topics
	if starting == nil {
		starting = []TopicDoc{} // known provenance: every topic is new
	}
	finishReplyPairingsWithOwned(work, &out, starting)
	stampEffectLabels(out.Effects, work)
	work.evictArchive()
	work.pruneLabels()
	work.stampChanges(mark, env.Now)
	work.stampBodyTimeProofs(origins)
	work.markMetadataRevision(out.Effects)
	byTopic := map[string][]OpenAsk{}
	for _, item := range work.Items {
		old, existed := preOpen[item.ID]
		if existed && triggered[item.Topic] && !touched[item.ID] && item.Status == StatusOpen {
			byTopic[item.Topic] = append(byTopic[item.Topic], old)
		}
	}
	topics := make([]string, 0, len(byTopic))
	for topic := range byTopic {
		topics = append(topics, topic)
	}
	sort.Strings(topics)
	for _, topic := range topics {
		items := byTopic[topic]
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		out.PreExistingOpenAsks = append(out.PreExistingOpenAsks, TopicOpenAsks{Topic: topic, Items: items})
	}
	out.MockupBundles = pendingBundles
	out.StructuralWarnings, out.WaitingReady = work.structuralWarnings(env.Tickets)
	// The lead nudges are not computed at all for a write whose result cannot
	// reach the lead: staleNudge stores a receipt, so computing one here would
	// consume a notice nobody reads. A snooze-only batch commits no board
	// state, so it can neither raise a transition nor store that receipt.
	var stale, moved string
	if !env.SkipLeadNudges && env.StatusAuthor == "" && !out.snoozeOnly {
		stale, moved = work.staleNudge(env.Now), work.transitionNudge(statesBefore)
		for _, nudge := range []string{stale, moved} {
			if nudge != "" {
				out.LeadNudges = append(out.LeadNudges, strings.Split(nudge, "\n")...)
			}
		}
	}
	out.Info = joinInfo(embedDirDeprecatedInfo(embedDir), withdrawnInfo(out.Withdrawn), stale, moved, strings.Join(out.StructuralWarnings, "\n"))
	return work, out, updates
}

// applyClose closes a topic, keeping its place in the close order if already
// closed. Every item of
// the topic still open is withdrawn, as a patch to withdrawn would (settled
// now, answer fields kept as history); a later reopen of the topic does not
// restore them. Assumed and commented items keep their status and history.
// It returns the withdrawn IDs.
func applyClose(p *problems, work *State, cmd command, topicOf topicResolver, mark int, now time.Time) []int {
	topic, topicOK := topicOf(cmd)
	result, _ := cmd.Attr("result")
	if !topicOK {
		return nil
	}
	if !work.topicKnown(topic) {
		p.Add("%s: no items, content, or entries for topic %q", cmd.Label(), topic)
		return nil
	}
	return work.closeTopic(topic, strings.TrimSpace(result), "Topic closed.", mark, now)
}

// closeTopic applies the shared agent/user close semantics to a known topic.
func (work *State) closeTopic(topic, result, text string, mark int, now time.Time) []int {
	closed := work.topicClosed(topic)
	if !closed {
		work.ClosedTopics = append(work.ClosedTopics, topic)
	}
	if work.CloseResults == nil {
		work.CloseResults = map[string]string{}
	}
	work.CloseResults[topic] = ""
	var withdrawn []int
	for i := range work.Items {
		item := &work.Items[i]
		if item.Topic != topic || item.Status != StatusOpen {
			continue
		}
		item.Status = StatusWithdrawn
		item.Changed = mark
		work.settle(item)
		withdrawn = append(withdrawn, item.ID)
		work.eventItem(topic, item.ID, now, "Item {{%d}} withdrawn [%s] by topic close: %s", item.ID, item.Class, item.Title)
	}
	if result != "" {
		work.appendEntry(topic, Entry{Kind: EntryAgent, Text: result}, now)
	}
	if !closed {
		work.closeStateEvent(topic, text, now)
	}
	return withdrawn
}

// embedDirDeprecatedInfo returns the deprecation notice when a batch carried
// wb:embed-dir, "" otherwise.
func embedDirDeprecatedInfo(seen bool) string {
	if !seen {
		return ""
	}
	return "wb:embed-dir is deprecated and ignored; embed HTML snapshots are no longer rendered."
}

// withdrawnInfo is the update result's note on the items a close withdrew,
// "" when it withdrew none.
func withdrawnInfo(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	labels := make([]string, len(ids))
	for i, id := range ids {
		labels[i] = FormatID(id)
	}
	return "wb:close withdrew " + strings.Join(labels, ", ") + " (still open in the closed topic)."
}

// joinInfo joins the non-empty info sentences with a space.
func joinInfo(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " ")
}

// itemFields are an add or patch command's item fields, read from its field
// tags; a nil slice or pointer is a field the command did not carry.
type itemFields struct {
	title, recommend, why *string
	options, links        []string
	hasOptions, hasLinks  bool
}

func readItemFields(p *problems, cmd command) itemFields {
	// Retain each field's own XML layout; the container may mix inline and
	// block fields, and decoded bodies have already lost boundary newlines.
	cmd.Fields = append(cmd.Fields[:0:0], cmd.Fields...)
	for i := range cmd.Fields {
		field := &cmd.Fields[i]
		switch field.Tag {
		case "wb:recommend", "wb:why", "wb:option":
			if commandMarkdownBlockForm(command{Body: field.Body, Source: field.Source}) {
				field.Body, _ = dedentXMLMarkdown(field.Body, nil)
			}
		}
	}
	var f itemFields
	if s, ok := cmd.Single(p, "wb:title"); ok {
		f.title = &s
	}
	if s, ok := cmd.Single(p, "wb:recommend"); ok {
		f.recommend = &s
	}
	if s, ok := cmd.Single(p, "wb:why"); ok {
		f.why = &s
	}
	if options := cmd.FieldsOf("wb:option"); len(options) > 0 {
		f.hasOptions = true
		f.options = checkOptions(p, cmd, options)
	}
	if links := cmd.FieldsOf("wb:link"); len(links) > 0 {
		f.hasLinks = true
		f.links = links
	}
	return f
}

func checkOptions(p *problems, cmd command, options []string) []string {
	for i, option := range options {
		if strings.TrimSpace(option) == "" {
			p.Add("%s: option %s must be non-empty", cmd.At("<wb:option>"), OptionLetterFor(i))
		}
	}
	if len(options) > 26 {
		p.Add("%s: at most 26 options (a-z); got %d", cmd.At("<wb:option>"), len(options))
	}
	return options
}

func applyAdd(p *problems, work *State, cmd command, topicOf topicResolver, mark int, now time.Time) int {
	item := Item{Status: StatusOpen, Changed: mark, Asked: mark}
	before := len(p.List)
	if _, present := cmd.Attr("id"); present {
		if id, ok := wsxmlcmd.IntAttr(p, cmd, "id", true); ok {
			if work.index(id) >= 0 {
				p.Add("%s: %s is already in the store", cmd.At("id"), FormatID(id))
			} else {
				item.ID = id
			}
		}
	}
	item.Class, _ = wsxmlcmd.EnumAttr(p, cmd, "class", classValues)
	topic, topicOK := topicOf(cmd)
	item.Topic = topic
	f := readItemFields(p, cmd)
	if f.title == nil {
		p.Add("%s: required", cmd.At("<wb:title>"))
	} else if wsxmlcmd.NonEmpty(p, cmd.At("<wb:title>"), *f.title) {
		item.Title = *f.title
	}
	item.Options = f.options
	item.Links = f.links
	if f.recommend != nil {
		item.Recommendation = *f.recommend
	}
	if f.why != nil {
		item.Rationale = *f.why
	}
	checkPolicyShape(p, cmd.Label(), item)
	if len(p.List) > before || !topicOK {
		return item.ID
	}
	if item.ID == 0 {
		work.Counter++
		item.ID = work.Counter
	} else if item.ID > work.Counter {
		work.Counter = item.ID
	}
	work.reopenWithEvent(item.Topic, now)
	work.Items = append(work.Items, item)
	work.eventItem(item.Topic, item.ID, now, "Item {{%d}} added [%s]: %s", item.ID, item.Class, item.Title)
	return item.ID
}

// applyAnswer records an answer. closedBy names the close earlier in the
// batch that withdrew an item, so answering it says to move the answer
// before that close rather than to reopen the item.
