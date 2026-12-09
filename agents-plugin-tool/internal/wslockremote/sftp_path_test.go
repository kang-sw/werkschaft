package wslockremote

import (
	"context"
	"strings"
	"testing"
)

func TestNormalizeSFTPRemotePath(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "windows backslash drive", in: `E:\foo\bar`, want: `/E:/foo/bar`},
		{name: "windows forward slash drive", in: `E:/foo/bar`, want: `/E:/foo/bar`},
		{name: "lowercase drive with spaces", in: `d:\Build Cache\ws-mcp.exe`, want: `/d:/Build Cache/ws-mcp.exe`},
		{name: "drive root", in: `C:\`, want: `/C:/`},
		{name: "already leading slash drive", in: `/E:/foo/bar`, want: `/E:/foo/bar`},
		{name: "already leading slash mixed slashes", in: `/E:\mixed\slash`, want: `/E:/mixed/slash`},
		{name: "already leading slash lowercase mixed", in: `/d:\a/b\c`, want: `/d:/a/b/c`},
		{name: "posix path untouched", in: `/home/builder/work`, want: `/home/builder/work`},
		{name: "posix path with backslash filename untouched", in: `/home/builder/a\b`, want: `/home/builder/a\b`},
		{name: "relative path untouched", in: `rel/path`, want: `rel/path`},
		{name: "rejects empty path", in: ``, wantErr: true},
		{name: "rejects tab", in: "E:\\foo\tbar", wantErr: true},
		{name: "rejects cr", in: "E:\\foo\rbar", wantErr: true},
		{name: "rejects lf", in: "/home/foo\nbar", wantErr: true},
		{name: "rejects nul", in: "E:/foo\x00bar", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeSFTPRemotePath(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeSFTPRemotePath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSftpQuoteRemoteAndJoin(t *testing.T) {
	q, err := sftpQuoteRemote(`E:\work\[stage]\a "file"*?.tar`)
	if err != nil {
		t.Fatalf("sftpQuoteRemote failed: %v", err)
	}
	want := `"/E:/work/\[stage\]/a \"file\"\*\?.tar"`
	if q != want {
		t.Fatalf("sftpQuoteRemote = %s, want %s", q, want)
	}

	posixQ, err := sftpQuoteRemote(`/home/u/[1]`)
	if err != nil {
		t.Fatalf("sftpQuoteRemote posix failed: %v", err)
	}
	if posixQ != `"/home/u/\[1\]"` {
		t.Fatalf("posix quote = %s", posixQ)
	}

	if _, err := sftpQuote("E:\\local\tfile"); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Fatalf("expected control character error from sftpQuote on tab, got %v", err)
	}
	if _, err := sftpQuoteRemote(`/E:\mixed\path` + "\t"); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Fatalf("expected control character error from sftpQuoteRemote on tab, got %v", err)
	}

	joinedWin, err := sftpJoinRemote(`E:\work\.ws-staging\sync-1`, "changes.tar")
	if err != nil || joinedWin != `/E:/work/.ws-staging/sync-1/changes.tar` {
		t.Fatalf("sftpJoinRemote windows = %q err=%v", joinedWin, err)
	}
	joinedMixed, err := sftpJoinRemote(`/E:\work\.ws-staging/sync-1`, "changes.tar")
	if err != nil || joinedMixed != `/E:/work/.ws-staging/sync-1/changes.tar` {
		t.Fatalf("sftpJoinRemote mixed = %q err=%v", joinedMixed, err)
	}
	joinedNorm, err := sftpJoinRemote(`/E:/work/.ws-staging/sync-1`, "0")
	if err != nil || joinedNorm != `/E:/work/.ws-staging/sync-1/0` {
		t.Fatalf("sftpJoinRemote normalized = %q err=%v", joinedNorm, err)
	}
	joinedPosix, err := sftpJoinRemote(`/tmp/.ws-staging/sync-2`, "changes.tar")
	if err != nil || joinedPosix != `/tmp/.ws-staging/sync-2/changes.tar` {
		t.Fatalf("sftpJoinRemote posix = %q err=%v", joinedPosix, err)
	}
	if _, err := sftpJoinRemote(`E:\stage`, "bad\nleaf"); err == nil {
		t.Fatal("expected control character error on leaf")
	}
	if _, err := sftpJoinRemote(`E:\stage`, "bad\tleaf"); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Fatalf("expected control character error on tab leaf, got %v", err)
	}
}

func TestSFTPUploadFileValidation(t *testing.T) {
	p := SyncPlan{Profile: Profile{Host: "host"}}
	if err := SFTPUploadFile(context.Background(), p, "", `E:\bin\tool.exe`); err == nil || !strings.Contains(err.Error(), "local path") {
		t.Fatalf("expected empty local path error, got %v", err)
	}
	if err := SFTPUploadFile(context.Background(), p, "local.exe", ""); err == nil || !strings.Contains(err.Error(), "remote path") {
		t.Fatalf("expected empty remote path error, got %v", err)
	}
}
