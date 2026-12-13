package mcp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/wsbufio"
)

// fsReadTextNarrowing names fs.read's text chunking arguments for a ws/do
// fail-closed reply.
const fsReadTextNarrowing = `offset/limit (lines), or format: "json" with max_bytes for a truncated slice`

// fsRead returns the text lines of file path after skipping offset lines,
// at most limit of them, each numbered from one. Inside ws/do a
// non-positive limit reads to the end, limit is not clamped, lines are not
// cut, and a reply over the CallBudget ceiling fails closed.
func fsRead(lim fsLimits, guard *fsCacheGuard, path string, offset, limit int) (string, error) {
	if offset < 0 {
		return "", errors.New("offset must not be negative")
	}
	switch {
	case lim.inDo:
		limit = max(limit, 0) // 0: no line limit
	case limit <= 0:
		limit = fsReadDefaultLines
	case limit > fsReadMaxLines:
		limit = fsReadMaxLines
	}
	protection := newFSProtection(guard)
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory; use fs.list", path)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err = fsCheckOpened(f, protection)
	if err != nil {
		return "", err
	}
	reader := wsbufio.GetReader(io.LimitReader(f, fsReadScanBytes))
	defer wsbufio.PutReader(reader)
	head, _ := reader.Peek(fsBinarySniff)
	if fsIsBinary(head) {
		return "", errFSBinary
	}
	out := lim.reply()
	lineNo, shown, scanned := 0, 0, int64(0)
	more, cutByBudget := false, false
	cutLine := false
	const cutRemedy = `[use format: "json" with max_bytes for full lines without the 512-byte cut]` + "\n"
	for {
		line, err := reader.ReadString('\n')
		if line == "" && err != nil {
			break
		}
		scanned += int64(len(line))
		lineNo++
		if lineNo <= offset {
			continue
		}
		if shown == limit && limit > 0 {
			more = true
			break
		}
		raw := strings.TrimRight(line, "\r\n")
		text := lim.cut(raw)
		long := !lim.inDo && len(raw) > fsLineBytes
		reserve := fsTruncNote
		if cutLine || long {
			reserve += len(cutRemedy)
		}
		if !out.add(fmt.Sprintf("%d\t%s", lineNo, text), reserve) {
			if lim.inDo {
				return "", lim.budget.Exceeded("fs.read", -1, fsReadTextNarrowing)
			}
			more, cutByBudget = true, true
			break
		}
		cutLine = cutLine || long
		shown++
		if err != nil {
			break
		}
	}
	scanCapped := scanned >= fsReadScanBytes && info.Size() > fsReadScanBytes
	switch {
	case shown == 0 && lineNo <= offset && !scanCapped:
		return fmt.Sprintf("(no lines after offset %d; the file has %d lines)\n", offset, lineNo), nil
	case cutByBudget:
		fmt.Fprintf(&out.b, "[truncated at the %d-byte reply budget after line %d; continue with offset=%d]\n", fsResultBudget, offset+shown, offset+shown)
	case more:
		fmt.Fprintf(&out.b, "[more lines follow line %d; continue with offset=%d]\n", offset+shown, offset+shown)
	case scanCapped:
		fmt.Fprintf(&out.b, "[stopped after reading %s of the file; lines beyond it are not reachable with fs.read]\n", fsSize(fsReadScanBytes))
	}
	if cutLine {
		out.b.WriteString(cutRemedy)
	}
	return lim.fit("fs.read", out.b.String(), fsReadTextNarrowing)
}

// fsSize names a byte count for a reply.
func fsSize(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}
