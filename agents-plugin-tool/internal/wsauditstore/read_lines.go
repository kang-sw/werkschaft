package wsauditstore

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// ErrUnavailable means retained bytes cannot currently be read. Callers can
// continue recovery without treating missing evidence as a successful empty read.
var ErrUnavailable = errors.New("audit data unavailable")

// All archive opens, including retention probes, pass this file-operation seam.
var openGzip = gzip.NewReader

// readMetadata skips body strings while validating the complete encoded line.
// In particular Meta is projected, not decoded into an arbitrary object tree.
type readMetadata struct {
	T       string            `json:"t"`
	V       int               `json:"v"`
	Session string            `json:"session"`
	State   *headerState      `json:"state"`
	ID      *wsaudit.SourceID `json:"id"`
	Reason  string            `json:"reason"`
	N       uint64            `json:"n"`
	Source  string            `json:"src"`
	Seq     uint64            `json:"seq"`
	At      string            `json:"at"`
	Event   *struct {
		Subkind  string       `json:"subkind"`
		ID       string       `json:"id"`
		Seq      uint64       `json:"seq"`
		Kind     wsaudit.Kind `json:"kind"`
		CallID   string       `json:"call_id"`
		ParentID string       `json:"parent_id"`
		At       time.Time    `json:"at"`
		Meta     struct {
			InferredBy string          `json:"inferred_by"`
			Request    json.RawMessage `json:"request"`
		} `json:"meta"`
	} `json:"e"`
}

type contextReader struct {
	ctx context.Context
	src io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// scanLines retains at most one stored line and fixed reader scratch. A torn
// final RAW line is ignored. Gzip checksum/deflate errors remain errors.
func scanLines(ctx context.Context, src io.Reader, bound int64, visit func([]byte, int64) (bool, error)) error {
	rd := bufio.NewReaderSize(contextReader{ctx, src}, 32<<10)
	var offset int64
	var pending []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := rd.ReadSlice('\n')
		if int64(len(pending)+len(part)) > bound {
			return ErrUnavailable
		}
		var raw []byte
		if pending != nil {
			pending = append(pending, part...)
			raw = pending
		} else {
			raw = part
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if pending == nil {
				pending = bytes.Clone(part)
			}
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		more, err := visit(raw, offset)
		if err != nil || !more {
			return err
		}
		offset += int64(len(raw))
		pending = nil
	}
}

var decodeRecord = func(raw []byte) (wsaudit.Envelope, error) {
	var ln line
	if err := json.Unmarshal(raw, &ln); err != nil {
		return wsaudit.Envelope{}, err
	}
	if ln.T != lineEvent || ln.Event == nil {
		return wsaudit.Envelope{}, ErrUnavailable
	}
	return *ln.Event, nil
}

func metadata(raw []byte) (readMetadata, error) {
	var m readMetadata
	err := json.Unmarshal(raw, &m)
	if err == nil && m.T == lineHeader && m.V != RingSchemaVersion {
		err = ErrNewerFormat
	}
	return m, err
}
