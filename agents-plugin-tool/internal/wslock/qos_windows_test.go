//go:build windows

package wslock

import (
	"bufio"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestPCoreDetectWindows(t *testing.T) {
	mask, hybrid, reason := DetectPCoreMask()
	t.Logf("DetectPCoreMask: mask=0x%x hybrid=%v reason=%q", mask, hybrid, reason)
	if hybrid && (mask == 0 || reason != "") {
		t.Fatalf("hybrid CPU must return non-zero mask and empty reason: mask=0x%x reason=%q", mask, reason)
	}
	if !hybrid && mask != 0 {
		t.Fatalf("non-hybrid CPU must return zero mask: mask=0x%x reason=%q", mask, reason)
	}
}

func TestWindowsJobLimitsFallbackLadder(t *testing.T) {
	hybridDetect := func() (uintptr, bool, string) { return 0x0FFF, true, "" }
	homoDetect := func() (uintptr, bool, string) { return 0, false, "" }
	multiGroupDetect := func() (uintptr, bool, string) {
		return 0, false, "multi-group or >=64 logical CPUs; skipping P-core affinity"
	}

	t.Run("hybrid_auto_applies_paired_qos", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAuto}, hybridDetect, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			seen = append(seen, info)
			return nil
		})
		if err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("got notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		b := seen[0].BasicLimitInformation
		wantFlags := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS | windows.JOB_OBJECT_LIMIT_AFFINITY)
		if b.LimitFlags != wantFlags || b.PriorityClass != windows.BELOW_NORMAL_PRIORITY_CLASS || b.Affinity != 0x0FFF {
			t.Fatalf("unexpected limits: flags=0x%x prio=0x%x aff=0x%x", b.LimitFlags, b.PriorityClass, b.Affinity)
		}
	})

	t.Run("homogeneous_auto_is_silent", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAuto}, homoDetect, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			seen = append(seen, info)
			return nil
		})
		if err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("got notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		b := seen[0].BasicLimitInformation
		wantFlags := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS)
		if b.LimitFlags != wantFlags || b.Affinity != 0 {
			t.Fatalf("unexpected limits: flags=0x%x aff=0x%x", b.LimitFlags, b.Affinity)
		}
	})

	t.Run("homogeneous_p_cores_emits_notice", func(t *testing.T) {
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityPCores}, homoDetect, func(windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			return nil
		})
		if err != nil || len(notices) != 1 || !strings.Contains(notices[0], "homogeneous") {
			t.Fatalf("got notices=%v err=%v", notices, err)
		}
	})

	t.Run("explicit_all_skips_detection_silently", func(t *testing.T) {
		detectCalled := false
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAll}, func() (uintptr, bool, string) {
			detectCalled = true
			return 0x0FFF, true, ""
		}, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			seen = append(seen, info)
			return nil
		})
		if detectCalled || err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("detectCalled=%v notices=%v err=%v calls=%d", detectCalled, notices, err, len(seen))
		}
		if seen[0].BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY != 0 {
			t.Fatalf("affinity unexpectedly set under cpu_affinity=all: 0x%x", seen[0].BasicLimitInformation.LimitFlags)
		}
	})

	t.Run("multi_group_emits_notice_and_keeps_priority", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAuto}, multiGroupDetect, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			seen = append(seen, info)
			return nil
		})
		if err != nil || len(notices) != 1 || !strings.Contains(notices[0], "multi-group") || len(seen) != 1 {
			t.Fatalf("notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		if seen[0].BasicLimitInformation.LimitFlags != uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE|windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS) {
			t.Fatalf("unexpected flags: 0x%x", seen[0].BasicLimitInformation.LimitFlags)
		}
	})

	t.Run("affinity_failure_falls_back_to_priority_and_kill", func(t *testing.T) {
		var flags []uint32
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAuto}, hybridDetect, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			flags = append(flags, info.BasicLimitInformation.LimitFlags)
			if info.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY != 0 {
				return windows.ERROR_ACCESS_DENIED
			}
			return nil
		})
		if err != nil || len(flags) != 2 || len(notices) != 1 {
			t.Fatalf("flags=%x notices=%v err=%v", flags, notices, err)
		}
		if flags[1] != uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE|windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS) {
			t.Fatalf("step 2 flags=0x%x", flags[1])
		}
	})

	t.Run("priority_failure_falls_back_to_kill_only", func(t *testing.T) {
		var flags []uint32
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAuto}, hybridDetect, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			flags = append(flags, info.BasicLimitInformation.LimitFlags)
			if info.BasicLimitInformation.LimitFlags&(windows.JOB_OBJECT_LIMIT_AFFINITY|windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS) != 0 {
				return windows.ERROR_ACCESS_DENIED
			}
			return nil
		})
		if err != nil || len(flags) != 3 || len(notices) != 2 {
			t.Fatalf("flags=%x notices=%v err=%v", flags, notices, err)
		}
		if flags[2] != windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE {
			t.Fatalf("step 3 dropped KILL_ON_JOB_CLOSE: 0x%x", flags[2])
		}
	})

	t.Run("kill_on_job_close_failure_fails_closed", func(t *testing.T) {
		_, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAll}, homoDetect, func(windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			return windows.ERROR_ACCESS_DENIED
		})
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("err=%v, want ERROR_ACCESS_DENIED", err)
		}
	})

	t.Run("breakaway_opt_in_sets_flag_and_notice_never_silent", func(t *testing.T) {
		var seen windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimits(StartDomainOptions{CPUAffinity: CPUAffinityAll, JobBreakaway: true}, homoDetect, func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			seen = info
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		flags := seen.BasicLimitInformation.LimitFlags
		if flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
			t.Fatalf("missing KILL_ON_JOB_CLOSE: 0x%x", flags)
		}
		if flags&windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK == 0 {
			t.Fatalf("missing BREAKAWAY_OK: 0x%x", flags)
		}
		if flags&windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK != 0 {
			t.Fatalf("SILENT_BREAKAWAY_OK must never be set: 0x%x", flags)
		}
		if len(notices) != 1 || notices[0] != jobBreakawayNotice {
			t.Fatalf("notices=%v, want [%q]", notices, jobBreakawayNotice)
		}
	})

	t.Run("max_cpu_count_narrows_hybrid_and_non_contiguous_p_cores", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAuto, MaxCPUCount: 4},
			func() (uintptr, bool, string) { return 0xFF00, true, "" },
			func() (uintptr, error) {
				t.Fatal("baseMaskFn must not be called when P-core mask is active")
				return 0, nil
			},
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				seen = append(seen, info)
				return nil
			},
		)
		if err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		b := seen[0].BasicLimitInformation
		if b.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY == 0 || b.Affinity != 0x0F00 {
			t.Fatalf("got flags=0x%x aff=0x%x, want AFFINITY=0x0f00", b.LimitFlags, b.Affinity)
		}
	})

	t.Run("max_cpu_count_applies_on_homogeneous_cpu", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAuto, MaxCPUCount: 6},
			homoDetect,
			func() (uintptr, error) { return 0xFFFF, nil },
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				seen = append(seen, info)
				return nil
			},
		)
		if err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		b := seen[0].BasicLimitInformation
		if b.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY == 0 || b.Affinity != 0x003F {
			t.Fatalf("got flags=0x%x aff=0x%x, want AFFINITY=0x003f", b.LimitFlags, b.Affinity)
		}
	})

	t.Run("max_cpu_count_applies_with_cpu_affinity_all", func(t *testing.T) {
		detectCalled := false
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAll, MaxCPUCount: 28},
			func() (uintptr, bool, string) {
				detectCalled = true
				return 0x0FFF, true, ""
			},
			func() (uintptr, error) { return 0xFFFFFFFF, nil },
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				seen = append(seen, info)
				return nil
			},
		)
		if detectCalled || err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("detectCalled=%v notices=%v err=%v calls=%d", detectCalled, notices, err, len(seen))
		}
		b := seen[0].BasicLimitInformation
		if b.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY == 0 || b.Affinity != 0x0FFFFFFF {
			t.Fatalf("got flags=0x%x aff=0x%x, want AFFINITY=0x0fffffff", b.LimitFlags, b.Affinity)
		}
	})

	t.Run("max_cpu_count_clamps_on_64_cpu_group", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAll, MaxCPUCount: 80},
			homoDetect,
			func() (uintptr, error) { return ^uintptr(0), nil },
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				seen = append(seen, info)
				return nil
			},
		)
		if err != nil || len(notices) != 0 || len(seen) != 1 {
			t.Fatalf("notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		if seen[0].BasicLimitInformation.Affinity != ^uintptr(0) {
			t.Fatalf("aff=0x%x, want full group mask", seen[0].BasicLimitInformation.Affinity)
		}
	})

	t.Run("max_cpu_count_fails_open_when_base_affinity_unavailable", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAll, MaxCPUCount: 4},
			homoDetect,
			func() (uintptr, error) { return 0, errors.New("multi-group process affinity mask unavailable") },
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				seen = append(seen, info)
				return nil
			},
		)
		if err != nil || len(seen) != 1 || len(notices) != 1 || !strings.Contains(notices[0], "max_cpu_count=4 affinity unavailable") {
			t.Fatalf("notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		if seen[0].BasicLimitInformation.LimitFlags != uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE|windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS) {
			t.Fatalf("unexpected flags: 0x%x", seen[0].BasicLimitInformation.LimitFlags)
		}
	})

	t.Run("max_cpu_count_os_affinity_rejection_fails_open", func(t *testing.T) {
		var flags []uint32
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAll, MaxCPUCount: 4},
			homoDetect,
			func() (uintptr, error) { return 0xFF, nil },
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				flags = append(flags, info.BasicLimitInformation.LimitFlags)
				if info.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY != 0 {
					return windows.ERROR_ACCESS_DENIED
				}
				return nil
			},
		)
		if err != nil || len(flags) != 2 || len(notices) != 1 || !strings.Contains(notices[0], "affinity limit failed") {
			t.Fatalf("flags=%x notices=%v err=%v", flags, notices, err)
		}
		if flags[1] != uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE|windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS) {
			t.Fatalf("step 2 flags=0x%x", flags[1])
		}
	})

	t.Run("non_positive_max_cpu_count_preserves_existing_behavior_without_notice", func(t *testing.T) {
		var seen []windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		notices, err := applyJobLimitsWithBaseMask(
			StartDomainOptions{CPUAffinity: CPUAffinityAll, MaxCPUCount: -2},
			homoDetect,
			func() (uintptr, error) {
				t.Fatal("baseMaskFn must not be called when MaxCPUCount <= 0")
				return 0xFF, nil
			},
			func(info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				seen = append(seen, info)
				return nil
			},
		)
		if err != nil || len(seen) != 1 || len(notices) != 0 {
			t.Fatalf("notices=%v err=%v calls=%d", notices, err, len(seen))
		}
		if seen[0].BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY != 0 {
			t.Fatalf("affinity unexpectedly set: 0x%x", seen[0].BasicLimitInformation.LimitFlags)
		}
	})
}

