package mcp

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Knob-on workflow text for workflow.whiteboard_enabled. It is applied
// code-side, after printPlaybook, by each reader that resolves the knob with
// its own scopes (the playbook.read handler and the workflow_manual tool), so
// the rsrc mirrors stay byte-identical and the template engine needs no
// conditional. "{{ns}}" stands for the runtime namespace.
// Each variant names the shipped text it replaces; when a prompt override or
// a later edit removed that text, the variant is appended instead of lost.

const (
	lineDiscussionNoCounter = "- Discussion keeps no counter. After compaction, continue from the highest ID\n" +
		"  the summary shows; a collision with an ID the summary dropped is accepted."
	lineDiscussionStoreCounter = "- Discussion IDs come from the whiteboard store: an item gets its ID when\n" +
		"  `{{ns}}/whiteboard.update` adds it, and the store keeps the counter across\n" +
		"  compaction. When a ticket queue you have read has a last-ID line above the\n" +
		"  store's highest ID, send it as `<wb:floor id=\"...\"/>`."

	lineTicketQueueExecute = "- Verify `{{ns}}/whiteboard.execute` and ask it to reconcile the queue with the board, retaining ticket IDs and Last ID. Record settled answers in both places and omit the chat queue."

	lineTicketQueueBoard = "- Whiteboard mode: query queue IDs via `{{ns}}/whiteboard.query`, following `next: offset` until no `next:` remains; in one `{{ns}}/whiteboard.update`, `wb:add` missing open items with ticket IDs and `wb:floor` at last-ID.\n" +
		"  Mirror settled answers via `wb:answer` and ticket; omit standalone chat ODQ response block."

	whiteboardManualMandate = "### Whiteboard\n\n" +
		"The whiteboard is your primary channel for what you ask the user. Every\n" +
		"discussion and Open Decision Queue item you ask goes on it through\n" +
		"`{{ns}}/whiteboard.update`. Use `wb:reply` for short direct answers (~1 paragraph),\n" +
		"a topic's `state` panel for durable current state, and other `wb:panel` entries\n" +
		"for longer explanations or substantial discussion. While the user is watching the board (the\n" +
		"playbook's Each turn rule says when), progress and explanations go on it\n" +
		"too and the chat does not repeat what the board holds; otherwise the chat\n" +
		"carries them as usual.\n\n" +
		"- Asks a skill or the project reserves for the user (the next-step handoff\n" +
		"  of `{{ns}}:lead-review`, the publish confirmation of `{{ns}}:lead-ship`,\n" +
		"  Approval Protocol asks) remain asks, shown on the whiteboard.\n" +
		"- Fixed-format output lines a playbook mandates (for example `Ticket: <path>`)\n" +
		"  stay in the terminal.\n\n" +
		"The rest of this section is the `whiteboard` playbook.\n"
)

func withNamespace(text, namespace string) string {
	return strings.ReplaceAll(text, "{{ns}}", namespace)
}

// replaceOrAppend replaces the first old in body with replacement, or
// appends replacement as its own paragraph when old is absent.
func replaceOrAppend(body, old, replacement string) string {
	if strings.Contains(body, old) {
		return strings.Replace(body, old, replacement, 1)
	}
	return strings.TrimRight(body, "\n") + "\n\n" + replacement
}

func (s *Server) sidecarLeadPrompt(key string) bool {
	return s.boardSidecarEnabled(s.promptLeadKey(key))
}

// A hosted caller can pass a descendant key. Its own prompt remains
// restricted. Launch renderers have no connection key and use the lead key.
func (s *Server) promptLeadKey(key string) string {
	if hosted := s.hostedSessionKey(); hosted != "" {
		key = hosted
	}
	return strings.TrimSpace(key)
}

// executeGuideParts names the ordered guide resources of the captured mode.
func (s *Server) executeGuideParts() []string {
	if s.vanillaManual() {
		return []string{"vanilla-whiteboard-execute"}
	}
	return []string{"whiteboard-execute", "whiteboard-execute-decisions", "whiteboard-execute-reference"}
}

func (s *Server) executeGuide(root fs.FS) (string, error) {
	return s.executeGuideCollected(root, nil)
}

