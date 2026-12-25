// harness_versions.go keeps the harness version each backend's processes
// last reported, with the binary they ran from, for the exec cutover's
// version gate (execCutoverFor). A version stands for a binary only while
// that binary is unchanged: a downgrade, upgrade or reinstall since the
// report leaves the version unknown until a process of the new binary
// reports. A harness that opts into ExecCutoverSupport.PreLaunchVersion has
// a second source: its pre-launch probe (prelaunch_version_probe.go) fills
// a cold or changed binary's gap before its first start
// (noteIfAbsentForBinary), never replacing a record of the same binary; a
// live process report stays authoritative and overwrites it (note).
//
// Storage (ai-docs/manuals/performance.md): memory is the source of truth;
// the file is read once when the runner is made, and each change is one
// appended JSONL line, written under the store's lock so the file's order
// is the order of the changes. An unchanged report writes nothing.
package wsagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// harnessVersionsFile, under the runner's directory, is the append-only
// log of reported harness versions.
const harnessVersionsFile = "harness-versions.jsonl"

// harnessVersionsCompactAt is the line count past which loading rewrites
// the log as one line per backend.
const harnessVersionsCompactAt = 256

// harnessSeen is one reported harness version: the backend, the version,
// and the fingerprint of the binary the reporting process launched from
// (harnessBinaryOf).
type harnessSeen struct {
	Backend string `json:"backend"`
	Version string `json:"version"`
	Binary  string `json:"binary"`
}

// harnessVersions is the runner's reported-version store.
type harnessVersions struct {
	mu   sync.Mutex
	seen map[string]harnessSeen
	path string
	log  io.Writer
}

// loadHarnessVersions reads dir's log once; the last line per backend wins.
// An empty dir keeps the store in memory only.
func loadHarnessVersions(dir string, log io.Writer) *harnessVersions {
	s := &harnessVersions{seen: map[string]harnessSeen{}, log: log}
	if dir == "" {
		return s
	}
	s.path = filepath.Join(dir, harnessVersionsFile)
	f, err := os.Open(s.path)
	if err != nil {
		return s
	}
	lines := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var v harnessSeen
		// A torn last line from a crash is skipped.
		if json.Unmarshal(sc.Bytes(), &v) == nil && v.Backend != "" && v.Version != "" {
			s.seen[v.Backend] = v
		}
		lines++
	}
	f.Close()
	if lines > harnessVersionsCompactAt {
		s.compact()
	}
	return s
}

