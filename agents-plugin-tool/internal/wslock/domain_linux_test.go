//go:build linux

package wslock

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// ordinaryChildIdentity builds the Identity of an ordinary Linux child
// started directly with prepareSessionCmd+Start (no domain waiter): boot
// identity from bootIdentity and start time from linuxReadProcStat.
func ordinaryChildIdentity(pid int, domainID string) (Identity, error) {
	boot, ns, err := bootIdentity()
	if err != nil {
		return Identity{}, err
	}
	st, err := linuxReadProcStat(pid)
	if err != nil {
		return Identity{}, err
	}
	return Identity{PID: pid, Start: st.start, Boot: boot, Namespace: ns, Domain: domainID}, nil
}

// ordinaryChildIsZombie reports whether pid is an actual unreaped zombie.
func ordinaryChildIsZombie(pid int) (bool, string) {
	st, err := linuxReadProcStat(pid)
	if err != nil {
		return false, fmt.Sprintf("linuxReadProcStat(%d): %v", pid, err)
	}
	return st.state == 'Z' || st.state == 'X' || st.state == 'x', fmt.Sprintf("state=%c threads=%d", st.state, st.threads)
}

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

func fakeLinuxScanner(t *testing.T) linuxScanner {
	t.Helper()
	return linuxScanner{
		list:   func(visit func(string) error) error { return visit("20") },
		getsid: func(int) (int, error) { return 9, nil },
		stat: func(pid int) (linuxProcStat, error) {
			if pid == 10 {
				return linuxProcStat{}, os.ErrNotExist
			}
			t.Fatalf("unexpected stat(%d)", pid)
			return linuxProcStat{}, nil
		},
		owner:   func(string) (uint32, error) { t.Fatal("unexpected owner lookup"); return 0, nil },
		backoff: func(context.Context, int) error { return nil }, now: time.Now,
	}
}

func TestLinuxNonmemberChurnCache(t *testing.T) {
	for _, mode := range []string{"exit", "reuse", "member", "second-pass"} {
		t.Run(mode, func(t *testing.T) {
			scan := fakeLinuxScanner(t)
			calls, stats := 0, 0
			scan.getsid = func(int) (int, error) {
				calls++
				if mode == "exit" && calls > 1 {
					return 0, unix.ESRCH
				}
				if mode == "member" && calls == 2 {
					return 10, nil
				}
				if mode == "second-pass" && calls == 2 {
					return 10, nil
				}
				return 9, nil
			}
			scan.stat = func(pid int) (linuxProcStat, error) {
				if pid == 10 {
					return linuxProcStat{}, os.ErrNotExist
				}
				stats++
				return linuxProcStat{sid: 10, pgrp: 10, start: 2, state: 'S'}, nil
			}
			w := &unixProofWindow{}
			members, err := linuxSessionMembersWith(context.Background(), 10, 1, true, w, scan)
			wantMember := mode == "member" || mode == "second-pass"
			if err != nil || (len(members) > 0) != wantMember || w.memberSeen != wantMember || calls != 2 {
				t.Fatalf("members=%v err=%v evidence=%+v calls=%d", members, err, w, calls)
			}
			if !wantMember && stats != 0 {
				t.Fatalf("nonmember stat reads=%d", stats)
			}
		})
	}
}

func TestLinuxUnclassifiedChurnAndBackoff(t *testing.T) {
	scan := fakeLinuxScanner(t)
	calls, pauses := 0, 0
	scan.getsid = func(int) (int, error) { calls++; return 0, unix.ESRCH }
	scan.backoff = func(_ context.Context, attempt int) error {
		if attempt != pauses {
			t.Fatalf("attempt=%d pauses=%d", attempt, pauses)
		}
		pauses++
		return nil
	}
	w := &unixProofWindow{}
	_, err := linuxSessionMembersWith(context.Background(), 10, 1, true, w, scan)
	if err != errUnstableSnapshot || w.memberSeen || calls != linuxMaxEmptySnapshotRetries || pauses != calls-1 || w.attempts != calls {
		t.Fatalf("err=%v evidence=%+v calls=%d pauses=%d", err, w, calls, pauses)
	}
}

func TestLinuxSnapshotBackoffCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scan := fakeLinuxScanner(t)
	scan.getsid = func(int) (int, error) { return 0, unix.ESRCH }
	scan.backoff = func(got context.Context, attempt int) error {
		if got != ctx || attempt != 0 {
			t.Fatal("lost context/attempt")
		}
		cancel()
		return unixFenceBackoff(got, attempt)
	}
	_, err := linuxSessionMembersWith(ctx, 10, 1, true, &unixProofWindow{}, scan)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLinuxSnapshotDrainBudget(t *testing.T) {
	// The context deadline and scanner clock share a synthetic epoch; no timer runs.
	now := time.Unix(100, 0)
	ctx := proofDeadlineContext{Context: context.Background(), end: now.Add(3 * time.Second)}
	scan := fakeLinuxScanner(t)
	scan.getsid = func(int) (int, error) { now = now.Add(700 * time.Millisecond); return 0, unix.ESRCH }
	scan.now = func() time.Time { return now }
	scan.backoff = func(_ context.Context, attempt int) error { now = now.Add(unixFenceDelay(attempt)); return nil }
	d := &linuxDomain{dead: true, pidfd: -1}
	d.scan = func(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
		return linuxSessionMembersWith(ctx, 10, 1, true, w, scan)
	}
	err := d.Fence(ctx)
	var churn *ProofChurnError
	if !errors.As(err, &churn) || churn.Attempts != 4 || !now.Before(ctx.end) || ctx.Err() != nil {
		t.Fatalf("err=%v now=%v", err, now)
	}
}

