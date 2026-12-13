package execjob

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sync"
)

var chunkWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}
var chunkReaders sync.Pool
var chunkBuffers = sync.Pool{New: func() any { return bytes.NewBuffer(make([]byte, 0, coldChunkBytes+4096)) }}

func encodeChunkPayload(recs []ChunkRecord) ([]byte, error) {
	b := chunkBuffers.Get().(*bytes.Buffer)
	b.Reset()
	defer func() {
		if b.Cap() <= coldChunkBytes*4 {
			chunkBuffers.Put(b)
		}
	}()
	w := chunkWriters.Get().(*gzip.Writer)
	w.Reset(b)
	defer func() { w.Reset(io.Discard); chunkWriters.Put(w) }()
	if _, err := w.Write([]byte{1}); err != nil {
		return nil, err
	}
	var h [31]byte
	var previous int64 = -1
	for _, r := range recs {
		if (r.Stream != StreamStdout && r.Stream != StreamStderr) || r.CStart < 0 || r.SStart < 0 || r.CStart <= previous || len(r.Data) == 0 || int64(len(r.Data)) > math.MaxInt64-r.CStart || int64(len(r.Data)) > math.MaxInt64-r.SStart {
			return nil, fmt.Errorf("invalid chunk record")
		}
		previous = r.CStart
		h[0] = byte(r.Stream)
		n := 1
		n += binary.PutUvarint(h[n:], uint64(r.CStart))
		n += binary.PutUvarint(h[n:], uint64(r.SStart))
		n += binary.PutUvarint(h[n:], uint64(len(r.Data)))
		if _, err := w.Write(h[:n]); err != nil {
			return nil, err
		}
		if _, err := w.Write(r.Data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return bytes.Clone(b.Bytes()), nil
}

func chunkUint(b *[]byte) (int64, error) {
	v, n := binary.Uvarint(*b)
	if n <= 0 || v > math.MaxInt64 {
		return 0, fmt.Errorf("invalid chunk integer")
	}
	*b = (*b)[n:]
	return int64(v), nil
}

func decodeChunkPayload(payload []byte) ([]ChunkRecord, error) {
	var r *gzip.Reader
	var err error
	if p := chunkReaders.Get(); p != nil {
		r = p.(*gzip.Reader)
		err = r.Reset(bytes.NewReader(payload))
	} else {
		r, err = gzip.NewReader(bytes.NewReader(payload))
	}
	if err != nil {
		return nil, err
	}
	defer func() { r.Close(); chunkReaders.Put(r) }()
	// A slot has at most one record per byte; 31 header bytes per record.
	var decoded bytes.Buffer
	decoded.Grow(coldChunkBytes + 4096)
	_, err = decoded.ReadFrom(io.LimitReader(r, coldChunkBytes*32+2))
	body := decoded.Bytes()
	if err != nil {
		return nil, err
	}
	if len(body) > coldChunkBytes*32+1 || len(body) == 0 || body[0] != 1 {
		return nil, fmt.Errorf("invalid chunk payload version or size")
	}
	body = body[1:]
	var out []ChunkRecord
	var previous int64 = -1
	for len(body) > 0 {
		tag := Stream(body[0])
		body = body[1:]
		if tag != StreamStdout && tag != StreamStderr {
			return nil, fmt.Errorf("invalid chunk stream")
		}
		c, e := chunkUint(&body)
		if e != nil {
			return nil, e
		}
		s, e := chunkUint(&body)
		if e != nil {
			return nil, e
		}
		n, e := chunkUint(&body)
		if e != nil {
			return nil, e
		}
		if n == 0 || n > int64(len(body)) || c <= previous || n > math.MaxInt64-c || n > math.MaxInt64-s {
			return nil, fmt.Errorf("invalid chunk record bounds")
		}
		out = append(out, ChunkRecord{Stream: tag, CStart: c, SStart: s, Data: body[:int(n)]})
		body = body[int(n):]
		previous = c
	}
	return out, nil
}

func encodeChunkJumps(jumps []ChunkJump) []byte {
	if len(jumps) == 0 {
		return nil
	}
	b := binary.AppendUvarint(nil, uint64(len(jumps)))
	for _, j := range jumps {
		for _, a := range [3][streamCount]int64{j.From, j.To, j.Lines} {
			for _, v := range a {
				b = binary.AppendUvarint(b, uint64(v))
			}
		}
	}
	return b
}
func decodeChunkJumps(b []byte) ([]ChunkJump, error) {
	if len(b) == 0 {
		return nil, nil
	}
	n, err := chunkUint(&b)
	if err != nil {
		return nil, err
	}
	if n > int64(len(b)/9) {
		return nil, fmt.Errorf("invalid jump count")
	}
	out := make([]ChunkJump, int(n))
	for i := range out {
		for _, a := range []*[streamCount]int64{&out[i].From, &out[i].To, &out[i].Lines} {
			for k := range a {
				v, e := chunkUint(&b)
				if e != nil {
					return nil, e
				}
				a[k] = v
			}
		}
	}
	if len(b) != 0 {
		return nil, fmt.Errorf("trailing jump bytes")
	}
	return out, nil
}
