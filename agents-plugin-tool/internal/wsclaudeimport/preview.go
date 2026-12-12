package wsclaudeimport

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
)

func Preview(path string) (PreviewResult, error) {
	out := PreviewResult{FilePath: path, SessionID: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), Turns: []Turn{}}
	f, err := fsys.Open(path)
	if err != nil {
		return out, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	out.SizeBytes = st.Size()
	offset := st.Size() - PreviewTailBytes
	if offset < 0 {
		offset = 0
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return out, err
	}
	b := make([]byte, PreviewTailBytes)
	n, err := io.ReadFull(f, b)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return out, err
	}
	b = b[:n]
	out.PreviewBytes = n
	if offset > 0 {
		out.TruncatedHead = true
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return out, nil
		}
		b = b[i+1:]
	}
	for _, line := range completeLines(b) {
		r, ok := parseRecord(line)
		if !ok {
			continue
		}
		if r.SessionID != "" {
			out.SessionID = r.SessionID
		}
		if r.Text != "" {
			out.Turns = append(out.Turns, Turn{Role: r.Type, Text: truncateBytes(r.Text, 4096), Timestamp: r.Timestamp})
		}
	}
	return out, nil
}