func TestLinuxCacheAcrossRetryAndReusedMemberVanish(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		t.Run(map[bool]string{false: "classified-exit", true: "reuse-then-vanish"}[reuse], func(t *testing.T) {
			scan := fakeLinuxScanner(t)
			passes, pauses := 0, 0
			scan.list = func(visit func(string) error) error {
				passes++
				if passes == 1 {
					if err := visit("20"); err != nil {
						return err
					}
					return visit("30")
				}
				return visit("20")
			}
			scan.getsid = func(pid int) (int, error) {
				if pid == 30 {
					return 0, unix.ESRCH
				}
				if passes == 1 {
					return 9, nil
				}
				if reuse && passes == 2 {
					return 10, nil
				}
				return 0, unix.ESRCH
			}
			scan.stat = func(int) (linuxProcStat, error) { return linuxProcStat{}, os.ErrNotExist }
			scan.backoff = func(context.Context, int) error { pauses++; return nil }
			w := &unixProofWindow{}
			_, err := linuxSessionMembersWith(context.Background(), 10, 1, true, w, scan)
			if reuse {
				if err != errUnstableSnapshot || !w.memberSeen {
					t.Fatalf("err=%v w=%+v", err, w)
				}
			} else if err != nil || passes != 3 || pauses != 1 || w.memberSeen {
				t.Fatalf("err=%v passes=%d pauses=%d w=%+v", err, passes, pauses, w)
			}
		})
	}
}

func TestLinuxFinalWindowMemberEvidence(t *testing.T) {
	for _, mode := range []string{"zombie", "vanished", "reused"} {
		t.Run(mode, func(t *testing.T) {
			scan := fakeLinuxScanner(t)
			passes := 0
			scan.list = func(visit func(string) error) error {
				passes++
				if err := visit("20"); err != nil {
					return err
				}
				return visit("30")
			}
			scan.getsid = func(pid int) (int, error) {
				if pid == 30 {
					return 0, unix.ESRCH
				}
				return 10, nil
			}
			scan.stat = func(pid int) (linuxProcStat, error) {
				if pid == 10 || mode == "vanished" && passes == linuxMaxEmptySnapshotRetries {
					return linuxProcStat{}, os.ErrNotExist
				}
				if mode == "reused" {
					return linuxProcStat{sid: 9, state: 'S'}, nil
				}
				return linuxProcStat{sid: 10, state: 'Z', threads: 1}, nil
			}
			d := &linuxDomain{dead: true, pidfd: -1}
			var evidence *unixProofWindow
			d.scan = func(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
				evidence = w
				return linuxSessionMembersWith(ctx, 10, 1, true, w, scan)
			}
			err := d.Fence(context.Background())
			var churn *ProofChurnError
			wantSeen := mode == "vanished"
			if !errors.Is(err, errUnstableSnapshot) || errors.As(err, &churn) == wantSeen || evidence.memberSeen != wantSeen || passes != linuxMaxEmptySnapshotRetries {
				t.Fatalf("err=%v evidence=%+v passes=%d", err, evidence, passes)
			}
		})
	}
}

func TestLinuxListingClassifiesBeforeAdvancing(t *testing.T) {
	scan := fakeLinuxScanner(t)
	classified, vanished := false, false
	scan.list = func(visit func(string) error) error {
		if err := visit("20"); err != nil {
			return err
		}
		if !classified {
			t.Fatal("listing advanced before classification")
		}
		vanished = true
		return nil
	}
	scan.getsid = func(int) (int, error) {
		if vanished {
			return 0, unix.ESRCH
		}
		classified = true
		return 9, nil
	}
	w := &unixProofWindow{}
	members, sawVanished, err := scanLinuxProcPass(10, 1, 0, 0, make(map[int]bool), scan, w)
	if err != nil || sawVanished || len(members) != 0 || w.memberSeen {
		t.Fatalf("members=%v vanished=%v err=%v evidence=%+v", members, sawVanished, err, w)
	}
}

func TestLinuxProcNamesBatchesAndVisitorError(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 300; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, stop := range []bool{false, true} {
		f, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		sentinel := errors.New("stop")
		count := 0
		err = visitLinuxProcNames(f, func(string) error {
			count++
			if stop {
				return sentinel
			}
			return nil
		})
		f.Close()
		if stop {
			if err != sentinel || count != 1 {
				t.Fatalf("count=%d err=%v", count, err)
			}
		} else if err != nil || count != 300 {
			t.Fatalf("count=%d err=%v", count, err)
		}
	}
}
