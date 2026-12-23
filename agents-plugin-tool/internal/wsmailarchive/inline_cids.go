package wsmailarchive

import (
	"encoding/json"
	"sort"
	"strings"
)

// inlineCIDsMetaKey mirrors settled content_id -> sha256 in mail_meta_json
// so reads can recover ContentIDs an older binary's trim dropped from
// attachments_json. Regenerated at write from the actual refs; on read it
// only fills refs lacking ContentID, matched by sha256.
const inlineCIDsMetaKey = "inline_cids"

// normalizeInlineCIDToken trims, strips at most one "cid:" prefix and one
// enclosing "<...>" (either order), and keeps only 1..256-byte tokens over
// [A-Za-z0-9._%+\-@=]; anything else yields "" (silently dropped).
func normalizeInlineCIDToken(raw string) string {
	s := strings.TrimSpace(raw)
	strippedPrefix, strippedBrackets := false, false
	for {
		if !strippedBrackets && len(s) >= 2 && s[0] == '<' && s[len(s)-1] == '>' {
			s, strippedBrackets = strings.TrimSpace(s[1:len(s)-1]), true
			continue
		}
		if !strippedPrefix && len(s) >= len("cid:") && strings.EqualFold(s[:len("cid:")], "cid:") {
			s, strippedPrefix = strings.TrimSpace(s[len("cid:"):]), true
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

// settleInlineCIDTokens normalizes ContentID in place, first-wins for exact
// duplicates; refs without a SHA-256 never carry a token. seen is shared
// across one message's refs.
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

// stampInlineCIDMirror rewrites the inline_cids mirror from refs, discarding
// any supplied (untrusted) value. With nothing to stamp and no exact key
// present it returns the input byte-identical; raw per-key JSON values are
// preserved verbatim so unrelated metadata is never mangled.
func stampInlineCIDMirror(mailMetaJSON string, refs []AttachmentRef) string {
	mirror := inlineCIDMirror(refs)
	if len(mirror) == 0 && !strings.Contains(mailMetaJSON, `"`+inlineCIDsMetaKey+`"`) {
		return mailMetaJSON
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(mailMetaJSON), &obj); err != nil || obj == nil {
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

// recoverInlineCIDs fills ContentID on refs lacking one from the exact
// "inline_cids" mirror key (case-variant keys never supply a mirror: Go
// struct decoding matches keys case-insensitively, so read the raw object).
// Per sha256, mirrored tokens no ref carries are assigned in lexicographic
// order, one per lacking ref in attachment order. It does not parse
// mail_meta_json at all when no ref needs recovery or no exact key appears.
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
	if !needs || !strings.Contains(mailMetaJSON, `"`+inlineCIDsMetaKey+`"`) {
		return refs
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(mailMetaJSON), &obj); err != nil {
		return refs
	}
	rawMirror, ok := obj[inlineCIDsMetaKey]
	if !ok {
		return refs
	}
	var mirror map[string]string
	if err := json.Unmarshal(rawMirror, &mirror); err != nil || len(mirror) == 0 {
		return refs
	}
	carried := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref.ContentID != "" {
			carried[ref.ContentID] = struct{}{}
		}
	}
	bySHA := map[string][]string{}
	for rawToken, rawSHA := range mirror {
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
