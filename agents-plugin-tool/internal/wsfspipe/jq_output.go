package wsfspipe

import (
	"context"
	"errors"
	"io"
	"math/big"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/itchyny/gojq"
)

// Stream containers and strings instead of marshaling an entire VM result.
// Only bounded string fragments and scalar numbers reach stock Marshal.
// Small objects have sorted keys; larger objects follow map iteration to bound
// sorting metadata independently of the size of a stock VM result.
type jqOutput struct {
	ctx     context.Context
	dst     io.Writer
	budget  Budget
	compact bool
}

const (
	jqOutputDepthLimit = 10000 // matches encoding/json's input nesting limit
	jqSortedKeyLimit   = 1024
)

func (o *jqOutput) write(s string) error {
	for len(s) > 0 {
		if err := o.ctx.Err(); err != nil {
			return err
		}
		part := s[:min(len(s), 4096)]
		n, err := io.WriteString(o.dst, part)
		if err != nil {
			if errors.Is(err, io.ErrClosedPipe) {
				return io.ErrClosedPipe
			}
			if errors.Is(err, errOutputLimit) {
				return errOutputLimit
			}
			if o.ctx.Err() != nil {
				return o.ctx.Err()
			}
			return jqFailure(o.budget, "jq_output_error", "jq output failed")
		}
		if n != len(part) {
			return jqFailure(o.budget, "jq_output_error", "jq output failed")
		}
		s = s[n:]
	}
	return o.ctx.Err()
}

func (o *jqOutput) line(depth int) error {
	if o.compact {
		return o.ctx.Err()
	}
	if err := o.write("\n"); err != nil {
		return err
	}
	for spaces := depth * 2; spaces > 0; {
		n := min(spaces, 128)
		if err := o.write(strings.Repeat(" ", n)); err != nil {
			return err
		}
		spaces -= n
	}
	return nil
}

func (o *jqOutput) quoted(s string) error {
	if err := o.write(`"`); err != nil {
		return err
	}
	for len(s) > 0 {
		if err := o.ctx.Err(); err != nil {
			return err
		}
		n := min(len(s), 4096)
		// Do not turn a valid rune crossing a fragment boundary into U+FFFD.
		if n < len(s) {
			for n > 0 && !utf8.RuneStart(s[n]) {
				n--
			}
			if n == 0 { // a long run of invalid continuation bytes
				n = 4096
			}
		}
		data, _ := gojq.Marshal(s[:n])
		if err := o.write(string(data[1 : len(data)-1])); err != nil {
			return err
		}
		s = s[n:]
	}
	return o.write(`"`)
}

func (o *jqOutput) value(v any, depth int) error {
	if err := o.ctx.Err(); err != nil {
		return err
	}
	if depth > jqOutputDepthLimit {
		return jqFailure(o.budget, "jq_output_depth_limit", "jq output nesting limit exceeded")
	}
	switch v := v.(type) {
	case string:
		return o.quoted(v)
	case []any:
		if err := o.write("["); err != nil {
			return err
		}
		for i, item := range v {
			if i != 0 {
				if err := o.write(","); err != nil {
					return err
				}
			}
			if err := o.line(depth + 1); err != nil {
				return err
			}
			if err := o.value(item, depth+1); err != nil {
				return err
			}
		}
		if len(v) != 0 {
			if err := o.line(depth); err != nil {
				return err
			}
		}
		return o.write("]")
	case map[string]any:
		if err := o.write("{"); err != nil {
			return err
		}
		first := true
		entry := func(key string, item any) error {
			if !first {
				if err := o.write(","); err != nil {
					return err
				}
			}
			first = false
			if err := o.line(depth + 1); err != nil {
				return err
			}
			if err := o.quoted(key); err != nil {
				return err
			}
			colon := ":"
			if !o.compact {
				colon = ": "
			}
			if err := o.write(colon); err != nil {
				return err
			}
			if err := o.value(item, depth+1); err != nil {
				return err
			}
			return nil
		}
		if len(v) <= jqSortedKeyLimit {
			keys := make([]string, 0, len(v))
			for key := range v {
				if err := o.ctx.Err(); err != nil {
					return err
				}
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if err := entry(key, v[key]); err != nil {
					return err
				}
			}
		} else {
			for key, item := range v {
				if err := entry(key, item); err != nil {
					return err
				}
			}
		}
		if len(v) != 0 {
			if err := o.line(depth); err != nil {
				return err
			}
		}
		return o.write("}")
	case *big.Int:
		// Decimal conversion allocates. Bound that allocation before calling
		// Marshal, even when stock arithmetic created a huge integer internally.
		if v.BitLen() > 4*MaxOutput {
			return jqFailure(o.budget, reasonOutputLimit, "jq output limit exceeded")
		}
	case nil, bool, int, float64:
	default:
		return jqFailure(o.budget, "jq_output_error", "jq output value unsupported")
	}
	data, _ := gojq.Marshal(v)
	return o.write(string(data))
}
