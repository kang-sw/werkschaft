// Git diff options, execution, and output formatting.
package wsgit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type DiffOptions struct {
	Range string
	Paths []string
	Mode  string
}

type DiffResult struct {
	Mode   string   `json:"mode"`
	Range  string   `json:"range,omitempty"`
	Paths  []string `json:"paths,omitempty"`
	Output string   `json:"output"`
	// Truncated and OutputBytes report a bounded Output: a direct tool call
	// caps the diff before encoding and tells the caller how to narrow the
	// request (inner ws/do calls are served whole or fail closed instead).
	// Both are additive (T0): absent unless the output was truncated.
	Truncated   bool `json:"truncated,omitempty"`
	OutputBytes int  `json:"output_bytes,omitempty"`
}

// DiffOutputByteLimit caps the raw diff text served through the tool surface.
// Normal diffs keep the full cap; escape-heavy diffs are bounded further by
// DiffJSONByteLimit in TruncateDiffResult.
const DiffOutputByteLimit = 32768

// DiffJSONByteLimit caps the compact JSON encoding of a directly served
// DiffResult, safely below ws/do's 49152-byte outer MaxReturnBytes. JSON escaping inflates
// quotes and backslashes (2 bytes each) and control bytes (6 bytes each as
// \u00XX), so dense-escape diffs shrink below the raw cap until the whole
// encoded result fits; the ws/do reply then stays parseable instead of being
// byte-sliced mid-JSON.
const DiffJSONByteLimit = 40960

// TruncateDiffOutput caps output at DiffOutputByteLimit bytes, the appended
// notice included. It clips on a UTF-8 rune boundary, preferring a nearby
// line boundary, and reports whether it truncated along with the original
// byte length. Output at or below the limit is returned unchanged with a
// zero length.
func TruncateDiffOutput(output string) (string, bool, int) {
	return truncateDiffToLimit(output, DiffOutputByteLimit, DiffModeFull, false)
}

// TruncateDiffResult bounds a result for JSON transport: first the raw
// DiffOutputByteLimit cap, then - when escape inflation still pushes the
// compact encoding past DiffJSONByteLimit - the largest raw prefix whose
// whole encoding fits. Truncated/OutputBytes always describe the original
// output; a result within both bounds is returned unchanged.
func TruncateDiffResult(result DiffResult) DiffResult {
	original := result.Output
	singlePath := len(result.Paths) == 1
	if len(original) > DiffOutputByteLimit {
		result.Output, result.Truncated, result.OutputBytes = truncateDiffToLimit(original, DiffOutputByteLimit, result.Mode, singlePath)
	}
	if encodedDiffSize(result) <= DiffJSONByteLimit {
		return result
	}
	// Binary search the largest raw budget whose full encoding fits; the
	// encoded size grows monotonically with the budget. The probe must
	// mirror the returned shape: this branch always reports truncation
	// with the original byte count, and those fields add bytes to the
	// encoding the search has to account for.
	fits := func(budget int) bool {
		probe := result
		probe.Output, _, _ = truncateDiffToLimit(original, budget, result.Mode, singlePath)
		probe.Truncated = true
		probe.OutputBytes = len(original)
		return encodedDiffSize(probe) <= DiffJSONByteLimit
	}
	lo, hi := 0, min(DiffOutputByteLimit, len(original))
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	clipped, _, total := truncateDiffToLimit(original, lo, result.Mode, singlePath)
	result.Output, result.Truncated, result.OutputBytes = clipped, true, total
	return result
}

// encodedDiffSize mirrors the ws/do outer return path: a compact JSON
// encoding with HTML escaping disabled, the exact byte range ws/do slices at
// MaxReturnBytes. DiffResult holds only JSON-native fields, so encoding
// cannot fail.
func encodedDiffSize(result DiffResult) int {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(result); err != nil {
		return -1
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, b.Bytes()); err != nil {
		return -1
	}
	return compact.Len()
}

func truncateDiffToLimit(output string, limit int, mode string, singlePath bool) (string, bool, int) {
	total := len(output)
	if total <= limit {
		return output, false, 0
	}
	// Reserve the notice at its widest plausible digit counts so the final
	// clip plus notice always fits the limit.
	reserved := truncationNotice(total, total, mode, singlePath)
	budget := limit - len(reserved) - 1
	if budget < 0 {
		budget = 0
	}
	shown := output[:clipDiffBoundary(output, budget)]
	clipped := shown + truncationNotice(len(shown), total, mode, singlePath)
	if strings.HasSuffix(shown, "\n") {
		// The clip already ends on a line boundary; skip the blank line.
		clipped = shown + strings.TrimPrefix(truncationNotice(len(shown), total, mode, singlePath), "\n")
	}
	return clipped, true, total
}

