package wscompact

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsredact"
)

const (
	// DialogBytes bounds the recent-dialog excerpt appended to a checkpoint.
	DialogBytes = 16 << 10
	// RereadBytes bounds the total inlined worktree text files in a checkpoint.
	//
	// Deprecated: callers migrate to FormatRereadIndex; removed with the last caller.
	RereadBytes = 40 << 10
	// FallbackRereadBytes bounds total inlined worktree files synthesized
	// automatically when a worker rotates without submitting a manual summary.
	//
	// Deprecated: callers migrate to FormatRereadIndex; removed with the last caller.
	FallbackRereadBytes = 24 << 10
	// FailedToolsBytes bounds the total emitted body bytes of <failed-tools>.
	FailedToolsBytes = ToolFailureReserveBytes
	// FailedToolOutputBytes bounds one emitted failed-tool body.
	FailedToolOutputBytes = 4 << 10
	// FailedToolEntries bounds how many failed results <failed-tools> lists.
	FailedToolEntries = 8
	// RereadIndexEntries bounds the <rereads> path index.
	RereadIndexEntries = 32
	// RereadLineScanBytes bounds one referenced file's line-count scan.
	RereadLineScanBytes = 4 << 20
)

// rereadIndexHeading heads the <rereads> path index. ParseCheckpointSummary
// recognizes it, so renderer and parser share this one constant.
const rereadIndexHeading = "## Files to re-read yourself (contents not inlined)"

// LineCount is one referenced file's line count for the <rereads> index.
// Capped marks a scan that stopped at its byte cap before EOF: the file has
// more than Lines lines.
type LineCount struct {
	Lines  int
	Capped bool
}

// CompactionState describes current scheduler state supplied by the owner at
// the quiescent boundary. Entries are text pointers to durable records.
type CompactionState struct {
	ChildrenInFlight []string
	ChildrenFinished []string
	ExecJobs         []string
}

// CheckpointInput supplies the harness-agnostic inputs for BuildCheckpoint.
type CheckpointInput struct {
	// WorkerRotation and WorkerRotationLimit are transient logical-turn counters.
	WorkerRotation      int
	WorkerRotationLimit int
	Lead                bool
	Ticket              string
	Phase               string
	Playbook            string
	InitialPrompt       string
	LatestInstruction   string
	State               CompactionState
	OmitChildren        bool
	// LiveStateOnly is set by compaction rotations (wsagent and Werk): render
	// only in-flight children and running exec jobs, never the finished-children
	// section, and omit <children> / <exec-jobs> entirely when they would be
	// empty. Restart and recovery callers leave it false and keep the (none)
	// boilerplate unchanged.
	LiveStateOnly bool
	Prose         []string
	Rereads       string
	Dialog        string
	// FailedTools is current-window evidence for non-self-authored checkpoints.
	// Explicit lead compactions and Werk pass nil; only failed results render.
	FailedTools []ToolEvidence
	// OmittedNotice is the OmittedNotice paragraph of a trimmed summary pass;
	// empty when the accepted summary saw the whole post-cut delta.
	OmittedNotice string
	// Hint is the compaction request's raw compactor hint, rendered whole
	// (scrubbed and framing-escaped) in a <hint> section; "" renders none.
	Hint    string
	Secrets []string
}

// WorkerConvergenceDirective guides a worker within its logical-turn budget.
// Zero counters preserve legacy callers.
func WorkerConvergenceDirective(rotation, limit int) string {
	if rotation <= 0 || limit <= 0 {
		return ""
	}
	return fmt.Sprintf("Worker rotation %d of %d. Converge on the assigned outcome: finish the current work and verification, then report concrete results and remaining blockers. Build on the carried-forward summary and retained findings. Do not restart exploration or re-read files already inspected unless a specific gap requires it. Synthesize and return your answer before the rotation cap; if completion is blocked, report retained findings, gaps, and the exact next step to your parent.", rotation, limit)
}

