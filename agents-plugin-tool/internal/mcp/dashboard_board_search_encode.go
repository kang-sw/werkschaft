package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Encode in bounded pieces, including individual unbounded titles/hints.
// json.Marshal of the whole response would ignore cancellation during copying
// and escaping a large board body.
func encodeBoardSearch(ctx context.Context, response wswhiteboard.BoardSearchResponse) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("{\"revision\":")
	out.WriteString(strconv.Itoa(response.Revision))
	out.WriteString(",\"complete\":")
	out.WriteString(strconv.FormatBool(response.Complete))
	out.WriteString(",\"results\":[")
	for i, hit := range response.Results {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteByte('{')
		fields := []struct {
			name, value string
			optional    bool
		}{
			{"kind", hit.Kind, false}, {"topic", hit.Topic, false},
			{"id", hit.ID, true}, {"entry", hit.Entry, true}, {"panel", hit.Panel, true},
			{"entryKind", hit.EntryKind, true}, {"title", hit.Title, false}, {"hint", hit.Hint, false},
		}
		comma := false
		for _, field := range fields {
			if field.optional && field.value == "" {
				continue
			}
			if comma {
				out.WriteByte(',')
			}
			comma = true
			out.WriteString(strconv.Quote(field.name))
			out.WriteByte(':')
			if err := encodeBoardSearchString(ctx, &out, field.value); err != nil {
				return nil, err
			}
		}
		out.WriteString(",\"at\":")
		out.WriteString(strconv.FormatInt(hit.At, 10))
		out.WriteString(",\"score\":")
		score, err := json.Marshal(hit.Score)
		if err != nil {
			return nil, err
		}
		out.Write(score)
		if hit.Settled {
			out.WriteString(`,"settled":true`)
		}
		if hit.VisibleAfter != nil {
			out.WriteString(",\"visibleAfter\":")
			out.WriteString(strconv.Itoa(*hit.VisibleAfter))
		}
		if len(hit.Indices) > 0 {
			out.WriteString(",\"indices\":[")
			for j, index := range hit.Indices {
				if j%1024 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				if j > 0 {
					out.WriteByte(',')
				}
				out.WriteString(strconv.Itoa(index))
			}
			out.WriteByte(']')
		}
		out.WriteByte('}')
	}
	out.WriteString("]}")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func encodeBoardSearchString(ctx context.Context, out *bytes.Buffer, value string) error {
	out.WriteByte('"')
	for len(value) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(4096, len(value))
		if n < len(value) {
			for n > 0 && !utf8.RuneStart(value[n]) {
				n--
			}
			// Invalid UTF-8 is replaced by encoding/json, just as in ordinary Marshal.
			if n == 0 {
				n = min(4096, len(value))
			}
		}
		raw, _ := json.Marshal(value[:n])
		out.Write(raw[1 : len(raw)-1])
		value = value[n:]
	}
	out.WriteByte('"')
	return ctx.Err()
}
