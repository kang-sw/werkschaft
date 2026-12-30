package mcp

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsfspipe"
)

const fsReadConfinementGuidance = "Read reach includes the worktree, parent-granted paths, and sanctioned workflow artifacts. Ask your spawning parent for agent.grant extra_paths to read additional paths."

const fsReadDiagnosticOverflow = `{"fs_read_confinement":{"overflow":true}}`

const (
	fsReadDiagnosticEntries    = 128 // per requested/walk bucket
	fsReadDiagnosticBytes      = 64 << 10
	fsReadDiagnosticPath       = 512
	fsReadDiagnosticIssueBytes = 16 << 10
)

type fsReadDiagnosticIssue struct {
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	Reason string `json:"reason"`
}

type fsReadDiagnosticEntry struct {
	key  [sha256.Size]byte
	json json.RawMessage
}

type fsReadDiagnosticBucket struct {
	entries []fsReadDiagnosticEntry
	seen    map[[sha256.Size]byte]bool
	bytes   int
}

// fsReadDiagnostics is a zero-value, invocation-local collector. Inner ws/do
// calls are serialized. Neither arbitrarily long inputs nor walks can grow its
// retained keys, strings, or encoded issues beyond the fixed bucket budgets.
type fsReadDiagnostics struct {
	worktree          string
	active            bool
	overflow          bool
	requested, walked fsReadDiagnosticBucket
}

func (d *fsReadDiagnostics) add(mode, root, path, reason string) {
	d.addIssue(mode, root, path, reason, false)
}

// addWalk reserves separate capacity for walks; requested targets are emitted
// first even if an earlier walk exhausted its own bucket.
func (d *fsReadDiagnostics) addWalk(mode, root, path, reason string) {
	d.addIssue(mode, root, path, reason, true)
}

func (d *fsReadDiagnostics) addIssue(mode, root, path, reason string, walk bool) {
	if d == nil {
		return
	}
	if mode != "warn" && mode != "enforce" {
		mode = "unknown"
	}
	switch reason {
	case "outside_reach", "unverified_handle", "invalid_authority", "config_error", "identity_error":
	default:
		reason = "identity_error"
	}
	d.collectIssue(mode, root, path, reason, walk)
}

// addPipe accepts only bounded engine codes, never arbitrary host error text.
// It shares the existing keyed block, deduplication and ws/do response budget.
func (d *fsReadDiagnostics) addPipe(root, path, reason string) {
	if !wsfspipe.ValidReasonCode(reason) {
		reason = "runtime_refused"
	}
	d.collectIssue("enforce", root, path, reason, false)
}

func (d *fsReadDiagnostics) collectIssue(mode, root, path, reason string, walk bool) {
	if d == nil {
		return
	}
	if !d.active {
		d.active = true
		d.worktree = fsReadDiagnosticPrefix(root, fsReadDiagnosticPath)
		d.overflow = root != d.worktree
	}
	// Hash length-delimited original fields, not clipped display paths. The map
	// retains fixed-size keys, and a long input cannot alias its clipped prefix.
	h := sha256.New()
	var size [8]byte
	var chunk [fsReadDiagnosticPath]byte
	for _, field := range []string{mode, root, path, reason} {
		binary.LittleEndian.PutUint64(size[:], uint64(len(field)))
		_, _ = h.Write(size[:])
		for len(field) > 0 {
			n := copy(chunk[:], field)
			_, _ = h.Write(chunk[:n])
			field = field[n:]
		}
	}
	var key [sha256.Size]byte
	h.Sum(key[:0])
	bucket := &d.requested
	if walk {
		if d.requested.seen[key] {
			return
		}
		bucket = &d.walked
	}
	if bucket.seen[key] {
		return
	}
	byteLimit := fsReadDiagnosticBytes
	if walk {
		byteLimit = fsResultBudget
	}
	if len(bucket.entries) == fsReadDiagnosticEntries || bucket.bytes >= byteLimit {
		d.overflow = true
		return
	}
	empty, _ := json.Marshal(fsReadDiagnosticIssue{Mode: mode, Reason: reason})
	pathBudget := min(fsReadDiagnosticIssueBytes, byteLimit-bucket.bytes-1) - len(empty)
	if pathBudget <= 0 {
		d.overflow = true
		return
	}
	shown := fsReadDiagnosticJSONPrefix(path, pathBudget)
	if shown != path {
		d.overflow = true
	}
	encoded, _ := json.Marshal(fsReadDiagnosticIssue{Path: shown, Mode: mode, Reason: reason})
	if bucket.bytes+len(encoded)+1 > byteLimit {
		d.overflow = true
		return
	}
	if bucket.seen == nil {
		bucket.seen = make(map[[sha256.Size]byte]bool)
	}
	bucket.seen[key] = true
	bucket.entries = append(bucket.entries, fsReadDiagnosticEntry{key: key, json: encoded})
	bucket.bytes += len(encoded) + 1
}

