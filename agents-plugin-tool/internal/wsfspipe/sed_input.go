package wsfspipe

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
)

var errSedOperandEnd = errors.New("sed operand ended")

// EOF lookahead is lazy: only an actually evaluated $ address probes the next
// byte. Scripts with q never prefetch past a record terminator. Ordinary scripts
// use buffered reads to avoid a syscall for every byte of a VFS file.
type sedInput struct {
	ctx     context.Context
	vfs     VFS
	stdin   io.Reader
	budget  Budget
	paths   []string
	at      int
	precise bool
	meter   textReader
	reader  *bufio.Reader
	source  io.Reader
	file    io.ReadCloser
	pending error
	peek    byte
	hasPeek bool
	number  int
}

func (in *sedInput) close() error {
	if in.file == nil {
		return nil
	}
	f := in.file
	in.file = nil
	if err := f.Close(); err != nil {
		return errors.New("sed input close failed")
	}
	return nil
}

func (in *sedInput) byte() (byte, error) {
	if in.hasPeek {
		in.hasPeek = false
		return in.peek, nil
	}
	for {
		if err := in.ctx.Err(); err != nil {
			return 0, err
		}
		if in.source == nil {
			if in.at == len(in.paths) {
				return 0, io.EOF
			}
			path := in.paths[in.at]
			in.at++
			in.source = in.stdin
			if path != "-" {
				file, err := in.vfs.Open(path)
				if err != nil {
					return 0, errors.New("sed input access failed")
				}
				in.file = file
				in.source = file
			}
			in.meter.src = in.source
			in.pending = nil
			if !in.precise {
				in.reader = bufio.NewReaderSize(&in.meter, 32<<10)
			}
		}
		var c byte
		var err error
		if in.pending != nil {
			err = in.pending
		} else if in.precise {
			var one [1]byte
			n, readErr := in.meter.Read(one[:])
			if n > 0 {
				in.pending = readErr
				return one[0], nil
			}
			err = readErr
			if err == nil {
				continue
			}
		} else {
			c, err = in.reader.ReadByte()
			if err == nil {
				return c, nil
			}
		}
		if err != io.EOF {
			if in.ctx.Err() != nil {
				return 0, in.ctx.Err()
			}
			return 0, errors.New("sed input read failed")
		}
		if err := in.close(); err != nil {
			return 0, err
		}
		in.source = nil
		return 0, errSedOperandEnd
	}
}

func (in *sedInput) next() (string, bool, error) {
	var body strings.Builder
	for {
		c, err := in.byte()
		if err == io.EOF || err == errSedOperandEnd {
			if body.Len() == 0 {
				if err == errSedOperandEnd {
					continue
				}
				return "", false, io.EOF
			}
			in.number++
			return body.String(), false, nil
		}
		if err != nil {
			return "", false, err
		}
		if c == '\n' {
			in.number++
			return body.String(), true, nil
		}
		if body.Len() == sedSpaceLimit {
			return "", false, textLimit(in.budget, "sed_line_limit")
		}
		body.WriteByte(c)
	}
}

func (in *sedInput) last() (bool, error) {
	if in.hasPeek {
		return false, nil
	}
	c, err := in.byte()
	for err == errSedOperandEnd {
		c, err = in.byte()
	}
	if err == io.EOF {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	in.peek = c
	in.hasPeek = true
	return false, nil
}
