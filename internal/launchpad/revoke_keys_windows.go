//go:build windows

package launchpad

import (
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func preserveKeyPermissions(*os.File, os.FileInfo) error { return nil }

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func replaceKeyFile(root *os.Root, temp, target string) error {
	// ReplaceFile preserves the original Windows DACL and attributes.
	dst, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), target))
	if err != nil {
		return err
	}
	src, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), temp))
	if err != nil {
		return err
	}
	ok, _, callErr := replaceFileW.Call(uintptr(unsafe.Pointer(dst)), uintptr(unsafe.Pointer(src)), 0, 0, 0, 0)
	runtime.KeepAlive(dst)
	runtime.KeepAlive(src)
	if ok == 0 {
		return callErr
	}
	return nil
}
