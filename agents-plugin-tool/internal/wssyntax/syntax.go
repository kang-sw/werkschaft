package wssyntax

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

const (
	// GitDiffMaxBytes is the maximum file content size highlighted for git diffs and file views.
	GitDiffMaxBytes = 256 << 10
	// MarkdownMaxBytes is the maximum fenced code block size highlighted in Markdown.
	MarkdownMaxBytes = 128 << 10
	// MarkdownMaxLines is the maximum fenced code block line count highlighted in Markdown.
	MarkdownMaxLines = 2000
	// MarkdownClassPrefix is the CSS class prefix used for Markdown syntax spans.
	MarkdownClassPrefix = "wb-hl-"
	// maxLanguageLen bounds accepted fenced language identifiers.
	maxLanguageLen = 64
)

// Token is a contiguous run of source text sharing one highlight class.
// Class is one of k, kt, kc, nf, nt, na, s, m, c, cp, or empty for plain text.
type Token struct {
	Text  string
	Class string
}

// Lines holds highlighted tokens split per line (0-based line index, newline delimiters stripped).
type Lines [][]Token

// Options configures eligibility bounds and byte-preservation checks.
type Options struct {
	// MaxBytes skips highlighting when len(content) > MaxBytes. Zero disables the byte cap.
	MaxBytes int
	// MaxLines skips highlighting when content has more than MaxLines lines. Zero disables the line cap.
	MaxLines int
	// VerifyBytes requires line-joined token bytes to match content byte-for-byte,
	// returning nil if the lexer alters, drops, or appends any byte.
	VerifyBytes bool
}

// GitDiffOptions returns the highlighting bounds used by git diff and file views.
func GitDiffOptions() Options {
	return Options{MaxBytes: GitDiffMaxBytes}
}

// MarkdownOptions returns the highlighting bounds and byte-verification policy used by Markdown fences.
func MarkdownOptions() Options {
	return Options{
		MaxBytes:    MarkdownMaxBytes,
		MaxLines:    MarkdownMaxLines,
		VerifyBytes: true,
	}
}

// Line returns the 1-based line n's tokens when their joined text matches text exactly,
// or nil otherwise (out of range, empty highlight, or lexer mismatch such as dropped CR).
func (h Lines) Line(n int, text string) []Token {
	if n < 1 || n > len(h) {
		return nil
	}
	toks := h[n-1]
	var sb strings.Builder
	for _, t := range toks {
		sb.WriteString(t.Text)
	}
	if sb.String() != text {
		return nil
	}
	return toks
}

// IsClass reports whether code is one of the supported highlight class suffixes:
// k, kt, kc, nf, nt, na, s, m, c, cp.
func IsClass(code string) bool {
	switch code {
	case "k", "kt", "kc", "nf", "nt", "na", "s", "m", "c", "cp":
		return true
	}
	return false
}

// Class folds a Chroma token type into the shared highlight code set:
// k keyword, kt type, kc constant or builtin, nf function or class name,
// nt tag, na attribute, s string, m number, c comment, cp preprocessor;
// empty for the rest.
func Class(t chroma.TokenType) string {
	switch t {
	case chroma.KeywordType:
		return "kt"
	case chroma.KeywordConstant, chroma.NameBuiltin, chroma.NameBuiltinPseudo, chroma.NameConstant:
		return "kc"
	case chroma.NameFunction, chroma.NameFunctionMagic, chroma.NameClass, chroma.NameDecorator:
		return "nf"
	case chroma.NameTag:
		return "nt"
	case chroma.NameAttribute:
		return "na"
	case chroma.CommentPreproc, chroma.CommentPreprocFile:
		return "cp"
	}
	switch {
	case t.Category() == chroma.Keyword:
		return "k"
	case t.SubCategory() == chroma.LiteralString:
		return "s"
	case t.SubCategory() == chroma.LiteralNumber:
		return "m"
	case t.Category() == chroma.Comment:
		return "c"
	}
	return ""
}

// SafeLanguage normalizes a fenced code language identifier to lowercase and returns it
// only if non-empty, at most 64 bytes, and composed strictly of [a-z0-9_+-].
func SafeLanguage(lang string) string {
	if lang == "" || len(lang) > maxLanguageLen {
		return ""
	}
	b := make([]byte, len(lang))
	for i := 0; i < len(lang); i++ {
		c := lang[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '+' || c == '-') {
			return ""
		}
		b[i] = c
	}
	return string(b)
}

// HighlightFile highlights content by file name using Chroma's filename matcher;
// returns nil when no non-plaintext lexer matches, bounds are exceeded, content is
// binary/invalid UTF-8, or lexing errors/panics.
func HighlightFile(path string, content []byte, opts Options) (lines Lines) {
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	if !eligible(content, opts) {
		return nil
	}
	lexer := lexers.Match(filepath.Base(path))
	if isPlainLexer(lexer) {
		return nil
	}
	return highlightWithLexer(lexer, content, opts)
}

