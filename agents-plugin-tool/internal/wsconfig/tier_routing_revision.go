package wsconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// TierRoutingRevision fences the stored routing and optional bundle badges.
// Omitting badges preserves the exact revision pre-badge editors computed.
func TierRoutingRevision(cfg Config) string {
	var compacted bytes.Buffer
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRouting]; ok {
		compacted.WriteByte('=')
		if json.Compact(&compacted, raw) != nil {
			compacted.Write(raw)
		}
	}
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRoutingBadges]; ok {
		compacted.WriteString(";badges=")
		if json.Compact(&compacted, raw) != nil {
			compacted.Write(raw)
		}
	}
	sum := sha256.Sum256(compacted.Bytes())
	return hex.EncodeToString(sum[:16])
}
