// Git diff options, execution, and output formatting.
package wsgit

import (
	"bytes"
	"context"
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
	// Truncated and OutputBytes report a bounded Output: ws/do byte-slices
	// its formatted response, so the tool surface caps the diff before
	// encoding and tells the caller how to narrow the request. Both are
	// additive (T0): absent unless the output was truncated.
	Truncated   bool `json:"truncated,omitempty"`
	OutputBytes int  `json:"output_bytes,omitempty"`
}

// DiffOutputByteLimit caps diff output served through the tool surface, so a
// JSON-encoded result stays below ws/do's 49152-byte formatted-response limit
// even with escape inflation from quotes, backslashes and line breaks.
const DiffOutputByteLimit = 32768

// TruncateDiffOutput caps output at DiffOutputByteLimit bytes, the appended
// notice included. It clips on a UTF-8 rune boundary, preferring a nearby
// line boundary, and reports whether it truncated along with the original
// byte length. Output at or below the limit is returned unchanged with a
// zero length.
func TruncateDiffOutput(output string) (string, bool, int) {
	total := len(output)
	if total <= DiffOutputByteLimit {
		return output, false, 0
	}
	// Reserve the notice at its widest plausible digit counts so the final
	// clip plus notice always fits the limit.
	reserved := truncationNotice(total, total)
	budget := DiffOutputByteLimit - len(reserved) - 1
	if budget < 0 {
		budget = 0
	}
	shown := output[:clipDiffBoundary(output, budget)]
	clipped := shown + truncationNotice(len(shown), total)
	if strings.HasSuffix(shown, "\n") {
		// The clip already ends on a line boundary; skip the blank line.
		clipped = shown + strings.TrimPrefix(truncationNotice(len(shown), total), "\n")
	}
	return clipped, true, total
}

func truncationNotice(shown, total int) string {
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
		untracked, err := c.untrackedFiles(ctx, root, opts.Paths)
		if err != nil {
			return DiffResult{}, err
		}
		output = appendUntrackedDiffOutput(output, mode, untracked)
	}
	return DiffResult{Mode: mode, Range: opts.Range, Paths: opts.Paths, Output: output}, nil
}

func (c Client) untrackedFiles(ctx context.Context, root string, paths []string) ([]string, error) {
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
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

func appendUntrackedDiffOutput(output, mode string, untracked []string) string {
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
		for _, path := range untracked {
			b.WriteString("  ")
			b.WriteString(path)
			b.WriteString("\n")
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