func TestWindowsQoSProcessHelper(t *testing.T) {
	switch os.Getenv("WSLOCK_QOS_HELPER") {
	case "supervisor":
		fmt.Printf("SUP_PID=%d\n", os.Getpid())
		child := exec.Command(os.Args[0], "-test.run=^TestWindowsQoSProcessHelper$")
		child.Env = append(os.Environ(), "WSLOCK_QOS_HELPER=grandchild")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		child.Stdin = os.Stdin
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		_ = child.Wait()
		os.Exit(0)
	case "grandchild":
		fmt.Printf("GRANDCHILD_PID=%d\n", os.Getpid())
		// Stay alive until stdin closes or the Job Object fences the domain.
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Scan()
		os.Exit(0)
	}
}

func readHelperLine(t *testing.T, r *bufio.Reader, d Domain) string {
	t.Helper()
	type res struct {
		line string
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		line, err := r.ReadString('\n')
		ch <- res{strings.TrimSpace(line), err}
	}()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	select {
	case got := <-ch:
		if got.err != nil {
			t.Fatalf("read helper line: %v", got.err)
		}
		return got.line
	case <-timer.C:
		_ = d.Fence(testContext(t))
		t.Fatal("timed out waiting for Windows QoS helper line")
		return ""
	}
}

func TestWindowsDomainQoSAndEcoQoSGrandchild(t *testing.T) {
	pCoreMask, hybrid, _ := DetectPCoreMask()

	t.Run("paired_qos_and_grandchild_iocp_ecoqos", func(t *testing.T) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsQoSProcessHelper$")
		cmd.Env = append(os.Environ(), "WSLOCK_QOS_HELPER=supervisor")
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr

		id := uuid.NewString()
		d, notice, err := StartDomainWithOptions(cmd, id, StartDomainOptions{CPUAffinity: CPUAffinityAuto})
		if err != nil {
			t.Fatalf("StartDomainWithOptions failed: %v", err)
		}
		waited := make(chan error, 1)
		go func() { waited <- cmd.Wait() }()
		t.Cleanup(func() {
			_ = stdinPipe.Close()
			_ = d.Fence(testContext(t))
			<-waited
			_ = d.Close()
		})

		reader := bufio.NewReader(stdoutPipe)
		supLine := readHelperLine(t, reader, d)
		if !strings.HasPrefix(supLine, "SUP_PID=") {
			t.Fatalf("unexpected supervisor line: %q", supLine)
		}
		supPID, err := strconv.Atoi(strings.TrimPrefix(supLine, "SUP_PID="))
		if err != nil || supPID != d.Identity().PID {
			t.Fatalf("supervisor pid mismatch: line=%q identity=%d err=%v", supLine, d.Identity().PID, err)
		}

		gcLine := readHelperLine(t, reader, d)
		if !strings.HasPrefix(gcLine, "GRANDCHILD_PID=") {
			t.Fatalf("unexpected grandchild line: %q", gcLine)
		}
		gcPID, err := strconv.Atoi(strings.TrimPrefix(gcLine, "GRANDCHILD_PID="))
		if err != nil || gcPID <= 0 {
			t.Fatalf("invalid grandchild pid: %q %v", gcLine, err)
		}

		// Verify Job Object limits on Global\wslock-<id>.
		job, err := openNamedJob(id)
		if err != nil {
			t.Fatalf("openNamedJob failed: %v", err)
		}
		defer windows.CloseHandle(job)
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
			nil,
		); err != nil {
			t.Fatalf("QueryInformationJobObject failed: %v", err)
		}
		flags := limits.BasicLimitInformation.LimitFlags
		if flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
			t.Fatalf("missing KILL_ON_JOB_CLOSE: 0x%x", flags)
		}
		if flags&(windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK|windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK) != 0 {
			t.Fatalf("breakaway unexpectedly enabled: 0x%x", flags)
		}
		if !strings.Contains(notice, "priority limit failed") {
			if flags&windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS == 0 || limits.BasicLimitInformation.PriorityClass != windows.BELOW_NORMAL_PRIORITY_CLASS {
				t.Fatalf("job priority limit not BELOW_NORMAL: flags=0x%x prio=0x%x notice=%q", flags, limits.BasicLimitInformation.PriorityClass, notice)
			}
		}
		if hybrid && pCoreMask != 0 && !strings.Contains(notice, "affinity limit failed") {
			if flags&windows.JOB_OBJECT_LIMIT_AFFINITY == 0 || limits.BasicLimitInformation.Affinity != pCoreMask {
				t.Fatalf("hybrid job affinity = (flags=0x%x aff=0x%x), want AFFINITY=0x%x (notice=%q)", flags, limits.BasicLimitInformation.Affinity, pCoreMask, notice)
			}
		}

		// Verify BELOW_NORMAL_PRIORITY_CLASS on both supervisor and grandchild.
		supHandle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(supPID))
		if err != nil {
			t.Fatalf("OpenProcess(supervisor) failed: %v", err)
		}
		defer windows.CloseHandle(supHandle)
		if prio, err := windows.GetPriorityClass(supHandle); err != nil || prio != windows.BELOW_NORMAL_PRIORITY_CLASS {
			t.Fatalf("supervisor PriorityClass = (0x%x, %v), want BELOW_NORMAL_PRIORITY_CLASS", prio, err)
		}

		gcHandle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(gcPID))
		if err != nil {
			t.Fatalf("OpenProcess(grandchild) failed: %v", err)
		}
		defer windows.CloseHandle(gcHandle)
		if prio, err := windows.GetPriorityClass(gcHandle); err != nil || prio != windows.BELOW_NORMAL_PRIORITY_CLASS {
			t.Fatalf("grandchild PriorityClass = (0x%x, %v), want BELOW_NORMAL_PRIORITY_CLASS", prio, err)
		}

		// Verify supervisor & grandchild EcoQoS opt-out via GetProcessInformation when supported.
		if supState, qErr := queryEcoQoSState(supHandle); qErr == nil {
			if supState.ControlMask&processPowerThrottlingExecSpeed == 0 || supState.StateMask&processPowerThrottlingExecSpeed != 0 {
				t.Fatalf("supervisor EcoQoS not opted out: %+v (notice=%q)", supState, notice)
			}
			wstestutil.Wait(t, "IOCP descendant EcoQoS opt-out on grandchild", func() (bool, string) {
				st, err := queryEcoQoSState(gcHandle)
				if err != nil {
					return false, fmt.Sprintf("queryEcoQoSState err=%v", err)
				}
				if st.ControlMask&processPowerThrottlingExecSpeed != 0 && st.StateMask&processPowerThrottlingExecSpeed == 0 {
					return true, ""
				}
				return false, fmt.Sprintf("grandchild power throttling state=%+v", st)
			})
		} else {
			t.Logf("GetProcessInformation(ProcessPowerThrottling) unavailable on host: %v", qErr)
		}

		// Verify Fence terminates both supervisor and grandchild and stops IOCP cleanly.
		if err := d.Fence(testContext(t)); err != nil {
			t.Fatalf("Fence failed: %v", err)
		}
		if empty, err := d.Empty(); err != nil || !empty {
			t.Fatalf("Empty after Fence = (%v, %v), want (true, nil)", empty, err)
		}
		wd := d.(*windowsDomain)
		wd.mu.Lock()
		watcherStillSet := wd.watcher != nil
		wd.mu.Unlock()
		if watcherStillSet {
			t.Fatal("IOCP watcher was not stopped during Fence teardown")
		}
	})

	t.Run("cpu_affinity_all_omits_affinity_silently", func(t *testing.T) {
		id := uuid.NewString()
		job, notices, err := createNamedJobWithOptions(id, StartDomainOptions{CPUAffinity: CPUAffinityAll})
		if err != nil {
			t.Fatalf("createNamedJobWithOptions failed: %v", err)
		}
		defer windows.CloseHandle(job)
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
			nil,
		); err != nil {
			t.Fatal(err)
		}
		if limits.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY != 0 {
			t.Fatalf("JOB_OBJECT_LIMIT_AFFINITY unexpectedly set under cpu_affinity=all: 0x%x", limits.BasicLimitInformation.LimitFlags)
		}
		for _, n := range notices {
			if strings.Contains(strings.ToLower(n), "affinity") {
				t.Fatalf("unexpected affinity notice under cpu_affinity=all: %v", notices)
			}
		}
	})

	t.Run("max_cpu_count_applies_real_job_affinity", func(t *testing.T) {
		id := uuid.NewString()
		job, notices, err := createNamedJobWithOptions(id, StartDomainOptions{CPUAffinity: CPUAffinityAll, MaxCPUCount: 1})
		if err != nil {
			t.Fatalf("createNamedJobWithOptions failed: %v", err)
		}
		defer windows.CloseHandle(job)
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
			nil,
		); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(notices, "; "), "affinity") {
			if limits.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_AFFINITY == 0 ||
				bits.OnesCount64(uint64(limits.BasicLimitInformation.Affinity)) != 1 {
				t.Fatalf("unexpected job limits: flags=0x%x aff=0x%x notices=%v",
					limits.BasicLimitInformation.LimitFlags, limits.BasicLimitInformation.Affinity, notices)
			}
		}
	})
}