// LoadPartFS trims outer space. One LF between the resources restores the
// full guide's original bytes; collector markers preserve each part's identity.
func (s *Server) executeGuideCollected(root fs.FS, parts *preparePartCollector) (string, error) {
	var sections []string
	for _, part := range s.executeGuideParts() {
		guide, err := wsrsrc.LoadPartFS(root, workflowManualPlaybookName, part)
		if err != nil {
			return "", fmt.Errorf("read whiteboard execute guide: %w", err)
		}
		sections = append(sections, parts.mark(part)+guide)
	}
	return substitutePlaybookVars(strings.Join(sections, "\n"), nil, map[string]string{"McpNamespace": s.runtimeNamespace()})
}

// Apply the same changes to the embedded Ticket section and its wrapper
// before computing installed-section hashes. Work on shipped templates only.
func executeLeadTemplate(name, body string) string {
	switch name {
	case workflowManualPlaybookName:
		body = strings.Replace(body, lineDiscussionNoCounter, "- Use the board's returned discussion IDs. Include any higher ticket `Last ID:` when delegating.", 1)
		body = strings.Replace(body, "For structured explanations, comparisons, diagnoses, and diagrams, use `<ws:view>` by default (see `# Interactive views`; if absent, read `{{.McpNamespace}}/convention.read(name: \"ws-view\")`); keep short confirmations plain.", "Keep short confirmations plain. Ask the executor for a panel and a brief reply for longer or structured explanations.", 1)
		body = strings.Replace(body, "`{{.McpNamespace}}/whiteboard.update`", "`{{.McpNamespace}}/whiteboard.execute`", 1)
		fallthrough
	case "lead-ticket":
		body = strings.Replace(body, " (post a `wb:add` ask when using the whiteboard)", " via `{{.McpNamespace}}/whiteboard.execute`", 1)
	case "lead-mockup":
		body = strings.NewReplacer(
			"`wb:panel src`", "`{{.McpNamespace}}/whiteboard.execute`",
			"`<wb:panel name=\"...\" title=\"...\" src=\"ai-docs/assets/mockups/YYMMDD/<topic>/index.html\"/>`", "`{{.McpNamespace}}/whiteboard.execute` with the panel name, title and `ai-docs/assets/mockups/YYMMDD/<topic>/index.html` path",
			"`<wb:panel name=\"...\" recap=\"...\" src=\"ai-docs/assets/mockups/YYMMDD/<topic>/index.html\"/>`", "`{{.McpNamespace}}/whiteboard.execute` with the panel name, title and `ai-docs/assets/mockups/YYMMDD/<topic>/index.html` path",
			"`wb:add` item", "board item",
			"re-post\n     `<wb:panel src=\"...\"/>` after every edit (`wb:change` is refused on mockup\n     panels).", "ask the executor to remount the entry from its path after every edit.",
		).Replace(body)
	case "lead-coauthor-paged-document":
		body = strings.NewReplacer(
			"via `wb:add`", "via `{{.McpNamespace}}/whiteboard.execute`",
			"`wb:panel src` routes", "mockup panel routes",
		).Replace(body)
	}
	return body
}

// The tracker still needs the shared XML rules, without board examples
// or a second citation lesson.
func trackerCommandSyntax(section string) string {
	return strings.NewReplacer(
		"(for example `wb:`)", "(for example `tk:`)",
		" (for example a `<ws:wref/>` citation)", "",
		"return failures in `<wb:failed>`", "return failures",
	).Replace(section)
}

// preferDiagramKey selects the session whose workflow.prefer_diagram
// setting governs a whiteboard playbook read. Only an authenticated live
// board sidecar (the owning lead's executor, public or private-router)
// inherits its parent boardKey; every other caller keeps its own key.
// There is deliberately no fallback to the entry parent, the hosted lead,
// or any other key when the live binding proof fails. The caller log-emoji
// setting is not affected: it always resolves against the caller key.
func (s *Server) preferDiagramKey(key string) string {
	if s == nil || key == "" || !s.boardSidecarCaller(key) {
		return key
	}
	entry, found := s.lookupSession(key)
	if !found {
		return key
	}
	board, ok := s.boardSidecarFor(key, entry)
	if !ok || board == nil || board.boardKey == "" {
		return key
	}
	return board.boardKey
}

// applyKnobVariants applies the knob-on variants of the command-language
// tools for one playbook. The workflow manual gets the shared command syntax
// section once (commandSyntaxEnabled), then the whiteboard section, then the
// tracker section; another playbook gets its whiteboard variants. Off knobs
// return body unchanged.
func applyKnobVariants(s *Server, rsrcRoot fs.FS, name, body string, whiteboardOn, trackerOn bool, key string, opts wsconfig.Options) (string, error) {
	return applyKnobVariantsCollected(s, nil, rsrcRoot, name, body, whiteboardOn, trackerOn, key, opts)
}

