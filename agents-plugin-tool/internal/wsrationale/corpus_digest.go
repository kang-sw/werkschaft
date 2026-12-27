package wsrationale

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// corpusDigest is a SHA-256 content-identity digest over a canonical
// length-delimited encoding of either the acquired commits or the live ticket
// files. It replaces retained raw snapshots in CorpusCache while preserving
// exact-content validation (decisions (8686), (6875)=a, (6882), (9451)).
type corpusDigest [sha256.Size]byte

// digestWriter appends length-delimited fields to a SHA-256 hash without
// per-field heap allocations.
type digestWriter struct {
	h   hash.Hash
	buf [4096]byte
	u64 [8]byte
}

func newDigestWriter(domain string) *digestWriter {
	d := &digestWriter{h: sha256.New()}
	d.writeString(domain)
	return d
}

func (d *digestWriter) writeUint64(v uint64) {
	binary.LittleEndian.PutUint64(d.u64[:], v)
	_, _ = d.h.Write(d.u64[:])
}

func (d *digestWriter) writeInt64(v int64) {
	d.writeUint64(uint64(v))
}

func (d *digestWriter) writeString(s string) {
	d.writeUint64(uint64(len(s)))
	for len(s) > 0 {
		n := copy(d.buf[:], s)
		_, _ = d.h.Write(d.buf[:n])
		s = s[n:]
	}
}

func (d *digestWriter) writeBytes(b []byte) {
	d.writeUint64(uint64(len(b)))
	if len(b) > 0 {
		_, _ = d.h.Write(b)
	}
}

func (d *digestWriter) sum() corpusDigest {
	var out corpusDigest
	d.h.Sum(out[:0])
	return out
}

const (
	commitDigestDomain = "wsrationale.commits.v1"
	ticketDigestDomain = "wsrationale.tickets.v1"
)

// digestCommits computes the length-delimited SHA-256 digest of commits and
// truncatedAt, covering every field validateCorpus previously compared:
// truncation/completeness (truncatedAt), commit count and order, and for each
// commit: hash, date, committerUnix, parentCount, subject, body, and paths
// (count, order, and each path string).
func digestCommits(ctx context.Context, commits []rawCommit, truncatedAt int) (corpusDigest, error) {
	if err := ctx.Err(); err != nil {
		return corpusDigest{}, err
	}
	d := newDigestWriter(commitDigestDomain)
	d.writeInt64(int64(truncatedAt))
	d.writeUint64(uint64(len(commits)))
	for i, c := range commits {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return corpusDigest{}, err
			}
		}
		d.writeString(c.hash)
		d.writeString(c.date)
		d.writeInt64(c.committerUnix)
		d.writeInt64(int64(c.parentCount))
		d.writeString(c.subject)
		d.writeString(c.body)
		d.writeUint64(uint64(len(c.paths)))
		for _, p := range c.paths {
			d.writeString(p)
		}
	}
	return d.sum(), nil
}

// ticketDigestSummary holds the streaming digest and size metadata computed
// while walking live ticket files, without retaining raw ticket bytes in heap.
type ticketDigestSummary struct {
	digest     corpusDigest
	count      int
	totalBytes int64
}

func ticketStatusDir(status string) string {
	for _, sd := range ticketStatusDirs {
		if sd.status == status {
			return sd.dir
		}
	}
	return status
}

func writeTicketDigestRecord(d *digestWriter, statusDir, status, name, stem string, raw []byte) {
	d.writeUint64(1) // file entry tag
	d.writeString(statusDir)
	d.writeString(status)
	d.writeString(name)
	d.writeString(stem)
	d.writeBytes(raw)
}

func writeTicketDigestStringRecord(d *digestWriter, statusDir, status, name, stem, body string) {
	d.writeUint64(1) // file entry tag
	d.writeString(statusDir)
	d.writeString(status)
	d.writeString(name)
	d.writeString(stem)
	d.writeString(body)
}

func finishTicketDigest(d *digestWriter, count int, totalBytes int64) corpusDigest {
	d.writeUint64(0) // end-of-stream sentinel tag
	d.writeUint64(uint64(count))
	d.writeInt64(totalBytes)
	return d.sum()
}

