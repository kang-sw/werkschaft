package wsfspipe

import (
	"context"
	"errors"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

const (
	sedSpaceLimit       = 4 << 20
	sedInstructionLimit = 100000
	sedProgramLimit     = 8192
	sedWorkLimit        = 64 << 20
)

var errSedSubset = errors.New("sed unsupported read-only subset: use -n, -e, -E/-r and addresses with p d q s y = n; file, execute, hold-space and branch commands are unavailable")
var errSedSyntax = errors.New("invalid sed script")

type sedAddress struct {
	number  int
	last    bool
	regex   *sedRegex
	isRegex bool
}

type sedCommand struct {
	first, second        *sedAddress
	negate, active, done bool
	op                   byte
	re                   *sedRegex
	replacement          []sedReplacement
	global, print        bool
	occurrence           int
	translate            map[rune]rune
}

type sedReplacement struct {
	text  string
	group int // -1 is literal text; 0 is &; 1..9 are captures.
}

type sedParser struct {
	ctx         context.Context
	budget      Budget
	script      string
	at          int
	extended    bool
	programSize int
}

func (p *sedParser) space() {
	for p.at < len(p.script) && (p.script[p.at] == ' ' || p.script[p.at] == '\t' || p.script[p.at] == '\r') {
		p.at++
	}
}

func (p *sedParser) decimal() (int, error) {
	value := 0
	start := p.at
	for p.at < len(p.script) && p.script[p.at] >= '0' && p.script[p.at] <= '9' {
		digit := int(p.script[p.at] - '0')
		if value > (int(^uint(0)>>1)-digit)/10 {
			return 0, errSedSyntax
		}
		value = value*10 + digit
		p.at++
	}
	if p.at == start || value == 0 {
		return 0, errSedSyntax
	}
	return value, nil
}

// delimited preserves regex/replacement escapes, removing only delimiter
// quoting. For a metacharacter delimiter, regex quoting must survive too.
func (p *sedParser) delimited(delimiter byte, mode byte) (string, error) {
	var out strings.Builder
	for p.at < len(p.script) {
		if err := p.ctx.Err(); err != nil {
			return "", err
		}
		c := p.script[p.at]
		p.at++
		if c == delimiter {
			return out.String(), nil
		}
		if c == '\n' {
			return "", errSedSyntax
		}
		if c == '\\' {
			if p.at == len(p.script) {
				return "", errSedSyntax
			}
			next := p.script[p.at]
			p.at++
			if next != delimiter || (mode == 'r' && (strings.ContainsRune(`.[]*^$`, rune(next)) || (p.extended && strings.ContainsRune(`+?|(){}`, rune(next))))) || (mode == 's' && (next == '&' || next == '\\')) {
				out.WriteByte('\\')
			}
			c = next
		}
		if out.Len() >= sedSpaceLimit {
			return "", textLimit(p.budget, "sed_pattern_limit")
		}
		out.WriteByte(c)
	}
	return "", errSedSyntax
}

func (p *sedParser) compile(raw string, fold bool) (*sedRegex, error) {
	if raw == "" {
		if fold {
			return nil, errSedSubset
		}
		return nil, nil // Empty expressions reuse the last expression executed.
	}
	if len(raw) > sedSpaceLimit {
		return nil, textLimit(p.budget, "sed_pattern_limit")
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	// Bound source parsing as well as expanded programs before syntax.Parse can
	// allocate a tree. Pattern-space bytes retain their separate 4 MiB cap.
	if len(raw) > sedProgramLimit {
		return nil, textLimit(p.budget, "sed_instruction_limit")
	}
	if !p.extended {
		raw = grepBasic(raw)
	}
	if fold {
		raw = "(?i)" + raw
	}
	tree, err := syntax.Parse(raw, syntax.Perl|syntax.DotNL)
	if err != nil || tree.MaxCap() > 9 {
		return nil, errors.New("invalid or unsupported sed expression (at most nine captures; no pattern backreferences)")
	}
	size := grepProgramSize(tree)
	if size > sedProgramLimit || size > 4*sedProgramLimit-p.programSize {
		return nil, textLimit(p.budget, "sed_instruction_limit")
	}
	p.programSize += size
	program, err := syntax.Compile(tree.Simplify())
	if err != nil {
		return nil, errSedSyntax
	}
	if len(program.Inst) > sedProgramLimit {
		return nil, textLimit(p.budget, "sed_instruction_limit")
	}
	return &sedRegex{program: program, groups: tree.MaxCap()}, p.ctx.Err()
}

func (p *sedParser) address() (*sedAddress, error) {
	p.space()
	if p.at == len(p.script) {
		return nil, nil
	}
	c := p.script[p.at]
	if c >= '0' && c <= '9' {
		n, err := p.decimal()
		return &sedAddress{number: n}, err
	}
	if c == '$' {
		p.at++
		return &sedAddress{last: true}, nil
	}
	if c == '/' {
		p.at++
		raw, err := p.delimited('/', 'r')
		if err != nil {
			return nil, err
		}
		re, err := p.compile(raw, false)
		return &sedAddress{regex: re, isRegex: true}, err
	}
	return nil, nil
}

func (p *sedParser) replacement(raw string) ([]sedReplacement, error) {
	var pieces []sedReplacement
	var literal strings.Builder
	flush := func() {
		if literal.Len() > 0 {
			pieces = append(pieces, sedReplacement{text: literal.String(), group: -1})
			literal.Reset()
		}
	}
	for at := 0; at < len(raw); at++ {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		c := raw[at]
		if c == '&' {
			flush()
			pieces = append(pieces, sedReplacement{group: 0})
		} else if c == '\\' {
			at++
			if at == len(raw) {
				return nil, errSedSyntax
			}
			c = raw[at]
			if c >= '1' && c <= '9' {
				flush()
				pieces = append(pieces, sedReplacement{group: int(c - '0')})
			} else {
				switch c {
				case 'n':
					c = '\n'
				case 't':
					c = '\t'
				case 'r':
					c = '\r'
				case '&', '\\', '\n':
				default:
					return nil, errSedSubset
				}
				literal.WriteByte(c)
			}
		} else {
			literal.WriteByte(c)
		}
		if len(pieces) > sedInstructionLimit {
			return nil, textLimit(p.budget, "sed_instruction_limit")
		}
	}
	flush()
	return pieces, nil
}

func sedTranslation(ctx context.Context, raw string) ([]rune, error) {
	var out []rune
	for len(raw) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r, width := utf8.DecodeRuneInString(raw)
		if r == utf8.RuneError && width == 1 {
			return nil, errSedSyntax
		}
		raw = raw[width:]
		if r == '\\' {
			if len(raw) == 0 {
				return nil, errSedSyntax
			}
			r, width = utf8.DecodeRuneInString(raw)
			raw = raw[width:]
			switch r {
			case 'n':
				r = '\n'
			case 't':
				r = '\t'
			case 'r':
				r = '\r'
			case '\\':
			default:
				return nil, errSedSubset
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func (p *sedParser) commands() ([]sedCommand, error) {
	var commands []sedCommand
	for {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		p.space()
		if p.at == len(p.script) {
			return commands, nil
		}
		if p.script[p.at] == ';' || p.script[p.at] == '\n' {
			p.at++
			continue
		}
		if p.script[p.at] == '#' {
			for p.at < len(p.script) && p.script[p.at] != '\n' {
				p.at++
			}
			continue
		}
		if len(commands) == sedInstructionLimit {
			return nil, textLimit(p.budget, "sed_instruction_limit")
		}
		first, err := p.address()
		if err != nil {
			return nil, err
		}
		cmd := sedCommand{first: first}
		p.space()
		if p.at < len(p.script) && p.script[p.at] == ',' {
			p.at++
			cmd.second, err = p.address()
			if err != nil || first == nil || cmd.second == nil {
				return nil, errSedSyntax
			}
		}
		p.space()
		if p.at < len(p.script) && p.script[p.at] == '!' {
			cmd.negate = true
			p.at++
			p.space()
		}
		if p.at == len(p.script) {
			return nil, errSedSyntax
		}
		cmd.op = p.script[p.at]
		p.at++
		switch cmd.op {
		case 'p', 'd', '=', 'n':
		case 'q':
			if cmd.second != nil {
				return nil, errSedSyntax
			}
		case 's', 'y':
			if p.at == len(p.script) {
				return nil, errSedSyntax
			}
			delim := p.script[p.at]
			p.at++
			if delim == '\\' || delim == '\n' || delim >= utf8.RuneSelf {
				return nil, errSedSyntax
			}
			mode := byte('y')
			if cmd.op == 's' {
				mode = 'r'
			}
			left, err := p.delimited(delim, mode)
			if err != nil {
				return nil, err
			}
			right, err := p.delimited(delim, cmd.op)
			if err != nil {
				return nil, err
			}
			if cmd.op == 'y' {
				from, err := sedTranslation(p.ctx, left)
				if err != nil {
					return nil, err
				}
				to, err := sedTranslation(p.ctx, right)
				if err != nil || len(from) != len(to) {
					return nil, errSedSyntax
				}
				cmd.translate = make(map[rune]rune, len(from))
				for i, r := range from {
					if i&1023 == 0 {
						if err := p.ctx.Err(); err != nil {
							return nil, err
						}
					}
					cmd.translate[r] = to[i]
				}
			} else {
				fold := false
				for p.at < len(p.script) {
					c := p.script[p.at]
					if c == ';' || c == '\n' || c == ' ' || c == '\t' || c == '\r' {
						break
					}
					switch c {
					case 'g':
						if cmd.global {
							return nil, errSedSyntax
						}
						cmd.global = true
					case 'p':
						if cmd.print {
							return nil, errSedSyntax
						}
						cmd.print = true
					case 'i':
						if fold {
							return nil, errSedSyntax
						}
						fold = true
					default:
						if c >= '1' && c <= '9' && cmd.occurrence == 0 {
							cmd.occurrence, err = p.decimal()
							if err != nil {
								return nil, err
							}
							continue
						}
						return nil, errSedSubset
					}
					p.at++
				}
				cmd.re, err = p.compile(left, fold)
				if err != nil {
					return nil, err
				}
				cmd.replacement, err = p.replacement(right)
				if err != nil {
					return nil, err
				}
				if cmd.re != nil {
					for _, part := range cmd.replacement {
						if part.group > cmd.re.groups {
							return nil, errSedSyntax
						}
					}
				}
			}
		default:
			return nil, errSedSubset
		}
		p.space()
		if p.at < len(p.script) && p.script[p.at] != ';' && p.script[p.at] != '\n' && p.script[p.at] != '#' {
			return nil, errSedSubset
		}
		commands = append(commands, cmd)
	}
}
