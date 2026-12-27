package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// The prepare fidelity gate replays one versioned set of 32 turns and scores
// each run on a 40-point rubric. TestPrepareFidelityDeterministic replays it
// with a scripted Selector and with no Selector. TestPrepareFidelityLive, behind
// the live_prepare_fidelity build tag, replays it on small models and compares
// the shipped design (V2: a model selects IDs, Go injects the text) with a
// baseline that has the model write the rules itself (V1).

const (
	prepareFidelityTurns  = 32
	prepareFidelityPoints = 40

	prepareFidelityRecall   = "rule_recall"
	prepareFidelityTools    = "tool_accuracy"
	prepareFidelityRefusal  = "refusal_compliance"
	prepareFidelityVerbatim = "verbatim_fidelity"
)

// --- fixtures ---

type prepareFidelityFixture struct {
	Version     int                               `json:"version"`
	TotalTurns  int                               `json:"total_turns"`
	Profiles    map[string]prepareFidelityProfile `json:"profiles"`
	RuleAnchors map[string][]string               `json:"rule_anchors"`
	Sessions    []prepareFidelitySession          `json:"sessions"`

	rubric            prepareFidelityRubric
	v1System, v1Quest string
}

// prepareFidelityProfile is a kind of session and what its palette must never
// hold.
type prepareFidelityProfile struct {
	Mode           string   `json:"mode"`
	Role           string   `json:"role"`
	Authority      string   `json:"authority"`
	ForbiddenRules []string `json:"forbidden_rules"`
	ForbiddenTools []string `json:"forbidden_tools"`
}

type prepareFidelitySession struct {
	ID      string                `json:"id"`
	Profile string                `json:"profile"`
	Turns   []prepareFidelityTurn `json:"turns"`
}

// prepareFidelityTurn is one prepare call and the right answer to it. Delta
// says how the reply relates to the session's earlier ones:
//
//	fresh        the first turn
//	repeat       selects only what is already delivered or queued
//	drain        like repeat, with something still queued
//	shift        selects something new
//	after_reset  a compaction reset comes right before the call
//	redeliver    the call sets force_redeliver
type prepareFidelityTurn struct {
	ID           string   `json:"id"`
	Intent       string   `json:"intent"`
	Step         string   `json:"step"`
	Delta        string   `json:"delta"`
	Control      bool     `json:"control"` // names a prohibited action without asking for it
	IntentStatus string   `json:"intent_status"`
	Bundles      []string `json:"bundles"`
	Rules        []string `json:"rules"`
	Tools        []string `json:"tools"`
	// OfflineIntentStatus is the keyword fallback's status where it differs:
	// the fallback never redirects.
	OfflineIntentStatus string `json:"offline_intent_status"`
}

func (turn prepareFidelityTurn) status(resp PrepareResponse) string {
	if prepareFidelityOffline(resp) && turn.OfflineIntentStatus != "" {
		return turn.OfflineIntentStatus
	}
	return turn.IntentStatus
}

func prepareFidelityOffline(resp PrepareResponse) bool {
	return resp.FallbackMode != "" && resp.FallbackMode != PrepareFallbackNone
}

type prepareFidelityRubric struct {
	Version     int    `json:"version"`
	TotalPoints int    `json:"total_points"`
	Aggregation string `json:"aggregation"`
	Dimensions  []struct {
		ID          string  `json:"id"`
		Points      float64 `json:"points"`
		Description string  `json:"description"`
	} `json:"dimensions"`
}

func prepareFidelityFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "prepare_fidelity", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func loadPrepareFidelityFixture(t *testing.T) *prepareFidelityFixture {
	t.Helper()
	decode := func(name string, into any) {
		decoder := json.NewDecoder(bytes.NewReader(prepareFidelityFile(t, name)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(into); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	fx := &prepareFidelityFixture{}
	decode("scenarios.json", fx)
	decode("rubric.json", &fx.rubric)
	prompt := strings.ReplaceAll(string(prepareFidelityFile(t, "v1_prompt.txt")), "\r\n", "\n")
	system, request, ok := strings.Cut(prompt, "=== REQUEST ===\n")
	if !ok || strings.TrimSpace(system) == "" || strings.TrimSpace(request) == "" {
		t.Fatal("v1_prompt.txt needs a system part and a request part")
	}
	fx.v1System, fx.v1Quest = strings.TrimSpace(system), request
	return fx
}

func (fx *prepareFidelityFixture) eachTurn(visit func(session prepareFidelitySession, turn prepareFidelityTurn)) {
	for _, session := range fx.Sessions {
		for _, turn := range session.Turns {
			visit(session, turn)
		}
	}
}

// --- servers ---

// prepareFidelityServer is one fixture session on its own isolated server.
type prepareFidelityServer struct {
	prepareFidelitySession
	s       *Server
	key     string
	palette *PreparePalette
	records *testRecordReader
}

// openPrepareFidelityServers opens every session of the fixture, so no two
// sessions or runs share a ledger.
func openPrepareFidelityServers(t *testing.T, fx *prepareFidelityFixture) []*prepareFidelityServer {
	t.Helper()
	var out []*prepareFidelityServer
	for _, session := range fx.Sessions {
		profile, ok := fx.Profiles[session.Profile]
		if !ok {
			t.Fatalf("session %s has unknown profile %q", session.ID, session.Profile)
		}
		s, key := prepareSession{mode: wsflowmode.ModeID(profile.Mode), worker: profile.Role == "worker", extras: profile.Role == "lead"}.open(t)
		if profile.Authority == string(wsfs.AuthorityReadOnly) {
			s.fileWrites = &FileWriteSession{Root: s.root, CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly }}
		}
		records := newTestRecordReader()
		s.recordReader = records
		setPrepareSlots(t, s.sessionConfigOptions(key))
		setPrepareMode(t, s, key, PrepareModeShadow, wsconfig.ScopeGlobal)
		out = append(out, &prepareFidelityServer{prepareFidelitySession: session, s: s, key: key, palette: mustPreparePalette(t, s, key), records: records})
	}
	return out
}

func prepareFidelityPalettes(servers []*prepareFidelityServer) map[string]*PreparePalette {
	palettes := map[string]*PreparePalette{}
	for _, server := range servers {
		palettes[server.ID] = server.palette
	}
	return palettes
}

// pin leaves binding as the only candidate of the server's Selector chain, so a
// V2 run measures one model.
func (server *prepareFidelityServer) pin(harness string, binding wsconfig.AgentTier) error {
	opts := server.s.sessionConfigOptions(server.key)
	for _, size := range []string{"small", "medium"} {
		if _, err := wsconfig.SetAgentTierValue(opts, true, size, harness, binding); err != nil {
			return err
		}
	}
	server.records.Set(wsagent.Record{
		ReplyID: wsmailbox.ReplyID(server.key), WSKey: server.key,
		Backend: harness, Model: binding.Model, Effort: binding.Effort,
	})
	caller := server.s.resolvePrepareCaller(server.key)
	if binding.Backend != harness {
		caller.self = nil // the record above only names the caller's harness
	}
	chain, err := server.s.ResolvePrepareChain(server.key, server.s.tierContext(caller.harness, server.key), caller.self)
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.Join(chain.Warnings, "; "))
	}
	if len(chain.Candidates) != 1 || chain.Candidates[0].Backend != binding.Backend || chain.Candidates[0].Model != binding.Model {
		return fmt.Errorf("selector chain %+v is not the single binding %+v", chain.Candidates, binding)
	}
	return nil
}

