package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const boardJSONGoldenPath = "../../frontend/src/board-json/testdata/golden-steps.json"

var updateBoardJSONGolden = flag.Bool("update-board-json-golden", false, "regenerate frontend/src/board-json/testdata/golden-steps.json")

// boardJSONGoldenFile is the compact committed golden verified by both Go and
// Node unit tests. Expected full HTML bytes are represented by SHA-256 + byte
// length so git diffs stay small while preserving exact byte-level parity.
type boardJSONGoldenFile struct {
	Version int                   `json:"version"`
	Steps   []boardJSONGoldenStep `json:"steps"`
}

type boardJSONGoldenStep struct {
	Name                string                          `json:"name"`
	Kind                string                          `json:"kind"`
	Snapshot            *wswhiteboard.BoardJsonSnapshot `json:"snapshot,omitempty"`
	Delta               *wswhiteboard.BoardJsonDelta    `json:"delta,omitempty"`
	ExpectedBoardSHA256 string                          `json:"expected_board_sha256"`
	ExpectedBoardLen    int                             `json:"expected_board_len"`
	ExpectedTopicSHA256 map[string]string               `json:"expected_topic_sha256"`
	ExpectedTopicLen    map[string]int                  `json:"expected_topic_len"`
}

// boardJSONRenderedSteps is built on the fly for the Playwright browser harness
// so the browser test gets full legacy HTML without duplicating megabytes in git.
type boardJSONRenderedSteps struct {
	Version int                     `json:"version"`
	Steps   []boardJSONRenderedStep `json:"steps"`
}

