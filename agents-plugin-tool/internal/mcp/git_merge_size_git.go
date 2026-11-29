package mcp

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// sizeRuleKind says how one path is checked.
type sizeRuleKind int

const (
	// ruleDefault applies the configured soft and hard byte limits.
	ruleDefault sizeRuleKind = iota
	// ruleSkip exempts the path (generated, vendored, unset or off).
	ruleSkip
	// ruleBytes applies one per-path byte limit from .gitattributes.
	ruleBytes
	// ruleLines applies a legacy per-path line limit (ws-size-guard=<N>).
	ruleLines
)

// sizeRule is the resolved check for one path.
type sizeRule struct {
	kind  sizeRuleKind
	limit int64
	// attr names the attribute a per-path limit came from, for messages.
	attr string
}

const (
	sizeGuardBytesAttr  = "ws-size-guard-bytes"
	sizeGuardLegacyAttr = "ws-size-guard"
)

func isSetAttr(value string) bool {
	return value == "set" || value == "true"
}

// resolveSizeRule maps a path's attributes to its check. Generated and
// vendored files are exempt. ws-size-guard-bytes wins over the legacy
// ws-size-guard, which stays honoured so older repositories keep their
// overrides: a plain number is a line limit, a K/KiB (or M/MiB) value is a
// byte limit, and both attributes accept off/exempt/unset to exempt the path.
// A malformed value skips the path; the guard never guesses a limit.
func resolveSizeRule(attrs map[string]string) sizeRule {
	if isSetAttr(attrs["linguist-generated"]) || isSetAttr(attrs["linguist-vendored"]) {
		return sizeRule{kind: ruleSkip}
	}
	for _, name := range []string{sizeGuardBytesAttr, sizeGuardLegacyAttr} {
		switch value := attrs[name]; value {
		case "unset":
			return sizeRule{kind: ruleSkip}
		case "", "unspecified":
			continue
		case "set":
			return sizeRule{kind: ruleDefault}
		default:
			if exempt, n, isBytes, ok := parseSizeGuardValue(value); !ok || exempt {
				return sizeRule{kind: ruleSkip}
			} else if isBytes {
				if n == 0 {
					return sizeRule{kind: ruleSkip}
				}
				return sizeRule{kind: ruleBytes, limit: n, attr: name}
			} else if name == sizeGuardBytesAttr {
				// A bare number is bytes in ws-size-guard-bytes; 0 disables.
				if n == 0 {
					return sizeRule{kind: ruleSkip}
				}
				return sizeRule{kind: ruleBytes, limit: n, attr: name}
			} else {
				return sizeRule{kind: ruleLines, limit: n, attr: name}
			}
		}
	}
	return sizeRule{kind: ruleDefault}
}