// applyKnobVariantsCollected is applyKnobVariants with an optional part
// collector, which marks each section appended to the workflow manual.
func applyKnobVariantsCollected(s *Server, parts *preparePartCollector, rsrcRoot fs.FS, name, body string, whiteboardOn, trackerOn bool, key string, opts wsconfig.Options) (string, error) {
	sidecar := name == workflowManualPlaybookName && s.sidecarLeadPrompt(key)
	if sidecar {
		whiteboardOn = false
	}
	preferDiagram := false
	logEmoji := false
	if name == whiteboardPlaybookName || (name == workflowManualPlaybookName && whiteboardOn) {
		adapter := sessionConfigAdapter{s: s.sessions}
		resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), adapter, adapter)
		diagramKey := key
		if name == whiteboardPlaybookName {
			diagramKey = s.preferDiagramKey(key)
		}
		rv, err := resolver.Get(diagramKey, wsconfig.ItemWorkflowPreferDiagram)
		if err != nil {
			return "", err
		}
		preferDiagram = rv.Value == "on"
		rv, err = resolver.Get(key, wsconfig.ItemWorkflowWhiteboardLogEmoji)
		if err != nil {
			return "", err
		}
		logEmoji = rv.Value == "on"
	}
	if name == whiteboardPlaybookName && preferDiagram {
		body = injectDiagramRule(body)
	}

	if name == whiteboardPlaybookName && logEmoji {
		body = injectWhiteboardRule(body, whiteboardLogEmojiRule)
	}

	if name == workflowManualPlaybookName && commandSyntaxEnabled(whiteboardOn, trackerOn) {
		// Conditional tool guidance is outside the final embedded core flow.
		// A top-level boundary keeps installed Review hashes identical to its wrapper.
		body = parts.append(body, commandSyntaxPart, "## Workflow tools")
		section, err := commandSyntaxManualSection(rsrcRoot)
		if err != nil {
			return "", err
		}
		if sidecar {
			section = trackerCommandSyntax(section)
		}
		body = strings.TrimRight(body, "\n") + "\n\n" + section
	}
	// In vanilla the conditional sections are the short mode parts, not
	// the full whiteboard/tracker playbooks; the command-syntax section
	// above still applies, and the diagram/emoji knobs still govern.
	if name == workflowManualPlaybookName && s.vanillaManual() {
		if whiteboardOn {
			section, err := s.loadVanillaManualPart(rsrcRoot, "vanilla-whiteboard")
			if err != nil {
				return "", err
			}
			if preferDiagram {
				section = injectDiagramRule(section)
			}
			if logEmoji {
				section = injectWhiteboardRule(section, whiteboardLogEmojiRule)
			}
			body = parts.append(body, "vanilla-whiteboard", section)
		}
		if trackerOn {
			section, err := s.loadVanillaManualPart(rsrcRoot, "vanilla-tracker")
			if err != nil {
				return "", err
			}
			body = parts.append(body, "vanilla-tracker", section)
		}
		return body, nil
	}
	body, err := applyWhiteboardVariantsCollected(s, parts, rsrcRoot, name, body, whiteboardOn, preferDiagram, logEmoji, opts)
	if err != nil {
		return "", err
	}
	if name == workflowManualPlaybookName && trackerOn {
		section, err := trackerManualSection(s, rsrcRoot, opts)
		if err != nil {
			return "", err
		}
		body = parts.append(body, trackerPlaybookName, section)
	}
	return body, nil
}

// applyWhiteboardVariants applies the whiteboard's knob-on variants for one
// playbook when enabled (see Server.whiteboardEnabled); a disabled knob or
// another playbook returns body unchanged. The shared command syntax section
// ahead of it is applyKnobVariants'.
func applyWhiteboardVariants(s *Server, rsrcRoot fs.FS, name, body string, enabled, preferDiagram bool, logEmoji bool, opts wsconfig.Options) (string, error) {
	return applyWhiteboardVariantsCollected(s, nil, rsrcRoot, name, body, enabled, preferDiagram, logEmoji, opts)
}

