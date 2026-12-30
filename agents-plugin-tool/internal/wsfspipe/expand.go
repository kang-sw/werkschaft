package wsfspipe

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

func sanitizedEnv(home, dir string) []string {
	return []string{
		"HOME=" + filepath.ToSlash(home), "PWD=" + filepath.ToSlash(dir), "TMPDIR=" + filepath.ToSlash(dir),
		"PATH=", "UID=0", "EUID=0", "GID=0", "LANG=C", "LC_ALL=C",
	}
}

type expandedField struct {
	value, pattern string
	present        bool
}

// expandWord delegates quote removal and safe variable lookup to stock expand.
// Only unquoted parameters undergo IFS splitting. Keeping the quoted pattern
// alongside each field lets our glob walker preserve link/.. without the stock
// globber's filepath.Join cleaning or a fallback to host ReadDir.
func expandWord(ctx context.Context, vfs VFS, word *syntax.Word, env []string, glob bool) ([]string, error) {
	cfg := &expand.Config{Env: expand.ListEnviron(env...)}
	var fields []expandedField
	current := expandedField{}
	flush := func() {
		if current.present {
			fields = append(fields, current)
		}
		current = expandedField{}
	}
	for _, part := range word.Parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		one := &syntax.Word{Parts: []syntax.WordPart{part}}
		value, err := expand.Literal(cfg, one)
		if _, literal := part.(*syntax.Lit); literal && err == nil {
			// Literal intentionally preserves unquoted backslashes. Remove
			// them without invoking Fields/its brace-expansion allocator.
			value = unescapePattern(value)
		}
		if err != nil {
			return nil, errors.New("pipeline expansion failed")
		}
		pat, err := expand.Pattern(cfg, one)
		if err != nil {
			return nil, errors.New("pipeline pattern expansion failed")
		}
		if len(value) > maxWordBytes || len(pat) > 2*maxWordBytes {
			return nil, errors.New("pipeline word exceeds its limit")
		}
		if _, split := part.(*syntax.ParamExp); split {
			start := 0
			for at := 0; at <= len(value); at++ {
				if at != len(value) && value[at] != ' ' && value[at] != '\t' && value[at] != '\n' {
					continue
				}
				if at > start {
					current.value += value[start:at]
					current.pattern += value[start:at]
					current.present = true
				}
				if at != len(value) {
					flush()
				}
				start = at + 1
			}
		} else {
			current.value += value
			current.pattern += pat
			current.present = true
		}
		if len(fields) > maxArguments || len(current.value) > maxWordBytes || len(current.pattern) > 2*maxWordBytes {
			return nil, errors.New("pipeline expansion exceeds its limit")
		}
	}
	flush()
	var values []string
	bytes := 0
	for _, field := range fields {
		matches := []string{field.value}
		if glob {
			var err error
			matches, err = globField(ctx, vfs, field.pattern, field.value)
			if err != nil {
				return nil, err
			}
		}
		for _, value := range matches {
			bytes += len(value)
			if bytes > maxExpandedBytes || len(values) >= maxArguments {
				return nil, errors.New("pipeline expansion exceeds its limit")
			}
			values = append(values, value)
		}
	}
	return values, nil
}

func expandCommand(ctx context.Context, vfs VFS, call *syntax.CallExpr, env []string) ([]string, error) {
	// The command name never undergoes splitting or globbing.
	name, ok := literalWord(call.Args[0])
	if !ok {
		return nil, errors.New("literal pipeline command required")
	}
	argv := []string{name}
	bytes := len(name)
	for _, word := range call.Args[1:] {
		fields, err := expandWord(ctx, vfs, word, env, true)
		if err != nil {
			return nil, err
		}
		for _, field := range fields {
			bytes += len(field)
			if len(argv) >= maxArguments || bytes > maxExpandedBytes {
				return nil, errors.New("pipeline arguments exceed their limit")
			}
			argv = append(argv, field)
		}
	}
	return argv, nil
}

func unescapePattern(value string) string {
	var out strings.Builder
	for at := 0; at < len(value); at++ {
		if value[at] == '\\' && at+1 < len(value) {
			at++
		}
		out.WriteByte(value[at])
	}
	return out.String()
}
