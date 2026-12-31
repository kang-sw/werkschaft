package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Encoded-size limits of the free-text reply fields a model writes.
const (
	prepareNoteTextMaxByte = 1200
	prepareFlowTextMaxByte = 1000
)

// prepareInjection is the input of one injectPrepareResponse call.
type prepareInjection struct {
	Palette        *PreparePalette
	Selection      PrepareSelectorOutput
	Rationale      []PrepareRationaleItem // what its queries found, best first
	FallbackMode   string
	Intent, Step   string
	ForceRedeliver bool
	// Diagnostics are the server's own notices. They follow the selection's
	// situational_note, one per line, and are never shortened for a selection.
	Diagnostics []string
}

// injectPrepareResponse turns a selection into the reply: verbatim rule text,
// tool signatures, and notes the ledger has not delivered yet, then rationale,
// within PrepareResponseByteCap encoded bytes. It records in ledger what the
// reply carries and queues the rules and tools left over. It does no I/O, so it
// can run inside updatePrepareLedger and the reply always matches the committed
// ledger.
func injectPrepareResponse(ledger *PrepareLedger, in prepareInjection) (PrepareResponse, error) {
	ledger.ensureInitialized()
	if in.ForceRedeliver {
		ledger.ClearDelivered()
	}
	allow := in.Selection.IntentStatus == PrepareIntentAllow
	d := prepareDelivery{
		ledger: ledger, palette: in.Palette, in: in,
		note:  clipPrepareEncoded(strings.TrimSpace(in.Selection.SituationalNote), prepareNoteTextMaxByte),
		rules: ledger.ruleQueue(in),
	}
	if allow {
		d.tools = ledger.toolQueue(in)
	}
	d.flow = clipPrepareEncoded(d.flowOverview(), prepareFlowTextMaxByte)
	if err := d.fit(); err != nil {
		return PrepareResponse{}, err
	}

	resp := d.response()
	for _, schema := range resp.SchemasVerbatim {
		if !slices.Contains(ledger.UnlockedTools, schema.Tool) {
			ledger.UnlockedTools = append(ledger.UnlockedTools, schema.Tool)
		}
		ledger.DeliveredSchemas[schema.Tool] = in.Palette.Tools[schema.Tool].Hash
	}
	for _, rule := range resp.RulesVerbatim {
		ledger.DeliveredSections[rule.ID] = in.Palette.Parts[rule.ID].Hash
	}
	for _, note := range d.notes {
		ledger.DeliveredNotes[note.id()] = note.Hash
	}
	// The reply may list only some deferred IDs; the ledger keeps them all.
	ledger.PendingRuleIDs = deferredPrepareIDs(d.rules)
	if allow {
		ledger.PendingTools = deferredPrepareIDs(d.tools)
	}
	return resp, nil
}

// ruleQueue lists the undelivered parts to send, most urgent first: deferred
// parts the caller names, other deferred parts, selected rules, bundle rules.
func (l *PrepareLedger) ruleQueue(in prepareInjection) []prepareQueued {
	var named, waiting []string
	text := in.Intent + "\n" + in.Step
	for _, id := range l.PendingRuleIDs {
		if namesPrepareID(text, id) || namesPrepareID(text, in.Palette.Parts[id].ParentID) {
			named = append(named, id)
		} else {
			waiting = append(waiting, id)
		}
	}
	ids := slices.Concat(named, waiting, in.Selection.RuleIDs)
	for _, bundle := range in.Selection.StepBundleIDs {
		ids = append(ids, in.Palette.Bundles[bundle].RuleIDs...)
	}
	var expanded []string
	for _, id := range ids {
		if chunks := in.Palette.ParentChunks[id]; len(chunks) > 0 {
			expanded = append(expanded, chunks...)
		} else {
			expanded = append(expanded, id)
		}
	}
	var queue []prepareQueued
	for _, id := range in.Palette.undeliveredRules(l, expanded) {
		queue = append(queue, prepareQueued{id: id})
	}
	return queue
}

func (p *PreparePalette) undeliveredRules(l *PrepareLedger, ids []string) []string {
	return filterPrepareIDs(ids, func(id string) bool {
		part, ok := p.Parts[id]
		return ok && l.DeliveredSections[id] != part.Hash
	})
}

