package mcp

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// prepareInjection is the input of one injectPrepareResponse call.
type prepareInjection struct {
	Palette        *PreparePalette
	Selection      PrepareSelectorOutput
	Rationale      []PrepareRationaleItem
	FallbackMode   string
	Intent, Step   string
	ForceRedeliver bool
	Diagnostics    []string
}

// injectPrepareResponse assembles full verbatim content and records precisely
// that delivery. The caller must persist any spill before committing the ledger.
// Selector indexes and history are bounded separately; delivery is never clipped.
func injectPrepareResponse(ledger *PrepareLedger, in prepareInjection) (PrepareResponse, error) {
	ledger.ensureInitialized()
	if in.ForceRedeliver {
		ledger.ClearDelivered()
	}
	rules := ledger.prepareRuleIDs(in)
	tools := []string{}
	if in.Selection.IntentStatus == PrepareIntentAllow {
		tools = ledger.prepareToolIDs(in)
	}
	resp := PrepareResponse{
		IntentStatus: in.Selection.IntentStatus, UnlockedTools: tools,
		RulesVerbatim: []PrepareRuleVerbatim{}, SchemasVerbatim: []PrepareSchemaVerbatim{}, Notes: []PrepareNoteItem{},
		DeferredRuleIDs: []string{}, DeferredTools: []string{},
		FlowOverview: in.Selection.FlowOverview, Epoch: ledger.Epoch, FallbackMode: in.FallbackMode,
	}
	for _, id := range rules {
		part := in.Palette.Parts[id]
		resp.RulesVerbatim = append(resp.RulesVerbatim, PrepareRuleVerbatim{ID: id, Text: part.Text})
		ledger.DeliveredSections[id] = part.Hash
	}
	for _, name := range tools {
		tool := in.Palette.Tools[name]
		resp.SchemasVerbatim = append(resp.SchemasVerbatim, PrepareSchemaVerbatim{Tool: name, DTS: tool.DTS})
		ledger.DeliveredSchemas[name] = tool.Hash
		if !slices.Contains(ledger.UnlockedTools, name) {
			ledger.UnlockedTools = append(ledger.UnlockedTools, name)
		}
	}
	resp.ActiveUnlockedTools = in.Palette.listedTools(ledger.UnlockedTools)
	if strings.TrimSpace(resp.FlowOverview) == "" {
		for _, id := range in.Selection.StepBundleIDs {
			bundle := in.Palette.Bundles[id]
			if bundle.FlowOverview != "" && slices.ContainsFunc(rules, func(id string) bool { return slices.Contains(bundle.RuleIDs, id) }) {
				resp.FlowOverview = bundle.FlowOverview
				break
			}
		}
	}
	notices := []string{}
	for _, notice := range slices.Concat([]string{in.Selection.SituationalNote}, in.Diagnostics) {
		if notice != "" {
			notices = append(notices, notice)
		}
	}
	resp.SituationalNote = strings.Join(notices, "\n")
	limit := PrepareNoteByteCapWorker
	if in.Palette.IsLead {
		limit = PrepareNoteByteCapLead
	}
	notes, err := fitPrepareItems(in.Palette.undeliveredNotes(ledger, in.Selection.NoteKeys), limit, func(n PrepareNoteIndexEntry) any { return n.item() })
	if err != nil {
		return PrepareResponse{}, err
	}
	for _, note := range notes {
		resp.Notes = append(resp.Notes, note.item())
		ledger.DeliveredNotes[note.id()] = note.Hash
	}
	resp.Rationale, err = fitPrepareItems(in.Rationale, PrepareRationaleByteCap, func(r PrepareRationaleItem) any { return r })
	if err != nil {
		return PrepareResponse{}, err
	}
	// Consume only eligible legacy pending entries. Unknown/ineligible entries
	// survive for older readers and for a later palette; never enqueue new work.
	ledger.PendingRuleIDs = slices.DeleteFunc(ledger.PendingRuleIDs, func(id string) bool {
		part, ok := in.Palette.Parts[in.Palette.currentPrepareRuleID(id)]
		return ok && ledger.DeliveredSections[part.ID] == part.Hash
	})
	if in.Selection.IntentStatus == PrepareIntentAllow {
		ledger.PendingTools = slices.DeleteFunc(ledger.PendingTools, func(name string) bool {
			tool, ok := in.Palette.Tools[name]
			return ok && ledger.DeliveredSchemas[name] == tool.Hash && slices.Contains(ledger.UnlockedTools, name)
		})
	}
	return resp, nil
}

// prepareRuleIDs sends legacy pending parts first, prioritizing explicit names,
// then selected parts and bundle members, with full-content hash deduplication.
func (l *PrepareLedger) prepareRuleIDs(in prepareInjection) []string {
	var named, waiting []string
	text := in.Intent + "\n" + in.Step
	for _, old := range l.PendingRuleIDs {
		id := in.Palette.currentPrepareRuleID(old)
		if namesPrepareID(text, old) || namesPrepareID(text, id) {
			named = append(named, id)
		} else {
			waiting = append(waiting, id)
		}
	}
	ids := slices.Concat(named, waiting, in.Selection.RuleIDs)
	for _, bundle := range in.Selection.StepBundleIDs {
		ids = append(ids, in.Palette.Bundles[bundle].RuleIDs...)
	}
	return filterPrepareIDs(ids, func(id string) bool {
		part, ok := in.Palette.Parts[id]
		return ok && l.DeliveredSections[id] != part.Hash
	})
}

// prepareToolIDs bounds deterministic hints, but delivers every exact canonical
// request and eligible legacy pending tool in this call, regardless of size.
func (l *PrepareLedger) prepareToolIDs(in prepareInjection) []string {
	requested := slices.Clone(in.Selection.UnlockTools)
	for _, bundle := range in.Selection.StepBundleIDs {
		requested = append(requested, in.Palette.Bundles[bundle].UnlockTools...)
	}
	undelivered := func(name string) bool {
		tool, ok := in.Palette.Tools[name]
		return ok && !(slices.Contains(l.UnlockedTools, name) && l.DeliveredSchemas[name] == tool.Hash)
	}
	requested = filterPrepareIDs(requested, undelivered)
	if in.FallbackMode != PrepareFallbackNone && len(requested) > PrepareFallbackMaxTools {
		requested = slices.Concat(requested[:PrepareFallbackMaxTools], filterPrepareIDs(requested[PrepareFallbackMaxTools:], func(name string) bool {
			return namesPrepareTool(in.Intent, name) || namesPrepareTool(in.Step, name)
		}))
	}
	return filterPrepareIDs(slices.Concat(l.PendingTools, requested), undelivered)
}

func (n PrepareNoteIndexEntry) item() PrepareNoteItem {
	return PrepareNoteItem{Key: n.Key, Layer: n.Layer, Value: n.Value}
}

// clipPrepareEncoded returns the longest prefix of text, cut between runes,
// whose JSON encoding takes at most limit bytes. Only selector inputs, history
// and diagnostics use this bound; delivered payload text is never clipped.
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
				return prepareHintMatchesCanonical(prepareSentences(text), prepareCompactHint(), name)
			}
			return true
		}
	}
	return false
}

// deterministicPrepareSelection answers from keyword rules and exact tool names. It
// blocks only on an explicit prohibition and never redirects. Without any
// keyword match it selects the bundles and parts whose whole ID the caller's
// words spell out. Notes come from their own word match. Delivery bounds
// hinted tools separately from explicit canonical requests.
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
		rules = append(rules, id)
	}
	out.RuleIDs = filterPrepareIDs(rules, spelledOut)
	return out
}

func prepareIDTokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}
