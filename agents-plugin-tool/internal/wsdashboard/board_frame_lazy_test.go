package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// boardMorphStateSource returns the production board-morph state declaration
// (boardPaged, boardLone, boardSwapGen) from normalized dashboard source.
func boardMorphStateSource(t *testing.T, norm string) string {
	t.Helper()
	state := regexp.MustCompile(`(?m)^  var boardPaged = [^\n]*\n`).FindString(norm)
	if state == "" {
		t.Fatal("dashboard.js holds no board morph state")
	}
	return state
}

// dashboardFuncs returns the named top-level functions of dashboard.js, in
// order, for a node harness.
func dashboardFuncs(t *testing.T, names ...string) string {
	t.Helper()
	board, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	norm := strings.ReplaceAll(string(board), "\r\n", "\n")
	src := ""
	// Production helpers these extracted owners call, resolved once here so
	// every fixture inherits the complete transitive set.
	deps := map[string][]string{
		"connect":            {"wsApplyDisabledHarnessBadgesInUpdates"},
		"flushRegionApplies": {"wsApplyDisabledHarnessBadgesInUpdates"},
		"prepareSwap":        {"topicKey", "boardChoiceResets"},
		"boardInputPatch":    {"topicKey"},
		"boardChoiceResets":  {"boardCanonicalItem"},
		"boardJump":          {"cancelBoardJump"},
	}
	expanded := append([]string{}, names...)
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		seen[name] = true
	}
	var addDeps func(string)
	addDeps = func(name string) {
		for _, dep := range deps[name] {
			if seen[dep] {
				continue
			}
			seen[dep] = true
			expanded = append(expanded, dep)
			addDeps(dep)
		}
	}
	for _, name := range names {
		addDeps(name)
	}
	// Extracted owners need the same shared transport/cache helpers as the page.
	needsInputs := map[string]bool{"connect": true, "prepareSwap": true, "keyedInputPatch": true, "mergeTreeRows": true, "mergePanelRows": true, "mergeEntriesRegion": true}
	for _, name := range expanded {
		if needsInputs[name] {
			inputs, err := dashboardTestAsset("assets/dashboard-stream-input.js")
			if err != nil {
				t.Fatal(err)
			}
			src += string(inputs)
			break
		}
	}
	for _, name := range expanded {
		if name == "morphBoard" || name == "prepareSwap" {
			src += boardMorphStateSource(t, norm)
			break
		}
	}
	for _, name := range expanded {
		f := regexp.MustCompile(`(?s)\n  function ` + regexp.QuoteMeta(name) + `\([^\n]*\{[^\n]*\}\n|\n  function ` + regexp.QuoteMeta(name) + `\(.*?\n  \}\n`).FindString(norm)
		if f == "" {
			t.Fatalf("dashboard.js holds no %s", name)
		}
		src += f
	}
	return src
}

// TestBoardFramesMountAtEveryInsert pins where the page runs the mount
// pass: once after the cards have moved the pinned topics (so no frame
// loads and then moves) and the board's script set up wbHistory (wbForm,
// whose visibility source the bands use), for every node a board swap inserts after its
// frame heights are restored, for an adopted closed page, and for a
// history load; the toggle listener is a capture listener. Every place that
// puts topics under the shared visibility source puts them under the
// viewport bands too (bandBoard). Capsule note editors bind between wbForm
// initialization and the initial band/mount pass without changing that order.
func TestBoardFramesMountAtEveryInsert(t *testing.T) {
	raw, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	board := string(raw)
	mount, first := strings.Index(board, "window.WsCards.mount(cardBoard"), strings.Index(board, "\n    mountFramesPaced(doc);\n")
	if mount < 0 || first < 0 || first < mount {
		t.Errorf("the first mount pass must follow WsCards.mount (cards %d, pass %d)", mount, first)
	}
	for what, pattern := range map[string]string{
		"swap insert":    `setFrameHeights\(n, frameH\);\n\s+mountFrames\(n\);`,
		"adopted page":   `adopted: function \(n\) \{\n[^}]*restoreOpen\(n\);\n\s+mountFrames\(n\);`,
		"history load":   `"wbhistoryload", function \(e\) \{\n[^}]*restoreOpen\(el\);\n\s+mountFrames\(el\);`,
		"toggle capture": `doc\.addEventListener\("toggle", frameToggle, true\);`,
		"bands at load":  `if \(window\.wbForm\) window\.wbForm\(\);\n\s+bindCapsuleNotes\(\);\n(\s+//[^\n]*\n)*\s+boardBoxes\(\)\.forEach\(bandBoard\);\n\s+mountFramesPaced\(doc\);`,
		"bands at swap":  `window\.wbHistory\.sweep\(\);\n\s+ins\.forEach\(bandBoard\);`,
		"bands adopted":  `adopted: function \(n\) \{\n[^}]*watchBoard\(n\);\n\s+bandBoard\(n\);`,
		"bands closed":   `function decorateClosed\(scope\) \{\n\s+watchBoard\(scope\);\n\s+bandBoard\(scope\);`,
		"closed batch":   `scopes\.forEach\(decorateClosed\);`,
	} {
		if !regexp.MustCompile(pattern).MatchString(board) {
			t.Errorf("dashboard.js: no mount pass at the %s (%s)", what, pattern)
		}
	}
}

// TestBoardAnswersFlushTheTypedReply pins that the dashboard's reader of
// the board's reply text flushes a reply build still waiting for its frame
// (form.js buildSoon), so a keystroke typed just before a send is in it.
func TestBoardAnswersFlushTheTypedReply(t *testing.T) {
	src := dashboardFuncs(t, "boardAnswers")
	flush, read := strings.Index(src, "window.wbFlushReply()"), strings.Index(src, `querySelector("#reply-text")`)
	if flush < 0 || read < 0 || flush > read {
		t.Errorf("boardAnswers reads #reply-text without flushing the waiting build first:\n%s", src)
	}
}
