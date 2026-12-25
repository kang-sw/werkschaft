package wsgocache

import "strings"

// GoFlagsTrimpath reports whether a GOFLAGS value already carries -trimpath in
// any spelling (-trimpath, --trimpath, or either with =value). Fields honor
// single and double quotes and fall back to plain whitespace fields when a
// quote is unterminated, so a caller appends -trimpath only when absent.
func GoFlagsTrimpath(flags string) bool {
	var tokens []string
	var buf strings.Builder
	inToken := false
	var quote byte
	for i := 0; i < len(flags); i++ {
		c := flags[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				buf.WriteByte(c)
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			inToken = true
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			if inToken {
				tokens = append(tokens, buf.String())
				buf.Reset()
				inToken = false
			}
			continue
		}
		buf.WriteByte(c)
		inToken = true
	}
	if quote != 0 {
		tokens = strings.Fields(flags)
	} else if inToken {
		tokens = append(tokens, buf.String())
	}
	for _, token := range tokens {
		if token == "-trimpath" || token == "--trimpath" ||
			strings.HasPrefix(token, "-trimpath=") || strings.HasPrefix(token, "--trimpath=") {
			return true
		}
	}
	return false
}