// toolQueue lists the tools to unlock: deferred ones still in the palette,
// then requested ones. A deterministic selection may request only a few.
func (l *PrepareLedger) toolQueue(in prepareInjection) []prepareQueued {
	requested := slices.Clone(in.Selection.UnlockTools)
	for _, bundle := range in.Selection.StepBundleIDs {
		requested = append(requested, in.Palette.Bundles[bundle].UnlockTools...)
	}
	undelivered := func(name string) bool {
		tool, ok := in.Palette.Tools[name]
		return ok && !(slices.Contains(l.UnlockedTools, name) && l.DeliveredSchemas[name] == tool.Hash)
	}
	// Delivered tools do not count, so asking again reaches the later ones.
	requested = filterPrepareIDs(requested, undelivered)
	if in.deterministic() && len(requested) > PrepareFallbackMaxTools {
		// Explicit requests beyond this turn's cap remain deferred. Hints alone
		// retain the legacy conservative subset; fit still caps actual unlocks.
		requested = slices.Concat(requested[:PrepareFallbackMaxTools], filterPrepareIDs(requested[PrepareFallbackMaxTools:], func(name string) bool {
			return namesPrepareTool(in.Intent, name) || namesPrepareTool(in.Step, name)
		}))
	}
	names := filterPrepareIDs(slices.Concat(l.PendingTools, requested), undelivered)
	var queue []prepareQueued
	for _, name := range names {
		queue = append(queue, prepareQueued{id: name})
	}
	return queue
}

func (in prepareInjection) deterministic() bool { return in.FallbackMode != PrepareFallbackNone }

// prepareQueued is one part or tool waiting to be sent.
type prepareQueued struct {
	id   string
	send bool
}

func deferredPrepareIDs(queue []prepareQueued) []string {
	var ids []string
	for _, item := range queue {
		if !item.send {
			ids = append(ids, item.id)
		}
	}
	return ids
}

// prepareDelivery decides which queued items one reply carries.
type prepareDelivery struct {
	ledger  *PrepareLedger
	palette *PreparePalette
	in      prepareInjection

	rules, tools []prepareQueued
	notes        []PrepareNoteIndexEntry // sent, unlike the queues above
	rationale    []PrepareRationaleItem  // sent
	flow, note   string
	cut          map[string]string // shortened text by part ID
	cutNote      string
	// deferredCap and activeCap limit how many IDs the reply lists; 0 is no
	// limit.
	deferredCap, activeCap int
}

// flowOverview is the Selector's, or else that of the first selected bundle
// that still has something to say.
func (d *prepareDelivery) flowOverview() string {
	if flow := strings.TrimSpace(d.in.Selection.FlowOverview); flow != "" {
		return flow
	}
	for _, id := range d.in.Selection.StepBundleIDs {
		bundle := d.palette.Bundles[id]
		if bundle.FlowOverview == "" {
			continue
		}
		for _, item := range d.rules {
			if slices.Contains(bundle.RuleIDs, item.id) || slices.Contains(bundle.RuleIDs, d.palette.Parts[item.id].ParentID) {
				return bundle.FlowOverview
			}
		}
	}
	return ""
}

func (d *prepareDelivery) response() PrepareResponse {
	shown := func(ids []string, limit int) []string {
		if limit > 0 && len(ids) > limit {
			return ids[:limit]
		}
		return ids
	}
	resp := PrepareResponse{
		IntentStatus:    d.in.Selection.IntentStatus,
		UnlockedTools:   []string{},
		FlowOverview:    d.flow,
		RulesVerbatim:   []PrepareRuleVerbatim{},
		SchemasVerbatim: []PrepareSchemaVerbatim{},
		Notes:           []PrepareNoteItem{},
		Rationale:       d.rationale,
		Epoch:           d.ledger.Epoch,
		FallbackMode:    d.in.FallbackMode,
	}
	for _, item := range d.tools {
		if item.send {
			resp.UnlockedTools = append(resp.UnlockedTools, item.id)
			resp.SchemasVerbatim = append(resp.SchemasVerbatim, PrepareSchemaVerbatim{Tool: item.id, DTS: d.palette.Tools[item.id].DTS})
		}
	}
	for _, item := range d.rules {
		if item.send {
			text, ok := d.cut[item.id]
			if !ok {
				text = d.palette.Parts[item.id].Text
			}
			resp.RulesVerbatim = append(resp.RulesVerbatim, PrepareRuleVerbatim{ID: item.id, Text: text})
		}
	}
	for _, note := range d.notes {
		resp.Notes = append(resp.Notes, note.item())
	}
	active := d.palette.listedTools(slices.Concat(d.ledger.UnlockedTools, resp.UnlockedTools))
	resp.ActiveUnlockedTools = shown(active, d.activeCap)
	activeNote := ""
	if len(resp.ActiveUnlockedTools) < len(active) {
		activeNote = fmt.Sprintf("active_unlocked_tools lists %d of %d tools to fit the reply.", len(resp.ActiveUnlockedTools), len(active))
	}
	notes := make([]string, 0, len(d.in.Diagnostics)+3)
	for _, line := range slices.Concat([]string{d.note}, d.in.Diagnostics, []string{activeNote, d.cutNote}) {
		if line != "" {
			notes = append(notes, line)
		}
	}
	resp.SituationalNote = strings.Join(notes, "\n")
	resp.DeferredRuleIDs = shown(deferredPrepareIDs(d.rules), d.deferredCap)
	resp.DeferredTools = shown(deferredPrepareIDs(d.tools), d.deferredCap)
	resp.Truncated = len(resp.DeferredRuleIDs)+len(resp.DeferredTools) > 0
	return resp
}