// readFileReuse reads path to io.EOF into buf (growing buf as needed) so
// streaming walks across thousands of files reuse one buffer instead of
// allocating a fresh []byte per file. Any read error (other than io.EOF) is
// returned immediately without returning partial bytes as success.
func readFileReuse(path string, buf []byte) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return buf[:0], err
	}
	defer f.Close()
	buf = buf[:0]
	for {
		if len(buf) == cap(buf) {
			grow := max(cap(buf)*2, 64<<10)
			next := make([]byte, len(buf), grow)
			copy(next, buf)
			buf = next
		}
		n, err := f.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return buf[:0], err
		}
	}
}

// walkTicketFiles streams every .md ticket file under root/ai-docs/tickets in
// canonical status-directory and ReadDir order, reading each file into a
// single reusable byte buffer and passing (statusDir, status, name, stem, raw)
// to fn. raw is only valid for the duration of fn. Absent status directories
// are skipped; any non-ErrNotExist ReadDir error, file open/read error, or
// context cancellation aborts the walk and returns the error.
func walkTicketFiles(ctx context.Context, root string, fn func(statusDir, status, name, stem string, raw []byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	base := filepath.Join(root, "ai-docs", "tickets")
	var buf []byte
	scanned := 0
	for _, sd := range ticketStatusDirs {
		dir := filepath.Join(base, sd.dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue // absent status directory
			}
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
				continue
			}
			if scanned%ticketScanCtxStride == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			scanned++
			name := entry.Name()
			var readErr error
			buf, readErr = readFileReuse(filepath.Join(dir, name), buf)
			if readErr != nil {
				return readErr
			}
			stem := strings.TrimSuffix(name, ".md")
			if err := fn(sd.dir, sd.status, name, stem, buf); err != nil {
				return err
			}
		}
	}
	return nil
}

// digestTicketFiles streams all live ticket files under root into a single
// length-delimited SHA-256 digest without retaining raw file bytes in heap.
func digestTicketFiles(ctx context.Context, root string) (ticketDigestSummary, error) {
	d := newDigestWriter(ticketDigestDomain)
	var count int
	var totalBytes int64
	err := walkTicketFiles(ctx, root, func(statusDir, status, name, stem string, raw []byte) error {
		writeTicketDigestRecord(d, statusDir, status, name, stem, raw)
		count++
		totalBytes += int64(len(raw))
		return nil
	})
	if err != nil {
		return ticketDigestSummary{}, err
	}
	return ticketDigestSummary{
		digest:     finishTicketDigest(d, count, totalBytes),
		count:      count,
		totalBytes: totalBytes,
	}, nil
}

// digestLiveTickets computes the identical canonical SHA-256 digest over an
// in-memory liveTicketFile slice (used by unit tests and in-memory fixtures).
func digestLiveTickets(ctx context.Context, files []liveTicketFile) (ticketDigestSummary, error) {
	if err := ctx.Err(); err != nil {
		return ticketDigestSummary{}, err
	}
	d := newDigestWriter(ticketDigestDomain)
	var totalBytes int64
	for i, f := range files {
		if i%ticketScanCtxStride == 0 {
			if err := ctx.Err(); err != nil {
				return ticketDigestSummary{}, err
			}
		}
		writeTicketDigestStringRecord(d, ticketStatusDir(f.status), f.status, f.stem+".md", f.stem, f.body)
		totalBytes += int64(len(f.body))
	}
	return ticketDigestSummary{
		digest:     finishTicketDigest(d, len(files), totalBytes),
		count:      len(files),
		totalBytes: totalBytes,
	}, nil
}

// stringInterner deduplicates repeated small strings (paths, stems, dates,
// sections, statuses) during a single corpus build and guarantees every
// interned string owns its own exact-sized backing allocation (never pinning a
// raw ticket or commit body buffer). The map is discarded when buildCorpus
// returns.
type stringInterner struct {
	m map[string]string
}

func newStringInterner() *stringInterner {
	return &stringInterner{m: make(map[string]string, 256)}
}

func (in *stringInterner) intern(s string) string {
	if s == "" {
		return ""
	}
	if v, ok := in.m[s]; ok {
		return v
	}
	c := strings.Clone(s)
	in.m[c] = c
	return c
}

func (in *stringInterner) internBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if v, ok := in.m[string(b)]; ok {
		return v
	}
	c := string(b)
	in.m[c] = c
	return c
}
