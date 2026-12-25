package wscomputeruse

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// remoteTransport is the remote filesystem and SSH client seam. Production
// uses OpenSSH ssh plus the wslockremote batch-sftp helpers; tests inject a
// fake so no real connection is ever opened.
type remoteTransport interface {
	sshProgram() (string, error)
	// ensureParent verifies (or creates) the call-dir parent; it must succeed
	// before a call dir is generated, created, removed, or swept.
	ensureParent(ctx context.Context, plan wslockremote.SyncPlan) error
	createDir(ctx context.Context, plan wslockremote.SyncPlan, dir string) error
	upload(ctx context.Context, plan wslockremote.SyncPlan, localPath, remotePath string) error
	download(ctx context.Context, plan wslockremote.SyncPlan, dir, localDir string) error
	remove(ctx context.Context, plan wslockremote.SyncPlan, dir string) error
	sweep(ctx context.Context, plan wslockremote.SyncPlan, before time.Time) error
}

type openSSHTransport struct{}

// sshProgram prefers the inbox Windows OpenSSH client, matching the sftp
// client resolver, and otherwise looks up ssh on PATH. It never looks up or
// probes a local gotto-hando.
func (openSSHTransport) sshProgram() (string, error) {
	if runtime.GOOS == "windows" {
		if root := os.Getenv("SystemRoot"); root != "" {
			p := filepath.Join(root, "System32", "OpenSSH", "ssh.exe")
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
				return p, nil
			}
		}
	}
	p, err := exec.LookPath("ssh")
	if err != nil {
		return "", errors.New("remote Computer Use requires the OpenSSH ssh client on PATH")
	}
	return p, nil
}

func (openSSHTransport) ensureParent(ctx context.Context, plan wslockremote.SyncPlan) error {
	return wslockremote.SFTPEnsureCallDirParent(ctx, plan)
}

func (openSSHTransport) createDir(ctx context.Context, plan wslockremote.SyncPlan, dir string) error {
	return wslockremote.SFTPCreateCallDir(ctx, plan, dir)
}

func (openSSHTransport) upload(ctx context.Context, plan wslockremote.SyncPlan, localPath, remotePath string) error {
	return wslockremote.SFTPUploadFile(ctx, plan, localPath, remotePath)
}

func (openSSHTransport) download(ctx context.Context, plan wslockremote.SyncPlan, dir, localDir string) error {
	return wslockremote.SFTPDownloadCaptures(ctx, plan, dir, localDir)
}

func (openSSHTransport) remove(ctx context.Context, plan wslockremote.SyncPlan, dir string) error {
	return wslockremote.SFTPRemoveCallDir(ctx, plan, dir)
}

func (openSSHTransport) sweep(ctx context.Context, plan wslockremote.SyncPlan, before time.Time) error {
	return wslockremote.SFTPSweepCallDirs(ctx, plan, before)
}

func (m *Manager) transportOrDefault() remoteTransport {
	if m.transport != nil {
		return m.transport
	}
	return openSSHTransport{}
}
