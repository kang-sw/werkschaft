package wscodeindex

import (
	"errors"
	"fmt"
	"strings"
)

// errNetworkFS refuses a code index directory on a network filesystem. SQLite
// WAL needs shared memory and POSIX/Win32 locks that SMB, NFS and similar
// filesystems do not provide reliably.
var errNetworkFS = errors.New("code index directory is on a network filesystem")

// checkLocalFS rejects dir when it lives on a network filesystem. dir must
// exist. Platforms without a probe accept every directory.
func checkLocalFS(dir string) error {
	remote, kind, err := isNetworkFS(dir)
	if err != nil {
		return fmt.Errorf("wscodeindex: probe filesystem of %s: %w", dir, err)
	}
	if remote {
		return fmt.Errorf("wscodeindex: %s (%s): %w", dir, kind, errNetworkFS)
	}
	return nil
}

// darwinNetworkFSNames lists macOS statfs f_fstypename values of network
// filesystems, checked in addition to a missing MNT_LOCAL flag.
var darwinNetworkFSNames = map[string]bool{
	"smbfs": true, "nfs": true, "afpfs": true, "webdav": true, "cifs": true, "ftp": true,
}

// linuxNetworkFSMagics maps Linux statfs f_type magic numbers of network and
// cluster filesystems to their names.
var linuxNetworkFSMagics = map[uint32]string{
	0x00006969: "nfs",
	0x0000517b: "smb",
	0xff534d42: "cifs",
	0xfe534d42: "smb2",
	0x73757245: "coda",
	0x5346414f: "afs",
	0x01021997: "9p",
	0x00c36400: "ceph",
	0x0bd00bd0: "lustre",
	0x01161970: "gfs2",
	0x7461636f: "ocfs2",
	0x47504653: "gpfs",
}

// windowsUNCPath reports whether p names a UNC share, in plain (\\host\share)
// or extended-length (\\?\UNC\host\share) form, with either slash style.
// Extended-length drive paths (\\?\C:\x) and device paths are not UNC.
func windowsUNCPath(p string) bool {
	p = strings.ReplaceAll(p, "/", `\`)
	if !strings.HasPrefix(p, `\\`) {
		return false
	}
	rest := p[2:]
	if strings.HasPrefix(rest, `?\`) || strings.HasPrefix(rest, `.\`) {
		return strings.HasPrefix(strings.ToUpper(rest[2:]), `UNC\`)
	}
	return true
}
