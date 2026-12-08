//go:build linux

package wslock

import (
	"testing"
)

func TestLinuxGateScansIsOne(t *testing.T) {
	if got := gateScans(); got != 1 {
		t.Fatalf("gateScans() = %d, want 1 on linux", got)
	}
}

func TestLinuxFSGuardMatrix(t *testing.T) {
	accepted := []struct {
		name  string
		magic uint32
		path  string
	}{
		{"ext4", linuxMagicExtFS, "/home/alice/.ws/locks"},
		{"xfs", linuxMagicXFS, "/home/alice/.ws/locks"},
		{"btrfs", linuxMagicBtrfs, "/home/alice/.ws/locks"},
		{"tmpfs", linuxMagicTmpfs, "/tmp/locks"},
		{"ramfs", linuxMagicRamfs, "/tmp/locks"},
		{"zfs", linuxMagicZFS, "/home/alice/.ws/locks"},
		{"f2fs", linuxMagicF2FS, "/home/alice/.ws/locks"},
		{"bcachefs", linuxMagicBcachefs, "/home/alice/.ws/locks"},
		{"overlayfs", linuxMagicOverlayFS, "/tmp/locks"},
	}
	for _, tc := range accepted {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			if err := validateLinuxFS(tc.magic, tc.path); err != nil {
				t.Fatalf("rejected %s: %v", tc.name, err)
			}
		})
	}

	rejected := []struct {
		name  string
		magic uint32
		path  string
	}{
		{"nfs", 0x00006969, "/mnt/nfs/locks"},
		{"smb", 0x0000517B, "/mnt/smb/locks"},
		{"smb2", 0xFE534D42, "/mnt/smb2/locks"},
		{"cifs", 0xFF534D42, "/mnt/cifs/locks"},
		{"9p-wsl", 0x01021997, "/mnt/c/Users/alice/locks"},
		{"fuse-virtiofs", 0x65735546, "/mnt/fuse/locks"},
		{"afs", 0x5346414F, "/afs/cell/locks"},
		{"ceph", 0x00C36400, "/mnt/ceph/locks"},
		{"vboxsf", 0x786F4256, "/media/sf_share/locks"},
		{"vmhgfs", 0xBACBACBC, "/mnt/hgfs/locks"},
		{"msdos", 0x00004D44, "/media/usb/locks"},
		{"exfat", 0x2011BAB0, "/media/usb/locks"},
		{"ext4-onedrive", linuxMagicExtFS, "/home/alice/OneDrive/locks"},
	}
	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if err := validateLinuxFS(tc.magic, tc.path); err == nil {
				t.Fatalf("accepted rejected case %s", tc.name)
			}
		})
	}
}

func TestLinuxParseProcStat(t *testing.T) {
	// Comm contains spaces and nested parentheses; field 22 (starttime) is 987654321.
	sample := []byte("4242 (my (weird) proc) S 1 4245 4242 0 -1 4194304 10 0 0 0 0 0 0 0 20 0 1 0 987654321 12345 100\n")
	st, err := parseLinuxProcStat(sample)
	if err != nil {
		t.Fatal(err)
	}
	if st.state != 'S' || st.pgrp != 4245 || st.sid != 4242 || st.threads != 1 || st.start != 987654321 || st.isDead() {
		t.Fatalf("unexpected stat: %+v", st)
	}

	zombie := []byte("4242 (defunct) Z 1 4242 4242 0 -1 4194304 10 0 0 0 0 0 0 0 20 0 1 0 987654321 0 0\n")
	zst, err := parseLinuxProcStat(zombie)
	if err != nil {
		t.Fatal(err)
	}
	if !zst.isDead() {
		t.Fatalf("expected zombie state to report isDead(): %+v", zst)
	}

	zombieWithLiveThreads := []byte("4242 (defunct) Z 1 4242 4242 0 -1 4194304 10 0 0 0 0 0 0 0 20 0 3 0 987654321 0 0\n")
	mtst, err := parseLinuxProcStat(zombieWithLiveThreads)
	if err != nil {
		t.Fatal(err)
	}
	if mtst.threads != 3 || mtst.isDead() {
		t.Fatalf("expected zombie leader with live threads to stay alive: %+v", mtst)
	}
}

func TestNiceLinuxRawPriorityConversion(t *testing.T) {
	for _, tc := range []struct {
		raw, want int
	}{
		{40, -20},
		{20, 0},
		{10, 10},
		{1, 19},
	} {
		if got := linuxRawPriorityToNice(tc.raw); got != tc.want {
			t.Fatalf("linuxRawPriorityToNice(%d) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestLinuxFenceWaitsForThreadGroupEmpty(t *testing.T) {
	for i := 0; i < 20; i++ {
		s := startSupervisor(t)
		peer, err := openDomain(s.domain.Identity())
		if err != nil {
			t.Fatalf("iter %d openDomain: %v", i, err)
		}
		if err := peer.Fence(testContext(t)); err != nil {
			_ = peer.Close()
			t.Fatalf("iter %d peer.Fence: %v", i, err)
		}
		_ = peer.Close()
		empty, err := s.domain.Empty()
		if err != nil || !empty {
			t.Fatalf("iter %d fenced domain not empty: empty=%v err=%v", i, empty, err)
		}
	}
}
