package execjob

import (
	"strconv"
	"strings"
)

// invokesShopt recognizes a literal command word, not a full Bash grammar.
// An ambiguous command prefix can make a later bare shopt a command. EOF
// inside an unfinished construct alone never exempts a script from -n.
func invokesShopt(script string) bool {
	if !strings.Contains(script, "shopt") {
		return false
	}
	type heredoc struct {
		end       string
		stripTabs bool
	}
	var bodies []heredoc
	// On leaving a substitution, restore the enclosing command's state.
	type position struct{ command, wrapper, uncertain bool }
	var nested []position
	command, wrapper, uncertain := true, false, false
	for i := 0; i < len(script); {
		switch script[i] {
		case ' ', '\t':
			i++
			continue
		case '#':
			n := strings.IndexByte(script[i:], '\n')
			if n < 0 {
				return false
			}
			i += n
			continue
		case '\n', ';', '&', '|', '(', ')':
			if script[i] == '&' && strings.HasPrefix(script[i:], "&>") {
				i++
				continue
			}
			if script[i] == '(' {
				// A shift in an arithmetic expression is not a heredoc.
				if strings.HasPrefix(script[i:], "((") {
					end := strings.Index(script[i+2:], "))")
					if end < 0 {
						return false
					}
					i += end + 4
					continue
				}
				nested = append(nested, position{command, wrapper, uncertain})
			} else if script[i] == ')' && len(nested) > 0 {
				p := nested[len(nested)-1]
				nested = nested[:len(nested)-1]
				command, wrapper, uncertain = p.command, p.wrapper, p.uncertain
				i++
				continue
			}
			command, wrapper, uncertain = true, false, false
			i++
			if script[i-1] == '\n' {
				for _, body := range bodies {
					for i < len(script) {
						line, _, more := strings.Cut(script[i:], "\n")
						i += len(line)
						if more {
							i++
						}
						if body.stripTabs {
							line = strings.TrimLeft(line, "\t")
						}
						if line == body.end {
							break
						}
					}
				}
				bodies = nil
			}
			continue
		case '<', '>':
			// Skip a redirection target without consuming the command position.
			op := script[i]
			i++
			here := false
			tabs := false
			if i < len(script) && script[i] == op {
				i++
				here = op == '<'
				if here && i < len(script) {
					switch script[i] {
					case '<':
						here = false
						i++ // here string
					case '-':
						tabs = true
						i++
					}
				}
			} else if i < len(script) && strings.IndexByte("&>|", script[i]) >= 0 {
				i++
			}
			for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
				i++
			}
			if here {
				next := bashWordEnd(script, i)
				delim := bashHeredocDelimiter(script[i:next])
				bodies = append(bodies, heredoc{delim, tabs})
				i = next
			} else {
				i = bashWordEnd(script, i)
			}
			continue
		case '\\':
			if strings.HasPrefix(script[i:], "\\\n") {
				i += 2
				continue
			}
		}
		start := i
		i = bashWordEnd(script, i)
		word := script[start:i]
		if word == "shopt" && (command || uncertain) {
			return true
		}
		if !command {
			continue
		}
		if assignmentWord.MatchString(word) {
			continue
		}
		if i < len(script) && (script[i] == '>' || script[i] == '<') {
			if _, err := strconv.ParseUint(word, 10, 32); err == nil {
				continue
			}
		}
		switch word {
		case "if", "then", "else", "elif", "while", "until", "do", "!", "{", "time":
			continue
		case "builtin", "command":
			wrapper = true
			continue
		}
		if wrapper && strings.HasPrefix(word, "-") {
			continue
		}
		// An expansion may disappear or supply a command prefix.
		uncertain = strings.HasPrefix(word, "$") || strings.HasPrefix(word, "`")
		command = false
	}
	return false
}

// A heredoc delimiter undergoes quote removal without parameter expansion.
// Both an empty quoted word and a literal dollar sign can end the body.
func bashHeredocDelimiter(word string) string {
	var delim strings.Builder
	var quote byte
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case quote != 0 && c == quote:
			quote = 0
		case c == '\\' && quote != '\'' && i+1 < len(word):
			next := word[i+1]
			if quote == '"' && strings.IndexByte("$`\\\"\n", next) < 0 {
				delim.WriteByte(c)
				continue
			}
			if next != '\n' {
				delim.WriteByte(next)
			}
			i++
		default:
			delim.WriteByte(c)
		}
	}
	return delim.String()
}

// Keep quotes and escapes in the raw word so only unquoted, unescaped
// tokens match. The caller handles operators and comments at word start.
func bashWordEnd(script string, i int) int {
	var quote byte
	for ; i < len(script); i++ {
		c := script[i]
		switch {
		case c == '\\' && quote != '\'':
			if i+1 < len(script) {
				i++
			}
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case strings.IndexByte(" \t\n;&|()<>", c) >= 0:
			return i
		}
	}
	return i
}
