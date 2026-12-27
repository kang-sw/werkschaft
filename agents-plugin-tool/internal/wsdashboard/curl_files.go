package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsfs"
)

const (
	curlInlineCap = 256 << 10
	curlFileCap   = 100 << 20
	curlJSONCap   = 140 << 20
	// Bounds repeated placeholders and multipart overhead independently of raw inputs.
	curlPayloadCap = curlJSONCap
)

var errCurlPath = errors.New("HTTP file path is outside the session boundary or protected")

type curlFileProtection struct {
	deny *denySet
	base wsfs.FileProtection
}

func newCurlFileProtection(write bool) wsfs.FileProtection {
	var base wsfs.FileProtection = NewFileCredentialProtection()
	if write {
		base = NewModelFileWriteProtection()
	}
	return &curlFileProtection{deny: newDenySet(), base: base}
}

func (p *curlFileProtection) CheckPath(path string) error {
	if !validEntrySyntax(path) || !utf8.ValidString(path) ||
		IsSecretPathName(filepath.VolumeName(path)+string(filepath.Separator), path) || p.deny.denied(path) {
		return errCurlPath
	}
	for _, segment := range strings.Split(strings.ToLower(filepath.ToSlash(path)), "/") {
		switch segment {
		case "credentials.json", "secret-keyring.json", "http-auth.json", "http-auth.json.staged", "lan-token", "localhost-secret", "endpoint.json":
			return errCurlPath
		}
	}
	return p.base.CheckPath(path)
}

func (p *curlFileProtection) CheckOpened(file *os.File, info os.FileInfo) error {
	if p.deny.opened(info) {
		return errCurlPath
	}
	if err := p.base.CheckOpened(file, info); err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		// An arbitrary hard link may alias a secret outside known credential stores.
		linked, err := wsfs.HasMultipleLinks(file, info)
		if err != nil || linked {
			return errCurlPath
		}
	}
	return nil
}

func curlPathSyntax(path string) error {
	if strings.TrimSpace(path) == "" || !validEntrySyntax(path) || !utf8.ValidString(path) {
		return errCurlPath
	}
	for _, r := range path {
		if r < 32 || r == 127 {
			return errCurlPath
		}
	}
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return errCurlPath
		}
	}
	return nil
}

// Project full authority down to the same bounded file reach as workdir-write.
// Read grants apply only to uploads. No approval or outside-target escape is used.
func curlSessionFiles(session CurlSession, write bool, admitted *wsfs.Authority) (*wsfs.Files, error) {
	s := session.Files
	if s == nil || session.Authorize == nil || !filepath.IsAbs(s.Root) {
		return nil, errors.New("HTTP session file boundary is unavailable")
	}
	if err := session.Authorize(); err != nil {
		return nil, err
	}
	var level wsfs.Authority
	if admitted != nil {
		level = *admitted
	} else {
		level = s.AuthorityForCall()
	}
	if level != wsfs.AuthorityFull && level != wsfs.AuthorityWorkdirWrite {
		return nil, errors.New("HTTP access requires writable session authority")
	}
	root, err := filepath.EvalSymlinks(s.Root)
	if err != nil || !filepath.IsAbs(root) {
		return nil, errors.New("HTTP session worktree boundary cannot be resolved")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, errors.New("HTTP session worktree boundary is not a directory")
	}
	if s.Cwd != "" && !filepath.IsAbs(s.Cwd) {
		return nil, errors.New("HTTP session working directory is not absolute")
	}
	grants := s.CurrentGrants()
	roots := append([]string(nil), grants.WriteRoots...)
	if !write {
		roots = append(roots, grants.ReadRoots...)
	}
	for _, root := range roots {
		if !filepath.IsAbs(root) || !validEntrySyntax(root) {
			return nil, errors.New("HTTP session grant boundary is invalid")
		}
	}
	scratch := s.Scratch.WriteRoot(level)
	if s.Scratch.CacheRoot != "" || s.Scratch.RootReplyID != "" || s.Scratch.ReplyID != "" {
		if !s.Scratch.Enabled() || scratch == "" {
			return nil, errors.New("HTTP session scratch boundary is invalid")
		}
		if err := wsfs.CheckScratchBoundary(s.Scratch.CacheRoot, scratch); err != nil {
			return nil, errors.New("HTTP session scratch boundary cannot be resolved")
		}
	}
	return &wsfs.Files{
		Root: root, Cwd: s.Cwd, Authority: wsfs.AuthorityWorkdirWrite,
		ExtraWriteRoots: roots, ScratchBase: s.Scratch.CacheRoot, ScratchWriteRoot: scratch,
		Protection: func() wsfs.FileProtection { return newCurlFileProtection(write) },
	}, nil
}

func curlResolveFile(files *wsfs.Files, path string) (string, error) {
	if err := curlPathSyntax(path); err != nil {
		return "", err
	}
	// Check both spellings, so aliases cannot launder a protected name.
	if !files.LexicallyInBoundary(path) {
		return "", errCurlPath
	}
	target, class, err := files.ClassifyWrite(path)
	if err != nil || class != wsfs.WriteTargetInBoundary || !files.LexicallyInBoundary(target) {
		return "", errCurlPath
	}
	return target, nil
}

func (p *curlPayload) checkOutput(admitted *wsfs.Authority) (*wsfs.Files, error) {
	files, err := curlSessionFiles(p.session, true, admitted)
	if err != nil {
		return nil, err
	}
	if files.Root != p.root {
		return nil, errors.New("HTTP session worktree changed during transfer")
	}
	info, err := os.Stat(files.Root)
	if err != nil || !os.SameFile(info, p.rootInfo) {
		return nil, errors.New("HTTP session worktree changed during transfer")
	}
	target, err := curlResolveFile(files, p.req.OutputPath)
	if err != nil || target != p.output {
		return nil, errors.New("HTTP output target changed or is no longer authorized")
	}
	return files, nil
}

func (p *curlPayload) admitOutput() (func(), error) {
	s := p.session.Files
	release := func() {}
	var admitted *wsfs.Authority
	if s.CurrentAuthority == nil && s.PerCallAuthority != nil {
		level, unlock := s.PerCallAuthority(true)
		admitted, release = &level, unlock
	} else if s.HoldAuthority != nil {
		release = s.HoldAuthority()
	}
	_, err := p.checkOutput(admitted)
	if err != nil {
		return release, fmt.Errorf("authorize HTTP output publication: %w", err)
	}
	return release, nil
}

type curlContextReader struct {
	ctx context.Context
	in  interface{ Read([]byte) (int, error) }
}

func (r curlContextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(b)
}
