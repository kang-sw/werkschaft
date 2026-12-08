package wsledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const sigCacheFile = "sig-cache.v1.jsonl"

type sigCacheRecord struct {
	OID     string   `json:"oid"`
	State   sigState `json:"state"`
	FP      string   `json:"fp"`
	Signers string   `json:"signers"`
}

// canonicalSignersDigest removes map iteration order and duplicate lines from
// the signer-set identity shared by independent processes.
func canonicalSignersDigest(allowed []byte) string {
	lines := strings.Split(string(allowed), "\n")
	unique := make(map[string]bool, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			unique[line] = true
		}
	}
	lines = lines[:0]
	for line := range unique {
		lines = append(lines, line)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

func persistableSig(info sigInfo) bool {
	return info.state == sigUnsigned || (info.state == sigGood && strings.HasPrefix(info.fp, "SHA256:"))
}

// readSigCache keeps an I/O error distinct for compaction: a failed read must
// never replace bytes another process may have appended.
func readSigCache(path, digest string) (map[string]sigInfo, int, error) {
	entries := map[string]sigInfo{}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			err = nil
		}
		return entries, 0, err
	}
	stale := 0
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec sigCacheRecord
		err := json.Unmarshal(line, &rec)
		info := sigInfo{state: rec.State, fp: rec.FP}
		if err != nil || rec.Signers != digest || !oidRe.MatchString(rec.OID) || !persistableSig(info) {
			stale++
			continue
		}
		entries[rec.OID] = info
	}
	return entries, stale, nil
}

func loadSigCache(path, digest string) (map[string]sigInfo, int) {
	entries, stale, _ := readSigCache(path, digest)
	return entries, stale
}

func sigCacheBytes(digest string, entries map[string]sigInfo) []byte {
	oids := make([]string, 0, len(entries))
	for oid, info := range entries {
		if oidRe.MatchString(oid) && persistableSig(info) {
			oids = append(oids, oid)
		}
	}
	sort.Strings(oids)
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	for _, oid := range oids {
		info := entries[oid]
		_ = enc.Encode(sigCacheRecord{OID: oid, State: info.state, FP: info.fp, Signers: digest})
	}
	return data.Bytes()
}

// appendSigCache is one delta write under the caller's already-held store
// lock. A leading newline isolates a torn tail left by a previous crash.
func appendSigCache(path, digest string, entries map[string]sigInfo) error {
	data := sigCacheBytes(digest, entries)
	if len(data) == 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	n, err := f.Write(append([]byte{'\n'}, data...))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if n != len(data)+1 {
		return io.ErrShortWrite
	}
	return closeErr
}

// compactSigCache runs only on a miss write under l.lock. Re-read here:
// another Ledger may have appended since this instance's lazy disk load.
func compactSigCache(path, digest string, entries map[string]sigInfo) error {
	current, _, err := readSigCache(path, digest)
	if err != nil {
		return err
	}
	for oid, info := range entries {
		if persistableSig(info) {
			current[oid] = info
		}
	}
	tmpDir := filepath.Join(filepath.Dir(path), "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(tmpDir, "sig-cache-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	data := sigCacheBytes(digest, current)
	n, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	if closeErr != nil {
		return closeErr
	}
	return wsstate.AtomicReplaceFile(f.Name(), path)
}
