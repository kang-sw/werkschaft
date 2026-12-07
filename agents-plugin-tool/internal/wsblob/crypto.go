// Package wsblob implements bounded-memory attachment encryption and opaque relay transfers.
// It has no dependency on remote sessions or dashboard stores.
package wsblob

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	ChunkSize      = 65536
	TagSize        = 16
	MaxAttachments = 8
	MaxPlaintext   = 26214400
	MaxBlobBytes   = MaxPlaintext + TagSize*((MaxPlaintext+ChunkSize-1)/ChunkSize)
)

var (
	ErrTooLarge = errors.New("wsblob: blob too large")
	ErrLength   = errors.New("wsblob: invalid blob length")
)

// SealedSize includes a tag for the sole empty chunk of an empty file.
func SealedSize(size int64) int64 {
	if size < 0 {
		return -1
	}
	n := size / ChunkSize
	if size%ChunkSize != 0 {
		n++
	}
	if n == 0 {
		n = 1
	}
	return size + TagSize*n
}

type Key struct {
	CEK   [32]byte
	Nonce [24]byte
}

func NewKey() (k Key, err error) {
	if _, err = rand.Read(k.CEK[:]); err != nil {
		return
	}
	_, err = rand.Read(k.Nonce[:])
	return
}

func NewBlobID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func EncodeCEK(cek [32]byte) string     { return base64.RawURLEncoding.EncodeToString(cek[:]) }
func EncodeNonce(nonce [24]byte) string { return base64.RawURLEncoding.EncodeToString(nonce[:]) }
func decodeKeyPart(s string, dst []byte) error {
	if len(s) != base64.RawURLEncoding.EncodedLen(len(dst)) {
		return errors.New("wsblob: invalid key encoding")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	// DecodeString ignores newlines, so canonical re-encoding is mandatory.
	if err != nil || len(b) != len(dst) || base64.RawURLEncoding.EncodeToString(b) != s {
		return errors.New("wsblob: invalid key encoding")
	}
	copy(dst, b)
	return nil
}
func DecodeCEK(s string) (b [32]byte, err error)   { err = decodeKeyPart(s, b[:]); return }
func DecodeNonce(s string) (b [24]byte, err error) { err = decodeKeyPart(s, b[:]); return }

func chunkNonce(base [24]byte, index uint64) [24]byte {
	binary.BigEndian.PutUint64(base[16:], binary.BigEndian.Uint64(base[16:])^index)
	return base
}
func writeChunk(dst io.Writer, b []byte) error {
	n, err := dst.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

// Seal hashes plaintext and writes headerless sealed chunks. A one-byte lookahead
// selects the authenticated final flag without buffering another chunk.
func Seal(dst io.Writer, src io.Reader, k Key) (size int64, hash [32]byte, err error) {
	aead, err := chacha20poly1305.NewX(k.CEK[:])
	if err != nil {
		return 0, hash, err
	}
	r := bufio.NewReaderSize(src, 16)
	buf := make([]byte, ChunkSize+TagSize)
	h := sha256.New()
	for i := uint64(0); ; i++ {
		n, readErr := io.ReadFull(r, buf[:ChunkSize])
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return size, hash, readErr
		}
		size += int64(n)
		if size > MaxPlaintext {
			return size, hash, ErrTooLarge
		}
		_, peekErr := r.Peek(1)
		if peekErr != nil && peekErr != io.EOF {
			return size, hash, peekErr
		}
		final := peekErr == io.EOF
		if size == MaxPlaintext && !final {
			return size, hash, ErrTooLarge
		}
		h.Write(buf[:n])
		nonce := chunkNonce(k.Nonce, i)
		aad := []byte{0}
		if final {
			aad[0] = 1
		}
		sealed := aead.Seal(buf[:0], nonce[:], buf[:n], aad)
		if err = writeChunk(dst, sealed); err != nil {
			return size, hash, err
		}
		if final {
			copy(hash[:], h.Sum(nil))
			return size, hash, nil
		}
	}
}

// Open requires the descriptor's plaintext size and hashes authenticated plaintext.
// dst may contain a prefix on failure; callers must discard it on any error and
// compare the returned hash with the descriptor before publishing the output.
func Open(dst io.Writer, src io.Reader, k Key, size int64) (hash [32]byte, err error) {
	if size < 0 {
		return hash, ErrLength
	}
	if size > MaxPlaintext {
		return hash, ErrTooLarge
	}
	aead, err := chacha20poly1305.NewX(k.CEK[:])
	if err != nil {
		return hash, err
	}
	n := (SealedSize(size) - size) / TagSize
	buf := make([]byte, ChunkSize+TagSize)
	h := sha256.New()
	remaining := size
	for i := int64(0); i < n; i++ {
		plainLen := min(remaining, int64(ChunkSize))
		sealed := buf[:int(plainLen)+TagSize]
		if _, err = io.ReadFull(src, sealed); err != nil {
			return hash, fmt.Errorf("%w: %v", ErrLength, err)
		}
		nonce := chunkNonce(k.Nonce, uint64(i))
		aad := []byte{0}
		if i == n-1 {
			aad[0] = 1
		}
		plain, openErr := aead.Open(buf[:0], nonce[:], sealed, aad)
		if openErr != nil {
			return hash, fmt.Errorf("wsblob: authentication failed: %w", openErr)
		}
		h.Write(plain)
		if err = writeChunk(dst, plain); err != nil {
			return hash, err
		}
		remaining -= plainLen
	}
	var extra [1]byte
	if _, err = io.ReadFull(src, extra[:]); err != io.EOF {
		return hash, ErrLength
	}
	copy(hash[:], h.Sum(nil))
	return hash, nil
}
