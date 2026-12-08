package wsdashboard

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/kang-sw/devenv/internal/wssyntax"
)

// referenceHighlightLines preserves the pre-extraction gitdiff.go Chroma pipeline
// so parity tests prove wssyntax retains exact output, classes, and limits.
func referenceHighlightLines(path string, content []byte) hlLines {
	if len(content) > hlMaxBytes || bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content) {
		return nil
	}
	lexer := lexers.Match(filepath.Base(path))
	if lexer == nil || lexer.Config().Name == "plaintext" {
		return nil
	}
	it, err := chroma.Coalesce(lexer).Tokenise(&chroma.TokeniseOptions{State: "root"}, string(content))
	if err != nil {
		return nil
	}
	lines := hlLines{nil}
	for t := it(); t != chroma.EOF; t = it() {
		class := referenceHLClass(t.Type)
		parts := strings.Split(t.Value, "\n")
		for i, p := range parts {
			if i > 0 {
				lines = append(lines, nil)
			}
			if p == "" {
				continue
			}
			last := &lines[len(lines)-1]
			if k := len(*last); k > 0 && (*last)[k-1].Class == class {
				(*last)[k-1].Text += p
			} else {
				*last = append(*last, hlTok{Text: p, Class: class})
			}
		}
	}
	return lines
}

func referenceHLClass(t chroma.TokenType) string {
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

func TestGitDiffHighlightParity(t *testing.T) {
	if hlMaxBytes != wssyntax.GitDiffMaxBytes {
		t.Fatalf("hlMaxBytes = %d, want %d", hlMaxBytes, wssyntax.GitDiffMaxBytes)
	}
	cases := []struct {
		name    string
		path    string
		content []byte
	}{
		{"go", "sub/main.go", []byte("package main\n\n/* multi\nline */\nfunc F(x int) string { return \"ok\" }\nvar n = 42\n")},
		{"c-preproc", "a.c", []byte("#include <stdio.h>\nint main(void) { return 0; }\n")},
		{"html", "index.html", []byte("<div class=\"x\">hello</div>\n")},
		{"python", "app.py", []byte("@dec\ndef run(flag=True):\n    return len([1, 2])\n")},
		{"sh", "run.sh", []byte("#!/bin/sh\necho \"hi\"\n")},
		{"empty-go", "empty.go", []byte{}},
		{"plaintext", "notes.txt", []byte("plain text\n")},
		{"unknown", "blob.unknownext", []byte("package main\n")},
		{"binary", "bin.go", []byte("package m\x00\n")},
		{"bad-utf8", "bad.go", []byte{0xff, 0xfe, '\n'}},
		{"over-2000-lines-under-256k", "many.go", []byte("package m\n" + strings.Repeat("var x = 1\n", 2500))},
		{"at-256k", "exact.go", append(bytes.Repeat([]byte("// c\n"), hlMaxBytes/5), bytes.Repeat([]byte("a"), hlMaxBytes-(hlMaxBytes/5)*5)...)},
		{"over-256k", "big.go", append(bytes.Repeat([]byte("// c\n"), hlMaxBytes/5), 'x', '\n')},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := highlightLines(tc.path, tc.content)
			want := referenceHighlightLines(tc.path, tc.content)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("highlightLines(%q) diverged from reference:\ngot:  %+v\nwant: %+v", tc.path, got, want)
			}
			// Also verify fsHighlightedLines matches reference line output.
			if got != nil {
				lines := strings.Split(string(tc.content), "\n")
				for i, line := range lines {
					if !reflect.DeepEqual(got.line(i+1, line), want.line(i+1, line)) {
						t.Fatalf("line %d diverged: got=%+v want=%+v", i+1, got.line(i+1, line), want.line(i+1, line))
					}
				}
			}
		})
	}
}
