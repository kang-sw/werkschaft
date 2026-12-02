//go:build windows

package wsholdergo

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsProcess struct {
	spec            SpawnSpec
	exe             string
	job, port       windows.Handle
	pi              windows.ProcessInformation
	in, out, errout *os.File
	childPipes      []*os.File
	inherited       []windows.Handle
	assigned        bool
	closeMu         sync.Mutex
	mu              sync.Mutex
	closed          bool
}

func (nativeStarter) Start(ctx context.Context, spec SpawnSpec) (Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	exe, err := executableFor(spec)
	if err != nil {
		return nil, err
	}
	p := &windowsProcess{spec: spec, exe: exe}
	if err = ownSuspended(p); err != nil {
		return nil, err
	}
	p.spec = SpawnSpec{} // retain no environment after launch
	return p, nil
}
func (p *windowsProcess) CreateJob() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	p.job = job
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	p.port, err = windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err != nil {
		return err
	}
	association := struct {
		Key  uintptr
		Port windows.Handle
	}{1, p.port}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectAssociateCompletionPortInformation, uintptr(unsafe.Pointer(&association)), uint32(unsafe.Sizeof(association)))
	return err
}
func (p *windowsProcess) CreateSuspended() error {
	var err error
	var childIn, childOut, childErr *os.File
	childIn, p.in, err = os.Pipe()
	if err != nil {
		return err
	}
	p.childPipes = append(p.childPipes, childIn)
	p.out, childOut, err = os.Pipe()
	if err != nil {
		return err
	}
	p.childPipes = append(p.childPipes, childOut)
	p.errout, childErr, err = os.Pipe()
	if err != nil {
		return err
	}
	p.childPipes = append(p.childPipes, childErr)
	for _, f := range p.childPipes {
		var h windows.Handle
		if err = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(f.Fd()), windows.CurrentProcess(), &h, 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
			return err
		}
		p.inherited = append(p.inherited, h)
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return err
	}
	defer attrs.Delete()
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&p.inherited[0]), uintptr(len(p.inherited))*unsafe.Sizeof(p.inherited[0])); err != nil {
		return err
	}
	si := windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput = p.inherited[0]
	si.StdOutput = p.inherited[1]
	si.StdErr = p.inherited[2]
	si.ProcThreadAttributeList = attrs.List()
	app, err := windows.UTF16PtrFromString(p.exe)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(p.spec.Argv))
	if err != nil {
		return err
	}
	cwd, err := windows.UTF16PtrFromString(p.spec.Cwd)
	if err != nil {
		return err
	}
	block := utf16.Encode([]rune(strings.Join(p.spec.Env, "\x00") + "\x00\x00"))
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT)
	err = windows.CreateProcess(app, line, nil, nil, true, flags, &block[0], cwd, &si.StartupInfo, &p.pi)
	p.closeChildHandles()
	return err
}
func (p *windowsProcess) Assign() error {
	err := windows.AssignProcessToJobObject(p.job, p.pi.Process)
	p.assigned = err == nil
	return err
}
func (p *windowsProcess) Resume() error { _, err := windows.ResumeThread(p.pi.Thread); return err }
func (p *windowsProcess) ReleaseThread() {
	if p.pi.Thread != 0 {
		windows.CloseHandle(p.pi.Thread)
		p.pi.Thread = 0
	}
}
func (p *windowsProcess) closeChildHandles() {
	for _, h := range p.inherited {
		windows.CloseHandle(h)
	}
	p.inherited = nil
	for _, f := range p.childPipes {
		f.Close()
	}
	p.childPipes = nil
}
func (p *windowsProcess) Abort() {
	p.closeChildHandles()
	if p.pi.Process != 0 {
		if p.assigned {
			windows.TerminateJobObject(p.job, 1)
		} else {
			windows.TerminateProcess(p.pi.Process, 1)
		}
		windows.WaitForSingleObject(p.pi.Process, windows.INFINITE)
	}
	p.ReleaseThread()
	p.closeHandles()
}
func (p *windowsProcess) closeHandles() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, f := range []*os.File{p.in, p.out, p.errout} {
		if f != nil {
			f.Close()
		}
	}
	if p.pi.Process != 0 {
		windows.CloseHandle(p.pi.Process)
		p.pi.Process = 0
	}
	if p.job != 0 {
		windows.CloseHandle(p.job)
		p.job = 0
	}
	if p.port != 0 {
		windows.CloseHandle(p.port)
		p.port = 0
	}
}
func (p *windowsProcess) PID() int              { return int(p.pi.ProcessId) }
func (p *windowsProcess) Stdin() io.WriteCloser { return p.in }
func (p *windowsProcess) Stdout() io.ReadCloser { return p.out }
func (p *windowsProcess) Stderr() io.ReadCloser { return p.errout }
func (p *windowsProcess) Wait() ExitStatus {
	if _, err := windows.WaitForSingleObject(p.pi.Process, windows.INFINITE); err != nil {
		return ExitStatus{Code: -1, Reason: "wait_failed"}
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.pi.Process, &code); err != nil {
		return ExitStatus{Code: -1, Reason: "wait_failed"}
	}
	return ExitStatus{Code: int(code)}
}
func platformSignal(name string) error {
	if name != "KILL" {
		return refusal("unsupported_signal", "hidden Windows pipe children support KILL only")
	}
	return nil
}
func (p *windowsProcess) SignalTree(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	if err := validateSignal(name); err != nil {
		return err
	}
	return windows.TerminateJobObject(p.job, 1)
}
func (p *windowsProcess) Close() error {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return nil
	}
	if err := waitJobEmpty(p); err != nil {
		return err
	}
	p.closeHandles()
	return nil
}
func (p *windowsProcess) ActiveProcesses() (uint32, error) {
	accounting := struct {
		User, Kernel, PeriodUser, PeriodKernel int64
		PageFaults, Total, Active, Terminated  uint32
	}{}
	err := windows.QueryInformationJobObject(p.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
	return accounting.Active, err
}
func (p *windowsProcess) WaitHint(d time.Duration) error {
	var message uint32
	var key uintptr
	var overlapped *windows.Overlapped
	err := windows.GetQueuedCompletionStatus(p.port, &message, &key, &overlapped, uint32(d/time.Millisecond))
	if err == windows.WAIT_TIMEOUT {
		return nil
	}
	return err
}
func (p *windowsProcess) CleanupReady() <-chan struct{} { return retryCleanupEvent() }
