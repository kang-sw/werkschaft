package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func init() { registerCoreBuiltin("diff", diffBuiltin) }

// Diff deliberately uses one contiguous change region between common prefix
// and suffix. This is valid normal/unified output with linear work and storage;
// it does not promise the smallest edit script or separate minimal hunks.
func diffBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, paths, err := textOptions(argv[1:], "uqs", "U")
	if err != nil {
		return 2, err
	}
	if len(paths) != 2 {
		return 2, errors.New("diff requires two input operands")
	}
	unified, brief, identical, contextLines := false, false, false, 3
	for _, opt := range opts {
		switch opt.flag {
		case 'u':
			unified = true
		case 'q':
			brief = true
		case 's':
			identical = true
		case 'U':
			unified = true
			contextLines, err = boundedDecimal(opt.value, 1024)
			if err != nil {
				return 2, errors.New("diff context must be between 0 and 1024")
			}
		}
	}
	var left, right []string
	size := 0
	for i, path := range paths {
		if i == 1 && path == "-" && paths[0] == "-" {
			right = left
			break
		}
		records := &left
		if i == 1 {
			records = &right
		}
		_, err := textInputs(ctx, vfs, stdin, budget, []string{path}, func(_ string, src io.Reader) error {
			return textCollect(ctx, src, budget, records, &size)
		})
		if err != nil {
			return 2, err
		}
		if len(left)+len(right) > textRecordLimit {
			return 2, textLimit(budget, "text_record_limit")
		}
	}
	prefix := 0
	for prefix < len(left) && prefix < len(right) && left[prefix] == right[prefix] {
		if err := ctx.Err(); err != nil {
			return 2, err
		}
		prefix++
	}
	if prefix == len(left) && prefix == len(right) {
		if identical {
			if err := textWrite(ctx, stdout, "Files "+paths[0]+" and "+paths[1]+" are identical\n"); err != nil {
				return 2, err
			}
		}
		return 0, nil
	}
	if brief {
		if err := textWrite(ctx, stdout, "Files "+paths[0]+" and "+paths[1]+" differ\n"); err != nil {
			return 2, err
		}
		return 1, nil
	}
	leftEnd, rightEnd := len(left), len(right)
	for leftEnd > prefix && rightEnd > prefix && left[leftEnd-1] == right[rightEnd-1] {
		if err := ctx.Err(); err != nil {
			return 2, err
		}
		leftEnd--
		rightEnd--
	}
	emit := func(marker string, lines []string) error {
		for _, line := range lines {
			if err := textWrite(ctx, stdout, marker+line); err != nil {
				return err
			}
			if !strings.HasSuffix(line, "\n") {
				if err := textWrite(ctx, stdout, "\n\\ No newline at end of file\n"); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if unified {
		start := max(0, prefix-contextLines)
		after := min(contextLines, min(len(left)-leftEnd, len(right)-rightEnd))
		header := fmt.Sprintf("--- %s\n+++ %s\n@@ -%s +%s @@\n", paths[0], paths[1], diffUnifiedRange(start, leftEnd+after-start), diffUnifiedRange(start, rightEnd+after-start))
		if err := textWrite(ctx, stdout, header); err != nil {
			return 2, err
		}
		if err := emit(" ", left[start:prefix]); err != nil {
			return 2, err
		}
		if err := emit("-", left[prefix:leftEnd]); err != nil {
			return 2, err
		}
		if err := emit("+", right[prefix:rightEnd]); err != nil {
			return 2, err
		}
		if err := emit(" ", left[leftEnd:leftEnd+after]); err != nil {
			return 2, err
		}
	} else {
		operation := "c"
		oldRange, newRange := diffNormalRange(prefix, leftEnd), diffNormalRange(prefix, rightEnd)
		if prefix == leftEnd {
			operation = "a"
			oldRange = fmt.Sprint(prefix)
		}
		if prefix == rightEnd {
			operation = "d"
			newRange = fmt.Sprint(prefix)
		}
		if err := textWrite(ctx, stdout, oldRange+operation+newRange+"\n"); err != nil {
			return 2, err
		}
		if err := emit("< ", left[prefix:leftEnd]); err != nil {
			return 2, err
		}
		if operation == "c" {
			if err := textWrite(ctx, stdout, "---\n"); err != nil {
				return 2, err
			}
		}
		if err := emit("> ", right[prefix:rightEnd]); err != nil {
			return 2, err
		}
	}
	return 1, nil
}

func diffNormalRange(start, end int) string {
	if end-start <= 1 {
		return fmt.Sprint(start + 1)
	}
	return fmt.Sprintf("%d,%d", start+1, end)
}
func diffUnifiedRange(start, count int) string {
	if count == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	if count == 1 {
		return fmt.Sprint(start + 1)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}
