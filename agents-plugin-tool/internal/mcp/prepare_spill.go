package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// spillPrepareResponse chooses transport only after marshaling the complete
// response. Persistence happens within the ledger callback, before its commit.
func spillPrepareResponse(resp PrepareResponse, scratch wsfs.ScratchBinding, namespace string) (PrepareResponse, error) {
	encoded, err := json.Marshal(resp)
	if err != nil || len(encoded) <= PrepareResponseByteCap {
		return resp, err
	}
	content, sections := renderPreparePayload(resp)
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return PrepareResponse{}, err
	}
	path, err := writeScratchSpill(scratch, "prepare", "prepare-"+hex.EncodeToString(nonce[:])+".md", []byte(content))
	if err != nil {
		return PrepareResponse{}, fmt.Errorf("persist prepared context: %w", err)
	}
	resp.PayloadPath, resp.PayloadBytes = path, len(content)
	resp.PayloadLines = strings.Count(content, "\n")
	resp.PayloadSections = sections
	resp.RulesVerbatim = []PrepareRuleVerbatim{}
	resp.SchemasVerbatim = []PrepareSchemaVerbatim{}
	resp.Notes = []PrepareNoteItem{}
	resp.Rationale = nil
	resp.DeferredRuleIDs, resp.DeferredTools = []string{}, []string{}
	resp.Truncated = false
	// JSON string encoding is also a JavaScript string literal and escapes paths,
	// quotes, newlines and U+2028/U+2029 without exposing the session key.
	literal, _ := json.Marshal(path)
	guidance := fmt.Sprintf("Read the full prepared context before proceeding. Worker direct %s/fs.read arguments: {\"path\":%s,\"format\":\"json\",\"max_bytes\":4096}. Lead %s/do code: return ws.fs_read({path:%s,format:\"json\",max_bytes:4096}); Read one page per call so %s/do does not spill its own output. For each JSON page with truncated:true, pass its exact next_offset as offset and next_byte_offset as byte_offset (use 0 when absent), retaining the same literal path, format:\"json\" and max_bytes:4096. Continue until truncated is false; long lines must not be reflowed.", namespace, literal, namespace, literal, namespace)
	if resp.SituationalNote != "" {
		resp.SituationalNote += "\n"
	}
	resp.SituationalNote += guidance
	return resp, nil
}

// renderPreparePayload preserves each identifier and the exact UTF-8 bytes of
// each selected body inside a collision-free Markdown fence. Every payload ends
// in a newline, so newline count is its exact line count, including blank lines.
func renderPreparePayload(resp PrepareResponse) (string, []string) {
	var b strings.Builder
	b.WriteString("# Prepared Context\n\n## Rules\n\n")
	block := func(kind string, identity any, text string) {
		id, _ := json.Marshal(identity)
		fmt.Fprintf(&b, "### %s: %s\n\n", kind, id)
		longest, run := 0, 0
		for _, r := range text {
			if r == '`' {
				run++
				longest = max(longest, run)
			} else {
				run = 0
			}
		}
		fence := strings.Repeat("`", max(3, longest+1))
		fmt.Fprintf(&b, "%s\n%s\n%s\n\n", fence, text, fence)
	}
	for _, rule := range resp.RulesVerbatim {
		block("Rule", rule.ID, rule.Text)
	}
	b.WriteString("## Schemas\n\n")
	for _, schema := range resp.SchemasVerbatim {
		block("Schema", schema.Tool, schema.DTS)
	}
	b.WriteString("## Notes\n\n")
	for _, note := range resp.Notes {
		block("Note", []string{note.Layer, note.Key}, note.Value)
	}
	b.WriteString("## Rationale\n\n")
	for _, rationale := range resp.Rationale {
		block("Rationale", rationale.Commit, rationale.Summary)
	}
	return b.String(), []string{"Rules", "Schemas", "Notes", "Rationale"}
}