// compact rewrites the log as its current state, once, at load.
func (s *harnessVersions) compact() {
	var b strings.Builder
	for _, v := range s.seen {
		raw, _ := json.Marshal(v)
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := writeFileAtomic(s.path, []byte(b.String()), 0o600); err != nil {
		fmt.Fprintf(s.log, "agent runner: compact harness versions: %v\n", err)
	}
}

// get is backend's last reported version, zero when none is known.
func (s *harnessVersions) get(backend string) harnessSeen {
	if s == nil {
		return harnessSeen{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[backend]
}

// note keeps a process's report of backend's version, launched from
// binary, and appends it to the log when it changed anything. A report
// with no version, no known binary (a rejoined process this daemon did not
// launch) or an unresolved one is not kept. It returns the record the
// report replaced (zero when none, or when the report was not kept), read
// under the same hold of s.mu as the write.
func (s *harnessVersions) note(backend, version, binary string) (prev harnessSeen) {
	if s == nil || version == "" || binary == "" || strings.HasPrefix(binary, harnessUnresolved) {
		return harnessSeen{}
	}
	v := harnessSeen{Backend: backend, Version: version, Binary: binary}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev = s.seen[backend]
	if prev == v {
		return prev
	}
	s.seen[backend] = v
	if s.path == "" {
		return prev
	}
	raw, _ := json.Marshal(v)
	if err := appendLine(s.path, append(raw, '\n')); err != nil {
		fmt.Fprintf(s.log, "agent runner: save harness version: %v\n", err)
	}
	return prev
}

// noteIfAbsentForBinary keeps a pre-launch probe's version of backend's
// binary unless the store already holds a record of that exact binary:
// a probe never overwrites a stored version (a live process report, or a
// seeded one), only fills a cold or changed binary's gap. It reports
// whether it wrote. The same refusals as note apply (empty version or
// binary, unresolved binary). Check and write happen under one hold of
// s.mu, so a concurrent live report for the same binary is never lost.
func (s *harnessVersions) noteIfAbsentForBinary(backend, version, binary string) bool {
	if s == nil || version == "" || binary == "" || strings.HasPrefix(binary, harnessUnresolved) {
		return false
	}
	v := harnessSeen{Backend: backend, Version: version, Binary: binary}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.seen[backend]; ok && cur.Binary == binary {
		return false
	}
	s.seen[backend] = v
	if s.path == "" {
		return true
	}
	raw, _ := json.Marshal(v)
	if err := appendLine(s.path, append(raw, '\n')); err != nil {
		fmt.Fprintf(s.log, "agent runner: save harness version: %v\n", err)
	}
	return true
}

// appendLine appends line to path with one write.
func appendLine(path string, line []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// harnessUnresolved prefixes the fingerprint of a command that does not
// resolve to a file: such a fingerprint never verifies a version.
const harnessUnresolved = "unresolved:"

// harnessBinaryOf fingerprints the binary reg's backend launches: each
// file of its resolved command (the program, and on Windows the script a
// cmd shim runs) by real path, size and modification time. A backend that
// names no executable has the empty fingerprint's stand-in "-"; a command
// that does not resolve fingerprints as unresolved (harnessUnresolved),
// which the store never keeps and the cutover gate never accepts.
func harnessBinaryOf(reg BackendRegistration) string {
	return harnessBinaryOfFor(reg, nil, nil)
}

func harnessBinaryOfFor(reg BackendRegistration, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) string {
	return harnessLaunchFor(reg, lookup, resolver).binary
}

// harnessLaunch is the command a backend's start launches, as the cutover
// gate fingerprints it: the program, its shim prefix (a Windows cmd shim's
// interpreter script, a bundled runtime's entry), the binary resolution
// whose ChildEnv the launch applies, and the fingerprint (binary). prog is
// empty when binary is "-" or unresolved; a pre-launch version probe runs
// exactly this command, so it fingerprints the same files it executes.
type harnessLaunch struct {
	prog   string
	pre    []string
	res    wsexec.ResolveResult
	binary string
}

// harnessLaunchFor resolves reg's launch command the way its start does
// (harnessBinaryOfFor is its fingerprint).
func harnessLaunchFor(reg BackendRegistration, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) harnessLaunch {
	if lookup == nil {
		lookup = lookPath
	}
	lister, ok := reg.Backend.(ChoiceLister)
	if !ok {
		return harnessLaunch{binary: "-"}
	}
	if bundled, ok := lister.(bundledRuntimeLister); ok {
		host, entry, why := bundled.bundledRuntime()
		if why != "" {
			return harnessLaunch{binary: harnessUnresolved + host}
		}
		if entry != "" {
			pre := []string{entry}
			return harnessLaunch{prog: host, pre: pre, res: wsexec.ResolveResult{Path: host, Source: wsexec.BinarySourcePath}, binary: harnessBinaryFingerprint(host, pre)}
		}
	}
	exe := lister.Executable()
	if exe == "" {
		return harnessLaunch{binary: "-"}
	}
	name := exe
	for _, named := range builtinRegistrations() {
		if named.reg.Binary != nil && reg.Binary != nil && named.reg.Binary.ConfigKey == reg.Binary.ConfigKey {
			name = named.name
			break
		}
	}
	prog, pre, res, err := registeredHarnessCommandFor(exe, name, lookup, resolver)
	if err != nil {
		return harnessLaunch{binary: harnessUnresolved + exe}
	}
	// A bare name passes through harnessCommand off Windows; the launch's
	// exec.Command then finds it on PATH, and so does this.
	if !filepath.IsAbs(prog) && !strings.ContainsRune(prog, filepath.Separator) && !strings.ContainsRune(prog, '/') {
		if prog, err = lookup(prog); err != nil {
			return harnessLaunch{binary: harnessUnresolved + exe}
		}
	}
	return harnessLaunch{prog: prog, pre: pre, res: res, binary: harnessBinaryFingerprint(prog, pre)}
}

func harnessBinaryFingerprint(prog string, pre []string) string {
	parts := make([]string, 0, 1+len(pre))
	for _, p := range append([]string{prog}, pre...) {
		if !filepath.IsAbs(p) {
			continue
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			parts = append(parts, p+"|missing")
			continue
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() {
			parts = append(parts, real+"|missing")
			continue
		}
		parts = append(parts, fmt.Sprintf("%s|%d|%d", real, info.Size(), info.ModTime().UnixNano()))
	}
	if len(parts) == 0 {
		return harnessUnresolved + prog
	}
	return strings.Join(parts, ";")
}
