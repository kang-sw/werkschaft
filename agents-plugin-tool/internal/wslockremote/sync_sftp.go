package wslockremote

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// Sftp sends <=16 changed regular files totalling <=8 MiB individually.
// Initial/ephemeral syncs and larger deltas use a single streamed tar on disk
// (type-5 temporary blob). Manifests live only in bounded operation memory;
// each entry/hash is a separate <=MaxFramePayload record on an Opener channel.
const sftpSmallFiles = 16
const sftpSmallBytes = 8 << 20

type sftpSyncDriver struct{}

func (sftpSyncDriver) Name() string { return SyncDriverSftp }

func (sftpSyncDriver) Push(ctx context.Context, p SyncPlan) error {
	program, err := wsexec.LookPath("sftp", p.Env)
	if err != nil {
		return fmt.Errorf("sftp sync requires the OpenSSH sftp client on PATH: %w", err)
	}
	if err := validateExcludes(p.Excludes); err != nil {
		return err
	}
	root, err := canonicalRoot(p.LocalRoot)
	if err != nil {
		return err
	}
	policy, err := symlinkPolicy([]string{p.SymlinkPolicy})
	if err != nil {
		return err
	}
	ctx, cancel := syncContext(ctx, p)
	defer cancel()
	for _, dir := range p.Dirs {
		dir, err := ValidateSyncRoot(dir)
		if err != nil {
			return err
		}
		source, info, err := syncRootInfo(root, dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("sync path %q must be a directory", dir)
		}
		entries, err := scanTree(ctx, source, p.Excludes, true, policy)
		if err != nil {
			return err
		}
		if err := pushSftp(ctx, p, program, source, dir, entries, info, policy); err != nil {
			return fmt.Errorf("sftp sync %q: %w", dir, err)
		}
	}
	return nil
}

// Sftp accepts SSH's -o/-i options; -p becomes -P, -l user becomes -o User=
// (sftp -l means bandwidth), and -T (no tty) is SSH-only. -S honors the
// controller's chosen SSH executable, including fakes.
func sftpArgs(p SyncPlan) []string {
	args := []string{"-b", "-"}
	options := sshOptions(p.Profile)
	for i := 0; i < len(options); i++ {
		if options[i] == "-T" {
			continue
		}
		if options[i] == "-l" {
			i++
			args = append(args, "-o", "User="+options[i])
			continue
		}
		option := options[i]
		if option == "-p" {
			option = "-P"
		}
		args = append(args, option)
	}
	if p.SSHProgram != "" {
		args = append(args, "-S", p.SSHProgram)
	}
	return append(args, "--", p.Profile.Host)
}

// Batch input has its own tokenizer and local glob expansion. Quote all paths
// and escape glob metacharacters, backslashes and quotes; never embed a newline.
func sftpQuote(p string) (string, error) {
	if strings.ContainsAny(p, "\r\n\x00") {
		return "", fmt.Errorf("sftp path contains a control character")
	}
	p = filepath.ToSlash(p)
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`).Replace(p) + `"`, nil
}

func sftpPut(ctx context.Context, p SyncPlan, program, source, target string) error {
	src, err := sftpQuote(source)
	if err != nil {
		return err
	}
	dst, err := sftpQuote(target)
	if err != nil {
		return err
	}
	transfer, cancel := context.WithTimeout(ctx, transferBudget(p))
	defer cancel()
	cmd := exec.CommandContext(transfer, program, sftpArgs(p)...)
	cmd.Env = p.Env
	// A terminated client can leave SSH holding the diagnostic pipes. Bound
	// that drain too, so cancellation cannot turn into an unbounded Wait.
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader("put " + src + " " + dst + "\n")
	var output diagnosticBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	if transfer.Err() != nil {
		return fmt.Errorf("sftp transport transfer timeout/cancel: %w", transfer.Err())
	}
	if err != nil {
		return fmt.Errorf("sftp transport: %w: %s", err, output.String())
	}
	return nil
}

