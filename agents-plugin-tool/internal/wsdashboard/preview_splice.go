package wsdashboard

import (
	"bytes"
	"fmt"
	"io"
)

// previewSplice streams the already-open file around a fixed-size script insert.
// Its virtual offsets also let ServeContent handle byte ranges without buffering.
type previewSplice struct {
	file             io.ReadSeeker
	insert           []byte
	split, size, pos int64
}

func (s *previewSplice) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += s.pos
	case io.SeekEnd:
		offset += s.size + int64(len(s.insert))
	default:
		return 0, fmt.Errorf("invalid seek origin")
	}
	if offset < 0 {
		return 0, fmt.Errorf("negative seek offset")
	}
	s.pos = offset
	return offset, nil
}

func (s *previewSplice) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	end := s.size + int64(len(s.insert))
	if s.pos >= end {
		return 0, io.EOF
	}
	var n int
	var err error
	if s.pos >= s.split && s.pos < s.split+int64(len(s.insert)) {
		n = copy(p, s.insert[s.pos-s.split:])
	} else {
		offset, limit := s.pos, s.split-s.pos
		if s.pos >= s.split {
			offset -= int64(len(s.insert))
			limit = end - s.pos
		}
		if int64(len(p)) > limit {
			p = p[:limit]
		}
		if _, err = s.file.Seek(offset, io.SeekStart); err != nil {
			return 0, err
		}
		n, err = s.file.Read(p)
	}
	s.pos += int64(n)
	return n, err
}

// Only the head and tail are inspected: large embedded images stay on disk.
// This binary sniff deliberately does not promise whole-file UTF-8 validation.
func spliceLargePreviewHTML(f io.ReadSeeker, size int64) (io.ReadSeeker, error) {
	head := make([]byte, min(size, 4096))
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(f, head); err != nil {
		return nil, err
	}
	tail := make([]byte, min(size, 65536))
	if _, err := f.Seek(size-int64(len(tail)), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(f, tail); err != nil {
		return nil, err
	}
	if bytes.IndexByte(head, 0) >= 0 || bytes.IndexByte(tail, 0) >= 0 {
		_, err := f.Seek(0, io.SeekStart)
		return f, err
	}
	idx := lastASCIIFoldIndex(tail, "</body>")
	if idx < 0 {
		idx = lastASCIIFoldIndex(tail, "</html>")
	}
	if idx < 0 {
		idx = len(tail)
	}
	return &previewSplice{file: f, insert: []byte(previewLineageBridgeScript() + previewZoomBridgeScript), split: size - int64(len(tail)) + int64(idx), size: size}, nil
}
