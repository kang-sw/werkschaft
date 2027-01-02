package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"strings"

	"github.com/kang-sw/devenv/internal/regexcache"
)

func init() { registerCoreBuiltin("grep", grepBuiltin) }

// Basic expressions quote ERE-only operators unless escaped. Backreferences
// are rejected by RE2, keeping matching bounded and independent of host tools.
func grepBasic(raw string) string {
	var out strings.Builder
	inClass := false
	for at := 0; at < len(raw); at++ {
		c := raw[at]
		if c == '\\' && at+1 < len(raw) {
			at++
			next := raw[at]
			if !inClass && strings.ContainsRune("+?|(){}", rune(next)) {
				out.WriteByte(next)
			} else {
				out.WriteByte('\\')
				out.WriteByte(next)
			}
			continue
		}
		if c == '[' {
			inClass = true
		}
		if !inClass && strings.ContainsRune("+?|(){}", rune(c)) {
			out.WriteByte('\\')
		}
		out.WriteByte(c)
		if c == ']' {
			inClass = false
		}
	}
	return out.String()
}

// Estimate expanded RE2 instruction count before compiling repetition nodes.
func grepProgramSize(re *syntax.Regexp) int {
	size := 1
	for _, sub := range re.Sub {
		part := grepProgramSize(sub)
		if part > 8192-size {
			return 8193
		}
		size += part
	}
	if re.Op == syntax.OpLiteral {
		size += len(re.Rune)
	}
	if re.Op == syntax.OpRepeat {
		copies := re.Max
		if copies < 0 {
			copies = re.Min + 1
		}
		if copies > 0 && size > 8192/copies {
			return 8193
		}
		size *= max(1, copies)
	}
	if re.Op == syntax.OpPlus {
		size *= 2
	}
	return size
}

var grepInstructionLimit = errors.New("grep expression exceeds instruction limit")

type grepMatcher struct {
	expression *regexp.Regexp
	workFactor int
}

func grepCompile(raw string, extended, fixed, fold, whole, word bool) (*grepMatcher, error) {
	pattern := raw
	if fixed {
		pattern = regexp.QuoteMeta(raw)
	} else if !extended {
		pattern = grepBasic(raw)
	}
	// Whole-line mode supersedes word mode; boundary wrappers consume padding.
	if word && !whole {
		pattern = "(?:^|[^[:alnum:]_])(?:" + pattern + ")(?:$|[^[:alnum:]_])"
	}
	if fold {
		pattern = "(?i)" + pattern
	}
	if whole {
		pattern = "^(?:" + pattern + ")$"
	}
	tree, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return nil, errors.New("invalid or unsupported grep expression")
	}
	size := grepProgramSize(tree)
	if size > 8192 {
		return nil, grepInstructionLimit
	}
	compiled, err := regexcache.Compile(pattern)
	if err != nil {
		return nil, errors.New("invalid or unsupported grep expression")
	}
	factor := max(1, (size+31)/32)
	if _, literal := compiled.LiteralPrefix(); literal {
		factor = 1
	}
	return &grepMatcher{expression: compiled, workFactor: factor}, nil
}

func grepBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, args, err := textOptions(argv[1:], "EinFvclHhqswx", "efm")
	if err != nil {
		return 2, err
	}
	extended, fold, number, fixed, invert := false, false, false, false, false
	countOnly, listOnly, forceName, hideName, quiet, silent, whole, word := false, false, false, false, false, false, false, false
	maxMatches := MaxInput
	var patterns []string
	patternBytes, explicit := 0, false
	addPattern := func(pattern string) error {
		if len(patterns) >= 128 || len(pattern) > 4096 || len(pattern) > 16384-patternBytes {
			return textLimit(budget, "grep_pattern_limit")
		}
		patterns = append(patterns, pattern)
		patternBytes += len(pattern)
		return nil
	}

	addPatterns := func(raw string) error {
		if len(raw) > 16384 {
			return textLimit(budget, "grep_pattern_limit")
		}
		for {
			pattern, rest, more := strings.Cut(raw, "\n")
			if err := addPattern(pattern); err != nil {
				return err
			}
			if !more {
				return nil
			}
			raw = rest
		}
	}
	for _, opt := range opts {
		switch opt.flag {
		case 'E':
			extended = true
			fixed = false
		case 'F':
			fixed = true
			extended = false
		case 'i':
			fold = true
		case 'n':
			number = true
		case 'v':
			invert = true
		case 'c':
			countOnly = true
		case 'l':
			listOnly = true
		case 'H':
			forceName, hideName = true, false
		case 'h':
			hideName, forceName = true, false
		case 'q':
			quiet = true
		case 's':
			silent = true
		case 'x':
			whole = true
		case 'w':
			word = true
		case 'm':
			maxMatches, err = boundedDecimal(opt.value, MaxInput)
			if err != nil {
				return 2, errors.New("invalid grep match count")
			}
		case 'e':
			explicit = true
			if err := addPatterns(opt.value); err != nil {
				return 2, err
			}
		case 'f':
			explicit = true
			_, err := textInputs(ctx, vfs, stdin, budget, []string{opt.value}, func(_ string, src io.Reader) error {
				lines := newTextLines(ctx, src, budget)
				for {
					line, err := lines.next()
					if err == io.EOF {
						return nil
					}
					if err != nil {
						return err
					}
					if err := addPattern(textBody(line)); err != nil {
						return err
					}
				}
			})
			if err != nil {
				return 2, err
			}
		}
	}
	if !explicit {
		if len(args) == 0 {
			return 2, errors.New("grep requires a pattern")
		}
		if err := addPatterns(args[0]); err != nil {
			return 2, err
		}
		args = args[1:]
	}
	var compiled []*grepMatcher
	for _, pattern := range patterns {
		if err := ctx.Err(); err != nil {
			return 2, err
		}
		re, err := grepCompile(pattern, extended, fixed, fold, whole, word)
		if err != nil {
			if errors.Is(err, grepInstructionLimit) {
				return 2, textLimit(budget, "grep_program_limit")
			}
			return 2, err
		}
		compiled = append(compiled, re)
	}
	showName := forceName || (!hideName && len(args) > 1)
	matched, hadError, quietDone := false, false, false
	work := 0
	paths := args
	if len(paths) == 0 {
		paths = []string{"-"}
	}
	for _, path := range paths {
		if quietDone {
			break
		}
		consuming := false
		_, err := textInputs(ctx, vfs, stdin, budget, []string{path}, func(name string, src io.Reader) error {
			consuming = true
			count, lineNo := 0, 0
			if maxMatches == 0 {
				if countOnly && !listOnly && !quiet {
					return grepPrint(ctx, stdout, name, showName, false, 0, "0\n")
				}
				return nil
			}
			lines := newTextLines(ctx, src, budget)
			for {
				line, err := lines.next()
				if err == io.EOF {
					break
				}
				if err != nil {
					return err
				}
				lineNo++
				body, hit := textBody(line), false
				for _, re := range compiled {
					if err := ctx.Err(); err != nil {
						return err
					}
					cost := max(1, len(body)) * re.workFactor
					// Bound pattern scans in 32-instruction units, including empty records.
					if cost > (64<<20)-work {
						return textLimit(budget, "grep_work_limit")
					}
					work += cost
					hit = re.expression.MatchString(body)
					if hit {
						break
					}
				}
				if invert {
					hit = !hit
				}
				if !hit {
					continue
				}
				matched = true
				count++
				if quiet {
					quietDone = true
					return nil
				}
				if listOnly {
					label := name
					if label == "-" {
						label = "(standard input)"
					}
					return textWrite(ctx, stdout, label+"\n")
				}
				if !countOnly {
					if err := grepPrint(ctx, stdout, name, showName, number, lineNo, line); err != nil {
						return err
					}
				}
				if count == maxMatches {
					break
				}
			}
			if countOnly && !listOnly && !quiet {
				return grepPrint(ctx, stdout, name, showName, false, 0, fmt.Sprint(count)+"\n")
			}
			return nil
		})
		if err != nil {
			if consuming || ctx.Err() != nil {
				return 2, err
			}
			hadError = true
			if !silent {
				commandError(stderr, "grep", err)
			}
		}
	}
	if hadError {
		return 2, nil
	}
	if matched {
		return 0, nil
	}
	return 1, nil
}

func grepPrint(ctx context.Context, out io.Writer, name string, showName, number bool, lineNo int, line string) error {
	prefix := ""
	if name == "-" {
		name = "(standard input)"
	}
	if showName {
		prefix += name + ":"
	}
	if number {
		prefix += fmt.Sprint(lineNo) + ":"
	}
	return textWrite(ctx, out, prefix+line)
}
