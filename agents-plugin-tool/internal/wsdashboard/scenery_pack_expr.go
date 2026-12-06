package wsdashboard

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// sceneryPackExprIdentifiers parses the complete ExprString grammar without
// evaluating it. The caller resolves identifiers in its field's namespace.
func sceneryPackExprIdentifiers(source string) ([]string, error) {
	if utf8.RuneCountInString(source) > sceneryPackMaxExprLength {
		return nil, fmt.Errorf("expression exceeds %d characters", sceneryPackMaxExprLength)
	}
	p := sceneryExprParser{source: source}
	p.next()
	p.or()
	if p.err == nil && p.token != "" {
		p.fail("unexpected token")
	}
	return p.identifiers, p.err
}

type sceneryExprParser struct {
	source, token, kind string
	pos                 int
	identifiers         []string
	err                 error
}

func (p *sceneryExprParser) fail(message string) {
	if p.err == nil {
		p.err = fmt.Errorf("%s at byte %d", message, p.pos)
	}
}

func sceneryExprLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func sceneryExprDigit(c byte) bool { return c >= '0' && c <= '9' }

func (p *sceneryExprParser) next() {
	p.token, p.kind = "", ""
	for p.pos < len(p.source) {
		r, n := utf8.DecodeRuneInString(p.source[p.pos:])
		if !unicode.IsSpace(r) {
			break
		}
		p.pos += n
	}
	if p.pos == len(p.source) || p.err != nil {
		return
	}
	start := p.pos
	c := p.source[p.pos]
	switch {
	case sceneryExprLetter(c):
		p.pos++
		for p.pos < len(p.source) && (sceneryExprLetter(p.source[p.pos]) || sceneryExprDigit(p.source[p.pos])) {
			p.pos++
		}
		p.kind = "ident"
	case sceneryExprDigit(c) || c == '.':
		digits := 0
		for p.pos < len(p.source) && sceneryExprDigit(p.source[p.pos]) {
			p.pos++
			digits++
		}
		if p.pos < len(p.source) && p.source[p.pos] == '.' {
			p.pos++
			for p.pos < len(p.source) && sceneryExprDigit(p.source[p.pos]) {
				p.pos++
				digits++
			}
		}
		if digits == 0 {
			p.fail("expected decimal number")
			return
		}
		if p.pos < len(p.source) && (p.source[p.pos] == 'e' || p.source[p.pos] == 'E') {
			p.pos++
			if p.pos < len(p.source) && strings.ContainsRune("+-", rune(p.source[p.pos])) {
				p.pos++
			}
			exponent := p.pos
			for p.pos < len(p.source) && sceneryExprDigit(p.source[p.pos]) {
				p.pos++
			}
			if exponent == p.pos {
				p.fail("expected exponent")
			}
		}
		p.kind = "number"
	default:
		p.pos++
		if p.pos < len(p.source) {
			two := p.source[start : p.pos+1]
			if two == "||" || two == "&&" || two == "==" || two == "!=" || two == "<=" || two == ">=" {
				p.pos++
			}
		}
		if p.pos == start+1 && !strings.ContainsRune("()+-*/!,<>", rune(c)) {
			p.fail("invalid character")
		}
	}
	p.token = p.source[start:p.pos]
}

func (p *sceneryExprParser) take(token string) bool {
	if p.err != nil || p.token != token {
		return false
	}
	p.next()
	return true
}

func (p *sceneryExprParser) or() {
	p.and()
	for p.take("||") {
		p.and()
	}
}

func (p *sceneryExprParser) and() {
	p.cmp()
	for p.take("&&") {
		p.cmp()
	}
}

func (p *sceneryExprParser) cmp() {
	p.sum()
	switch p.token {
	case "==", "!=", "<", ">", "<=", ">=":
		p.next()
		p.sum()
	}
}

func (p *sceneryExprParser) sum() {
	p.product()
	for p.err == nil && (p.token == "+" || p.token == "-") {
		p.next()
		p.product()
	}
}

func (p *sceneryExprParser) product() {
	p.unary()
	for p.err == nil && (p.token == "*" || p.token == "/") {
		p.next()
		p.unary()
	}
}

func (p *sceneryExprParser) unary() {
	if p.err != nil {
		return
	}
	if p.take("!") || p.take("-") {
		p.unary()
		return
	}
	if p.take("(") {
		p.or()
		if !p.take(")") {
			p.fail("expected closing parenthesis")
		}
		return
	}
	if p.kind == "number" {
		p.next()
		return
	}
	if p.kind != "ident" {
		p.fail("expected expression")
		return
	}
	name := p.token
	p.next()
	if !p.take("(") {
		p.identifiers = append(p.identifiers, name)
		return
	}
	arity := map[string]int{"abs": 1, "min": 2, "max": 2}[name]
	if arity == 0 {
		p.fail("unknown function " + name)
		return
	}
	count := 1
	p.or()
	for p.take(",") {
		count++
		p.or()
	}
	if !p.take(")") {
		p.fail("expected closing parenthesis")
	}
	if count != arity {
		p.fail("wrong function argument count")
	}
}
