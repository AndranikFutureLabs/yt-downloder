//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// hideWindow — не показывать консольные окна yt-dlp/ffmpeg на Windows.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGetShortPathW  = kernel32.NewProc("GetShortPathNameW")
)

// shortPath возвращает 8.3-версию пути (PyInstaller yt-dlp не справляется
// с не-ASCII путями вроде C:\Users\Администратор\...); при ошибке — исходный путь.
func shortPath(p string) string {
	if p == "" {
		return p
	}
	ptr, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	n, _, _ := procGetShortPathW.Call(uintptr(unsafe.Pointer(ptr)), 0, 0)
	if n == 0 {
		return p
	}
	buf := make([]uint16, n)
	procGetShortPathW.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n))
	return syscall.UTF16ToString(buf)
}
