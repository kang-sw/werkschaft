package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
)

// Separate sites let diagnostics distinguish retention I/O from ReadPage I/O.

type retentionReader struct{ file *os.File }

func (r retentionReader) Read(p []byte) (int, error) {
	wsstate.CountFileIO("read")
	return r.file.Read(p)
}

type recoveryReader struct{ file *os.File }

func (r recoveryReader) Read(p []byte) (int, error) {
	wsstate.CountFileIO("read")
	return r.file.Read(p)
}

type pageInspectReader struct{ file *os.File }

func (r pageInspectReader) Read(p []byte) (int, error) {
	wsstate.CountFileIO("read")
	return r.file.Read(p)
}

type pageDecodeReader struct{ file *os.File }

func (r pageDecodeReader) Read(p []byte) (int, error) {
	wsstate.CountFileIO("read")
	return r.file.Read(p)
}