// TicketRefRE extracts a ticket path or stem reference from text or tool args.
var TicketRefRE = regexp.MustCompile(`ai-docs/tickets/[A-Za-z._-]+/[0-9]{6}-[a-z0-9][a-z0-9-]*\.md|\b[0-9]{6}-[a-z]+-[a-z0-9][a-z0-9-]*\b`)

// SkillRE extracts a leading skill name from a user prompt.
var SkillRE = regexp.MustCompile(`^<skill name="([^"]+)"`)

// bearerToken matches an Authorization-style credential outside a header line,
// which wsredact's rules do not cover.
var bearerToken = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{6,}`)

// Scrub masks credentials in text before it enters a checkpoint, error, or log.
func Scrub(s string, secrets ...string) string {
	for _, secret := range secrets {
		if len(secret) >= 8 {
			s = strings.ReplaceAll(s, secret, wsredact.Mask)
		}
	}
	s = wsredact.Secrets(s)
	return bearerToken.ReplaceAllString(s, "${1}"+wsredact.Mask)
}

// NormalizePlaybook strips any namespace prefix and ignores lead-revive.
func NormalizePlaybook(name string) string {
	if _, suffix, found := strings.Cut(name, ":"); found {
		name = suffix
	}
	if name == "" || name == "lead-revive" {
		return ""
	}
	return BoundedText(Scrub(name), 128)
}

// BoundedText truncates text to at most limit bytes on a valid UTF-8 boundary.
func BoundedText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	if limit <= len("…") {
		return "…"[:limit]
	}
	text = text[:limit-len("…")]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text + "…"
}

// FormatRereads formats the requested reread files within RereadBytes,
// inlining the smallest readable files first and deferring the rest.
//
// Deprecated: callers migrate to FormatRereadIndex; removed with the last caller.
func FormatRereads(paths []string, files map[string]string, secrets ...string) string {
	return FormatRereadsWithBudget(paths, files, RereadBytes, secrets...)
}

// FormatRereadsWithBudget formats requested reread files within budget bytes
// (clamped to RereadBytes), inlining the smallest readable files first and
// deferring the rest.
//
// Deprecated: callers migrate to FormatRereadIndex; removed with the last caller.
func FormatRereadsWithBudget(paths []string, files map[string]string, budget int, secrets ...string) string {
	if len(paths) == 0 {
		return ""
	}
	if budget <= 0 || budget > RereadBytes {
		budget = RereadBytes
	}
	type candidate struct {
		name, body string
		ok, taken  bool
	}
	all := make([]candidate, 0, len(paths))
	seen := make(map[string]bool)
	for _, name := range paths {
		if seen[name] {
			continue
		}
		seen[name] = true
		text, ok := files[name]
		all = append(all, candidate{
			name: Scrub(name, secrets...),
			body: Scrub(text, secrets...),
			ok:   ok,
		})
	}
	ordered := make([]*candidate, 0, len(all))
	for i := range all {
		if all[i].ok {
			ordered = append(ordered, &all[i])
		}
	}
	slices.SortStableFunc(ordered, func(a, b *candidate) int { return len(a.body) - len(b.body) })
	left := budget
	for _, item := range ordered {
		if len(item.body) > left {
			break
		}
		item.taken = true
		left -= len(item.body)
	}
	var inlined, deferred strings.Builder
	for _, item := range all {
		if item.taken {
			// Escape closing framing tags so file contents cannot terminate the
			// enclosing <file>, <rereads>, or checkpoint block.
			body := EscapeFramingCloseTags(strings.TrimSuffix(item.body, "\n"))
			fmt.Fprintf(&inlined, "<file path=\"%s\">\n%s\n</file>\n", EscapeXMLAttr(item.name), body)
		} else {
			fmt.Fprintf(&deferred, "- %s\n", EscapeFramingCloseTags(item.name))
		}
	}
	if inlined.Len() == 0 && deferred.Len() == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("\n<rereads>\n")
	if inlined.Len() > 0 {
		out.WriteString("## Required re-reads (inlined)\n")
		out.WriteString(inlined.String())
	}
	if deferred.Len() > 0 {
		if inlined.Len() > 0 {
			out.WriteString("\n")
		}
		out.WriteString("## Required re-reads (to read first)\n")
		out.WriteString(deferred.String())
	}
	out.WriteString("</rereads>\n")
	return out.String()
}

// FormatRereadIndex renders the <rereads> block as a path + line-count index:
// one entry per unique requested path present in counts (absent paths were
// unreadable, denied, or not text), in request order, at most
// RereadIndexEntries entries. It never inlines file contents and returns ""
// when no path remains.
func FormatRereadIndex(paths []string, counts map[string]LineCount, secrets ...string) string {
	if len(paths) == 0 || len(counts) == 0 {
		return ""
	}
	var lines strings.Builder
	seen := make(map[string]bool, len(paths))
	listed, more := 0, 0
	for _, name := range paths {
		if seen[name] || strings.ContainsAny(name, "\r\n") {
			continue
		}
		seen[name] = true
		count, ok := counts[name]
		if !ok {
			continue
		}
		if listed >= RereadIndexEntries {
			more++
			continue
		}
		listed++
		fmt.Fprintf(&lines, "- %s (%s)\n", EscapeFramingCloseTags(Scrub(name, secrets...)), lineCountLabel(count))
	}
	if listed == 0 {
		return ""
	}
	if more > 0 {
		fmt.Fprintf(&lines, "- (+%d more paths)\n", more)
	}
	return "\n<rereads>\n" + rereadIndexHeading + "\n" + lines.String() + "</rereads>\n"
}

func lineCountLabel(count LineCount) string {
	switch {
	case count.Capped:
		return fmt.Sprintf(">%d lines", count.Lines)
	case count.Lines == 1:
		return "1 line"
	default:
		return fmt.Sprintf("%d lines", count.Lines)
	}
}

// BuildCheckpoint assembles the harness-agnostic compaction checkpoint with
// XML-framed provenance blocks so machine-generated state, agent-authored
// summary prose, inlined files, and historical dialog cannot spoof boundaries.
func BuildCheckpoint(in CheckpointInput) string {
	var out strings.Builder
	role := "worker"
	proseTag := "worker-summary"
	proseHeading := "Carried forward"
	if in.Lead {
		role = "lead"
		proseTag = "lead-summary"
		proseHeading = "Carried forward by the lead"
	}
	fmt.Fprintf(&out, "<compaction-checkpoint role=\"%s\">\n", role)
	fmt.Fprintf(&out, "Compacted %s conversation. Use the ticket and ws tooling for durable state.\n", role)
	out.WriteString("Earlier or trimmed history stays retrievable: search it with ws/transcript.search and read records verbatim with ws/transcript.read.\n\n")

	if !in.Lead {
		if directive := WorkerConvergenceDirective(in.WorkerRotation, in.WorkerRotationLimit); directive != "" {
			out.WriteString(directive)
			out.WriteByte(10)
			out.WriteByte(10)
		}
	}
	ticket, playbook := in.Ticket, in.Playbook
	if ticket == "" {
		ticket = "(none recorded)"
	}
	if in.Phase != "" {
		ticket += ", phase " + BoundedText(Scrub(in.Phase, in.Secrets...), 128)
	}
	if playbook == "" {
		playbook = "(none recorded)"
	}
	out.WriteString("<session>\n## Session\n")
	fmt.Fprintf(&out, "- Active ticket: %s\n- Active playbook: %s\n", EscapeFramingCloseTags(ticket), EscapeFramingCloseTags(playbook))
	out.WriteString("</session>\n")

	if !in.Lead {
		initial := strings.TrimSpace(in.InitialPrompt)
		latest := strings.TrimSpace(in.LatestInstruction)
		if initial != "" || latest != "" {
			if initial != "" {
				initial = EscapeFramingCloseTags(Scrub(initial, in.Secrets...))
			}
			if latest != "" {
				latest = EscapeFramingCloseTags(Scrub(latest, in.Secrets...))
			}
			out.WriteString("\n<task>\n## Task\n")
			if initial != "" {
				fmt.Fprintf(&out, "\n### Original prompt\n%s\n", initial)
			}
			if latest != "" && latest != initial {
				fmt.Fprintf(&out, "\n### Latest instruction\n%s\n", latest)
			}
			out.WriteString("</task>\n")
		}
	}

	hasProse := false
	for _, text := range in.Prose {
		if strings.TrimSpace(text) != "" {
			hasProse = true
			break
		}
	}
	if hasProse {
		fmt.Fprintf(&out, "\n<%s>\n## %s\n", proseTag, proseHeading)
		for i, field := range ProseFields() {
			body := ""
			if i < len(in.Prose) {
				body = strings.TrimSpace(in.Prose[i])
			}
			if body == "" {
				continue
			}
			body = escapeProseHeadingLines(EscapeFramingCloseTags(Scrub(body, in.Secrets...)))
			fmt.Fprintf(&out, "\n### %s\n%s\n", field.Heading, body)
		}
		fmt.Fprintf(&out, "</%s>\n", proseTag)
	}
	// The hint follows the summary block so it can never anchor or cut it.
	if hint := hintBody(in.Hint, in.Secrets...); hint != "" {
		fmt.Fprintf(&out, "\n<hint>\n## Compaction hint\n%s\n</hint>\n", hint)
	}
	if notice := strings.TrimSpace(in.OmittedNotice); notice != "" {
		fmt.Fprintf(&out, "\n<omitted-range>\n%s\n</omitted-range>\n", EscapeFramingCloseTags(Scrub(notice, in.Secrets...)))
	}

	if in.LiveStateOnly {
		// Compaction rotations carry live state only; empty blocks are omitted.
		if !in.OmitChildren && len(in.State.ChildrenInFlight) > 0 {
			out.WriteString("\n<children>")
			writeCompactSection(&out, "Child agents in flight", in.State.ChildrenInFlight, in.Secrets)
			out.WriteString("</children>\n")
		}
		if len(in.State.ExecJobs) > 0 {
			out.WriteString("\n<exec-jobs>")
			writeCompactSection(&out, "Exec jobs", in.State.ExecJobs, in.Secrets)
			out.WriteString("</exec-jobs>\n")
		}
	} else {
		if !in.OmitChildren {
			out.WriteString("\n<children>")
			writeCompactSection(&out, "Child agents in flight", in.State.ChildrenInFlight, in.Secrets)
			writeCompactSection(&out, "Child agents finished since the previous compaction", in.State.ChildrenFinished, in.Secrets)
			out.WriteString("</children>\n")
		}
		out.WriteString("\n<exec-jobs>")
		writeCompactSection(&out, "Exec jobs", in.State.ExecJobs, in.Secrets)
		out.WriteString("</exec-jobs>\n")
	}
	if rereads := strings.TrimSpace(in.Rereads); rereads != "" {
		out.WriteString("\n")
		out.WriteString(rereads)
		out.WriteString("\n")
	}
	writeFailedTools(&out, in.FailedTools, in.Secrets)
	if dialog := strings.TrimSpace(in.Dialog); dialog != "" {
		out.WriteString("\n")
		out.WriteString(dialog)
		out.WriteString("\n")
	}
	out.WriteString("</compaction-checkpoint>\n")
	return out.String()
}

func writeCompactSection(out *strings.Builder, heading string, entries, secrets []string) {
	fmt.Fprintf(out, "\n## %s\n", heading)
	if len(entries) == 0 {
		out.WriteString("(none)\n")
	}
	for _, entry := range entries[:min(len(entries), 32)] {
		fmt.Fprintf(out, "- %s\n", EscapeFramingCloseTags(BoundedText(Scrub(entry, secrets...), 256)))
	}
}
