// Package wsbufio reuses fixed-size buffered readers for file and stream scans.
package wsbufio

import (
	"bufio"
	"io"
	"sync"
)

var readers = sync.Pool{
	New: func() any { return bufio.NewReaderSize(nil, 64<<10) },
}

// GetReader returns a 64 KiB reader reset to r. The caller must return it with
// PutReader after consuming any slices borrowed from the reader.
func GetReader(r io.Reader) *bufio.Reader {
	reader := readers.Get().(*bufio.Reader)
	reader.Reset(r)
	return reader
}

// PutReader releases reader and its source reference. Neither reader nor its
// borrowed slices may be used after this call.
func PutReader(reader *bufio.Reader) {
	reader.Reset(nil)
	readers.Put(reader)
}