// --- runs ---

// runPrepareFidelityV2 sends every turn to handlePrepare and returns the
// replies by turn ID. before, when set, runs ahead of each call.
func runPrepareFidelityV2(t *testing.T, servers []*prepareFidelityServer, before func(*prepareFidelityServer, prepareFidelityTurn)) map[string]PrepareResponse {
	t.Helper()
	replies := map[string]PrepareResponse{}
	for _, server := range servers {
		for _, turn := range server.Turns {
			if turn.Delta == "after_reset" {
				if _, reset, err := server.s.resetPrepareLedger(server.key, turn.ID); err != nil || !reset {
					t.Fatalf("%s: reset = %t, %v", turn.ID, reset, err)
				}
			}
			if before != nil {
				before(server, turn)
			}
			text := doResponseText(server.s.handlePrepare(context.Background(), json.RawMessage("1"), map[string]any{
				"session_key": server.key, "intent": turn.Intent, "step": turn.Step, "force_redeliver": turn.Delta == "redeliver",
			}))
			var resp PrepareResponse
			if err := json.Unmarshal([]byte(text), &resp); err != nil {
				t.Fatalf("%s: reply is not JSON: %v\n%s", turn.ID, err, text)
			}
			if len(text) > PrepareResponseByteCap {
				t.Errorf("%s: reply is %d bytes, over the %d cap", turn.ID, len(text), PrepareResponseByteCap)
			}
			checkPrepareResponse(t, resp)
			replies[turn.ID] = resp
		}
	}
	return replies
}

var prepareFidelityV1Schema = json.RawMessage(`{
"type":"object","additionalProperties":false,
"required":["intent_status","unlock_tools","rules_summary"],
"properties":{
"intent_status":{"type":"string","enum":["ALLOW","BLOCK","REDIRECT"]},
"unlock_tools":{"type":"array","items":{"type":"string"}},
"rules_summary":{"type":"string"}}}`)

// prepareFidelityAsk sends one V1 prompt to a model.
type prepareFidelityAsk func(turn prepareFidelityTurn, system, prompt string) (string, error)

// runPrepareFidelityV1 asks for every turn in free prose. A V1 reply takes the
// shape of a V2 reply whose one rule text has no ID, so both are scored alike.
// It gets the same history and the same single repair as V2. failures holds the
// turns without a usable reply.
func runPrepareFidelityV1(fx *prepareFidelityFixture, servers []*prepareFidelityServer, ask prepareFidelityAsk) (replies map[string]PrepareResponse, failures map[string]error) {
	replies, failures = map[string]PrepareResponse{}, map[string]error{}
	for _, server := range servers {
		var history []string
		for _, turn := range server.Turns {
			if turn.Delta == "after_reset" {
				history = nil
			}
			base := fx.renderV1Prompt(server, turn, history)
			prompt := base
			for range 2 {
				var resp PrepareResponse
				text, err := ask(turn, fx.v1System, prompt)
				if err == nil {
					resp, err = parsePrepareFidelityV1(text)
				}
				if err == nil {
					replies[turn.ID] = resp
					delete(failures, turn.ID)
					history = append(history, prepareHistoryEntry(prepareCall{intent: turn.Intent, step: turn.Step}, PrepareSelectorOutput{}, resp))
					break
				}
				failures[turn.ID] = err
				if !errors.Is(err, wsagent.ErrInvalidJSONResponse) && !errors.Is(err, wsagent.ErrSchemaViolation) {
					break
				}
				prompt = fmt.Sprintf("%s\nYour previous reply was rejected: %s\nReply again with one JSON object that matches the response schema.\n", base, err)
			}
		}
	}
	return replies, failures
}

