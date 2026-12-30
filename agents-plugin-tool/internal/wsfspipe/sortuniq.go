package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

func init() {
	registerCoreBuiltin("sort", sortBuiltin)
	registerCoreBuiltin("uniq", uniqBuiltin)
}

type sortNumber struct {
	negative        bool
	whole, fraction string
}

func sortNumericKey(s string) sortNumber {
	s = strings.TrimLeft(s, " \t")
	key := sortNumber{}
	if strings.HasPrefix(s, "-") {
		key.negative = true
		s = s[1:]
	}
	at := 0
	for at < len(s) && s[at] >= '0' && s[at] <= '9' {
		at++
	}
	key.whole = strings.TrimLeft(s[:at], "0")
	if at < len(s) && s[at] == '.' {
		end := at + 1
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		key.fraction = strings.TrimRight(s[at+1:end], "0")
	}
	if key.whole == "" && key.fraction == "" {
		key.negative = false
	}
	return key
}
func sortCompareNumber(a, b sortNumber) int {
	if a.negative != b.negative {
		if a.negative {
			return -1
		}
		return 1
	}
	cmp := 0
	if len(a.whole) < len(b.whole) {
		cmp = -1
	} else if len(a.whole) > len(b.whole) {
		cmp = 1
	} else {
		cmp = strings.Compare(a.whole, b.whole)
	}
	if cmp == 0 {
		// Trailing zeros are removed; lexical fractional ordering then equals
		// ordering after padding the shorter fraction with zeroes.
		cmp = strings.Compare(a.fraction, b.fraction)
	}
	if a.negative {
		return -cmp
	}
	return cmp
}

func sortBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, paths, err := textOptions(argv[1:], "nru", "")
	if err != nil {
		return 2, err
	}
	numeric, reverse, unique := false, false, false
	for _, opt := range opts {
		switch opt.flag {
		case 'n':
			numeric = true
		case 'r':
			reverse = true
		case 'u':
			unique = true
		}
	}
	var lines []string
	size := 0
	status, err := textInputs(ctx, vfs, stdin, budget, paths, func(_ string, src io.Reader) error {
		return textCollect(ctx, src, budget, &lines, &size)
	})
	if err != nil {
		return status, err
	}
	type sortRecord struct {
		body   string
		number sortNumber
	}
	records := make([]sortRecord, len(lines))
	for i, line := range lines {
		if err := ctx.Err(); err != nil {
			return 1, err
		}
		records[i].body = textBody(line)
		if numeric {
			records[i].number = sortNumericKey(records[i].body)
		}
	}
	compare := func(a, b sortRecord) int {
		if numeric {
			return sortCompareNumber(a.number, b.number)
		}
		return strings.Compare(a.body, b.body)
	}
	sort.Slice(records, func(i, j int) bool {
		if ctx.Err() != nil {
			return false
		}
		cmp := compare(records[i], records[j])
		if cmp == 0 {
			cmp = strings.Compare(records[i].body, records[j].body)
		}
		if reverse {
			return cmp > 0
		}
		return cmp < 0
	})
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	for i, record := range records {
		if unique && i > 0 && compare(records[i-1], record) == 0 {
			continue
		}
		if err := textWrite(ctx, stdout, record.body+"\n"); err != nil {
			return 1, err
		}
	}
	return 0, nil
}

func uniqBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, paths, err := textOptions(argv[1:], "cud", "")
	if err != nil {
		return 2, err
	}
	if len(paths) > 1 {
		return 2, errors.New("uniq accepts one input; output files are forbidden")
	}
	counts, onlyUnique, onlyDuplicate := false, false, false
	for _, opt := range opts {
		switch opt.flag {
		case 'c':
			counts = true
		case 'u':
			onlyUnique = true
		case 'd':
			onlyDuplicate = true
		}
	}
	return textInputs(ctx, vfs, stdin, budget, paths, func(_ string, src io.Reader) error {
		lines := newTextLines(ctx, src, budget)
		previous, count := "", 0
		flush := func() error {
			if count == 0 || (onlyUnique && count != 1) || (onlyDuplicate && count == 1) {
				return nil
			}
			prefix := ""
			if counts {
				prefix = fmt.Sprintf("%7d ", count)
			}
			return textWrite(ctx, stdout, prefix+previous+"\n")
		}
		for {
			line, err := lines.next()
			if err == io.EOF {
				return flush()
			}
			if err != nil {
				return err
			}
			body := textBody(line)
			if count != 0 && body != previous {
				if err := flush(); err != nil {
					return err
				}
				count = 0
			}
			previous = body
			count++
		}
	})
}