type boardJSONRenderedStep struct {
	Name              string                          `json:"name"`
	Kind              string                          `json:"kind"`
	Snapshot          *wswhiteboard.BoardJsonSnapshot `json:"snapshot,omitempty"`
	Delta             *wswhiteboard.BoardJsonDelta    `json:"delta,omitempty"`
	ExpectedBoardHTML string                          `json:"expected_board_html"`
	ExpectedTopicHTML map[string]string               `json:"expected_topic_html"`
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func buildBoardJSONGoldenSteps(t *testing.T) (boardJSONGoldenFile, boardJSONRenderedSteps) {
	t.Helper()

	st := &wswhiteboard.State{}
	baseTime := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tick := 0
	apply := func(xml string) {
		t.Helper()
		tick++
		env := wswhiteboard.Env{Now: baseTime.Add(time.Duration(tick) * time.Minute)}
		if _, problems := wswhiteboard.Apply(st, xml, env); len(problems) > 0 {
			t.Fatalf("Apply(%s): %v", xml, problems)
		}
	}

	// Build beta with older batches so LazyHistory creates a real inert gap.
	for i := 1; i <= 4; i++ {
		apply(fmt.Sprintf(`<wb:topic name="beta" label="Beta Topic"><wb:log>Beta older %02d</wb:log></wb:topic>`, i))
	}
	apply(`<wb:topic name="beta"><wb:reply>Beta reply</wb:reply><wb:add class="check"><wb:title>Beta check</wb:title></wb:add><wb:log>Beta recent</wb:log></wb:topic>`)

	// Build alpha with folds, items of every class, panel versions/diffs, reply pairing, and wrefs.
	apply(`<wb:topic name="alpha" label="Alpha Topic">` +
		`<wb:add class="policy"><wb:title>Primary policy choice</wb:title><wb:option>Option A</wb:option><wb:option>Option B</wb:option><wb:recommend>a</wb:recommend><wb:why>Keeps updates atomic.</wb:why></wb:add>` +
		`<wb:add class="technical"><wb:title>Sibling technical decision</wb:title><wb:why>Use cache for warm paths.</wb:why></wb:add>` +
		`<wb:add class="announced"><wb:title>Announced notice</wb:title></wb:add>` +
		`<wb:add class="check"><wb:title>Open check item</wb:title></wb:add>` +
		`<wb:add class="check"><wb:title>Assumed check item</wb:title></wb:add>` +
		`<wb:log>Alpha log 01</wb:log><wb:log>Alpha log 02</wb:log><wb:log>Alpha log 03</wb:log><wb:log>Alpha log 04</wb:log>` +
		`<wb:state value="discussing"/>` +
		`<wb:panel name="design" recap="Initial design">` + "## Design\n\nLine one\nLine two\n" + `</wb:panel>` +
		`</wb:topic>`)

	var focusedPolicyID, siblingTechID, assumedCheckID int
	for i := range st.Items {
		switch st.Items[i].Title {
		case "Primary policy choice":
			focusedPolicyID = st.Items[i].ID
		case "Sibling technical decision":
			siblingTechID = st.Items[i].ID
		case "Assumed check item":
			assumedCheckID = st.Items[i].ID
			st.Items[i].Status = wswhiteboard.StatusAssumed
			st.Items[i].Answer = "verified"
			st.Items[i].Settled = 1
			st.SettleSeq = 1
		}
	}
	if focusedPolicyID == 0 || siblingTechID == 0 || assumedCheckID == 0 {
		t.Fatalf("missing expected item IDs: policy=%d tech=%d assumed=%d", focusedPolicyID, siblingTechID, assumedCheckID)
	}

	apply(fmt.Sprintf(`<wb:topic name="alpha">`+
		`<wb:panel name="design" recap="Revised design">`+"## Design\n\nLine one\nLine two updated for <ws:wref q=\"%d\"/>\nLine three\n"+`</wb:panel>`+
		`<wb:reply panel="design" about="Why pair this reply?">Reviewed <ws:wref topic="alpha"/> design v2.</wb:reply>`+
		`<wb:log>Alpha recent log referencing <ws:wref topic="alpha"/> and <ws:wref q="%d"/></wb:log>`+
		`</wb:topic>`, focusedPolicyID, focusedPolicyID))

	// Additional consecutive logs in alpha so older logs form a fold run while latest stay visible.
	for i := 5; i <= 8; i++ {
		apply(fmt.Sprintf(`<wb:topic name="alpha"><wb:log>Alpha stream log %02d</wb:log></wb:topic>`, i))
	}

	snap := wsdevassets.Embedded()
	alphaRelations := false
	customOrder := []string{"alpha", "beta"}
	dropTopics := map[string]bool{}

	projectStep := func() *wswhiteboard.BoardProjection {
		t.Helper()
		// Keep alpha's entries in the active batch across mutations so alpha's
		// live nodes remain stable for keyed patching, while beta preserves its
		// older batch sequences so LazyHistory renders a lazy gap in beta.
		for i := range st.Topics {
			if st.Topics[i].Name == "alpha" {
				for j := range st.Topics[i].Entries {
					st.Topics[i].Entries[j].Seq = st.Seq
				}
			}
		}
		v := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{
			ReplyID:     "golden-fixture",
			Location:    time.UTC,
			LazyHistory: true,
		})
		v.Lang = "en"

		byName := map[string]wswhiteboard.TopicView{}
		for _, tv := range v.Topics {
			if dropTopics[tv.Name] {
				continue
			}
			if tv.Name == "alpha" {
				tv.Doc = "Alpha spec.\n\n```mermaid\ngraph LR; A-->B\n```\n\nFormula $x^2$."
				if alphaRelations {
					tv.State = &wswhiteboard.TopicState{
						Value: wswhiteboard.StateImplementing,
						Run: &wswhiteboard.TopicRun{
							ID:                "run-golden",
							Owner:             "worker",
							ETAMinutes:        5,
							InitialETAMinutes: 5,
							StartedAt:         "2099-01-01T00:00:00Z",
							DeadlineAt:        "2099-01-01T00:05:00Z",
						},
					}
					tv.Agents = []wswhiteboard.AgentBadge{{ReplyID: "agent-1", Label: "Worker", Status: "running"}}
					tv.Tickets = []wswhiteboard.TicketBadge{{Stem: "261210-golden-related", Name: "Related", Status: wswhiteboard.TicketReady}}
					tv.RelatedTopics = []wswhiteboard.TopicRelation{{Topic: "beta", Label: "Beta Topic", Role: "dependency"}}
					tv.Dependencies = []wswhiteboard.DependencyView{{Token: "topic:beta", Label: "Beta Topic", Topic: "beta"}}
				}
			}
			byName[tv.Name] = tv
		}
		ordered := make([]wswhiteboard.TopicView, 0, len(customOrder))
		for _, name := range customOrder {
			if tv, ok := byName[name]; ok {
				ordered = append(ordered, tv)
			}
		}
		v.Topics = ordered

		regionsLegacy, units, err := wswhiteboard.RenderUnitsFor(snap, v, nil)
		if err != nil {
			t.Fatalf("RenderUnitsFor: %v", err)
		}
		regionsProj, proj, err := wswhiteboard.ProjectBoardFor(snap, v, wswhiteboard.BoardJSONReuse{})
		if err != nil {
			t.Fatalf("ProjectBoardFor: %v", err)
		}
		if regionsLegacy != regionsProj {
			t.Fatalf("regions mismatch between RenderUnitsFor and ProjectBoardFor")
		}
		wantBoard := string(units.Serialize())
		gotBoard := proj.AssembleBoardHTML()
		if gotBoard != wantBoard {
			t.Fatalf("board HTML parity mismatch (got len %d, want len %d)", len(gotBoard), len(wantBoard))
		}
		return proj
	}

	var goldenSteps []boardJSONGoldenStep
	var renderedSteps []boardJSONRenderedStep
	var prev *wswhiteboard.BoardProjection
	record := func(name string, proj *wswhiteboard.BoardProjection) {
		t.Helper()
		boardHTML := proj.AssembleBoardHTML()
		topicHTML := make(map[string]string, len(proj.Order))
		topicSHA := make(map[string]string, len(proj.Order))
		topicLen := make(map[string]int, len(proj.Order))
		for _, topicName := range proj.Order {
			html, ok := proj.AssembleTopicHTML(topicName)
			if !ok {
				t.Fatalf("AssembleTopicHTML(%q) returned false", topicName)
			}
			topicHTML[topicName] = html
			topicSHA[topicName] = sha256HexString(html)
			topicLen[topicName] = len(html)
		}
		gs := boardJSONGoldenStep{
			Name:                name,
			ExpectedBoardSHA256: sha256HexString(boardHTML),
			ExpectedBoardLen:    len(boardHTML),
			ExpectedTopicSHA256: topicSHA,
			ExpectedTopicLen:    topicLen,
		}
		rs := boardJSONRenderedStep{
			Name:              name,
			ExpectedBoardHTML: boardHTML,
			ExpectedTopicHTML: topicHTML,
		}
		if prev == nil {
			s := proj.Snapshot()
			gs.Kind = "snapshot"
			gs.Snapshot = &s
			rs.Kind = "snapshot"
			rs.Snapshot = &s
		} else {
			d, changed := proj.DeltaFrom(prev)
			if !changed {
				t.Fatalf("step %q produced no delta", name)
			}
			gs.Kind = "delta"
			gs.Delta = &d
			rs.Kind = "delta"
			rs.Delta = &d
		}
		goldenSteps = append(goldenSteps, gs)
		renderedSteps = append(renderedSteps, rs)
		prev = proj
	}

	// Step 0: initial snapshot. Verify all required fixture features are present.
	p0 := projectStep()
	assertGoldenFeatureCoverage(t, p0)
	record("initial", p0)

	// Step 1: log append on alpha (includes inline math for hydrate check).
	apply(`<wb:topic name="alpha"><wb:log>Appended progress log with math $y = mx + b$.</wb:log></wb:topic>`)
	record("log_append", projectStep())

	// Step 2: state/owner/ETA and relation chips change on alpha.
	alphaRelations = true
	record("meta_relations", projectStep())

	// Step 3: settle sibling technical item while focused policy item stays open.
	for i := range st.Items {
		if st.Items[i].ID == siblingTechID {
			st.SettleSeq++
			st.Items[i].Status = wswhiteboard.StatusAnswered
			st.Items[i].Answer = "ok"
			st.Items[i].Settled = st.SettleSeq
			st.Items[i].Changed = st.Seq + 1
			st.Seq++
		}
	}
	record("sibling_item_status", projectStep())

	// Step 4: panel version update on alpha (doc iframe remains unchanged).
	apply(fmt.Sprintf(`<wb:topic name="alpha"><wb:panel name="design" recap="Final design">`+
		"## Design\n\nLine one\nLine two updated for <ws:wref q=\"%d\"/>\nLine three\nLine four added\n"+
		`</wb:panel></wb:topic>`, focusedPolicyID))
	record("panel_version_update", projectStep())

	// Step 5: settle focused policy item.
	for i := range st.Items {
		if st.Items[i].ID == focusedPolicyID {
			st.SettleSeq++
			st.Items[i].Status = wswhiteboard.StatusAnswered
			st.Items[i].Answer = "a"
			st.Items[i].Settled = st.SettleSeq
			st.Items[i].Changed = st.Seq + 1
			st.Seq++
		}
	}
	record("focused_item_settle", projectStep())

	// Step 6: add topic gamma and reorder topics.
	apply(`<wb:topic name="gamma" label="Gamma Topic"><wb:log>Gamma kickoff log</wb:log><wb:add class="announced"><wb:title>Gamma notice</wb:title></wb:add></wb:topic>`)
	customOrder = []string{"gamma", "alpha", "beta"}
	record("topic_add_reorder", projectStep())

	// Step 7: remove topic beta.
	dropTopics["beta"] = true
	customOrder = []string{"gamma", "alpha"}
	record("topic_remove", projectStep())

	return boardJSONGoldenFile{Version: 1, Steps: goldenSteps}, boardJSONRenderedSteps{Version: 1, Steps: renderedSteps}
}

