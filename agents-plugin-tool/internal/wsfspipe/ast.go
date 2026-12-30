package wsfspipe

import (
	"errors"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

const (
	maxScriptBytes   = 64 << 10
	maxASTNodes      = 4096
	maxASTDepth      = 64
	maxPipeStages    = 64
	maxArguments     = 4096
	maxExpandedBytes = 1 << 20
	maxWordBytes     = 64 << 10
	maxGlobMatches   = 4096
	maxGlobDepth     = 64
)

func admitScript(script string, table commandTable) (*syntax.File, error) {
	if len(script) == 0 || len(script) > maxScriptBytes || strings.IndexByte(script, 0) >= 0 {
		return nil, errors.New("pipeline script is empty or exceeds its limit")
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		// Parser diagnostics may quote input; keep admission diagnostics bounded.
		return nil, errors.New("invalid pipeline shell syntax")
	}
	nodes, depth := 0, 0
	syntax.Walk(file, func(node syntax.Node) bool {
		if node == nil {
			depth--
			return true
		}
		nodes++
		depth++
		if nodes > maxASTNodes || depth > maxASTDepth {
			err = errors.New("pipeline syntax exceeds its limit")
			return false
		}
		return err == nil
	})
	if err != nil {
		return nil, err
	}
	for _, stmt := range file.Stmts {
		if err := admitStmt(stmt, table); err != nil {
			return nil, err
		}
	}
	if len(file.Stmts) == 0 {
		return nil, errors.New("pipeline command required")
	}
	return file, nil
}

func admitStmt(stmt *syntax.Stmt, table commandTable) error {
	if stmt == nil || stmt.Background || stmt.Coprocess || stmt.Negated {
		return errors.New("unsupported pipeline statement")
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		if len(stmt.Redirs) != 0 {
			return errors.New("redirection requires a simple command")
		}
		if cmd.Op != syntax.Pipe && cmd.Op != syntax.AndStmt && cmd.Op != syntax.OrStmt {
			return errors.New("unsupported pipeline operator")
		}
		if cmd.Op == syntax.Pipe && countPipeStages(stmt) > maxPipeStages {
			return errors.New("too many pipeline stages")
		}
		if err := admitStmt(cmd.X, table); err != nil {
			return err
		}
		return admitStmt(cmd.Y, table)
	case *syntax.CallExpr:
		if len(cmd.Assigns) != 0 || len(cmd.Args) == 0 || len(cmd.Args) > maxArguments {
			return errors.New("assignments and empty or oversized commands are unsupported")
		}
		name, ok := literalWord(cmd.Args[0])
		if !ok || !table.accepts(name) {
			return errors.New("pipeline command must be a supported literal name")
		}
		for _, word := range cmd.Args {
			if err := admitParts(word.Parts, false); err != nil {
				return err
			}
		}
		if len(stmt.Redirs) > 1 {
			return errors.New("only one input redirection is supported")
		}
		for _, redir := range stmt.Redirs {
			// Nothing, including fd > 2, reaches interpreter goroutines.
			if redir.Op != syntax.RdrIn || redir.Hdoc != nil || redir.N != nil && redir.N.Value != "0" {
				return errors.New("only simple stdin redirection is supported")
			}
			if err := admitParts(redir.Word.Parts, false); err != nil {
				return err
			}
		}
		switch name {
		case "printf":
			if len(cmd.Args) < 2 {
				return errors.New("printf requires a literal bounded format")
			}
			format, ok := literalWord(cmd.Args[1])
			if !ok {
				return errors.New("printf requires a literal bounded format")
			}
			if err := checkFormat(format); err != nil {
				return err
			}
		case "echo":
			// Runtime checks repeat this after safe variable expansion.
			for _, word := range cmd.Args[1:] {
				value, ok := literalWord(word)
				if !ok || value != "-n" && value != "-E" && value != "-e" {
					break
				}
				if value == "-e" {
					return errors.New("echo escape expansion is unsupported; use printf")
				}
			}
		case "xargs":
			return admitXargs(cmd.Args, table)
		}
		return admitStaticPlumbing(cmd.Args)
	default:
		return errors.New("unsupported pipeline shell construct")
	}
}

func countPipeStages(stmt *syntax.Stmt) int {
	if cmd, ok := stmt.Cmd.(*syntax.BinaryCmd); ok && cmd.Op == syntax.Pipe {
		return countPipeStages(cmd.X) + countPipeStages(cmd.Y)
	}
	return 1
}

func admitParts(parts []syntax.WordPart, quoted bool) error {
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			// No brace/tilde expansion enters stock expansion. Quoted text is
			// ordinary data; backslash escapes are interpreted by stock expand.
			if !quoted && hasUnescaped(p.Value, "~{}") {
				return errors.New("tilde and brace expansion are unsupported")
			}
		case *syntax.SglQuoted:
			if p.Dollar {
				return errors.New("dollar quoting is unsupported")
			}
		case *syntax.DblQuoted:
			if p.Dollar || quoted {
				return errors.New("unsupported nested quoting")
			}
			if err := admitParts(p.Parts, true); err != nil {
				return err
			}
		case *syntax.ParamExp:
			if p.Param == nil || !safeVariable(p.Param.Value) || p.Excl || p.Length || p.Width ||
				p.Index != nil || p.Slice != nil || p.Repl != nil || p.Names != 0 || p.Exp != nil {
				return errors.New("only simple named variable expansion is supported")
			}
		default:
			return errors.New("unsupported pipeline expansion")
		}
	}
	return nil
}