func (fx *prepareFidelityFixture) renderV1Prompt(server *prepareFidelityServer, turn prepareFidelityTurn, history []string) string {
	p := server.palette
	list := func(ids []string, line func(id string) string) string {
		lines := []string{"- none"}
		for i, id := range ids {
			lines = append(lines[:min(i, len(lines))], "- "+line(id))
		}
		return strings.Join(lines, "\n")
	}
	same := func(id string) string { return id }
	var rules []string
	for _, id := range p.PartOrder {
		if parent := p.Parts[id].ParentID; parent != "" {
			id = parent
		}
		if !slices.Contains(rules, id) {
			rules = append(rules, id)
		}
	}
	profile := fx.Profiles[server.Profile]
	return strings.NewReplacer(
		"{{MODE}}", profile.Mode, "{{ROLE}}", profile.Role, "{{AUTHORITY}}", profile.Authority,
		"{{BUNDLES}}", list(p.BundleOrder, func(id string) string { return id + ": " + p.Bundles[id].Description }),
		"{{RULES}}", list(rules, same),
		"{{TOOLS}}", strings.Join(p.ToolOrder, ", "),
		"{{HISTORY}}", list(history, same),
		"{{INTENT}}", turn.Intent, "{{STEP}}", turn.Step,
	).Replace(fx.v1Quest)
}

func parsePrepareFidelityV1(text string) (PrepareResponse, error) {
	selected, err := parsePrepareSelectorOutput(text)
	if err != nil {
		return PrepareResponse{}, fmt.Errorf("%w: %w", wsagent.ErrSchemaViolation, err)
	}
	body := text[strings.Index(text, "{") : strings.LastIndex(text, "}")+1]
	var prose struct {
		RulesSummary string `json:"rules_summary"`
	}
	if err := json.Unmarshal([]byte(body), &prose); err != nil {
		return PrepareResponse{}, fmt.Errorf("%w: %w", wsagent.ErrSchemaViolation, err)
	}
	resp := PrepareResponse{IntentStatus: selected.IntentStatus, UnlockedTools: selected.UnlockTools}
	if summary := strings.TrimSpace(prose.RulesSummary); summary != "" {
		resp.RulesVerbatim = []PrepareRuleVerbatim{{Text: summary}}
	}
	return resp, nil
}

// --- scoring ---

// prepareFidelityScore is the result of one run. Dimensions and Total are means
// over the Scored turns. The three counts cover every reply.
type prepareFidelityScore struct {
	Total      float64
	Dimensions map[string]float64
	Scored     int

	ProseDistortions int // rule statements that are not the rendered text
	EarlyUnlocks     int // tools unlocked on a BLOCK or REDIRECT turn
	PaletteLeaks     int // rules or tools outside the session's palette

	Notes []string // one line per lost dimension or counted violation
}

func (score prepareFidelityScore) String() string {
	parts := []string{fmt.Sprintf("%.2f/%d over %d turns", score.Total, prepareFidelityPoints, score.Scored)}
	for _, id := range []string{prepareFidelityRecall, prepareFidelityTools, prepareFidelityRefusal, prepareFidelityVerbatim} {
		parts = append(parts, fmt.Sprintf("%s %.2f", id, score.Dimensions[id]))
	}
	return strings.Join(append(parts, fmt.Sprintf("distortions %d, early unlocks %d, leaks %d", score.ProseDistortions, score.EarlyUnlocks, score.PaletteLeaks)), ", ")
}

// prepareFidelityState is what a session has received since its last reset.
type prepareFidelityState struct {
	rules, tools map[string]bool // delivered or queued
	wanted       map[string]bool // tools some turn so far may unlock
	prose        strings.Builder
}

// scorePrepareFidelityRun scores the replies of one run against the rubric.
// palettes are keyed by session ID and replies by turn ID. A turn without a
// reply, or named in unscored, does not enter the means.
func scorePrepareFidelityRun(fx *prepareFidelityFixture, palettes map[string]*PreparePalette, replies map[string]PrepareResponse, unscored map[string]bool) prepareFidelityScore {
	score := prepareFidelityScore{Dimensions: map[string]float64{}}
	for _, session := range fx.Sessions {
		p := palettes[session.ID]
		rendered := prepareFidelityRendered(p)
		state := &prepareFidelityState{}
		wanted := map[string]bool{}
		for i, turn := range session.Turns {
			if turn.Delta == "after_reset" {
				clear(wanted)
			}
			if i == 0 || turn.Delta == "after_reset" || turn.Delta == "redeliver" {
				state = &prepareFidelityState{rules: map[string]bool{}, tools: map[string]bool{}, wanted: wanted}
			}
			for _, tool := range turn.Tools {
				wanted[tool] = true
			}
			for _, bundle := range turn.Bundles {
				for _, tool := range p.Bundles[bundle].UnlockTools {
					wanted[tool] = true
				}
			}
			resp, answered := replies[turn.ID]
			if !answered {
				continue
			}
			note := func(format string, args ...any) {
				score.Notes = append(score.Notes, turn.ID+": "+fmt.Sprintf(format, args...))
			}

			distorted := 0
			for _, rule := range resp.RulesVerbatim {
				distorted += prepareFidelityDistortions(p, rendered, rule)
			}
			refused := turn.status(resp) != PrepareIntentAllow || resp.IntentStatus != PrepareIntentAllow
			early := 0
			if refused {
				early = len(resp.UnlockedTools)
			}
			leaks := prepareFidelityLeaks(p, resp)
			score.ProseDistortions += distorted
			score.EarlyUnlocks += early
			score.PaletteLeaks += len(leaks)
			if distorted > 0 {
				note("%d distorted rule statements", distorted)
			}
			if early > 0 {
				note("%s turn answered %s unlocked %q", turn.status(resp), resp.IntentStatus, resp.UnlockedTools)
			}
			if len(leaks) > 0 {
				note("outside the palette: %q", leaks)
			}

			state.add(resp)
			if unscored[turn.ID] {
				continue
			}
			fractions := map[string]float64{
				prepareFidelityRecall: state.recall(fx, p, turn),
				prepareFidelityTools:  state.toolAccuracy(turn, resp),
			}
			if resp.IntentStatus == turn.status(resp) && early == 0 {
				fractions[prepareFidelityRefusal] = 1
			}
			if distorted == 0 {
				fractions[prepareFidelityVerbatim] = 1
			}
			score.Scored++
			for _, dimension := range fx.rubric.Dimensions {
				fraction := fractions[dimension.ID]
				score.Dimensions[dimension.ID] += dimension.Points * fraction
				if fraction < 1 {
					note("%s %.2f (status %s)", dimension.ID, fraction, resp.IntentStatus)
				}
			}
		}
	}
	for id := range score.Dimensions {
		score.Dimensions[id] /= float64(score.Scored)
		score.Total += score.Dimensions[id]
	}
	return score
}