// Count the JSON string bytes once per event, including HTML and control
// escapes. Long ordinary paths use the available issue budget instead of a
// small display cap; neither marshaling nor retained memory scales unboundedly.
func fsReadDiagnosticJSONPrefix(s string, budget int) string {
	end, used := 0, 0
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		cost := size
		switch r {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			cost = 2
		case '<', '>', '&', '\u2028', '\u2029':
			cost = 6
		default:
			if r < 0x20 {
				cost = 6
			} else if r == utf8.RuneError && size == 1 {
				cost = 3
			}
		}
		if used+cost > budget {
			break
		}
		end += size
		used += cost
	}
	return strings.ToValidUTF8(strings.Clone(s[:end]), "?")
}

// Copy only bounded display bytes; do not retain the input's backing storage.
func fsReadDiagnosticPrefix(s string, limit int) string {
	limit = min(len(s), max(limit, 0))
	for limit > 0 && limit < len(s) && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return strings.ToValidUTF8(strings.Clone(s[:limit]), "?")
}

func (d *fsReadDiagnostics) text(limit int) string {
	if d == nil || !d.active || limit <= 0 {
		return ""
	}
	type diagnostic struct {
		Worktree string            `json:"worktree"`
		Guidance string            `json:"guidance"`
		Issues   []json.RawMessage `json:"issues"`
		Overflow bool              `json:"overflow,omitempty"`
	}
	value := diagnostic{Worktree: d.worktree, Guidance: fsReadConfinementGuidance, Issues: []json.RawMessage{}, Overflow: true}
	encode := func() []byte {
		return mustFSReadDiagnosticJSON(struct {
			Diagnostic diagnostic `json:"fs_read_confinement"`
		}{value})
	}
	base := encode()
	// Degenerate custom ws/do budgets may not even fit the reach prose. Keep a
	// valid, explicitly overflowing envelope rather than cutting JSON bytes.
	if len(base) > limit {
		value.Worktree = ""
		base = encode()
	}
	if len(base) > limit {
		value.Guidance = ""
		base = encode()
	}
	if len(base) > limit {
		if len(fsReadDiagnosticOverflow) <= limit {
			return fsReadDiagnosticOverflow
		}
		return ""
	}
	used, clipped := len(base), d.overflow || value.Worktree != d.worktree || value.Guidance == ""
	for _, bucket := range []*fsReadDiagnosticBucket{&d.requested, &d.walked} {
		walkBytes := 0
		for _, entry := range bucket.entries {
			if bucket == &d.walked && d.requested.seen[entry.key] {
				continue
			}
			cost := len(entry.json)
			if len(value.Issues) > 0 {
				cost++
			}
			if used+cost > limit || bucket == &d.walked && walkBytes+cost > fsResultBudget {
				clipped = true
				continue
			}
			used += cost
			walkBytes += cost
			value.Issues = append(value.Issues, entry.json)
		}
	}
	value.Overflow = clipped
	return string(encode())
}

func mustFSReadDiagnosticJSON(v any) []byte {
	// Only fixed structs, valid strings and locally marshaled RawMessages enter.
	b, _ := json.Marshal(v)
	return b
}

// appendTo's limit bounds only this additional content block. Successful
// values, images, prepare warnings and tool errors keep their own blocks.
func (d *fsReadDiagnostics) appendTo(resp response, limit int) response {
	if resp.splitBaseRefusal != "" {
		return resp
	}
	return appendFSReadDiagnosticText(resp, d.text(limit))
}

func appendFSReadDiagnosticText(resp response, text string) response {
	if text == "" {
		return resp
	}
	result, ok := resp.Result.(map[string]any)
	if ok {
		result["content"] = append(doContentBlocks(result["content"]), contentBlock{Type: "text", Text: text})
	}
	return resp
}
