package wsdashboard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func curlFixture(t *testing.T) (CurlSession, string) {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	home := filepath.Join(base, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	sandboxHome(t, home)
	t.Setenv(wsstate.EnvCacheHome, filepath.Join(base, "cache"))
	root := filepath.Join(base, "project")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return CurlSession{
		Files:          &wsfs.FileWriteSession{Root: root, Authority: wsfs.AuthorityWorkdirWrite},
		Authorize:      func() error { return nil },
		ManagedAllowed: func() bool { return true },
	}, root
}

func curlPut(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func curlInt64(v int64) *int64 { return &v }

// curlRawUploads sends path as is: whole, and as an empty slice, which must
// pass the same checks although it reads nothing.
func curlRawUploads(path string) []CurlRequest {
	return []CurlRequest{
		{Files: []CurlFile{{Path: path, As: "raw"}}},
		{Files: []CurlFile{{Path: path, As: "raw", Length: curlInt64(0)}}},
	}
}

// curlSparse makes a size-byte file of zeros with marks written at offsets.
func curlSparse(t *testing.T, path string, size int64, marks map[int64]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	for at, mark := range marks {
		if _, err := file.WriteAt([]byte(mark), at); err != nil {
			t.Fatal(err)
		}
	}
}

func curlSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) { // ERROR_PRIVILEGE_NOT_HELD
			t.Skipf("symbolic links need Developer Mode or the privilege: %v", err)
		}
		t.Fatal(err)
	}
}

func curlPrepare(t *testing.T, session CurlSession, req CurlRequest) *curlPayload {
	t.Helper()
	p, err := prepareCurlPayload(context.Background(), session, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p
}

func curlReceive(p *curlPayload, status int, contentType string, reader io.Reader, secret string) (CurlResponse, error) {
	header := http.Header{"Content-Type": []string{contentType}}
	resp := &http.Response{StatusCode: status, Body: io.NopCloser(reader), Header: header}
	defer resp.Body.Close()
	out := CurlResponse{Status: status, StatusText: http.StatusText(status), Headers: map[string]string{"Content-Type": contentType}}
	err := p.receive(context.Background(), resp, &out, nil, secret)
	return out, err
}

func TestCurlBoundFilelessPreflight(t *testing.T) {
	session, _ := curlFixture(t)
	for _, mode := range []string{"nil-files", "no-root", "relative-root", "missing-root", "nil-authorizer", "revoked", "read-only", "missing-cwd"} {
		t.Run(mode, func(t *testing.T) {
			s := session
			copyFiles := *session.Files
			s.Files = &copyFiles
			switch mode {
			case "nil-files":
				s.Files = nil
			case "no-root":
				s.Files.Root = ""
			case "relative-root":
				s.Files.Root = "relative"
			case "missing-root":
				s.Files.Root = filepath.Join(session.Files.Root, "absent")
			case "nil-authorizer":
				s.Authorize = nil
			case "revoked":
				s.Authorize = func() error { return errors.New("revoked") }
			case "read-only":
				s.Files.Authority = wsfs.AuthorityReadOnly
			case "missing-cwd":
				s.Files.Cwd = "relative"
			}
			if _, err := prepareCurlPayload(context.Background(), s, CurlRequest{}); err == nil {
				t.Fatal("invalid fileless boundary admitted")
			}
		})
	}
}

func TestCurlFileBoundaries(t *testing.T) {
	session, root := curlFixture(t)
	curlPut(t, filepath.Join(root, "ordinary"), "inside")
	for _, name := range []string{"credentials.json", "secret-keyring.json", "auth/SECRET-KEYRING.JSON", "http-auth.json", "http-auth.json.staged", "auth/HTTP-AUTH.JSON", "lan-token", "localhost-secret", "endpoint.json", ".env.local", ".ssh/id", "a/../ordinary"} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(name, "..") {
				curlPut(t, filepath.Join(root, name), "secret")
			}
			for _, req := range append(curlRawUploads(name),
				CurlRequest{Body: "@file", Files: []CurlFile{{Path: name, As: "base64", Placeholder: "@file"}}},
				CurlRequest{OutputPath: name},
			) {
				if _, err := prepareCurlPayload(context.Background(), session, req); err == nil {
					t.Fatalf("protected path admitted: %s", name)
				}
			}
		})
	}
	t.Run("full-authority-outside", func(t *testing.T) {
		s, subRoot := curlFixture(t)
		s.Files.Authority = wsfs.AuthorityFull
		subOutside := filepath.Join(filepath.Dir(subRoot), "outside")
		curlPut(t, subOutside, "outside")
		for _, req := range append(curlRawUploads(subOutside),
			CurlRequest{OutputPath: subOutside},
			CurlRequest{Body: "@file", Files: []CurlFile{{Path: subOutside, As: "base64", Placeholder: "@file"}}},
		) {
			if _, err := prepareCurlPayload(context.Background(), s, req); err == nil {
				t.Fatal("full authority escaped the HTTP file boundary")
			}
		}
	})
	t.Run("outside-symlink", func(t *testing.T) {
		s, subRoot := curlFixture(t)
		s.Files.Authority = wsfs.AuthorityFull
		subOutside := filepath.Join(filepath.Dir(subRoot), "outside")
		curlPut(t, subOutside, "outside")
		link := filepath.Join(subRoot, "alias")
		curlSymlink(t, subOutside, link)
		t.Cleanup(func() { _ = os.Remove(link) })
		for _, req := range append(curlRawUploads(link), CurlRequest{OutputPath: link}) {
			if _, err := prepareCurlPayload(context.Background(), s, req); err == nil {
				t.Fatal("outside symlink admitted")
			}
		}
	})
	t.Run("hardlink", func(t *testing.T) {
		s, subRoot := curlFixture(t)
		s.Files.Authority = wsfs.AuthorityFull
		creds := filepath.Join(subRoot, "credentials.json")
		curlPut(t, creds, "secret")
		hardlink := filepath.Join(subRoot, "hardlink")
		if err := os.Link(creds, hardlink); err != nil {
			t.Fatal(err)
		}
		for _, req := range append(curlRawUploads(hardlink),
			CurlRequest{OutputPath: hardlink},
			CurlRequest{Body: "@file", Files: []CurlFile{{Path: hardlink, As: "base64", Placeholder: "@file"}}},
		) {
			if _, err := prepareCurlPayload(context.Background(), s, req); err == nil {
				t.Fatal("credential hardlink admitted")
			}
		}
	})
}