// room is how many encoded bytes the reply has left; negative is over the cap.
func (d *prepareDelivery) room() (int, error) {
	data, err := json.Marshal(d.response())
	return PrepareResponseByteCap - len(data), err
}

// fit marks what the reply carries: one rule part first, so signatures cannot
// crowd out the rules, then tools, then more parts, then notes and rationale.
func (d *prepareDelivery) fit() error {
	if len(d.rules) > 0 {
		d.rules[0].send = true
	}
	if err := d.makeRoom(); err != nil {
		return err
	}
	unlocked := 0
	for i := range d.tools {
		if d.in.deterministic() && unlocked == PrepareFallbackMaxTools {
			break
		}
		if err := d.try(&d.tools[i]); err != nil {
			return err
		}
		if d.tools[i].send {
			unlocked++
		}
	}
	skipped := map[string]bool{}
	for i := range d.rules {
		item := &d.rules[i]
		parent := d.palette.Parts[item.id].ParentID
		// Chunks of one part are sent in order.
		if item.send || parent != "" && skipped[parent] {
			continue
		}
		if err := d.try(item); err != nil {
			return err
		}
		skipped[parent] = !item.send
	}
	return d.fitMemory()
}

// fitMemory adds the selected notes and then the rationale that still fit,
// each within its own cap. What does not fit is dropped, not queued.
func (d *prepareDelivery) fitMemory() error {
	if selected := d.palette.undeliveredNotes(d.ledger, d.in.Selection.NoteKeys); len(selected) > 0 {
		limit := PrepareNoteByteCapWorker
		if d.palette.IsLead {
			limit = PrepareNoteByteCapLead
		}
		room, err := d.room()
		if err != nil {
			return err
		}
		// The reply already counts the empty array.
		d.notes, err = fitPrepareItems(selected, min(limit, room+len("[]")), func(n PrepareNoteIndexEntry) any { return n.item() })
		if err != nil {
			return err
		}
	}
	if len(d.in.Rationale) == 0 {
		return nil
	}
	room, err := d.room()
	if err != nil {
		return err
	}
	// The reply omits an empty rationale field, name and all.
	d.rationale, err = fitPrepareItems(d.in.Rationale, min(PrepareRationaleByteCap, room-len(`"rationale":,`)), func(r PrepareRationaleItem) any { return r })
	return err
}

func (n PrepareNoteIndexEntry) item() PrepareNoteItem {
	return PrepareNoteItem{Key: n.Key, Layer: n.Layer, Value: n.Value}
}

func (d *prepareDelivery) try(item *prepareQueued) error {
	item.send = true
	room, err := d.room()
	if room < 0 || err != nil {
		item.send = false
	}
	return err
}

// makeRoom gets the envelope and the first rule part under the cap. It lists
// fewer deferred IDs, drops the flow overview, shortens the selection's note,
// lists fewer active tools, and as a last resort cuts the part, so a part that
// never fits cannot stay deferred forever.
func (d *prepareDelivery) makeRoom() error {
	room, err := d.room()
	halve := func(limit *int, longest int) {
		if room >= 0 || err != nil {
			return
		}
		for *limit = longest; room < 0 && err == nil && *limit > 1; {
			*limit = (*limit + 1) / 2
			room, err = d.room()
		}
	}
	halve(&d.deferredCap, max(len(d.rules), len(d.tools)))
	if room < 0 && err == nil {
		d.flow = ""
		room, err = d.room()
	}
	if room < 0 && err == nil {
		d.note = clipPrepareEncoded(d.note, prepareNoteTextMaxByte/4)
		room, err = d.room()
	}
	halve(&d.activeCap, len(d.ledger.UnlockedTools))
	if room < 0 && err == nil && len(d.rules) > 0 {
		id := d.rules[0].id
		d.cutNote = fmt.Sprintf("Rule part %s is cut short to fit the reply.", id)
		d.cut = map[string]string{id: ""}
		if room, err = d.room(); err == nil {
			d.cut[id] = clipPrepareEncoded(d.palette.Parts[id].Text, room)
		}
	}
	return err
}

