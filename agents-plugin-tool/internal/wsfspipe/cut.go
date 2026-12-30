package wsfspipe

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"unicode/utf8"
)

func init() { registerCoreBuiltin("cut", cutBuiltin) }

type cutRange struct{ first, last int }

func cutRanges(raw string) ([]cutRange, error) {
	// Bound selector metadata independently of the number of selected positions.
	if len(raw) > 8192 || strings.Count(raw, ",") >= 1024 {
		return nil, errors.New("cut selector limit exceeded")
	}
	var ranges []cutRange
	for _, item := range strings.Split(raw, ",") {
		first, last, ok := strings.Cut(item, "-")
		if !ok {
			last = first
		}
		lo, hi := 1, textLineLimit
		var err error
		if first != "" {
			lo, err = boundedDecimal(first, textLineLimit)
			if err != nil || lo == 0 {
				return nil, errors.New("invalid cut range")
			}
		}
		if last != "" {
			hi, err = boundedDecimal(last, textLineLimit)
			if err != nil || hi == 0 {
				return nil, errors.New("invalid cut range")
			}
		}
		if item == "" || item == "-" || hi < lo {
			return nil, errors.New("invalid cut range")
		}
		ranges = append(ranges, cutRange{lo, hi})
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].first < ranges[j].first })
	merged := ranges[:0]
	for _, r := range ranges {
		if len(merged) > 0 && r.first <= merged[len(merged)-1].last+1 {
			merged[len(merged)-1].last = max(merged[len(merged)-1].last, r.last)
		} else {
			merged = append(merged, r)
		}
	}
	return merged, nil
}

func cutBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, paths, err := textOptions(argv[1:], "s", "dfcb")
	if err != nil {
		return 2, err
	}
	mode, delim, suppress := byte(0), "\t", false
	delimiterSet := false
	var ranges []cutRange
	for _, opt := range opts {
		switch opt.flag {
		case 'd':
			if len(opt.value) != 1 {
				return 2, errors.New("cut delimiter must be one byte")
			}
			delim, delimiterSet = opt.value, true
		case 's':
			suppress = true
		default:
			if mode != 0 {
				return 2, errors.New("cut requires exactly one selector")
			}
			mode = opt.flag
			ranges, err = cutRanges(opt.value)
			if err != nil {
				return 2, err
			}
		}
	}
	if mode == 0 || (mode != 'f' && (delimiterSet || suppress)) {
		return 2, errors.New("invalid cut option combination")
	}
	return textInputs(ctx, vfs, stdin, budget, paths, func(_ string, src io.Reader) error {
		lines := newTextLines(ctx, src, budget)
		for {
			line, err := lines.next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			body := textBody(line)
			if mode == 'f' && !strings.Contains(body, delim) {
				if !suppress {
					if err := textWrite(ctx, stdout, line); err != nil {
						return err
					}
				}
				continue
			}
			var out strings.Builder
			rangeAt := 0
			selected := func(position int) bool {
				for rangeAt < len(ranges) && position > ranges[rangeAt].last {
					rangeAt++
				}
				return rangeAt < len(ranges) && position >= ranges[rangeAt].first
			}
			if mode == 'f' {
				field, start, emitted := 1, 0, false
				for at := 0; at <= len(body); at++ {
					if at%4096 == 0 {
						if err := ctx.Err(); err != nil {
							return err
						}
					}
					if at < len(body) && body[at] != delim[0] {
						continue
					}
					if selected(field) {
						if emitted {
							out.WriteString(delim)
						}
						out.WriteString(body[start:at])
						emitted = true
					}
					start, field = at+1, field+1
				}
			} else {
				position := 1
				for at := 0; at < len(body); {
					if at%4096 == 0 {
						if err := ctx.Err(); err != nil {
							return err
						}
					}
					size := 1
					if mode == 'c' {
						_, size = utf8.DecodeRuneInString(body[at:])
					}
					if selected(position) {
						out.WriteString(body[at : at+size])
					}
					at += size
					position++
				}
			}
			if strings.HasSuffix(line, "\n") {
				out.WriteByte('\n')
			}
			if err := textWrite(ctx, stdout, out.String()); err != nil {
				return err
			}
		}
	})
}
