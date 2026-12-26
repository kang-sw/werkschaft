package wswhiteboard

import (
	"fmt"
	"strings"
)

// recapWarningCap bounds the missing-recap warnings one apply returns, as
// changedReplyWarnings bounds its own.
const recapWarningCap = 16

// recapWatch records, per batch, the topics whose situation moved (a new
// panel version, an accepted wb:state, or a close) and the topics whose
// wb:topic group carried a recap attribute, so the batch can remind the
// caller to keep the topic recap current. A recap attribute counts even when
// it repeats the stored text: the caller reviewed it.
type recapWatch struct {
	order   []string
	kinds   map[string][]string
	present map[string]bool
}

// note records one accepted command: its group's recap attribute (key is
// the group's resolved topic) or the topics it moved, read from its own
// semantic effects so a panel that changed nothing does not count.
func (w *recapWatch) note(cmd command, key string, effects []Effect, topics []string, appended bool) {
	if cmd.IsGroup() {
		if _, ok := cmd.Scope.Extra("recap"); ok && key != "" {
			if w.present == nil {
				w.present = map[string]bool{}
			}
			w.present[key] = true
		}
		return
	}
	switch cmd.Tag {
	case "wb:panel":
		for _, e := range effects {
			if e.Kind == "panel" && e.Field == "payload" {
				w.add(e.Topic, "panel")
			}
		}
	case "wb:state":
		if !appended { // a state that changed nothing appends no entry
			return
		}
		for _, topic := range topics {
			w.add(topic, "state")
		}
	case "wb:close":
		for _, e := range effects {
			if e.Kind == "topic" && e.Field == "closed" && e.After == "closed" {
				w.add(e.Topic, "close")
			}
		}
	}
}

func (w *recapWatch) add(topic, kind string) {
	if topic == "" {
		return
	}
	if w.kinds == nil {
		w.kinds = map[string][]string{}
	}
	kinds, seen := w.kinds[topic]
	if !seen {
		w.order = append(w.order, topic)
	}
	for _, k := range kinds {
		if k == kind {
			return
		}
	}
	w.kinds[topic] = append(kinds, kind)
}

// warnings returns one fail-open line per moved topic whose group carried no
// recap attribute, in first-move order, at most recapWarningCap. A topic the
// batch no longer knows (dropped or renamed away) is skipped.
func (w *recapWatch) warnings(after *State) []string {
	var out []string
	for _, topic := range w.order {
		if w.present[topic] || !after.topicKnown(topic) {
			continue
		}
		out = append(out, fmt.Sprintf(`topic %s: %s updated without a topic recap; accepted as stored. Refresh the one-line situation summary with <wb:topic name=%q recap="..."></wb:topic> (a recap-only group needs no commands)`, topic, strings.Join(w.kinds[topic], "/"), topic))
		if len(out) == recapWarningCap {
			break
		}
	}
	return out
}
