package wsclaudeimport

import (
	"io"
	"os"
	"path/filepath"
)

type sourceFile interface {
	io.Reader
	io.Seeker
	io.Closer
	Stat() (os.FileInfo, error)
}
type fileSystem interface {
	Open(string) (sourceFile, error)
	ReadDir(string) ([]os.DirEntry, error)
	Stat(string) (os.FileInfo, error)
	Lstat(string) (os.FileInfo, error)
	EvalSymlinks(string) (string, error)
}
type osFS struct{}

func (osFS) Open(p string) (sourceFile, error)       { return os.Open(p) }
func (osFS) ReadDir(p string) ([]os.DirEntry, error) { return os.ReadDir(p) }
func (osFS) Stat(p string) (os.FileInfo, error)      { return os.Stat(p) }
func (osFS) Lstat(p string) (os.FileInfo, error)     { return os.Lstat(p) }
func (osFS) EvalSymlinks(p string) (string, error)   { return filepath.EvalSymlinks(p) }

// fsys makes all source I/O observable without changing production callers.
var fsys fileSystem = osFS{}