func truncationNotice(shown, total int, mode string, singlePath bool) string {
	if singlePath {
		if mode == DiffModeStat || mode == "" {
			return fmt.Sprintf("\n... [truncated: showing %d of %d bytes; single path already narrowed - use mode=\"name_only\" or a narrower range]", shown, total)
		}
		return fmt.Sprintf("\n... [truncated: showing %d of %d bytes; single path already narrowed - use mode=\"stat\" or a narrower range, or inspect the file in chunks]", shown, total)
	}
	if mode == DiffModeStat || mode == "" {
		return fmt.Sprintf("\n... [truncated: showing %d of %d bytes; narrow with paths]", shown, total)
	}
	return fmt.Sprintf("\n... [truncated: showing %d of %d bytes; narrow with paths or mode=\"stat\"]", shown, total)
}

// clipDiffBoundary returns the largest cut at or below budget that ends on a
// UTF-8 rune boundary, preferring the last line break within the final 128
// bytes so a complete line survives when one is close.
func clipDiffBoundary(output string, budget int) int {
	if budget >= len(output) {
		return len(output)
	}
	if budget <= 0 {
		return 0
	}
	cut := budget
	if i := strings.LastIndexByte(output[:cut], '\n'); i >= 0 && cut-i-1 <= 128 {
		cut = i + 1
	}
	for cut > 0 && output[cut]&0xC0 == 0x80 {
		cut--
	}
	return cut
}

func (c Client) Diff(ctx context.Context, root string, opts DiffOptions) (DiffResult, error) {
	args, mode, err := DiffArgs(opts)
	if err != nil {
		return DiffResult{}, err
	}
	out, err := c.runner().RunGit(ctx, root, args...)
	if err != nil {
		return DiffResult{}, err
	}
	output := string(out)
	if opts.Range == "" {
		collapse := mode == DiffModeStat && len(opts.Paths) == 0
		untracked, err := c.untrackedFiles(ctx, root, opts.Paths, collapse)
		if err != nil {
			return DiffResult{}, err
		}
		output = appendUntrackedDiffOutput(output, mode, untracked, collapse)
	}
	return DiffResult{Mode: mode, Range: opts.Range, Paths: opts.Paths, Output: output}, nil
}

func (c Client) untrackedFiles(ctx context.Context, root string, paths []string, collapse bool) ([]string, error) {
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	if collapse {
		// Stop at untracked directory boundaries rather than enumerate their files.
		args = append(args, "--directory", "--no-empty-directory")
	}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	out, err := c.runner().RunGit(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	return parseNULTerminatedPaths(out), nil
}

func DiffArgs(opts DiffOptions) ([]string, string, error) {
	mode := opts.Mode
	if mode == "" {
		mode = DiffModeStat
	}
	args := []string{"diff"}
	switch mode {
	case DiffModeFull:
	case DiffModeStat:
		args = append(args, "--stat")
	case DiffModeNameOnly:
		args = append(args, "--name-only")
	default:
		return nil, "", fmt.Errorf("unsupported diff mode %q", opts.Mode)
	}
	if opts.Range != "" {
		if err := validateRevision("range", opts.Range); err != nil {
			return nil, "", err
		}
		args = append(args, opts.Range)
	}
	if len(opts.Paths) > 0 {
		args = append(args, "--")
		args = append(args, opts.Paths...)
	}
	return args, mode, nil
}

func validateRevision(name, value string) error {
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("%s must be a revision or range, not a git option", name)
	}
	return nil
}

const untrackedStatEntryLimit = 100

func appendUntrackedDiffOutput(output, mode string, untracked []string, collapse bool) string {
	if len(untracked) == 0 {
		return output
	}
	sort.Strings(untracked)
	var b strings.Builder
	b.WriteString(output)
	if b.Len() > 0 && !strings.HasSuffix(output, "\n") {
		b.WriteString("\n")
	}
	switch mode {
	case DiffModeNameOnly:
		for _, path := range untracked {
			b.WriteString(path)
			b.WriteString("\n")
		}
	default:
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("Untracked files:\n")
		shown := len(untracked)
		if collapse {
			shown = min(shown, untrackedStatEntryLimit)
		}
		for _, path := range untracked[:shown] {
			b.WriteString("  ")
			b.WriteString(path)
			if collapse && strings.HasSuffix(path, "/") {
				b.WriteString(" (untracked directory)")
			}
			b.WriteString("\n")
		}
		if shown < len(untracked) {
			fmt.Fprintf(&b, "  ... and %d more untracked entries; pass paths to inspect\n", len(untracked)-shown)
		}
	}
	return b.String()
}

func parseNULTerminatedPaths(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	parts := bytes.Split(out, []byte{0})
	paths := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		paths = append(paths, string(part))
	}
	return paths
}
