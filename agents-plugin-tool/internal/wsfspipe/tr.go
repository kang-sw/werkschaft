package wsfspipe

import (
	"context"
	"errors"
	"io"
	"strings"
)

func init() { registerCoreBuiltin("tr", trBuiltin) }

func trClass(name string) ([]byte, error) {
	var result []byte
	for c := 0; c < 128; c++ {
		upper, lower, digit := c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9'
		ok := false
		switch name {
		case "alnum":
			ok = upper || lower || digit
		case "alpha":
			ok = upper || lower
		case "blank":
			ok = c == ' ' || c == '\t'
		case "cntrl":
			ok = c < 32 || c == 127
		case "digit":
			ok = digit
		case "graph":
			ok = c >= 33 && c <= 126
		case "lower":
			ok = lower
		case "print":
			ok = c >= 32 && c <= 126
		case "punct":
			ok = c >= 33 && c <= 126 && !upper && !lower && !digit
		case "space":
			ok = c == ' ' || c >= '\t' && c <= '\r'
		case "upper":
			ok = upper
		case "xdigit":
			ok = digit || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
		default:
			return nil, errors.New("unsupported tr character class")
		}
		if ok {
			result = append(result, byte(c))
		}
	}
	return result, nil
}
func trAtom(raw string, at int) (byte, int, error) {
	c := raw[at]
	if c != '\\' {
		return c, at + 1, nil
	}
	at++
	if at == len(raw) {
		return 0, 0, errors.New("tr trailing escape")
	}
	switch raw[at] {
	case 'a':
		return '\a', at + 1, nil
	case 'b':
		return '\b', at + 1, nil
	case 'f':
		return '\f', at + 1, nil
	case 'n':
		return '\n', at + 1, nil
	case 'r':
		return '\r', at + 1, nil
	case 't':
		return '\t', at + 1, nil
	case 'v':
		return '\v', at + 1, nil
	case '\\', '-':
		return raw[at], at + 1, nil
	}
	if raw[at] >= '0' && raw[at] <= '7' {
		n, digits := 0, 0
		for at < len(raw) && raw[at] >= '0' && raw[at] <= '7' && digits < 3 {
			n = n*8 + int(raw[at]-'0')
			at++
			digits++
		}
		if n > 255 {
			return 0, 0, errors.New("tr octal byte exceeds 255")
		}
		return byte(n), at, nil
	}
	return 0, 0, errors.New("unsupported tr escape")
}
func trSet(raw string) ([]byte, error) {
	if len(raw) > 8192 {
		return nil, errors.New("tr set exceeds limit")
	}
	var set []byte
	for at := 0; at < len(raw); {
		if strings.HasPrefix(raw[at:], "[:") {
			end := strings.Index(raw[at+2:], ":]")
			if end < 0 {
				return nil, errors.New("invalid tr class")
			}
			class, err := trClass(raw[at+2 : at+2+end])
			if err != nil {
				return nil, err
			}
			set = append(set, class...)
			at += end + 4
		} else {
			c, next, err := trAtom(raw, at)
			if err != nil {
				return nil, err
			}
			if next < len(raw)-1 && raw[next] == '-' {
				last, end, err := trAtom(raw, next+1)
				if err != nil || last < c {
					return nil, errors.New("invalid tr range")
				}
				for n := int(c); n <= int(last); n++ {
					set = append(set, byte(n))
				}
				at = end
			} else {
				set = append(set, c)
				at = next
			}
		}
		if len(set) > 4096 {
			return nil, errors.New("tr expanded set exceeds limit")
		}
	}
	return set, nil
}

func trBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	opts, args, err := textOptions(argv[1:], "cdsC", "")
	if err != nil {
		return 2, err
	}
	complement, deleteSet, squeeze := false, false, false
	for _, opt := range opts {
		switch opt.flag {
		case 'c', 'C':
			complement = true
		case 'd':
			deleteSet = true
		case 's':
			squeeze = true
		}
	}
	if len(args) < 1 || len(args) > 2 || (!deleteSet && !squeeze && len(args) != 2) || (deleteSet && !squeeze && len(args) != 1) || (deleteSet && squeeze && len(args) != 2) {
		return 2, errors.New("invalid tr set operands")
	}
	first, err := trSet(args[0])
	if err != nil {
		return 2, err
	}
	var member [256]bool
	for _, c := range first {
		member[c] = true
	}
	if complement {
		first = nil
		for n := 0; n < 256; n++ {
			member[n] = !member[n]
			if member[n] {
				first = append(first, byte(n))
			}
		}
	}
	var second []byte
	if len(args) == 2 {
		second, err = trSet(args[1])
		if err != nil {
			return 2, err
		}
		if len(second) == 0 {
			return 2, errors.New("tr second set must not be empty")
		}
	}
	var translate [256]byte
	for n := range translate {
		translate[n] = byte(n)
	}
	if !deleteSet && len(args) == 2 {
		for i, c := range first {
			translate[c] = second[min(i, len(second)-1)]
		}
	}
	var squeezed [256]bool
	squeezeSet := first
	if len(args) == 2 {
		squeezeSet = second
	}
	for _, c := range squeezeSet {
		squeezed[c] = true
	}
	return textInputs(ctx, vfs, stdin, budget, nil, func(_ string, src io.Reader) error {
		var buf, out [32 << 10]byte
		last, haveLast := byte(0), false
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := src.Read(buf[:])
			used := 0
			for _, c := range buf[:n] {
				if deleteSet && member[c] {
					continue
				}
				c = translate[c]
				if squeeze && haveLast && c == last && squeezed[c] {
					continue
				}
				out[used] = c
				used++
				last, haveLast = c, true
			}
			if used > 0 {
				written, writeErr := stdout.Write(out[:used])
				if writeErr != nil {
					return writeErr
				}
				if written != used {
					return io.ErrShortWrite
				}
			}
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
}
