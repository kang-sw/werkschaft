package wscompact

import (
	"strings"
	"testing"
)

func TestCheckpointFailedToolsLargeSecretSafeWindow(t *testing.T) {
	secret := "secret-start-" + strings.Repeat("private-material-", 200000) + "-secret-end"
	for _, body := range []string{
		"safe head\n" + secret + "\nsafe tail </transcript>",
		"safe head\n-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("private-key-data\n", 200000) + "-----END PRIVATE KEY-----\nsafe tail",
	} {
		var out strings.Builder
		writeFailedTools(&out, []ToolEvidence{{Kind: ToolEvidenceResult, Tool: "exec", Failed: true, Body: body}}, []string{secret})
		text := out.String()
		for _, forbidden := range []string{"private-material-", "secret-start-", "secret-end", "private-key-data", "PRIVATE KEY", "</transcript>"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("large body leaked %q", forbidden)
			}
		}
		if !strings.Contains(text, "safe head") || !strings.Contains(text, "safe tail") || len(text) > FailedToolOutputBytes+512 {
			t.Fatalf("large failed tool not bounded: %d", len(text))
		}
	}
}