func applyWhiteboardVariantsCollected(s *Server, parts *preparePartCollector, rsrcRoot fs.FS, name, body string, enabled, preferDiagram bool, logEmoji bool, opts wsconfig.Options) (string, error) {
	if !enabled {
		return body, nil
	}
	switch name {
	case workflowManualPlaybookName:
		body = replaceOrAppend(body, lineDiscussionNoCounter, s.namespaced(lineDiscussionStoreCounter))
		section, err := whiteboardManualSection(s, rsrcRoot, preferDiagram, logEmoji, opts)
		if err != nil {
			return "", err
		}
		body = parts.append(body, whiteboardPlaybookName, section)
	}
	return body, nil
}

// whiteboardManualSection is the manual's knob-on section: the mandate, then
// the whiteboard playbook's own content (its title dropped, its headings
// demoted under the section), so the lead needs no extra read.
func whiteboardManualSection(s *Server, rsrcRoot fs.FS, preferDiagram bool, logEmoji bool, opts wsconfig.Options) (string, error) {
	playbook, _, err := renderPlaybookBody(s, rsrcRoot, whiteboardPlaybookName, nil, opts, "", "", "", nil, "")
	if err != nil {
		return "", fmt.Errorf("render %s playbook: %w", whiteboardPlaybookName, err)
	}
	if preferDiagram {
		playbook = injectDiagramRule(playbook)
	}
	if logEmoji {
		playbook = injectWhiteboardRule(playbook, whiteboardLogEmojiRule)
	}
	var sb strings.Builder
	sb.WriteString(s.namespaced(whiteboardManualMandate))
	var fence markdownFence
	legacyFence := false
	for _, line := range strings.Split(strings.TrimSpace(playbook), "\n") {
		// Preserve existing off-mode rendering, including custom prompt bytes.
		insideFence := false
		if preferDiagram {
			insideFence = fence.contains(line)
		} else {
			if strings.HasPrefix(line, "```") {
				legacyFence = !legacyFence
			}
			insideFence = legacyFence
		}
		if !insideFence {
			if strings.HasPrefix(line, "# ") {
				continue
			}
			if strings.HasPrefix(line, "## ") {
				line = "##" + line
			}
		}
		sb.WriteString(line + "\n")
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

const preferDiagramRule = "- When explaining architecture, flows, trade-offs, or multi-step changes on the whiteboard, prefer concise Mermaid flowcharts, sequence or state diagrams and compact comparison tables to avoid walls of prose; keep surrounding text brief and scannable. For complex architecture or flow explanations, use <ws:view> with <v:mermaid>; read convention.read(name: \"ws-view\")."

// markdownFence tracks backtick and tilde fences, including longer delimiters.
// A shorter delimiter or one with trailing content cannot close an open fence.
type markdownFence struct {
	marker byte
	length int
}

func (f *markdownFence) contains(line string) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return f.length > 0
	}
	count := 0
	for count < len(trimmed) && trimmed[count] == trimmed[0] {
		count++
	}
	if count < 3 {
		return f.length > 0
	}
	if f.length == 0 {
		f.marker, f.length = trimmed[0], count
		return true
	}
	if trimmed[0] == f.marker && count >= f.length && strings.TrimSpace(trimmed[count:]) == "" {
		f.length = 0
	}
	return true
}

// injectDiagramRule edits only the whiteboard playbook, before it is embedded
// in a manual. Exact heading lines outside fences keep examples intact.
func injectDiagramRule(body string) string {
	return injectWhiteboardRule(body, preferDiagramRule)
}

const whiteboardLogEmojiRule = "- For wb:log only, open each line with a single scannable status prefix emoji: 🔍 investigating/diagnosing, 🔧 editing/implementing, 🧪 verifying/testing, ✅ passed/completed, ⚠️ blocked/warning. Use one prefix without extra emoji; this rule does not apply to regular chat prose or chat bubbles."

func injectWhiteboardRule(body, rule string) string {
	var fence markdownFence
	offset := 0
	for _, line := range strings.SplitAfter(body, "\n") {
		if !fence.contains(line) && strings.TrimSpace(line) == "## Rules" {
			end := offset + len(line)
			separator := "\n"
			if !strings.HasSuffix(line, "\n") {
				separator = "\n\n"
			}
			return body[:end] + separator + rule + "\n" + body[end:]
		}
		offset += len(line)
	}
	// Close an unterminated example before appending the real rules section.
	if fence.length > 0 {
		body = strings.TrimRight(body, "\n") + "\n" + strings.Repeat(string(fence.marker), fence.length)
	}
	return strings.TrimRight(body, "\n") + "\n\n## Rules\n\n" + rule + "\n"
}