func TestCurlFileGrantsAndScratch(t *testing.T) {
	session, root := curlFixture(t)
	readRoot := filepath.Join(filepath.Dir(root), "read")
	writeRoot := filepath.Join(filepath.Dir(root), "write")
	curlPut(t, filepath.Join(readRoot, "input"), "read")
	curlPut(t, filepath.Join(writeRoot, "input"), "write")
	session.Files.Grants = func() wsfs.CapabilityGrants {
		return wsfs.CapabilityGrants{ReadRoots: []string{readRoot}, WriteRoots: []string{writeRoot}}
	}
	for _, path := range []string{filepath.Join(readRoot, "input"), filepath.Join(writeRoot, "input")} {
		p := curlPrepare(t, session, CurlRequest{Body: "@file", Files: []CurlFile{{Path: path, As: "base64", Placeholder: "@file"}}})
		if p.size == 0 {
			t.Fatal("granted upload is empty")
		}
		for i, req := range curlRawUploads(path) {
			if p := curlPrepare(t, session, req); (p.size == 0) != (i == 1) {
				t.Fatalf("granted raw upload %d has %d bytes", i, p.size)
			}
		}
	}
	if _, err := prepareCurlPayload(context.Background(), session, CurlRequest{OutputPath: filepath.Join(readRoot, "out")}); err == nil {
		t.Fatal("read grant admitted output")
	}
	curlPrepare(t, session, CurlRequest{OutputPath: filepath.Join(writeRoot, "out")})
	session.Files.Scratch = wsfs.ScratchBinding{CacheRoot: filepath.Join(filepath.Dir(root), "scratch-cache"), RootReplyID: "root", ReplyID: "child"}
	scratch := session.Files.Scratch.SessionDir()
	curlPut(t, filepath.Join(scratch, "input"), "scratch")
	curlPrepare(t, session, CurlRequest{Body: "@file", Files: []CurlFile{{Path: filepath.Join(scratch, "input"), As: "base64", Placeholder: "@file"}}})
	curlPrepare(t, session, CurlRequest{OutputPath: filepath.Join(scratch, "out")})
	sibling := filepath.Join(filepath.Dir(scratch), "sibling", "out")
	if _, err := prepareCurlPayload(context.Background(), session, CurlRequest{OutputPath: sibling}); err == nil {
		t.Fatal("sibling scratch admitted")
	}
	t.Run("scratch-boundary-symlink", func(t *testing.T) {
		// A scratch boundary alias must not redefine the admitted path.
		s, subRoot := curlFixture(t)
		s.Files.Scratch = wsfs.ScratchBinding{
			CacheRoot:   filepath.Join(filepath.Dir(subRoot), "scratch-cache"),
			RootReplyID: "root",
			ReplyID:     "child",
		}
		subScratch := s.Files.Scratch.SessionDir()
		curlPut(t, filepath.Join(subScratch, "input"), "scratch")
		saved := subScratch + "-saved"
		if err := os.Rename(subScratch, saved); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Remove(subScratch)
			_ = os.Rename(saved, subScratch)
		})
		curlSymlink(t, saved, subScratch)
		if _, err := prepareCurlPayload(context.Background(), s, CurlRequest{}); err == nil {
			t.Fatal("scratch boundary symlink admitted")
		}
	})
}

func TestCurlFileOpenedProtection(t *testing.T) {
	session, root := curlFixture(t)
	path := filepath.Join(root, "ordinary")
	curlPut(t, path, "secret")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	alias := filepath.Join(root, "endpoint.json")
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	files, err := curlSessionFiles(session, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Protection().CheckOpened(file, info); err == nil {
		t.Fatal("actual credential-alias handle admitted")
	}
}
