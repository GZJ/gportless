package hosts

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

func prepare(src, dest string) error { return nil }

// ReplaceFileW retains the existing file's security descriptor and attributes.
func replace(temp, path string) error {
	dst, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	src, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")
	ok, _, err := proc.Call(uintptr(unsafe.Pointer(dst)), uintptr(unsafe.Pointer(src)), 0, 0, 0, 0)
	if ok == 0 {
		return err
	}
	return nil
}