func assertGoldenFeatureCoverage(t *testing.T, proj *wswhiteboard.BoardProjection) {
	t.Helper()
	if len(proj.Order) < 2 {
		t.Fatalf("expected >= 2 topics, got %v", proj.Order)
	}
	var hasFold, hasDoc, hasGap, hasFramedDoc, hasPanelDiff, hasPairing bool
	classes := map[string]bool{}
	var hasOpenCheck, hasAssumedCheck bool
	for _, topic := range proj.Topics {
		if len(topic.Pairings) > 0 {
			hasPairing = true
		}
		for _, node := range topic.Nodes {
			switch node.Kind {
			case wswhiteboard.NodeFold:
				hasFold = true
			case wswhiteboard.NodeDoc:
				hasDoc = true
			case wswhiteboard.NodeGap:
				hasGap = true
			}
		}
		for _, item := range topic.Items {
			classes[item.Class] = true
			if item.Class == wswhiteboard.ClassCheck && item.Status == wswhiteboard.StatusOpen {
				hasOpenCheck = true
			}
			if item.Class == wswhiteboard.ClassCheck && item.Status == wswhiteboard.StatusAssumed {
				hasAssumedCheck = true
			}
		}
	}
	for _, frag := range proj.Fragments() {
		switch frag.Kind {
		case wswhiteboard.FragmentFramedDoc:
			hasFramedDoc = true
		case wswhiteboard.FragmentPanelDiff:
			hasPanelDiff = true
		}
	}
	boardHTML := proj.AssembleBoardHTML()
	hasWref := strings.Contains(boardHTML, `href="#topic-alpha"`) || strings.Contains(boardHTML, `href="#item-`)
	if !hasFold || !hasDoc || !hasGap || !hasFramedDoc || !hasPanelDiff || !hasPairing || !hasWref {
		t.Fatalf("fixture coverage incomplete: fold=%t doc=%t gap=%t framedDoc=%t panelDiff=%t pairing=%t wref=%t",
			hasFold, hasDoc, hasGap, hasFramedDoc, hasPanelDiff, hasPairing, hasWref)
	}
	for _, cls := range []string{wswhiteboard.ClassPolicy, wswhiteboard.ClassTechnical, wswhiteboard.ClassAnnounced, wswhiteboard.ClassCheck} {
		if !classes[cls] {
			t.Fatalf("fixture missing item class %q (found %+v)", cls, classes)
		}
	}
	if !hasOpenCheck || !hasAssumedCheck {
		t.Fatalf("fixture missing check statuses: open=%t assumed=%t", hasOpenCheck, hasAssumedCheck)
	}
}

func TestBoardJSONGoldenParity(t *testing.T) {
	fixture, _ := buildBoardJSONGoldenSteps(t)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fixture); err != nil {
		t.Fatalf("encode golden: %v", err)
	}
	want := buf.Bytes()

	if *updateBoardJSONGolden || os.Getenv("WS_UPDATE_BOARD_JSON_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(boardJSONGoldenPath), 0o755); err != nil {
			t.Fatalf("mkdir golden dir: %v", err)
		}
		if err := os.WriteFile(boardJSONGoldenPath, want, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		t.Logf("updated %s (%d steps, %d bytes)", boardJSONGoldenPath, len(fixture.Steps), len(want))
		return
	}

	got, err := os.ReadFile(boardJSONGoldenPath)
	if err != nil {
		t.Fatalf("read golden %s (run with WS_UPDATE_BOARD_JSON_GOLDEN=1 to generate): %v", boardJSONGoldenPath, err)
	}
	// Normalize CRLF on Windows checkouts.
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Fatalf("golden %s is stale (%d bytes vs %d bytes); regenerate with WS_UPDATE_BOARD_JSON_GOLDEN=1",
			boardJSONGoldenPath, len(got), len(want))
	}
}
