package wsfspipe

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"
)

func init() { registerCoreBuiltin("wc", wcBuiltin) }

type wcCounts struct{ lines, words, chars, bytes uint64 }

func (c *wcCounts) add(other wcCounts) {
	c.lines += other.lines
	c.words += other.words
	c.chars += other.chars
	c.bytes += other.bytes
}
func wcBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, paths, err := textOptions(argv[1:], "clmw", "")
	if err != nil {
		return 2, err
	}
	var selected [256]bool
	for _, opt := range opts {
		selected[opt.flag] = true
	}
	if len(opts) == 0 {
		selected['l'], selected['w'], selected['c'] = true, true, true
	}
	var total wcCounts
	printCounts := func(c wcCounts, name string) error {
		var fields []string
		for _, item := range []struct {
			flag rune
			n    uint64
		}{{'l', c.lines}, {'w', c.words}, {'m', c.chars}, {'c', c.bytes}} {
			if selected[item.flag] {
				fields = append(fields, fmt.Sprint(item.n))
			}
		}
		if name != "" {
			fields = append(fields, name)
		}
		return textWrite(ctx, stdout, strings.Join(fields, " ")+"\n")
	}
	status, err := textInputs(ctx, vfs, stdin, budget, paths, func(path string, src io.Reader) error {
		var counts wcCounts
		reader := bufio.NewReaderSize(src, 32<<10)
		inWord := false
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			r, n, err := reader.ReadRune()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			counts.bytes += uint64(n)
			counts.chars++
			if r == '\n' {
				counts.lines++
			}
			if unicode.IsSpace(r) {
				inWord = false
			} else if !inWord {
				counts.words++
				inWord = true
			}
		}
		total.add(counts)
		name := path
		if len(paths) == 0 {
			name = ""
		}
		return printCounts(counts, name)
	})
	if err == nil && len(paths) > 1 {
		err = printCounts(total, "total")
	}
	if err != nil {
		return 1, err
	}
	return status, nil
}
