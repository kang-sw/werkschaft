package wsfspipe

import (
	"bufio"
	"context"
	"io"
	"strings"
)

type textLines struct {
	ctx     context.Context
	reader  *bufio.Reader
	budget  Budget
	pending error
}

func newTextLines(ctx context.Context, src io.Reader, budget Budget) *textLines {
	return &textLines{ctx: ctx, reader: bufio.NewReaderSize(src, 32<<10), budget: budget}
}

// next retains the newline, distinguishing an empty stream from a blank line
// and a terminated line from an unterminated final record.
func (r *textLines) next() (string, error) {
	if r.pending != nil {
		return "", r.pending
	}
	var line []byte
	for {
		if err := r.ctx.Err(); err != nil {
			return "", err
		}
		part, err := r.reader.ReadSlice('\n')
		if len(part) > textLineLimit-len(line) {
			return "", textLimit(r.budget, "text_line_limit")
		}
		if len(line) == 0 && err != bufio.ErrBufferFull {
			if len(part) > 0 {
				r.pending = err
				return string(part), nil
			}
			return "", err
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if len(line) > 0 {
			r.pending = err
			return string(line), nil
		}
		return "", err
	}
}

func textCollect(ctx context.Context, src io.Reader, budget Budget, records *[]string, size *int) error {
	lines := newTextLines(ctx, src, budget)
	for {
		line, err := lines.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if len(*records) == textRecordLimit {
			return textLimit(budget, "text_record_limit")
		}
		if len(line) > textRetainLimit-*size {
			return textLimit(budget, "text_retained_limit")
		}
		*size += len(line)
		*records = append(*records, line)
	}
}

func textBody(line string) string { return strings.TrimSuffix(line, "\n") }