// parseSizeGuardValue parses a per-path limit: off/exempt, a plain
// non-negative number, or a number with a K/KiB or M/MiB suffix (any case,
// optional space). isBytes is true when a suffix named a byte unit.
func parseSizeGuardValue(value string) (exempt bool, n int64, isBytes, ok bool) {
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "off", "exempt":
		return true, 0, false, true
	}
	mult := int64(1)
	for _, unit := range []struct {
		suffix string
		mult   int64
	}{{"kib", 1 << 10}, {"mib", 1 << 20}, {"k", 1 << 10}, {"m", 1 << 20}} {
		if strings.HasSuffix(v, unit.suffix) {
			v, mult, isBytes = strings.TrimSpace(strings.TrimSuffix(v, unit.suffix)), unit.mult, true
			break
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/mult {
		return false, 0, false, false
	}
	return false, n * mult, isBytes, true
}

// formatSizeBytes renders a size as `43.2 KiB (44,236 B)`.
func formatSizeBytes(n int64) string {
	return fmt.Sprintf("%.1f KiB (%s B)", float64(n)/1024, groupThousands(n))
}

// formatSizeLimit renders a limit, dropping the decimal for whole KiB:
// `40 KiB (40,960 B)`.
func formatSizeLimit(n int64) string {
	if n%1024 == 0 {
		return fmt.Sprintf("%d KiB (%s B)", n/1024, groupThousands(n))
	}
	return formatSizeBytes(n)
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		return "-" + groupThousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// gitattributesPattern renders a repository-relative path as a .gitattributes
// pattern matching exactly that path: anchored with a leading slash (a
// slash-less pattern would match at any depth), glob metacharacters escaped,
// and C-style quoted when it holds whitespace, a quote, or a control byte.
func gitattributesPattern(file string) string {
	var b strings.Builder
	b.WriteByte('/')
	for _, r := range file {
		switch r {
		case '*', '?', '[', '\\':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	pattern := b.String()
	if !strings.ContainsAny(pattern, " \t\"") && !strings.ContainsFunc(pattern, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return pattern
	}
	var q strings.Builder
	q.WriteByte('"')
	for _, r := range pattern {
		switch {
		case r == '"' || r == '\\':
			q.WriteByte('\\')
			q.WriteRune(r)
		case r == '\t':
			q.WriteString(`\t`)
		case r == '\n':
			q.WriteString(`\n`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&q, `\%03o`, r)
		default:
			q.WriteRune(r)
		}
	}
	q.WriteByte('"')
	return q.String()
}

// mergeSizeGrepChunk bounds the paths passed to one git invocation so a large
// merge stays under the platform's argument-length limit.
const mergeSizeGrepChunk = 400

// mergeSizeBlobSizes reads the byte size of each path's blob in rev with one
// ls-tree per chunk: object metadata only, so no working-tree I/O, and the
// count is the same for text and binary content. Absent paths, symlinks, and
// non-blob entries are missing from the result.
func mergeSizeBlobSizes(run func(string, ...string) (string, error), top, rev string, paths []string) (map[string]int64, error) {
	sizes := map[string]int64{}
	for start := 0; start < len(paths); start += mergeSizeGrepChunk {
		end := min(start+mergeSizeGrepChunk, len(paths))
		args := append([]string{"--literal-pathspecs", "ls-tree", "-r", "-l", "-z", rev, "--"}, paths[start:end]...)
		out, err := run(top, args...)
		if err != nil {
			return nil, err
		}
		// Each record is "<mode> blob <oid> <size>\t<path>" with NUL after it.
		for _, record := range strings.Split(out, "\x00") {
			meta, name, ok := strings.Cut(record, "\t")
			if !ok {
				continue
			}
			f := strings.Fields(meta)
			if len(f) != 4 || f[1] != "blob" || f[0] == "120000" {
				continue
			}
			n, perr := strconv.ParseInt(f[3], 10, 64)
			if perr != nil {
				continue
			}
			sizes[name] = n
		}
	}
	return sizes, nil
}

// mergeSizeLineCounts counts the lines of each path in rev with one git grep
// per chunk. Binary and empty files are absent from the result. Only legacy
// per-path line limits use it.
func mergeSizeLineCounts(run func(string, ...string) (string, error), top, rev string, paths []string) (map[string]int64, error) {
	counts := map[string]int64{}
	prefix := rev + ":"
	for start := 0; start < len(paths); start += mergeSizeGrepChunk {
		end := min(start+mergeSizeGrepChunk, len(paths))
		args := append([]string{"--literal-pathspecs", "grep", "--no-color", "-c", "-I", "-z", "-e", "", rev, "--"}, paths[start:end]...)
		out, err := run(top, args...)
		if err != nil {
			// git grep exits 1 when nothing matched (every path binary or empty).
			var exitErr *exec.ExitError
			if out == "" && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
				continue
			}
			return nil, err
		}
		for _, line := range strings.Split(out, "\n") {
			name, count, ok := strings.Cut(line, "\x00")
			if !ok || !strings.HasPrefix(name, prefix) {
				continue
			}
			n, perr := strconv.ParseInt(strings.TrimSpace(count), 10, 64)
			if perr != nil {
				continue
			}
			counts[strings.TrimPrefix(name, prefix)] = n
		}
	}
	return counts, nil
}

// mergeSizeAttributes reads the exclusion and limit attributes of each path
// from the merged tree. A git older than 2.40 refuses --source; the warning is
// advisory, so it then falls back to the working tree, which the merge just
// checked out.
func mergeSizeAttributes(run func(string, ...string) (string, error), top, rev string, paths []string) (map[string]map[string]string, error) {
	attrs := map[string]map[string]string{}
	names := []string{"linguist-generated", "linguist-vendored", sizeGuardBytesAttr, sizeGuardLegacyAttr}
	for start := 0; start < len(paths); start += mergeSizeGrepChunk {
		end := min(start+mergeSizeGrepChunk, len(paths))
		tail := append(append(append([]string{}, names...), "--"), paths[start:end]...)
		out, err := run(top, append([]string{"check-attr", "-z", "--source", rev}, tail...)...)
		if err != nil {
			out, err = run(top, append([]string{"check-attr", "-z"}, tail...)...)
			if err != nil {
				return nil, err
			}
		}
		fields := strings.Split(out, "\x00")
		for i := 0; i+2 < len(fields); i += 3 {
			file, name, value := fields[i], fields[i+1], fields[i+2]
			if attrs[file] == nil {
				attrs[file] = map[string]string{}
			}
			attrs[file][name] = value
		}
	}
	return attrs, nil
}
