package wsblob

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strconv"
	"testing"
)

var updateVectors = flag.Bool("update", false, "regenerate committed blob vectors")

type vector struct {
	Size             int     `json:"size"`
	CEK              string  `json:"cek"`
	Nonce            string  `json:"nonce"`
	PlaintextHex     *string `json:"plaintext_hex,omitempty"`
	CiphertextHex    *string `json:"ciphertext_hex,omitempty"`
	CiphertextSHA256 string  `json:"ciphertext_sha256"`
}
type vectorFile struct {
	Pattern string   `json:"pattern"`
	Cases   []vector `json:"cases"`
}

func pattern(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte((i*31 + 7) % 251)
	}
	return b
}
func fixedKey() Key {
	var k Key
	for i := range k.CEK {
		k.CEK[i] = byte(i)
	}
	for i := range k.Nonce {
		k.Nonce[i] = byte(32 + i)
	}
	return k
}
func sealTest(t *testing.T, plain []byte, k Key) []byte {
	t.Helper()
	var dst bytes.Buffer
	n, h, err := Seal(&dst, bytes.NewReader(plain), k)
	if err != nil || n != int64(len(plain)) || h != sha256.Sum256(plain) {
		t.Fatalf("Seal: size=%d hash=%x err=%v", n, h, err)
	}
	if int64(dst.Len()) != SealedSize(n) {
		t.Fatal("sealed size")
	}
	return dst.Bytes()
}

func TestBoundaries(t *testing.T) {
	if MaxBlobBytes != 26220800 || SealedSize(MaxPlaintext) != MaxBlobBytes {
		t.Fatal("max blob contract drift")
	}
	for _, size := range []int{0, 1, 65535, 65536, 65537, 131072, 200000, MaxPlaintext} {
		t.Run(stringSize(size), func(t *testing.T) {
			plain := pattern(size)
			sealed := sealTest(t, plain, fixedKey())
			var dst bytes.Buffer
			hash, err := Open(&dst, bytes.NewReader(sealed), fixedKey(), int64(size))
			if err != nil || !bytes.Equal(dst.Bytes(), plain) || hash != sha256.Sum256(plain) {
				t.Fatalf("Open: %v hash=%x", err, hash)
			}
		})
	}
}
func stringSize(n int) string { return strconv.Itoa(n) }

