package wsfspipe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func init() {
	registerCoreBuiltin("head", headBuiltin)
	registerCoreBuiltin("tail", tailBuiltin)
}

func headBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	return headtailBuiltin(ctx, vfs, stdin, stdout, budget, argv, false)
}
func tailBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	return headtailBuiltin(ctx, vfs, stdin, stdout, budget, argv, true)
}

func headtailBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout io.Writer, budget Budget, argv []string, tail bool) (int, error) {
	opts, paths, err := textOptions(argv[1:], "qv", "nc")
	if err != nil {
		return 2, err
	}
	count, bytes, from, quiet, verbose := 10, false, false, false, false
	for _, opt := range opts {
		switch opt.flag {
		case 'q':
			quiet, verbose = true, false
		case 'v':
			verbose, quiet = true, false
		default:
			raw := opt.value
			from = tail && strings.HasPrefix(raw, "+")
			if from {
				raw = raw[1:]
			}
			count, err = boundedDecimal(raw, MaxInput)
			if err != nil {
				return 2, fmt.Errorf("count must be between 0 and %d", MaxInput)
			}
			bytes = opt.flag == 'c'
		}
	}
	if tail && !bytes && !from && count > textRecordLimit {
		return 1, textLimit(budget, "text_record_limit")
	}
	first := true
	return textInputs(ctx, vfs, stdin, budget, paths, func(path string, src io.Reader) error {
		if verbose || (!quiet && len(paths) > 1) {
			if !first {
				if err := textWrite(ctx, stdout, "\n"); err != nil {
					return err
				}
			}
			name := path
			if name == "-" {
				name = "standard input"
			}
			if err := textWrite(ctx, stdout, "==> "+name+" <==\n"); err != nil {
				return err
			}
		}
		first = false
		if from {
			return headtailFrom(ctx, src, stdout, count, bytes)
		}
		if !tail {
			return headtailHead(ctx, src, stdout, count, bytes)
		}
		if count == 0 {
			return nil
		}
		if bytes {
			return headtailBytes(ctx, src, stdout, count)
		}
		return headtailLines(ctx, src, stdout, budget, count)
	})
}

func headtailHead(ctx context.Context, src io.Reader, out io.Writer, count int, bytes bool) error {
	if count == 0 {
		return ctx.Err()
	}
	reader := bufio.NewReaderSize(src, 32<<10)
	if bytes {
		err := copyPipe(ctx, out, io.LimitReader(reader, int64(count)))
		return err
	}
	for count > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := reader.ReadSlice('\n')
		if len(part) > 0 {
			if e := textWrite(ctx, out, string(part)); e != nil {
				return e
			}
			if part[len(part)-1] == '\n' {
				count--
			}
		}
		if count == 0 || err == io.EOF {
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
	}
	return nil
}

func headtailFrom(ctx context.Context, src io.Reader, out io.Writer, count int, bytes bool) error {
	skip := count - 1
	if skip < 0 {
		skip = 0
	}
	reader := bufio.NewReaderSize(src, 32<<10)
	if bytes {
		var buf [32 << 10]byte
		for skip > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := reader.Read(buf[:min(skip, len(buf))])
			skip -= n
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	} else {
		for skip > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			part, err := reader.ReadSlice('\n')
			if len(part) > 0 && part[len(part)-1] == '\n' {
				skip--
			}
			if err == io.EOF {
				return nil
			}
			if err != nil && err != bufio.ErrBufferFull {
				return err
			}
		}
	}
	return copyPipe(ctx, out, reader)
}

func headtailBytes(ctx context.Context, src io.Reader, out io.Writer, count int) error {
	if count == 0 {
		return ctx.Err()
	}
	// Grow only for bytes actually received. A large count with empty input
	// allocates no ring, even when many pipeline stages run concurrently.
	var ring []byte
	next := 0
	var buf [32 << 10]byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buf[:])
		data := buf[:n]
		if n >= count {
			if cap(ring) < count {
				ring = make([]byte, count)
			} else {
				ring = ring[:count]
			}
			copy(ring, data[n-count:])
			next = 0
		} else {
			if len(ring) < count {
				take := min(n, count-len(ring))
				if len(ring)+take > cap(ring) {
					capacity := min(count, max(len(ring)+take, max(32<<10, 2*cap(ring))))
					grown := make([]byte, len(ring), capacity)
					copy(grown, ring)
					ring = grown
				}
				ring = append(ring, data[:take]...)
				data = data[take:]
				next = 0
			}
			if len(data) > 0 {
				first := min(len(data), count-next)
				copy(ring[next:], data[:first])
				copy(ring, data[first:])
				next = (next + len(data)) % count
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if len(ring) < count {
		return textWriteBytes(ctx, out, ring)
	}
	if err := textWriteBytes(ctx, out, ring[next:]); err != nil {
		return err
	}
	return textWriteBytes(ctx, out, ring[:next])
}

func headtailLines(ctx context.Context, src io.Reader, out io.Writer, budget Budget, count int) error {
	if count <= 0 {
		return errors.New("invalid tail line count")
	}
	ring := make([]string, 0, min(count, 256))
	next, size := 0, 0
	lines := newTextLines(ctx, src, budget)
	for {
		line, err := lines.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if len(ring) == count {
			size -= len(ring[next])
		}
		if len(line) > textRetainLimit-size {
			return textLimit(budget, "text_retained_limit")
		}
		size += len(line)
		if len(ring) < count {
			ring = append(ring, line)
		} else {
			ring[next] = line
		}
		next = (next + 1) % count
	}
	if len(ring) < count {
		next = 0
	}
	for i := 0; i < len(ring); i++ {
		if err := textWrite(ctx, out, ring[(next+i)%len(ring)]); err != nil {
			return err
		}
	}
	return nil
}
