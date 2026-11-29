//go:build windows

package runtime

import (
	"golang.org/x/sys/windows"
	"os"
	"sort"
	"strings"
	"time"
	"unsafe"
)

type nativeProcess struct {
	job, process windows.Handle
	pid          int
	created      time.Time
}

func startNative(exe string, args []string, dir string, env []string) (_ *nativeProcess, _ *os.File, _ *os.File, _ *os.File, err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			windows.CloseHandle(job)
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, nil, nil, nil, err
	}
	var files []*os.File
	defer func() {
		if !ok {
			for _, f := range files {
				f.Close()
			}
		}
	}()
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	files = append(files, inR, inW)
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	files = append(files, outR, outW)
	errR, errW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	files = append(files, errR, errW)
	// Duplicate only stdio as inheritable handles. The attribute list excludes all others.
	handles := make([]windows.Handle, 3)
	defer func() {
		for _, h := range handles {
			if h != 0 {
				windows.CloseHandle(h)
			}
		}
	}()
	for i, f := range []*os.File{inR, outW, errW} {
		err = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(f.Fd()), windows.CurrentProcess(), &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer attrs.Delete()
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(handles[0])); err != nil {
		return nil, nil, nil, nil, err
	}
	si := windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[2]
	si.ProcThreadAttributeList = attrs.List()
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	argv := append([]string{exe}, args...)
	for i := range argv {
		argv[i] = windows.EscapeArg(argv[i])
	}
	cmd, err := windows.UTF16PtrFromString(strings.Join(argv, " "))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var cwd *uint16
	if dir != "" {
		cwd, err = windows.UTF16PtrFromString(dir)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	var environment []uint16
	for _, v := range env {
		u, e := windows.UTF16FromString(v)
		if e != nil {
			return nil, nil, nil, nil, e
		}
		environment = append(environment, u...)
	}
	environment = append(environment, 0)
	if len(environment) == 1 {
		environment = append(environment, 0)
	}
	var pi windows.ProcessInformation
	err = windows.CreateProcess(app, cmd, nil, nil, true, windows.CREATE_SUSPENDED|windows.CREATE_NO_WINDOW|windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT, &environment[0], cwd, &si.StartupInfo, &pi)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer windows.CloseHandle(pi.Thread)
	defer func() {
		if !ok {
			windows.TerminateProcess(pi.Process, 1)
			windows.CloseHandle(pi.Process)
		}
	}()
	if err = windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		return nil, nil, nil, nil, err
	}
	var creation, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(pi.Process, &creation, &exit, &kernel, &user); err != nil {
		return nil, nil, nil, nil, err
	}
	if _, err = windows.ResumeThread(pi.Thread); err != nil {
		return nil, nil, nil, nil, err
	}
	inR.Close()
	outW.Close()
	errW.Close()
	ok = true
	return &nativeProcess{job: job, process: pi.Process, pid: int(pi.ProcessId), created: time.Unix(0, creation.Nanoseconds()).UTC()}, inW, outR, errR, nil
}
func (n *nativeProcess) terminate() error { return windows.TerminateJobObject(n.job, 1) }
func (n *nativeProcess) poll() (bool, int, error) {
	s, e := windows.WaitForSingleObject(n.process, 0)
	if e != nil || s != windows.WAIT_OBJECT_0 {
		return false, 0, e
	}
	var c uint32
	e = windows.GetExitCodeProcess(n.process, &c)
	return true, int(c), e
}
func (n *nativeProcess) stopped() (bool, error) {
	var info struct {
		TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
		TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
	}
	e := windows.QueryInformationJobObject(n.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return info.ActiveProcesses == 0, e
}
func (n *nativeProcess) close() { windows.CloseHandle(n.process); windows.CloseHandle(n.job) }
