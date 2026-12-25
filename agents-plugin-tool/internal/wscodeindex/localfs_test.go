package wscodeindex

import "testing"

func TestStoreLocalFSAcceptsTempDir(t *testing.T) {
	if err := checkLocalFS(t.TempDir()); err != nil {
		t.Fatalf("temp dir rejected: %v", err)
	}
}

func TestStoreLocalFSWindowsUNC(t *testing.T) {
	cases := map[string]bool{
		`\\server\share\cache`:       true,
		`//server/share/cache`:       true,
		`\\?\UNC\server\share\cache`: true,
		`\\?\unc\server\share`:       true,
		`\\?\C:\Users\me\cache`:      false,
		`\\.\C:\Users\me\cache`:      false,
		`C:\Users\me\cache`:          false,
		`/home/me/.cache`:            false,
	}
	for p, want := range cases {
		if got := windowsUNCPath(p); got != want {
			t.Errorf("windowsUNCPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestStoreLocalFSNetworkTables(t *testing.T) {
	for _, magic := range []uint32{0x6969, 0x517b, 0xff534d42, 0xfe534d42} {
		if linuxNetworkFSMagics[magic] == "" {
			t.Errorf("linux magic 0x%x not classified as network", magic)
		}
	}
	for _, name := range []string{"smbfs", "nfs", "afpfs", "webdav"} {
		if !darwinNetworkFSNames[name] {
			t.Errorf("darwin %s not classified as network", name)
		}
	}
	if darwinNetworkFSNames["apfs"] || linuxNetworkFSMagics[0xef53] != "" {
		t.Error("local filesystem classified as network")
	}
}
