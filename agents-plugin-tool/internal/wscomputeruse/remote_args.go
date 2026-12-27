package wscomputeruse

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// seqFileLimit bounds one remote sequence (positional lines or -f contents).
const seqFileLimit = 256 * 1024

// remoteSpec is the fully normalized remote invocation. Only fixed tokens and
// normalized values reach the remote command line; caller sequence text
// travels exclusively in seq (uploaded as seq.txt).
type remoteSpec struct {
	standalone string   // --help* or --version; empty for a local run
	flags      []string // canonical allowlisted flags (and --delay <N>ms)
	seq        []byte   // nil when the run has no lines (--ping, --request-perms)
}

// buildRemoteSpec re-walks already validate()d args and hard-rejects anything
// the remote command line cannot carry safely. It never spawns a process.
func buildRemoteSpec(args []string, p parsedArgs, workDir string) (remoteSpec, error) {
	var spec remoteSpec
	if p.standalone {
		spec.standalone = args[0]
		return spec, nil
	}
	var lines []string
	file := ""
	destSeen, delaySeen := false, false
	seen := map[string]bool{}
	addFlag := func(flag string) {
		if !seen[flag] {
			seen[flag] = true
			spec.flags = append(spec.flags, flag)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-f", "--file":
			i++
			if file != "" {
				return spec, fmt.Errorf("remote Computer Use accepts one -f/--file")
			}
			file = args[i]
		case "--timeout":
			i++ // managed: re-emitted from the effective deadline
		case "--delay":
			i++
			if delaySeen {
				return spec, fmt.Errorf("remote Computer Use accepts one --delay")
			}
			delaySeen = true
			d, err := parseOptionDuration("--delay", args[i])
			if err != nil {
				return spec, err
			}
			spec.flags = append(spec.flags, "--delay", fmt.Sprintf("%dms", d.Milliseconds()))
		case "-k", "--keep-going":
			addFlag("--keep-going")
		case "-q", "--quiet":
			addFlag("--quiet")
		case "--jsonl", "--check", "--ir", "--cap-on-error", "--ping", "--request-perms":
			addFlag(a)
		default:
			if !destSeen {
				destSeen = true // validate() proved this is "local"
				continue
			}
			if a == "-" {
				return spec, fmt.Errorf("stdin sequences are not supported")
			}
			lines = append(lines, a)
		}
	}
	if file != "" && len(lines) > 0 {
		return spec, fmt.Errorf("-f/--file and sequence lines cannot be mixed")
	}
	switch {
	case file != "":
		data, err := readSeqFile(workDir, file)
		if err != nil {
			return spec, err
		}
		spec.seq = data
	case len(lines) > 0:
		// gotto-hando splits a newline inside one argument into several lines,
		// so newline-joined arguments are the same sequence as the argv form.
		spec.seq = []byte(strings.Join(lines, "\n") + "\n")
	}
	if len(spec.seq) > seqFileLimit {
		return spec, fmt.Errorf("remote sequence exceeds %d KiB", seqFileLimit/1024)
	}
	return spec, nil
}

// readSeqFile reads a caller -f file confined to the session work directory
// after resolving every symlink, refusing non-regular files (devices, FIFOs,
// sockets, directories) before opening and oversized contents.
func readSeqFile(workDir, name string) ([]byte, error) {
	if workDir == "" || !filepath.IsAbs(workDir) {
		return nil, fmt.Errorf("remote -f requires an absolute session work directory")
	}
	root, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		return nil, fmt.Errorf("remote -f: session work directory is unavailable")
	}
	path := name
	if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fmt.Errorf("remote -f %s: file not found", name)
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, fmt.Errorf("remote -f %s must stay inside the session work directory", name)
	}
	before, err := os.Lstat(real)
	if err != nil {
		return nil, fmt.Errorf("remote -f %s: file not found", name)
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("remote -f %s must be a regular file", name)
	}
	if before.Size() > seqFileLimit {
		return nil, fmt.Errorf("remote -f %s exceeds %d KiB", name, seqFileLimit/1024)
	}
	f, err := openSeqFile(real)
	if err != nil {
		return nil, fmt.Errorf("remote -f %s: cannot open file", name)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("remote -f %s changed while opening", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, seqFileLimit+1))
	if err != nil {
		return nil, fmt.Errorf("remote -f %s: read failed", name)
	}
	if len(data) > seqFileLimit {
		return nil, fmt.Errorf("remote -f %s exceeds %d KiB", name, seqFileLimit/1024)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("remote -f file contains NUL")
	}
	return data, nil
}
