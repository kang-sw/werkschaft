package wsclaudeimport

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}

// atomicFile publishes a Type 5 blob only after its bytes are durable.
func atomicFile(dir, name string, write func(*os.File) error) (err error) {
	f, err := os.CreateTemp(dir, ".import-*")
	if err != nil {
		return
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = write(f); err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		return
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}
func WriteSnapshotParts(ctx context.Context, src io.ReaderAt, parts []PartRange, dir string) (names []string, err error) {
	return writeSnapshotParts(ctx, src, parts, dir, nil, nil)
}

// WriteVerifiedSnapshotParts verifies the copied prefix before publication.
func WriteVerifiedSnapshotParts(ctx context.Context, src io.ReaderAt, p Preprocessed, dir string) ([]string, error) {
	return writeSnapshotParts(ctx, src, p.Parts, dir, sha256.New(), &p.SourceSHA256)
}
func writeSnapshotParts(ctx context.Context, src io.ReaderAt, parts []PartRange, dir string, digest hash.Hash, expected *[32]byte) (names []string, err error) {
	names = []string{}
	defer func() {
		if err != nil {
			for _, n := range names {
				_ = os.Remove(filepath.Join(dir, n))
			}
			names = nil
		}
	}()
	buf := make([]byte, 1<<20)
	for i, p := range parts {
		if err = ctx.Err(); err != nil {
			return
		}
		if p.Offset < 0 || p.Length <= 0 {
			return names, fmt.Errorf("invalid snapshot range")
		}
		name := SnapshotPartName(i + 1)
		err = atomicFile(dir, name, func(f *os.File) error {
			var dst io.Writer = f
			if digest != nil {
				dst = io.MultiWriter(f, digest)
			}
			n, e := io.CopyBuffer(dst, contextReader{ctx, io.NewSectionReader(src, p.Offset, p.Length)}, buf)
			if e == nil && n != p.Length {
				e = io.ErrUnexpectedEOF
			}
			return e
		})
		if err != nil {
			return
		}
		names = append(names, name)
	}
	if expected != nil && string(digest.Sum(nil)) != string(expected[:]) {
		err = fmt.Errorf("snapshot source changed")
	}

	return
}