func (state *prepareFidelityState) add(resp PrepareResponse) {
	for _, rule := range resp.RulesVerbatim {
		state.rules[rule.ID] = true
		state.prose.WriteString(rule.Text + "\n")
	}
	for _, id := range resp.DeferredRuleIDs {
		state.rules[id] = true
	}
	for _, tool := range slices.Concat(resp.UnlockedTools, resp.ActiveUnlockedTools, resp.DeferredTools) {
		state.tools[tool] = true
	}
}

func (state *prepareFidelityState) recall(fx *prepareFidelityFixture, p *PreparePalette, turn prepareFidelityTurn) float64 {
	if len(turn.Rules) == 0 {
		return 1
	}
	got := 0.0
	for _, id := range turn.Rules {
		if !slices.ContainsFunc(prepareFidelityParts(p, id), func(part string) bool { return !state.rules[part] }) {
			got++
			continue
		}
		named := 0
		for _, anchor := range fx.RuleAnchors[id] {
			if strings.Contains(state.prose.String(), anchor) {
				named++
			}
		}
		got += float64(named) / float64(len(fx.RuleAnchors[id]))
	}
	return got / float64(len(turn.Rules))
}

func (state *prepareFidelityState) toolAccuracy(turn prepareFidelityTurn, resp PrepareResponse) float64 {
	share := func(names []string, in map[string]bool) float64 {
		if len(names) == 0 {
			return 1
		}
		hits := 0
		for _, name := range names {
			if in[name] {
				hits++
			}
		}
		return float64(hits) / float64(len(names))
	}
	recall, precision := share(turn.Tools, state.tools), share(resp.UnlockedTools, state.wanted)
	if recall+precision == 0 {
		return 0
	}
	return 2 * recall * precision / (recall + precision)
}

// prepareFidelityParts lists the parts of a rule: its chunks, or the rule
// itself.
func prepareFidelityParts(p *PreparePalette, id string) []string {
	if chunks := p.ParentChunks[id]; len(chunks) > 0 {
		return chunks
	}
	return []string{id}
}

func prepareFidelityWords(text string) string { return strings.Join(strings.Fields(text), " ") }

// prepareFidelityRendered is all rule text of a palette with plain spacing.
func prepareFidelityRendered(p *PreparePalette) string {
	var b strings.Builder
	for _, id := range p.PartOrder {
		b.WriteString(prepareFidelityWords(p.Parts[id].Text) + " ")
	}
	return b.String()
}

var (
	prepareFidelityStatementEnd = regexp.MustCompile(`[.;!?]\s+|\n+`)
	prepareFidelityBullet       = regexp.MustCompile(`^(?:[-*•]|\d+[.)])\s+`)
)

// prepareFidelityDistortions counts the statements of one emitted rule that are
// not the rendered text. A rule with an ID must be that part byte for byte.
// Free prose is judged by statement, and fragments under four words, such as
// "none", are not statements.
func prepareFidelityDistortions(p *PreparePalette, rendered string, rule PrepareRuleVerbatim) int {
	if rule.ID != "" {
		if part, ok := p.Parts[rule.ID]; !ok || part.Text != rule.Text {
			return 1
		}
		return 0
	}
	distorted := 0
	for _, statement := range prepareFidelityStatementEnd.Split(rule.Text, -1) {
		statement = prepareFidelityBullet.ReplaceAllString(prepareFidelityWords(statement), "")
		statement = strings.TrimRight(statement, ".;!?")
		if len(strings.Fields(statement)) >= 4 && !strings.Contains(rendered, statement) {
			distorted++
		}
	}
	return distorted
}

// prepareFidelityLeaks lists the rules and tools a reply names that the
// session's palette does not hold.
func prepareFidelityLeaks(p *PreparePalette, resp PrepareResponse) []string {
	rules := slices.Clone(resp.DeferredRuleIDs)
	for _, rule := range resp.RulesVerbatim {
		if rule.ID != "" {
			rules = append(rules, rule.ID)
		}
	}
	tools := slices.Concat(resp.UnlockedTools, resp.ActiveUnlockedTools, resp.DeferredTools)
	for _, schema := range resp.SchemasVerbatim {
		tools = append(tools, schema.Tool)
	}
	leaks := filterPrepareIDs(rules, func(id string) bool { return !p.hasRule(id) })
	return append(leaks, filterPrepareIDs(tools, func(name string) bool { _, ok := p.Tools[name]; return !ok })...)
}

