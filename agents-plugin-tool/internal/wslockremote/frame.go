package wslockremote

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

const ProtocolVersion = 1
const MaxFramePayload = 64 << 10
const (
	FrameData byte = iota + 1
	FrameEOF
	FrameCredit
	FrameControl
	FrameReset
	FramePing
)
const frameHeaderSize = 29
const maxSyncDiscard = 1 << 20

type Nonce [16]byte

func NewNonce() (Nonce, error) { var n Nonce; _, err := rand.Read(n[:]); return n, err }
func ParseNonce(s string) (Nonce, error) {
	var n Nonce
	if len(s) != 32 || strings.ToLower(s) != s {
		return n, errors.New("nonce must be 32 lowercase hex characters")
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return n, err
	}
	copy(n[:], b)
	return n, nil
}
func (n Nonce) String() string { return hex.EncodeToString(n[:]) }

type frame struct {
	kind    byte
	channel uint32
	payload []byte
}

func (f frame) validate() error {
	if len(f.payload) > MaxFramePayload {
		return errors.New("frame payload exceeds limit")
	}
	switch f.kind {
	case FrameData:
		if f.channel == 0 {
			return errors.New("data on control channel")
		}
	case FrameEOF:
		if f.channel == 0 || len(f.payload) != 0 {
			return errors.New("invalid EOF frame")
		}
	case FrameCredit:
		if f.channel == 0 || len(f.payload) != 4 || binary.BigEndian.Uint32(f.payload) == 0 {
			return errors.New("invalid credit frame")
		}
	case FrameControl:
		if f.channel != 0 {
			return errors.New("control frame on byte channel")
		}
	case FrameReset:
		if f.channel == 0 || !utf8.Valid(f.payload) {
			return errors.New("invalid reset frame")
		}
	case FramePing:
		if f.channel != 0 || len(f.payload) != 0 {
			return errors.New("invalid ping frame")
		}
	default:
		return fmt.Errorf("unknown frame type %d", f.kind)
	}
	return nil
}
func writeFrame(w io.Writer, nonce Nonce, f frame) error {
	if err := f.validate(); err != nil {
		return err
	}
	b := make([]byte, frameHeaderSize+len(f.payload))
	copy(b, "WSL1")
	copy(b[4:20], nonce[:])
	b[20] = f.kind
	binary.BigEndian.PutUint32(b[21:25], f.channel)
	binary.BigEndian.PutUint32(b[25:29], uint32(len(f.payload)))
	copy(b[29:], f.payload)
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}

type frameReader struct {
	r      *bufio.Reader
	nonce  Nonce
	synced bool
	mu     sync.Mutex
	noise  []byte
}

func newFrameReader(r io.Reader, n Nonce) *frameReader {
	return &frameReader{r: bufio.NewReader(r), nonce: n}
}
func (r *frameReader) Noise() []byte { r.mu.Lock(); defer r.mu.Unlock(); return bytes.Clone(r.noise) }
func (r *frameReader) discard(b byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noise = append(r.noise, b)
	if len(r.noise) > 4096 {
		copy(r.noise, r.noise[len(r.noise)-4096:])
		r.noise = r.noise[:4096]
	}
}
func (r *frameReader) read() (frame, error) {
	var f frame
	var h [frameHeaderSize]byte
	if !r.synced {
		prefix := append([]byte("WSL1"), r.nonce[:]...)
		for discarded := 0; ; discarded++ {
			b, err := r.r.Peek(len(prefix))
			if err != nil {
				// Peek retains a short tail on EOF; include it in diagnostics.
				for _, tail := range b {
					if discarded == maxSyncDiscard {
						return f, errors.New("frame sync discard limit exceeded")
					}
					r.discard(tail)
					discarded++
				}
				return f, err
			}
			if bytes.Equal(b, prefix) {
				r.synced = true
				break
			}
			if discarded == maxSyncDiscard {
				return f, errors.New("frame sync discard limit exceeded")
			}
			b0, err := r.r.ReadByte()
			if err != nil {
				return f, err
			}
			r.discard(b0)
		}
	}
	if _, err := io.ReadFull(r.r, h[:]); err != nil {
		return f, err
	}
	if string(h[:4]) != "WSL1" || !bytes.Equal(h[4:20], r.nonce[:]) {
		return f, errors.New("frame header mismatch after sync")
	}
	f.kind, f.channel = h[20], binary.BigEndian.Uint32(h[21:25])
	size := binary.BigEndian.Uint32(h[25:29])
	if size > MaxFramePayload {
		return f, errors.New("frame payload exceeds limit")
	}
	f.payload = make([]byte, int(size))
	if _, err := io.ReadFull(r.r, f.payload); err != nil {
		return f, err
	}
	return f, f.validate()
}

// ValidateStartFrame checks the encoded size, including JSON escaping and metadata.
// It does not perform I/O; callers can reject oversized inline scripts before spawning.
func ValidateStartFrame(s Control) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal remote start: %w", err)
	}
	if len(raw) > MaxFramePayload {
		return fmt.Errorf("remote start payload (%d bytes) exceeds max frame size (%d bytes; 64 KiB Control frame limit); stage the script into a synced file and invoke that file instead of passing an inline command", len(raw), MaxFramePayload)
	}
	return nil
}