func TestFramingFailures(t *testing.T) {
	plain := pattern(200000)
	sealed := sealTest(t, plain, fixedKey())
	swapped := bytes.Clone(sealed)
	block := ChunkSize + TagSize
	copy(swapped[:block], sealed[block:2*block])
	copy(swapped[block:2*block], sealed[:block])
	tampered := bytes.Clone(sealed)
	tampered[10] ^= 1
	for name, tc := range map[string]struct {
		data []byte
		size int64
	}{
		"truncated-final":   {sealed[:block], 200000},
		"forged-final-size": {sealed[:block], ChunkSize},
		"reorder":           {swapped, 200000},
		"bit-flip":          {tampered, 200000},
		"extra-byte":        {append(bytes.Clone(sealed), 0), 200000},
		"short-byte":        {sealed[:len(sealed)-1], 200000},
		"wrong-size":        {sealed, 199999},
		"negative-size":     {sealed, -1},
		"oversize":          {sealed, MaxPlaintext + 1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Open(io.Discard, bytes.NewReader(tc.data), fixedKey(), tc.size); err == nil {
				t.Fatal("accepted invalid framing")
			}
		})
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
func TestSealOversize(t *testing.T) {
	if _, _, err := Seal(io.Discard, io.LimitReader(zeros{}, MaxPlaintext+1), fixedKey()); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, nil }

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func TestIOFailures(t *testing.T) {
	if _, _, err := Seal(brokenWriter{}, bytes.NewReader([]byte{1}), fixedKey()); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	if _, _, err := Seal(io.Discard, brokenReader{}, fixedKey()); err == nil {
		t.Fatal("ignored read failure")
	}
	data := sealTest(t, []byte{1}, fixedKey())
	if _, err := Open(brokenWriter{}, bytes.NewReader(data), fixedKey(), 1); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
}
func TestKeys(t *testing.T) {
	a, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewKey()
	if err != nil || a == b {
		t.Fatal("key randomness", err)
	}
	cek, err := DecodeCEK(EncodeCEK(a.CEK))
	if err != nil || cek != a.CEK {
		t.Fatal(err)
	}
	nonce, err := DecodeNonce(EncodeNonce(a.Nonce))
	if err != nil || nonce != a.Nonce {
		t.Fatal(err)
	}
	canonical := EncodeCEK(a.CEK)
	// The last base64 character must have zero unused low bits.
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	badPadBits := canonical[:42] + string(alphabet[bytes.IndexByte([]byte(alphabet), canonical[42])|1])
	for _, s := range []string{"", canonical + "=", canonical + "\n", canonical[:42], badPadBits, "+" + canonical[1:]} {
		if _, err := DecodeCEK(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	if _, err := DecodeNonce(EncodeNonce(a.Nonce) + "="); err == nil {
		t.Fatal("nonce padding")
	}
	id, err := NewBlobID()
	if err != nil || !blobIDPattern.MatchString(id) {
		t.Fatal(id, err)
	}
	other, err := NewBlobID()
	if err != nil || id == other {
		t.Fatal("id randomness", err)
	}
}

func TestVectors(t *testing.T) {
	path := "testdata/vectors.json"
	if *updateVectors {
		vf := vectorFile{Pattern: "For cases without plaintext_hex, byte i = (i * 31 + 7) mod 251, i starts at 0."}
		for _, size := range []int{0, 1, 65535, 65536, 65537, 200000} {
			k := fixedKey()
			plain := pattern(size)
			ct := sealTest(t, plain, k)
			hash := sha256.Sum256(ct)
			v := vector{Size: size, CEK: EncodeCEK(k.CEK), Nonce: EncodeNonce(k.Nonce), CiphertextSHA256: hex.EncodeToString(hash[:])}
			if size <= 1 {
				p, c := hex.EncodeToString(plain), hex.EncodeToString(ct)
				v.PlaintextHex = &p
				v.CiphertextHex = &c
			}
			vf.Cases = append(vf.Cases, v)
		}
		data, err := json.MarshalIndent(vf, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var vf vectorFile
	if err = json.Unmarshal(data, &vf); err != nil {
		t.Fatal(err)
	}
	if len(vf.Cases) != 6 {
		t.Fatal("missing vectors")
	}
	for _, v := range vf.Cases {
		t.Run(stringSize(v.Size), func(t *testing.T) {
			var k Key
			k.CEK, err = DecodeCEK(v.CEK)
			if err != nil {
				t.Fatal(err)
			}
			k.Nonce, err = DecodeNonce(v.Nonce)
			if err != nil {
				t.Fatal(err)
			}
			plain := pattern(v.Size)
			if v.PlaintextHex != nil {
				plain, err = hex.DecodeString(*v.PlaintextHex)
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(plain) != v.Size {
				t.Fatal("vector plaintext size")
			}
			ct := sealTest(t, plain, k)
			h := sha256.Sum256(ct)
			if hex.EncodeToString(h[:]) != v.CiphertextSHA256 {
				t.Fatal("ciphertext hash drift")
			}
			if v.CiphertextHex != nil && hex.EncodeToString(ct) != *v.CiphertextHex {
				t.Fatal("ciphertext bytes drift")
			}
			var opened bytes.Buffer
			h, err = Open(&opened, bytes.NewReader(ct), k, int64(v.Size))
			if err != nil || !bytes.Equal(opened.Bytes(), plain) || h != sha256.Sum256(plain) {
				t.Fatal("vector open", err)
			}
		})
	}
}