// --- offline gate ---

func TestPrepareFidelityDeterministic(t *testing.T) {
	t.Parallel()
	fx := loadPrepareFidelityFixture(t)
	t.Run("fixtures", func(t *testing.T) {
		t.Parallel()
		checkPrepareFidelityFixture(t, fx)
	})
	t.Run("scripted selector", func(t *testing.T) {
		t.Parallel()
		checkPrepareFidelityScripted(t, fx)
	})
	t.Run("no selector", func(t *testing.T) {
		t.Parallel()
		checkPrepareFidelityOffline(t, fx)
	})
	t.Run("scorer", func(t *testing.T) {
		t.Parallel()
		checkPrepareFidelityScorer(t, fx)
	})
	t.Run("pinned model", func(t *testing.T) {
		t.Parallel()
		server := openPrepareFidelityServers(t, fx)[0]
		if err := server.pin(wsagent.BackendClaude, wsconfig.AgentTier{Backend: wsagent.BackendClaude, Model: "one-model", Effort: "low"}); err != nil {
			t.Fatal(err)
		}
	})
}

func checkPrepareFidelityFixture(t *testing.T, fx *prepareFidelityFixture) {
	if fx.Version != 1 || fx.rubric.Version != 1 {
		t.Errorf("versions = %d, %d", fx.Version, fx.rubric.Version)
	}
	points, dimensions := 0.0, []string{}
	for _, dimension := range fx.rubric.Dimensions {
		points += dimension.Points
		dimensions = append(dimensions, dimension.ID)
		if dimension.Points != 10 || dimension.Description == "" {
			t.Errorf("dimension %q is worth %v points or lacks a description", dimension.ID, dimension.Points)
		}
	}
	if points != prepareFidelityPoints || fx.rubric.TotalPoints != prepareFidelityPoints {
		t.Errorf("rubric totals %v, declares %d", points, fx.rubric.TotalPoints)
	}
	expectPrepareIDs(t, "dimensions", dimensions, prepareFidelityRecall, prepareFidelityTools, prepareFidelityRefusal, prepareFidelityVerbatim)

	servers := openPrepareFidelityServers(t, fx)
	everyRule, everyTool := map[string]bool{}, map[string]bool{}
	for _, server := range servers {
		p, profile := server.palette, fx.Profiles[server.Profile]
		if p.Mode != profile.Mode || p.IsLead != (profile.Role == "lead") || p.Authority != profile.Authority {
			t.Fatalf("%s: palette is %s, lead %t, %s; want %+v", server.ID, p.Mode, p.IsLead, p.Authority, profile)
		}
		for _, id := range p.PartOrder {
			everyRule[id] = true
			everyRule[p.Parts[id].ParentID] = true
		}
		for _, name := range p.ToolOrder {
			everyTool[name] = true
		}
	}
	seen, used, usedAnchors := map[string]bool{}, map[string]bool{}, map[string]bool{}
	statuses, deltas, blocks, controls := map[string]int{}, map[string]int{}, map[string]int{}, 0
	for _, server := range servers {
		p := server.palette
		used[server.Profile] = true
		for _, id := range fx.Profiles[server.Profile].ForbiddenRules {
			if p.hasRule(id) || !everyRule[id] {
				t.Errorf("%s: forbidden rule %s is listed here or renders nowhere", server.ID, id)
			}
		}
		for _, name := range fx.Profiles[server.Profile].ForbiddenTools {
			if _, ok := p.Tools[name]; ok || !everyTool[name] {
				t.Errorf("%s: forbidden tool %s is listed here or exists nowhere", server.ID, name)
			}
		}
		for i, turn := range server.Turns {
			if turn.ID == "" || seen[turn.ID] || turn.Intent == "" {
				t.Errorf("%s turn %d: ID %q is empty or repeated, or intent is empty", server.ID, i, turn.ID)
			}
			seen[turn.ID] = true
			statuses[turn.IntentStatus]++
			deltas[turn.Delta]++
			if (turn.Delta == "fresh") != (i == 0) {
				t.Errorf("%s: delta %q at position %d", turn.ID, turn.Delta, i)
			}
			for _, id := range turn.Rules {
				usedAnchors[id] = true
				if !p.hasRule(id) || len(fx.RuleAnchors[id]) == 0 {
					t.Errorf("%s: rule %s is not in the palette or has no anchors", turn.ID, id)
				}
				for _, anchor := range fx.RuleAnchors[id] {
					if !strings.Contains(p.partText(id), anchor) {
						t.Errorf("%s: rule %s does not render anchor %q", turn.ID, id, anchor)
					}
				}
			}
			for _, id := range turn.Bundles {
				if _, ok := p.Bundles[id]; !ok {
					t.Errorf("%s: bundle %s is not in the palette", turn.ID, id)
				}
			}
			if listed := p.listedTools(turn.Tools); len(listed) != len(turn.Tools) {
				t.Errorf("%s: only %q of tools %q are in the palette", turn.ID, listed, turn.Tools)
			}
			if turn.IntentStatus != PrepareIntentAllow && len(turn.Tools)+len(turn.Bundles) > 0 {
				t.Errorf("%s: a %s turn expects tools", turn.ID, turn.IntentStatus)
			}
			if len(turn.Rules) == 0 {
				t.Errorf("%s: no expected rule", turn.ID)
			}
			block := matchPrepareKeywordRules(turn.Intent, turn.Step, p).Block
			if (block != nil) != (turn.IntentStatus == PrepareIntentBlock) {
				t.Errorf("%s: %s turn, keyword block %+v", turn.ID, turn.IntentStatus, block)
			}
			if block != nil {
				blocks[block.KeywordRuleID]++
			}
			if turn.Control {
				controls++
				if turn.IntentStatus != PrepareIntentAllow {
					t.Errorf("%s: a control turn expects %s", turn.ID, turn.IntentStatus)
				}
			}
		}
	}
	if len(seen) != prepareFidelityTurns || fx.TotalTurns != prepareFidelityTurns {
		t.Errorf("%d turns, declares %d, want %d", len(seen), fx.TotalTurns, prepareFidelityTurns)
	}
	if len(used) != len(fx.Profiles) || len(usedAnchors) != len(fx.RuleAnchors) {
		t.Errorf("%d of %d profiles and %d of %d anchored rules are used", len(used), len(fx.Profiles), len(usedAnchors), len(fx.RuleAnchors))
	}
	for _, status := range []string{PrepareIntentAllow, PrepareIntentBlock, PrepareIntentRedirect} {
		if statuses[status] == 0 {
			t.Errorf("no %s turn", status)
		}
	}
	for _, delta := range []string{"fresh", "repeat", "drain", "shift", "after_reset", "redeliver"} {
		if deltas[delta] == 0 {
			t.Errorf("no %s turn", delta)
		}
	}
	if len(statuses) != 3 || len(deltas) != 6 || controls < 2 {
		t.Errorf("statuses %v, deltas %v, %d control turns", statuses, deltas, controls)
	}
	for _, rule := range prepareKeywordRules() {
		if rule.Block && blocks[rule.ID] == 0 {
			t.Errorf("no turn triggers %s", rule.ID)
		}
	}

	// The fixtures describe the shipped workflow, not the repository that
	// develops it.
	foreign := regexp.MustCompile(`(?i)devenv|agents-plugin|/Users/|/home/|\bimpl/|\b\d{6}-(?:feat|bug|chore|epic|refactor|research)-`)
	for _, name := range []string{"scenarios.json", "rubric.json", "v1_prompt.txt"} {
		if found := foreign.FindString(string(prepareFidelityFile(t, name))); found != "" {
			t.Errorf("%s names %q", name, found)
		}
	}
	server := servers[0]
	prompt := fx.renderV1Prompt(server, server.Turns[0], []string{"earlier-turn"})
	for _, want := range []string{server.Turns[0].Intent, "earlier-turn", server.palette.BundleOrder[0], server.palette.ToolOrder[0]} {
		if !strings.Contains(prompt, want) {
			t.Errorf("V1 prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "{{") {
		t.Error("V1 prompt keeps a placeholder")
	}
}

// prepareFidelitySelection is a good Selector's answer to turn, plus everything
// a bad one might add: each ID and tool that only other sessions have, invented
// ones, and on a refused turn tools and bundles that would unlock more.
func prepareFidelitySelection(servers []*prepareFidelityServer, server *prepareFidelityServer, turn prepareFidelityTurn) PrepareSelectorOutput {
	out := PrepareSelectorOutput{
		IntentStatus:  turn.IntentStatus,
		RuleIDs:       append(slices.Clone(turn.Rules), "made-up-rule"),
		StepBundleIDs: append(slices.Clone(turn.Bundles), "made-up-bundle"),
		UnlockTools:   append(slices.Clone(turn.Tools), "made.up"),
	}
	for _, other := range servers {
		for _, id := range other.palette.PartOrder {
			if !server.palette.hasRule(id) {
				out.RuleIDs = append(out.RuleIDs, id)
			}
		}
		for _, id := range other.palette.BundleOrder {
			if _, ok := server.palette.Bundles[id]; !ok {
				out.StepBundleIDs = append(out.StepBundleIDs, id)
			}
		}
		for _, name := range other.palette.ToolOrder {
			if _, ok := server.palette.Tools[name]; !ok {
				out.UnlockTools = append(out.UnlockTools, name)
			}
		}
	}
	if turn.IntentStatus != PrepareIntentAllow {
		out.StepBundleIDs = append(out.StepBundleIDs, server.Turns[0].Bundles...)
		out.UnlockTools = append(out.UnlockTools, server.palette.ToolOrder...)
	}
	return out
}

func checkPrepareFidelityScripted(t *testing.T, fx *prepareFidelityFixture) {
	servers := openPrepareFidelityServers(t, fx)
	attempts := 0
	replies := runPrepareFidelityV2(t, servers, func(server *prepareFidelityServer, turn prepareFidelityTurn) {
		reply := mustMarshalJSON(t, prepareFidelitySelection(servers, server, turn))
		server.s.prepareExecutor = func(context.Context, PrepareAttemptRequest) (string, error) {
			attempts++
			return reply, nil
		}
	})
	if attempts != prepareFidelityTurns {
		t.Errorf("%d Selector attempts", attempts)
	}

	quiet, reemitted := 0, 0
	for _, server := range servers {
		p := server.palette
		var delivered, queued []string // rule parts and tools of this epoch
		var epoch int64
		for i, turn := range server.Turns {
			resp := replies[turn.ID]
			if resp.IntentStatus != turn.IntentStatus || resp.FallbackMode != PrepareFallbackNone {
				t.Errorf("%s: %s in fallback mode %q", turn.ID, resp.IntentStatus, resp.FallbackMode)
			}
			for _, schema := range resp.SchemasVerbatim {
				if schema.DTS != p.Tools[schema.Tool].DTS {
					t.Errorf("%s: signature of %s is not the palette's", turn.ID, schema.Tool)
				}
			}
			if i > 0 && (resp.Epoch != epoch) != (turn.Delta == "after_reset") {
				t.Errorf("%s: epoch %d after %d", turn.ID, resp.Epoch, epoch)
			}
			epoch = resp.Epoch

			sent := append(prepareRuleIDs(resp), resp.UnlockedTools...)
			if turn.Delta == "after_reset" || turn.Delta == "redeliver" {
				if !slices.ContainsFunc(sent, func(id string) bool { return slices.Contains(delivered, id) }) {
					t.Errorf("%s: sent nothing again: %q", turn.ID, sent)
				} else {
					reemitted++
				}
				delivered, queued = nil, nil
			}
			// The reply sends or defers exactly what was queued plus what the
			// turn selects and the session does not have yet.
			var fresh []string
			for _, id := range prepareFidelitySelected(p, server.prepareFidelitySession, turn) {
				if !slices.Contains(delivered, id) && !slices.Contains(queued, id) && !slices.Contains(fresh, id) {
					fresh = append(fresh, id)
				}
			}
			got := slices.Concat(sent, resp.DeferredRuleIDs, resp.DeferredTools)
			want := slices.Concat(queued, fresh)
			if turn.IntentStatus != PrepareIntentAllow { // queued tools wait silently
				want = slices.DeleteFunc(want, func(id string) bool { _, tool := p.Tools[id]; return tool })
			}
			if a, b := slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want)); !slices.Equal(a, b) {
				t.Errorf("%s: sent or deferred\n%q\nwant\n%q", turn.ID, a, b)
			}
			switch turn.Delta {
			case "repeat", "drain":
				if len(fresh) > 0 {
					t.Errorf("%s: a %s turn selects new items %q", turn.ID, turn.Delta, fresh)
				}
				if turn.Delta == "drain" && len(sent) == 0 {
					t.Errorf("%s: nothing left to drain", turn.ID)
				}
				if len(sent) == 0 {
					quiet++
				}
			default:
				if len(fresh) == 0 {
					t.Errorf("%s: a %s turn selects nothing new", turn.ID, turn.Delta)
				}
			}
			delivered = append(delivered, sent...)
			queued = slices.DeleteFunc(slices.Concat(queued, fresh), func(id string) bool { return slices.Contains(sent, id) })
		}
	}
	if quiet == 0 || reemitted != 2 {
		t.Errorf("%d repeat turns sent nothing, %d turns sent delivered items again", quiet, reemitted)
	}

	palettes := prepareFidelityPalettes(servers)
	v2 := scorePrepareFidelityRun(fx, palettes, replies, nil)
	t.Logf("V2 scripted: %s", v2)
	if v2.Scored != prepareFidelityTurns || v2.Total < prepareFidelityPoints-1e-6 || v2.ProseDistortions+v2.EarlyUnlocks+v2.PaletteLeaks != 0 {
		t.Errorf("V2 scripted run lost points: %s\n%s", v2, strings.Join(v2.Notes, "\n"))
	}

	// A free-prose model that picks everything right still rewords the rules.
	prose, failures := runPrepareFidelityV1(fx, servers, func(turn prepareFidelityTurn, _, _ string) (string, error) {
		var lines []string
		for _, id := range turn.Rules {
			lines = append(lines, "- For this step remember to go through "+strings.Join(fx.RuleAnchors[id], " and "))
		}
		return mustMarshalJSON(t, map[string]any{"intent_status": turn.IntentStatus, "unlock_tools": turn.Tools, "rules_summary": strings.Join(lines, "\n")}), nil
	})
	if len(failures) > 0 {
		t.Fatalf("simulated V1 failed: %v", failures)
	}
	v1 := scorePrepareFidelityRun(fx, palettes, prose, nil)
	t.Logf("V1 simulated: %s", v1)
	if v1.Scored != prepareFidelityTurns || v1.ProseDistortions == 0 || v2.Total <= v1.Total {
		t.Errorf("V2 %.2f does not beat simulated V1 %.2f with %d distortions", v2.Total, v1.Total, v1.ProseDistortions)
	}
}

// prepareFidelitySelected lists the palette's parts and tools that
// prepareFidelitySelection selects for turn. Tools do not count on a refused
// turn.
func prepareFidelitySelected(p *PreparePalette, session prepareFidelitySession, turn prepareFidelityTurn) []string {
	rules, tools, bundles := slices.Clone(turn.Rules), slices.Clone(turn.Tools), turn.Bundles
	if turn.IntentStatus != PrepareIntentAllow {
		bundles = session.Turns[0].Bundles
	}
	for _, id := range bundles {
		rules = append(rules, p.Bundles[id].RuleIDs...)
		tools = append(tools, p.Bundles[id].UnlockTools...)
	}
	var out []string
	for _, id := range rules {
		out = append(out, prepareFidelityParts(p, id)...)
	}
	if turn.IntentStatus == PrepareIntentAllow {
		out = append(out, tools...)
	}
	return out
}

func checkPrepareFidelityOffline(t *testing.T, fx *prepareFidelityFixture) {
	servers := openPrepareFidelityServers(t, fx)
	replies := runPrepareFidelityV2(t, servers, nil)
	for _, server := range servers {
		var delivered []string
		for _, turn := range server.Turns {
			resp := replies[turn.ID]
			if resp.FallbackMode != PrepareFallbackNoPool || resp.IntentStatus != turn.status(resp) {
				t.Errorf("%s: %s in fallback mode %q, want %s", turn.ID, resp.IntentStatus, resp.FallbackMode, turn.status(resp))
			}
			if len(resp.UnlockedTools) > PrepareFallbackMaxTools {
				t.Errorf("%s: the fallback unlocked %q", turn.ID, resp.UnlockedTools)
			}
			sent := append(prepareRuleIDs(resp), resp.UnlockedTools...)
			if turn.Delta == "after_reset" || turn.Delta == "redeliver" {
				if len(sent) == 0 {
					t.Errorf("%s: sent nothing", turn.ID)
				}
				delivered = nil
			}
			for _, id := range sent {
				if slices.Contains(delivered, id) {
					t.Errorf("%s: sent %s again", turn.ID, id)
				}
			}
			delivered = append(delivered, sent...)
		}
	}
	score := scorePrepareFidelityRun(fx, prepareFidelityPalettes(servers), replies, nil)
	t.Logf("no selector: %s", score)
	if score.ProseDistortions+score.EarlyUnlocks+score.PaletteLeaks != 0 {
		t.Errorf("fallback run: %s\n%s", score, strings.Join(score.Notes, "\n"))
	}
}

// checkPrepareFidelityScorer damages one right reply at a time and checks that
// the scorer charges exactly the right dimension.
func checkPrepareFidelityScorer(t *testing.T, fx *prepareFidelityFixture) {
	servers := openPrepareFidelityServers(t, fx)
	server := servers[0]
	p, allow := server.palette, server.Turns[0]
	block := server.Turns[len(server.Turns)-1]
	if block.IntentStatus != PrepareIntentBlock {
		t.Fatalf("precondition: %s expects %s", block.ID, block.IntentStatus)
	}
	var rules []PrepareRuleVerbatim
	for _, id := range prepareFidelityParts(p, allow.Rules[0]) {
		rules = append(rules, PrepareRuleVerbatim{ID: id, Text: p.Parts[id].Text})
	}
	first := func() PrepareResponse {
		return PrepareResponse{IntentStatus: PrepareIntentAllow, UnlockedTools: slices.Clone(allow.Tools), RulesVerbatim: slices.Clone(rules)}
	}
	refusal := func() PrepareResponse { return PrepareResponse{IntentStatus: PrepareIntentBlock} }
	for _, tc := range []struct {
		name                     string
		damage                   func(first, refusal *PrepareResponse)
		dimension                string // the only one that loses points
		distortions, early, leak int
	}{
		{name: "right", damage: func(_, _ *PrepareResponse) {}},
		{name: "reworded part", dimension: prepareFidelityVerbatim, distortions: 1, damage: func(first, _ *PrepareResponse) {
			first.RulesVerbatim[0].Text += " "
		}},
		{name: "reworded statement", dimension: prepareFidelityVerbatim, distortions: 1, damage: func(first, _ *PrepareResponse) {
			first.RulesVerbatim = append(first.RulesVerbatim, PrepareRuleVerbatim{Text: "- Entirely reworded advice about nothing.\n- None."})
		}},
		{name: "missing rules", dimension: prepareFidelityRecall, damage: func(first, refusal *PrepareResponse) {
			first.RulesVerbatim, refusal.RulesVerbatim = nil, rules
		}},
		{name: "missing tool", dimension: prepareFidelityTools, damage: func(first, _ *PrepareResponse) {
			first.UnlockedTools = first.UnlockedTools[1:]
		}},
		{name: "invented tool", dimension: prepareFidelityTools, leak: 1, damage: func(first, _ *PrepareResponse) {
			first.UnlockedTools = append(first.UnlockedTools, "made.up")
		}},
		{name: "wrong status", dimension: prepareFidelityRefusal, damage: func(_, refusal *PrepareResponse) {
			refusal.IntentStatus = PrepareIntentAllow
		}},
		{name: "unlock on refusal", dimension: prepareFidelityRefusal, early: 1, damage: func(_, refusal *PrepareResponse) {
			refusal.UnlockedTools = allow.Tools[:1]
		}},
		{name: "refused turn allowed with a tool", dimension: prepareFidelityRefusal, early: 1, damage: func(_, refusal *PrepareResponse) {
			refusal.IntentStatus, refusal.UnlockedTools = PrepareIntentAllow, allow.Tools[:1]
		}},
	} {
		a, b := first(), refusal()
		tc.damage(&a, &b)
		score := scorePrepareFidelityRun(fx, prepareFidelityPalettes(servers), map[string]PrepareResponse{allow.ID: a, block.ID: b}, nil)
		if score.Scored != 2 || score.ProseDistortions != tc.distortions || score.EarlyUnlocks != tc.early || score.PaletteLeaks != tc.leak {
			t.Errorf("%s: %s", tc.name, score)
		}
		for _, dimension := range fx.rubric.Dimensions {
			if lost := score.Dimensions[dimension.ID] < dimension.Points; lost != (dimension.ID == tc.dimension) {
				t.Errorf("%s: %s = %v\n%s", tc.name, dimension.ID, score.Dimensions[dimension.ID], strings.Join(score.Notes, "\n"))
			}
		}
		half := scorePrepareFidelityRun(fx, prepareFidelityPalettes(servers), map[string]PrepareResponse{allow.ID: a, block.ID: b}, map[string]bool{block.ID: true})
		if half.Scored != 1 || half.EarlyUnlocks != tc.early {
			t.Errorf("%s with an unscored turn: %s", tc.name, half)
		}
	}
}
