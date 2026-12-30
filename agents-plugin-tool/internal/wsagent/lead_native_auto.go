package wsagent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// leadNativeAutoAttestation binds the exact launch rules and admission policy
// to one holder. Sorting and deduplication never mutate the supplied rules.
func leadNativeAutoAttestation(holderID string, allowed []string) string {
	if holderID == "" || len(allowed) == 0 {
		return ""
	}
	canonical := func(rules []string) []string {
		rules = slices.Clone(rules)
		slices.Sort(rules)
		return slices.Compact(rules)
	}
	digest := sha256.New()
	writeCount := func(n int) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(n))
		digest.Write(size[:])
	}
	writeString := func(value string) {
		writeCount(len(value))
		digest.Write([]byte(value))
	}
	writeRules := func(rules []string) {
		rules = canonical(rules)
		writeCount(len(rules))
		for _, rule := range rules {
			writeString(rule)
		}
	}
	writeString("lead-native-auto:v1")
	writeString(holderID)
	writeRules(allowed)
	writeRules(nativeAutoProtectedExecTools[:])
	writeRules(append(slices.Clone(nativeAutoProtectedExecTools[:]), nativeAutoIndirectOnlyExecTools[:]...))
	return "v1:" + hex.EncodeToString(digest.Sum(nil))
}

// leadNativeAutoAllowedTools is shared by fresh launch and deferred holder
// verification. The caller supplies the launch snapshot and captured mode;
// unavailable resolution fails closed without substituting desired policy.
func (r *Runner) leadNativeAutoAllowedTools(rec Record, mode wsflowmode.ModeID) ([]string, error) {
	if resolve := r.opts.LeadNativeAutoAllowedToolsWithMode; resolve != nil {
		return resolve(rec.Backend, rec.workDir(), rec.WSKey, rec, mode)
	}
	if resolve := r.opts.LeadNativeAutoAllowedTools; resolve != nil {
		return resolve(rec.Backend, rec.workDir(), rec.WSKey, rec)
	}
	return nil, errors.New("native auto MCP allowlist resolver unavailable")
}