func safeVariable(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for at, c := range name {
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (at == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func hasUnescaped(value, chars string) bool {
	escaped := false
	for _, c := range value {
		if escaped {
			escaped = false
		} else if c == '\\' {
			escaped = true
		} else if strings.ContainsRune(chars, c) {
			return true
		}
	}
	return false
}

func literalWord(word *syntax.Word) (string, bool) {
	if word == nil {
		return "", false
	}
	if len(word.Parts) == 1 {
		if lit, ok := word.Parts[0].(*syntax.Lit); ok && lit.Value == "[" {
			return "[", true
		}
	}
	var check func([]syntax.WordPart) bool
	check = func(parts []syntax.WordPart) bool {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				if hasUnescaped(p.Value, "~{}*?[") {
					return false
				}
			case *syntax.SglQuoted:
				if p.Dollar {
					return false
				}
			case *syntax.DblQuoted:
				if p.Dollar || !checkQuotedParts(p.Parts) {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	if !check(word.Parts) {
		return "", false
	}
	parts := append([]syntax.WordPart(nil), word.Parts...)
	for at, part := range parts {
		if literal, ok := part.(*syntax.Lit); ok {
			parts[at] = &syntax.SglQuoted{Value: unescapePattern(literal.Value)}
		}
	}
	value, err := expand.Literal(&expand.Config{Env: expand.ListEnviron()}, &syntax.Word{Parts: parts})
	return value, err == nil
}

func checkQuotedParts(parts []syntax.WordPart) bool {
	for _, part := range parts {
		if _, ok := part.(*syntax.Lit); !ok {
			return false
		}
	}
	return true
}

func admitXargs(words []*syntax.Word, table commandTable) error {
	argv := make([]string, 0, len(words))
	computed := false
	for _, word := range words {
		lit, ok := literalWord(word)
		if !ok {
			computed = true
			break
		}
		argv = append(argv, lit)
	}
	opts := xargsOptions{}
	at, err := xargsTarget(argv, &opts)
	if err != nil {
		return err
	}
	if at == len(argv) && computed {
		return errors.New("xargs options and target must be literal")
	}
	parsed, err := parseXargs(argv)
	if err != nil {
		return err
	}
	target := parsed.Args[0]
	if target == "xargs" || target == "cd" || !table.accepts(target) {
		return errors.New("unsupported literal xargs target")
	}
	// printf's format is part of the trusted fixed argv, never stdin tokens.
	if target == "printf" {
		if len(parsed.Args) < 2 {
			return errors.New("xargs printf requires a fixed format")
		}
		if err := checkFormat(parsed.Args[1]); err != nil {
			return fmt.Errorf("xargs: %w", err)
		}
	}
	return nil
}

func admitStaticPlumbing(words []*syntax.Word) error {
	var argv []string
	for _, word := range words {
		value, ok := literalWord(word)
		if !ok {
			return nil // runtime checks repeat after expansion
		}
		argv = append(argv, value)
	}
	switch argv[0] {
	case "printf", "echo":
		return checkStockArgs(argv)
	case "pwd":
		if len(argv) != 1 {
			return errors.New("pwd does not accept options")
		}
	case "cd":
		if len(argv) != 2 || argv[1] == "" || argv[1] == "-" {
			return errors.New("cd requires one directory")
		}
	case "test", "[":
		args, err := testArguments(argv)
		if err != nil {
			return err
		}
		_, err = testValue(nil, args, true, 0)
		return err
	}
	return nil
}
