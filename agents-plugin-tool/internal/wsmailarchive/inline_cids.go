package wsmailarchive

import (
	"encoding/json"
	"sort"
	"strings"
)

// inlineCIDsMetaKey is the additive mail_meta_json mirror of normalized
// content_id -> sha256 mappings. It exists purely so a later read can
// deterministically recover ContentID values that an older binary's trim
// dropped when it re-marshaled attachments_json through a typed
// []AttachmentRef without the field, while leaving mail_meta_json
// untouched. It is never authoritative on its own: the mirror is always
// regenerated from the message's actual attachment refs (see
// stampInlineCIDMirror) and only fills refs that lack ContentID on read
// (see recoverInlineCIDs), matching by sha256.
const inlineCIDsMetaKey = "inline_cids"

// normalizeInlineCIDToken defensively normalizes one adapter-supplied
// content_id: trim outer whitespace, strip an optional leading "cid:"
// (case-insensitive) and enclosing "<...>" in any order, then keep only
// 1..256-byte tokens over [A-Za-z0-9._%+\-@=]. Anything else yields ""
// (silently dropped), mirroring the cid: alphabet of mail_html.go.
func normalizeInlineCIDToken(raw string) string {
	s := strings.TrimSpace(raw)
	for range 2 {
		if len(s) >= 2 && s[0] == '<' && s[len(s)-1] == '>' {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		if len(s) >= len("cid:") && strings.EqualFold(s[:len("cid:")], "cid:") {
			s = strings.TrimSpace(s[len("cid:"):])
			continue
		}
		break
	}
	if len(s) == 0 || len(s) > 256 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '%' || c == '+' || c == '-' || c == '@' || c == '='
		if !ok {
			return ""
		}
	}
	return s
}

// settleInlineCIDTokens normalizes ref.ContentID in place and applies
// first-wins for exact duplicates: the first attachment (in order) keeps
// a normalized token, later repeats are cleared. Refs without a SHA-256
// (external links) never carry a token — the mirror maps tokens to owned
// blob hashes only. seen must be shared across one message's refs.
func settleInlineCIDTokens(refs []AttachmentRef, seen map[string]struct{}) {
	for i := range refs {
		token := ""
		if refs[i].SHA256 != "" {
			token = normalizeInlineCIDToken(refs[i].ContentID)
		}
		if token != "" {
			if _, dup := seen[token]; dup {
				token = ""
			} else {
				seen[token] = struct{}{}
			}
		}
		refs[i].ContentID = token
	}
}

// inlineCIDMirror builds the trusted content_id -> sha256 mirror from the
// message's actual (already settled) attachment refs. Refs without a
// token or a SHA-256 contribute nothing.
func inlineCIDMirror(refs []AttachmentRef) map[string]string {
	var mirror map[string]string
	for _, ref := range refs {
		if ref.ContentID == "" || ref.SHA256 == "" {
			continue
		}
		if mirror == nil {
			mirror = map[string]string{}
		}
		mirror[ref.ContentID] = strings.ToLower(ref.SHA256)
	}
	return mirror
}

// stampInlineCIDMirror rewrites the inline_cids mirror inside
// mail_meta_json from refs, discarding any pre-existing (adapter- or
// caller-supplied, therefore untrusted) inline_cids value. When no ref
// carries a token the key is removed; when mail_meta_json holds no such
// key and there is nothing to stamp it is returned byte-identical, so
// ordinary messages pay no rewrite. Raw per-key JSON values are preserved
// verbatim (map[string]json.RawMessage) so unrelated metadata — numbers
// included — is never mangled by a float round-trip.
func stampInlineCIDMirror(mailMetaJSON string, refs []AttachmentRef) string {
	mirror := inlineCIDMirror(refs)
	if len(mirror) == 0 && !strings.Contains(mailMetaJSON, `"`+inlineCIDsMetaKey+`"`) {
		return mailMetaJSON
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(mailMetaJSON), &obj); err != nil || obj == nil {
		// Not a JSON object: an inline_cids key cannot exist inside it,
		// and a mirror cannot be stamped into it. Leave it untouched.
		return mailMetaJSON
	}
	if len(mirror) == 0 {
		if _, present := obj[inlineCIDsMetaKey]; !present {
			return mailMetaJSON
		}
		delete(obj, inlineCIDsMetaKey)
	} else {
		encoded, err := json.Marshal(mirror)
		if err != nil {
			return mailMetaJSON
		}
		obj[inlineCIDsMetaKey] = encoded
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return mailMetaJSON
	}
	return string(encoded)
}

// recoverInlineCIDs fills ContentID on refs that lack one from the
// mail_meta_json inline_cids mirror, matching by sha256. For each
// sha256 the mirrored tokens that no ref already carries are assigned in
// lexicographic order, one per ref of that sha256 lacking ContentID, in
// attachment order; a ref with no unassigned token stays empty, so a
// later exact duplicate settled at ingest is never revived. With the
// same surviving attachments every cid: reference therefore resolves the
// same before and after an old-binary trim rewrite.
//
// It is a no-op (and does not even parse mail_meta_json) when there are
// no refs, when every sha-bearing ref already carries a token, or when
// the mirror is absent/malformed.
func recoverInlineCIDs(mailMetaJSON string, refs []AttachmentRef) []AttachmentRef {
	if len(refs) == 0 {
		return refs
	}
	needs := false
	for _, ref := range refs {
		if ref.ContentID == "" && ref.SHA256 != "" {
			needs = true
			break
		}
	}
	if !needs {
		return refs
	}
	var parsed struct {
		InlineCIDs map[string]string `json:"inline_cids"`
	}
	if err := json.Unmarshal([]byte(mailMetaJSON), &parsed); err != nil || len(parsed.InlineCIDs) == 0 {
		return refs
	}
	carried := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref.ContentID != "" {
			carried[ref.ContentID] = struct{}{}
		}
	}
	bySHA := map[string][]string{}
	for rawToken, rawSHA := range parsed.InlineCIDs {
		token := normalizeInlineCIDToken(rawToken)
		sha := strings.ToLower(strings.TrimSpace(rawSHA))
		if token == "" || !isSHA256Hex(sha) {
			continue
		}
		if _, dup := carried[token]; dup {
			continue
		}
		bySHA[sha] = append(bySHA[sha], token)
	}
	if len(bySHA) == 0 {
		return refs
	}
	for sha := range bySHA {
		sort.Strings(bySHA[sha])
	}
	next := map[string]int{}
	for i := range refs {
		if refs[i].ContentID != "" {
			continue
		}
		sha := strings.ToLower(strings.TrimSpace(refs[i].SHA256))
		if sha == "" {
			continue
		}
		tokens := bySHA[sha]
		if next[sha] < len(tokens) {
			refs[i].ContentID = tokens[next[sha]]
			next[sha]++
		}
	}
	return refs
}
