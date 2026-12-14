package wsconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// TierRoutingRevision fences the stored routing, optional bundle badges, and
// optional per-tier badges. Omitting optional keys preserves the exact revision
// computed before those keys existed.
func TierRoutingRevision(cfg Config) string {
	var compacted bytes.Buffer
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRouting]; ok {
		appendRevisionPart(&compacted, "=", raw)
	}
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRoutingBadges]; ok {
		appendRevisionPart(&compacted, ";badges=", raw)
	}
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRoutingTierBadges]; ok {
		appendRevisionPart(&compacted, ";tier_badges=", raw)
	}
	sum := sha256.Sum256(compacted.Bytes())
	return hex.EncodeToString(sum[:16])
}

func appendRevisionPart(buf *bytes.Buffer, prefix string, raw json.RawMessage) {
	buf.WriteString(prefix)
	if json.Compact(buf, raw) != nil {
		buf.Write(raw)
	}
}
