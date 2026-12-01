package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func prepare(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED}
}

func own(c *exec.Cmd) (func(), error) {
	j, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, e = windows.SetInformationJobObject(j, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if e == nil {
		var h windows.Handle
		h, e = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Process.Pid))
		if e == nil {
			e = windows.AssignProcessToJobObject(j, h)
			windows.CloseHandle(h)
		}
	}
	if e != nil {
		windows.CloseHandle(j)
		return nil, e
	}
	if e = resume(uint32(c.Process.Pid)); e != nil {
		windows.CloseHandle(j)
		return nil, e
	}
	return sync.OnceFunc(func() { windows.CloseHandle(j) }), nil
}

func interrupt(c *exec.Cmd) {
	windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(c.Process.Pid))
}

func Detach(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
}

func resume(pid uint32) error {
	snap, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(snap)
	var t windows.ThreadEntry32
	t.Size = uint32(unsafe.Sizeof(t))
	for e = windows.Thread32First(snap, &t); e == nil; e = windows.Thread32Next(snap, &t) {
		if t.OwnerProcessID == pid {
			h, e := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, t.ThreadID)
			if e != nil {
				return e
			}
			defer windows.CloseHandle(h)
			_, e = windows.ResumeThread(h)
			return e
		}
	}
	return e
}

// Resolve standard Node shims to their JS entrypoints without passing user argv through cmd.exe.
func command(args []string) (*exec.Cmd, error) {
	path, e := exec.LookPath(args[0])
	if e != nil {
		return nil, e
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" {
		return exec.Command(path, args[1:]...), nil
	}
	dir := filepath.Dir(path)
	name := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	var candidates []string
	switch name {
	case "npm", "npx":
		candidates = []string{filepath.Join(dir, "node_modules", "npm", "bin", name+"-cli.js")}
	case "pnpm", "pnpx":
		candidates = []string{filepath.Join(dir, "node_modules", "pnpm", "bin", name+".cjs"), filepath.Join(dir, "node_modules", "corepack", "dist", name+".js")}
	}
	for _, entry := range candidates {
		if st, e := os.Stat(entry); e == nil && !st.IsDir() {
			return exec.Command("node", append([]string{entry}, args[1:]...)...), nil
		}
	}
	return nil, fmt.Errorf("cannot run batch wrapper %s directly; pass its native executable or node entrypoint", path)
}

func inheritOwnerPipe(c *exec.Cmd, reader *os.File) (uintptr, error) {
	fd := reader.Fd()
	handle := syscall.Handle(fd)
	if err := syscall.SetHandleInformation(handle, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT); err != nil {
		return 0, err
	}
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP, AdditionalInheritedHandles: []syscall.Handle{handle}}
	return fd, nil
}

// A synchronous pipe can be read in the supervisor without sharing the
// launcher's I/O completion port.
func ownerPipe() (*os.File, *os.File, error) {
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(r), "owner reader"), os.NewFile(uintptr(w), "owner writer"), nil
}
func closeOnExec(fd uintptr) { syscall.CloseOnExec(syscall.Handle(fd)) }
