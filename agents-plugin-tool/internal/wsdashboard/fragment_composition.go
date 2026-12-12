package wsdashboard

import (
	"fmt"
	"strconv"
	"strings"
)

// Fixed region names bound the diagnostic header regardless of user markup.
func fragmentCompositionTiming(t *ServerTiming, regions regionSet, pr pageRender, jsonBytes int) {
	if t == nil {
		return
	}
	sizes := make([]string, 0, 16)
	for _, name := range []string{"head", "git", "tree", "entries", "convlive", "ctx", "cmds", "sline", "board", "panels", "sessions", "mode"} {
		if r, ok := regions[name]; ok {
			sizes = append(sizes, name+"="+strconv.Itoa(len(r.content())))
		}
	}
	board := string(regions[regionBoard].HTML)
	stubs := strings.Count(board, ` data-wb-stub="1"`)
	topics := strings.Count(board, `<section class="topic`)
	// Count individual open policy/check/ack controls, including held ones.
	// The topic-level data-open-asks flag counts topics, not questions.
	asks := strings.Count(board, `<div class="card policy`) +
		strings.Count(board, `<div class="ckrow`) + strings.Count(board, `<div class="arow`)
	// A missing keyed split forces the full-region fallback. No additional
	// HTML parsing is performed merely to diagnose this condition.
	fallback := pr.board == nil && len(pr.regions[regionBoard].HTML) > 0 ||
		pr.entries == nil && len(pr.regions[regionEntries].HTML) > 0
	t.Add("rbytes", 0, strings.Join(sizes, ","))
	t.Add("jbytes", 0, strconv.Itoa(jsonBytes))
	t.Add("rcount", 0, fmt.Sprintf("topics=%d,stubs=%d,asks=%d,fallback=%t", max(0, topics-stubs), stubs, asks, fallback))
}