// HighlightLanguage highlights content by fenced code language identifier;
// returns nil when lang is unsafe/empty/unknown/plaintext, bounds are exceeded,
// content is binary/invalid UTF-8, or lexing errors/panics.
func HighlightLanguage(lang string, content []byte, opts Options) (lines Lines) {
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	safe := SafeLanguage(lang)
	if safe == "" {
		return nil
	}
	if !eligible(content, opts) {
		return nil
	}
	lexer := lexers.Get(safe)
	if isPlainLexer(lexer) {
		return nil
	}
	return highlightWithLexer(lexer, content, opts)
}

// HighlightLexer highlights content using an explicit Chroma lexer, enforcing opts
// and recovering from any lexer error or panic.
func HighlightLexer(lexer chroma.Lexer, content []byte, opts Options) (lines Lines) {
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	if isPlainLexer(lexer) || !eligible(content, opts) {
		return nil
	}
	return highlightWithLexer(lexer, content, opts)
}

func isPlainLexer(lexer chroma.Lexer) bool {
	if lexer == nil {
		return true
	}
	cfg := lexer.Config()
	return cfg == nil || cfg.Name == "plaintext" || cfg.Name == "fallback"
}

func eligible(content []byte, opts Options) bool {
	if opts.MaxBytes > 0 && len(content) > opts.MaxBytes {
		return false
	}
	if bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content) {
		return false
	}
	if opts.MaxLines > 0 && countLines(content) > opts.MaxLines {
		return false
	}
	return true
}

func countLines(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	n := bytes.Count(b, []byte{'\n'})
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

func highlightWithLexer(lexer chroma.Lexer, content []byte, opts Options) Lines {
	it, err := chroma.Coalesce(lexer).Tokenise(&chroma.TokeniseOptions{State: "root"}, string(content))
	if err != nil {
		return nil
	}
	lines := Lines{nil}
	var run strings.Builder
	var runClass string
	hasRun := false
	flush := func() {
		if !hasRun {
			return
		}
		last := &lines[len(lines)-1]
		*last = append(*last, Token{Text: run.String(), Class: runClass})
		run.Reset()
		hasRun = false
	}
	for t := it(); t != chroma.EOF; t = it() {
		class := Class(t.Type)
		s := t.Value
		for {
			nl := strings.IndexByte(s, '\n')
			p := s
			if nl >= 0 {
				p = s[:nl]
			}
			if p != "" {
				if hasRun && runClass != class {
					flush()
				}
				if !hasRun {
					runClass = class
					hasRun = true
				}
				run.WriteString(p)
			}
			if nl < 0 {
				break
			}
			flush()
			lines = append(lines, nil)
			s = s[nl+1:]
		}
	}
	flush()
	if opts.VerifyBytes && !linesEqualBytes(lines, content) {
		return nil
	}
	return lines
}

func linesEqualBytes(lines Lines, src []byte) bool {
	pos := 0
	for i, line := range lines {
		if i > 0 {
			if pos >= len(src) || src[pos] != '\n' {
				return false
			}
			pos++
		}
		for _, tok := range line {
			if pos+len(tok.Text) > len(src) {
				return false
			}
			if string(src[pos:pos+len(tok.Text)]) != tok.Text {
				return false
			}
			pos += len(tok.Text)
		}
	}
	return pos == len(src)
}

// WriteHTML writes lines to w as HTML-escaped text with <span class="wb-hl-<class>">
// wrappers around classified tokens, preserving exact newline placement between lines.
func WriteHTML(w io.Writer, lines Lines) error {
	for i, line := range lines {
		if i > 0 {
			if _, err := w.Write([]byte{'\n'}); err != nil {
				return err
			}
		}
		for _, tok := range line {
			if tok.Text == "" {
				continue
			}
			if IsClass(tok.Class) {
				if _, err := io.WriteString(w, `<span class="`+MarkdownClassPrefix+tok.Class+`">`); err != nil {
					return err
				}
				if err := writeEscapedHTML(w, tok.Text); err != nil {
					return err
				}
				if _, err := io.WriteString(w, `</span>`); err != nil {
					return err
				}
			} else {
				if err := writeEscapedHTML(w, tok.Text); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// WriteMarkdownCode highlights src for lang under MarkdownOptions and writes the resulting
// safe HTML into w, falling back to plain HTML-escaped src when highlighting is skipped.
func WriteMarkdownCode(w io.Writer, lang string, src []byte) error {
	if lines := HighlightLanguage(lang, src, MarkdownOptions()); lines != nil {
		return WriteHTML(w, lines)
	}
	return writeEscapedBytes(w, src)
}

func writeEscapedHTML(w io.Writer, s string) error {
	return writeEscapedBytes(w, []byte(s))
}

func writeEscapedBytes(w io.Writer, b []byte) error {
	last := 0
	for i, c := range b {
		var esc []byte
		switch c {
		case '&':
			esc = []byte("&amp;")
		case '<':
			esc = []byte("&lt;")
		case '>':
			esc = []byte("&gt;")
		case '"':
			esc = []byte("&quot;")
		default:
			continue
		}
		if i > last {
			if _, err := w.Write(b[last:i]); err != nil {
				return err
			}
		}
		if _, err := w.Write(esc); err != nil {
			return err
		}
		last = i + 1
	}
	if last < len(b) {
		_, err := w.Write(b[last:])
		return err
	}
	return nil
}