func pushSftp(ctx context.Context, p SyncPlan, program, root, dir string, entries []entry, info os.FileInfo, policy string) (err error) {
	ch, err := p.Transport.Open(ctx, "sftp_push", nil, dir)
	if err != nil {
		return err
	}
	defer abortOnCancel(ctx, ch)()
	defer func() {
		if err != nil {
			ch.Reset(err.Error())
		}
	}()
	rootEntry := entry{Path: dir, Type: "dir", Mode: uint32(info.Mode().Perm()), Mtime: info.ModTime().Unix()}
	if err := writeMessage(ch, syncMessage{Entry: &rootEntry, Excludes: p.Excludes}); err != nil {
		return err
	}
	header, err := readMessage(ch)
	if err != nil {
		return err
	}
	if header.Stage == "" {
		return fmt.Errorf("worker omitted sftp staging directory")
	}
	remote := make(map[string]syncMessage)
	for {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		if m.Done {
			break
		}
		if m.Entry == nil {
			return fmt.Errorf("missing remote manifest entry")
		}
		if err := validateEntry(*m.Entry); err != nil {
			return err
		}
		if _, exists := remote[m.Entry.Path]; exists || len(remote) >= maxManifestEntries {
			return fmt.Errorf("duplicate or oversized remote manifest")
		}
		remote[m.Entry.Path] = m
	}
	var needed []entry
	metadata := make(map[string]bool)
	count, size := 0, int64(0)
	for _, e := range entries {
		if err := writeMessage(ch, syncMessage{Entry: &e}); err != nil {
			return err
		}
		old, exists := remote[e.Path]
		if exists && old.Entry.Type == e.Type {
			switch e.Type {
			case "file":
				if e.Size == old.Entry.Size {
					hash, err := fileHash(ctx, root, e.Path)
					if err != nil {
						return err
					}
					if hash == old.SHA256 {
						if e.Mode == old.Entry.Mode && e.Mtime == old.Entry.Mtime {
							continue
						}
						metadata[e.Path] = true
					}
				}
			case "link":
				if e.Link == old.Entry.Link {
					continue
				}
			}
		}
		needed = append(needed, e)
		if e.Type == "file" && !metadata[e.Path] {
			count++
			size += e.Size
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	packed := len(remote) == 0 || p.SyncMode == SyncModeEphemeral || count > sftpSmallFiles || size > sftpSmallBytes
	for _, e := range needed {
		hash := ""
		if metadata[e.Path] {
			hash = "metadata"
		}
		if err := writeMessage(ch, syncMessage{Entry: &e, SHA256: hash}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true, Archive: packed}); err != nil {
		return err
	}
	if packed && len(needed) > 0 {
		f, err := os.CreateTemp("", "ws-sync-*.tar")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		writeErr := writeTar(ctx, f, root, needed, metadata, policy)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err := sftpPut(ctx, p, program, f.Name(), path.Join(header.Stage, "changes.tar")); err != nil {
			return err
		}
	} else {
		for i, e := range needed {
			if e.Type != "file" || metadata[e.Path] {
				continue
			}
			file, info, err := safeInfo(root, e.Path)
			if err != nil {
				return err
			}
			actual, err := describe(root, e.Path, info)
			if err != nil {
				return err
			}
			if actual != e {
				return fmt.Errorf("source changed during sync: %q", e.Path)
			}
			if err := sftpPut(ctx, p, program, file, path.Join(header.Stage, strconv.Itoa(i))); err != nil {
				return err
			}
		}
	}
	// This is the apply signal: no content is sent over the worker mux.
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	if err := ch.CloseWrite(); err != nil {
		return err
	}
	ack, err := readMessage(ch)
	if err != nil {
		return err
	}
	if !ack.Done {
		return fmt.Errorf("missing sftp apply acknowledgement")
	}
	_, err = io.Copy(io.Discard, ch)
	return err
}

func readSftpEntries(ch *Channel, excludes []string, policy string) ([]syncMessage, syncMessage, error) {
	var out []syncMessage
	seen := make(map[string]bool)
	for {
		m, err := readMessage(ch)
		if err != nil {
			return nil, m, err
		}
		if m.Done {
			return out, m, nil
		}
		if m.Entry == nil {
			return nil, m, fmt.Errorf("missing sftp manifest entry")
		}
		e := *m.Entry
		if err := validateEntry(e); err != nil {
			return nil, m, err
		}
		if seen[e.Path] || len(out) >= maxManifestEntries || excluded(e.Path, e.Type == "dir", excludes) {
			return nil, m, fmt.Errorf("duplicate, excluded or oversized manifest at %q", e.Path)
		}
		if e.Type == "link" && policy != SymlinkPreserve {
			return nil, m, fmt.Errorf("sftp manifest violates symlink_policy %s", policy)
		}
		seen[e.Path] = true
		out = append(out, m)
	}
}

func serveSftpPush(ctx context.Context, ch *Channel, workspace, root, dir string, excludes []string, policy string) error {
	header, err := readMessage(ch)
	if err != nil {
		return err
	}
	if header.Entry == nil || header.Entry.Path != dir || header.Entry.Type != "dir" {
		return fmt.Errorf("missing sync-directory metadata")
	}
	rootEntry := *header.Entry
	rootEntry.Path = "sync-root"
	if err := validateEntry(rootEntry); err != nil {
		return err
	}
	if err := validateExcludes(header.Excludes); err != nil {
		return err
	}
	excludes = append(append([]string{}, excludes...), header.Excludes...)
	remote, err := scanTree(ctx, root, excludes, false, policy)
	if err != nil {
		return err
	}
	staging, err := ensureDir(workspace, ".ws-staging")
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(staging, "sync-")
	if err != nil {
		return err
	}
	defer func() {
		if stage != "" {
			_ = os.RemoveAll(stage)
		}
	}() // worker-owned nonce; never follows an uploaded link
	if err := writeMessage(ch, syncMessage{Stage: filepath.ToSlash(stage)}); err != nil {
		return err
	}
	for _, e := range remote {
		hash := ""
		if e.Type == "file" {
			hash, err = fileHash(ctx, root, e.Path)
			if err != nil {
				return err
			}
		}
		if err := writeMessage(ch, syncMessage{Entry: &e, SHA256: hash}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	desired, _, err := readSftpEntries(ch, excludes, policy)
	if err != nil {
		return err
	}
	needed, end, err := readSftpEntries(ch, excludes, policy)
	if err != nil {
		return err
	}
	local := make(map[string]entry, len(desired))
	for _, m := range desired {
		local[m.Entry.Path] = *m.Entry
	}
	expected := make(map[string]entry, len(needed))
	for _, m := range needed {
		e := *m.Entry
		if want, ok := local[e.Path]; !ok || want != e {
			return fmt.Errorf("delta disagrees with manifest at %q", e.Path)
		}
		expected[e.Path] = e
	}
	apply, err := readMessage(ch)
	if err != nil {
		return err
	}
	if !apply.Done {
		return fmt.Errorf("missing sftp apply signal")
	}
	if len(needed) > 0 {
		if end.Archive {
			archive, info, err := safeInfo(stage, "changes.tar")
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("staged archive is not a regular file")
			}
			f, err := os.Open(archive)
			if err != nil {
				return err
			}
			err = applyTar(ctx, root, f, "", expected, excludes, policy)
			_ = f.Close()
			if err != nil {
				return err
			}
		} else if err := applySftpFiles(ctx, root, stage, needed, expected, excludes, policy); err != nil {
			return err
		}
	}
	// Deepest first, skipping descendants replaced by non-directories. Protected
	// children keep their parent directory alive through removeEntry.
	sort.Slice(remote, func(i, j int) bool { return len(remote[i].Path) > len(remote[j].Path) })
	for _, e := range remote {
		if _, ok := local[e.Path]; ok {
			continue
		}
		replaced := false
		for parent := path.Dir(e.Path); parent != "."; parent = path.Dir(parent) {
			if item, ok := local[parent]; ok && item.Type != "dir" {
				replaced = true
				break
			}
		}
		if !replaced {
			if err := removeEntry(root, e.Path, excludes, policy); err != nil {
				return err
			}
		}
	}
	for i := len(desired) - 1; i >= 0; i-- {
		e := *desired[i].Entry
		if e.Type == "dir" {
			target, err := checkedPath(root, e.Path, false)
			if err != nil {
				return err
			}
			if err := setMetadata(target, e.Mode, e.Mtime); err != nil {
				return err
			}
		}
	}
	if err := setMetadata(root, rootEntry.Mode, rootEntry.Mtime); err != nil {
		return err
	}
	// Cleanup precedes acknowledgement so a successful sync observes no nonce.
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	stage = ""
	return writeMessage(ch, syncMessage{Done: true})
}

// Use the archive validator for individual uploads too, via a streaming pipe.
// Staged numeric names never become destination paths; the manifest owns those.
func applySftpFiles(ctx context.Context, root, stage string, needed []syncMessage, expected map[string]entry, excludes []string, policy string) error {
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := stagedTar(ctx, w, stage, needed)
		_ = w.CloseWithError(err)
		done <- err
	}()
	err := applyTar(ctx, root, r, "", expected, excludes, policy)
	_ = r.CloseWithError(err)
	writeErr := <-done
	if err != nil {
		return err
	}
	return writeErr
}

func stagedTar(ctx context.Context, dst io.Writer, stage string, needed []syncMessage) error {
	tw := tar.NewWriter(dst)
	for i, m := range needed {
		e := *m.Entry
		h := &tar.Header{Name: e.Path, Mode: int64(e.Mode), ModTime: time.Unix(e.Mtime, 0), Size: e.Size, Format: tar.FormatPAX}
		switch e.Type {
		case "dir":
			h.Typeflag = tar.TypeDir
		case "link":
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.Link
		case "file":
			h.Typeflag = tar.TypeReg
			if m.SHA256 == "metadata" {
				h.Size = 0
				h.PAXRecords = map[string]string{metadataKey: "1"}
			}
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if e.Type == "file" && m.SHA256 != "metadata" {
			file, info, err := safeInfo(stage, strconv.Itoa(i))
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() != e.Size {
				return fmt.Errorf("invalid staged file %q", e.Path)
			}
			f, err := os.Open(file)
			if err != nil {
				return err
			}
			_, err = io.CopyN(tw, contextReader{ctx, f}, e.Size)
			_ = f.Close()
			if err != nil {
				return err
			}
		}
	}
	return tw.Close()
}