// clipPrepareEncoded returns the longest prefix of text, cut between runes,
// whose JSON encoding takes at most limit bytes.
func clipPrepareEncoded(text string, limit int) string {
	size := 0
	for i, r := range text {
		width := utf8.RuneLen(r)
		switch {
		case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t':
			width = 2
		case r < 0x20 || r == '<' || r == '>' || r == '&' || r == '\u2028' || r == '\u2029' || r == utf8.RuneError:
			width = 6
		}
		if size += width; size > limit {
			return text[:i]
		}
	}
	return text
}

// namesPrepareID reports whether text holds id as a whole token. A sentence's
// final period does not extend the token; a chunk suffix does.
func namesPrepareID(text, id string) bool {
	if id == "" {
		return false
	}
	inToken := func(s string) bool {
		if s == "" {
			return false
		}
		c := s[0]
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_' || c == '#'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], id)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(id)
		after := text[end:]
		if !(start > 0 && (inToken(text[start-1:]) || text[start-1] == '.')) && !inToken(after) &&
			!(strings.HasPrefix(after, ".") && inToken(after[1:])) {
			return true
		}
		from = start + 1
	}
}

// namesPrepareTool recognizes a canonical name as one case-sensitive token.
// Sentence periods and surrounding punctuation are allowed; identifier, path,
// alias, and Unicode-letter extensions cannot turn a substring into a tool.
func namesPrepareTool(text, name string) bool {
	if name == "" {
		return false
	}
	for _, token := range strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-/#\\", r)
	}) {
		if strings.TrimRight(token, ".") == name {
			// Unlike dotted tool names, compact is also an ordinary verb.
			// Use the catalog's action matcher so a mention cannot bypass it.
			if name == "compact" {
				for _, rule := range prepareKeywordRules() {
					if rule.ID == "hint-action-compact" {
						return prepareHintMatchesCanonical(prepareSentences(text), rule, name)
					}
				}
				return false
			}
			return true
		}
	}
	return false
}

// deterministicPrepareSelection answers from keyword rules and exact tool names. It
// blocks only on an explicit prohibition and never redirects. Without any
// keyword match it selects the bundles and parts whose whole ID the caller's
// words spell out. Notes come from their own word match. injectPrepareResponse
// caps the tools it unlocks.
func deterministicPrepareSelection(intent, step string, palette *PreparePalette, match prepareKeywordMatch) PrepareSelectorOutput {
	notes := matchPrepareNotes(intent, step, palette)
	if block := match.Block; block != nil {
		return PrepareSelectorOutput{
			IntentStatus: PrepareIntentBlock, RuleIDs: match.RuleIDs, NoteKeys: notes,
			SituationalNote: fmt.Sprintf("Blocked: %q matches rule %s. %s", block.Keyword, block.RuleID, block.Reason),
		}
	}
	out := PrepareSelectorOutput{
		IntentStatus: PrepareIntentAllow, RuleIDs: match.RuleIDs,
		StepBundleIDs: match.StepBundleIDs, UnlockTools: match.UnlockTools, NoteKeys: notes,
	}
	hinted := len(out.RuleIDs)+len(out.StepBundleIDs)+len(out.UnlockTools) > 0
	// Exact canonical names take priority over hinted tools under the fallback
	// cap, including when the surrounding prose also matches a keyword rule.
	named := filterPrepareIDs(palette.ToolOrder, func(name string) bool {
		_, eligible := palette.Tools[name]
		return eligible && (namesPrepareTool(intent, name) || namesPrepareTool(step, name))
	})
	out.UnlockTools = filterPrepareIDs(slices.Concat(named, out.UnlockTools), func(string) bool { return true })
	if hinted {
		return out
	}
	words := prepareIDTokens(intent + "\n" + step)
	spelledOut := func(id string) bool {
		tokens := prepareIDTokens(id)
		for _, token := range tokens {
			if !slices.Contains(words, token) {
				return false
			}
		}
		return len(tokens) > 0
	}
	out.StepBundleIDs = filterPrepareIDs(palette.BundleOrder, spelledOut)
	var rules []string
	for _, id := range palette.PartOrder {
		rules = append(rules, palette.Parts[id].ParentID, id)
	}
	out.RuleIDs = filterPrepareIDs(rules, spelledOut)
	return out
}

func prepareIDTokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}
