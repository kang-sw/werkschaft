package codexshard

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// UserMessagePart is the subset of a userMessage content part used for
// steer acceptance.
type UserMessagePart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// UserMessageText joins nonempty text parts in wire order. Whitespace,
// including a whitespace-only part, is significant in the steer journal.
func UserMessageText(content []UserMessagePart) string {
	var parts []string
	for _, part := range content {
		if part.Type == "text" && part.Text != "" {
			parts = append(parts, part.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// PreMaskID identifies the original user message across redaction and
// holder replay. The runner hashes the exact journaled steer text.
func PreMaskID(text string) string {
	sum := sha256.Sum256([]byte("ws-codexshard-premask-v1:" + text))
	return hex.EncodeToString(sum[:])
}