func TestWindowsDomainAsyncEcoQoSNoticeDelivery(t *testing.T) {
	if ch := DomainNotices(nil); ch != nil {
		t.Fatalf("DomainNotices(nil) = %v, want nil", ch)
	}

	id := uuid.NewString()
	job, err := createNamedJob(id)
	if err != nil {
		t.Fatalf("createNamedJob failed: %v", err)
	}
	defer windows.CloseHandle(job)

	d := &windowsDomain{
		job:     job,
		notices: make(chan string, 1),
	}
	if DomainNotices(d) == nil {
		t.Fatal("DomainNotices returned nil for owned windowsDomain")
	}

	w, err := startJobEcoQoSWatcherWith(job, d.recordEcoQoSNotice, func(windows.Handle) error {
		return windows.ERROR_ACCESS_DENIED
	})
	if err != nil {
		t.Fatalf("startJobEcoQoSWatcherWith failed: %v", err)
	}
	t.Cleanup(func() { _ = w.stop() })

	// Assign a real short-lived process to the Job Object so the kernel posts
	// JOB_OBJECT_MSG_NEW_PROCESS through the real IOCP and exercises failure notice delivery.
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsQoSProcessHelper$")
	cmd.Env = append(os.Environ(), "WSLOCK_QOS_HELPER=grandchild")
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child failed: %v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = stdinPipe.Close()
		_ = windows.TerminateJobObject(job, 1)
		<-waited
	})

	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatalf("OpenProcess failed: %v", err)
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		t.Fatalf("AssignProcessToJobObject failed: %v", err)
	}
	// Drain child stdout line asynchronously to keep pipe unblocked.
	go func() { _, _ = bufio.NewReader(stdoutPipe).ReadString('\n') }()

	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 15*time.Second)))
	defer timer.Stop()
	select {
	case got := <-DomainNotices(d):
		if !strings.Contains(got, "descendant EcoQoS opt-out failed") {
			t.Fatalf("unexpected async notice: %q", got)
		}
	case <-timer.C:
		t.Fatal("timed out waiting for async descendant EcoQoS failure notice")
	}

	// Recording a second notice must be a non-blocking no-op (at-most-once).
	d.recordEcoQoSNotice("duplicate notice")
	select {
	case extra := <-DomainNotices(d):
		t.Fatalf("unexpected duplicate notice delivered: %q", extra)
	default:
	}

	if err := w.stop(); err != nil {
		t.Fatalf("watcher stop failed: %v", err)
	}
}
