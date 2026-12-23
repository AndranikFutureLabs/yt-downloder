//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

// killProcess — убить процесс вместе с дочерними (cmd.exe → yt-dlp).
func killProcess(p *os.Process) {
	kill := exec.Command("taskkill", "/F", "/T", "/PID", itoa(p.Pid))
	hideWindow(kill)
	_ = kill.Run()
}

// hideWindow — не показывать консольные окна yt-dlp/ffmpeg на Windows.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetShortPathW = kernel32.NewProc("GetShortPathNameW")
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

// newYtDlpCmd запускает yt-dlp через cmd.exe /s /c: прямой CreateProcess из Go
// ломает PyInstaller-загрузчик yt-dlp в части сред («Could not create temporary directory»),
// а через cmd — работает всегда. TEMP направляем в каталог приложения.
func newYtDlpCmd(ctx context.Context, args []string) *exec.Cmd {
	cmdline := `cmd.exe /s /c "` + q(ytdlpBin) + " " + strings.Join(quoteArgs(args), " ") + `"`
	cmd := exec.CommandContext(ctx, "cmd.exe")
	hideWindow(cmd)
	cmd.SysProcAttr.CmdLine = cmdline
	if tmp := appTempDir(); tmp != "" {
		cmd.Env = append(os.Environ(), "TMP="+tmp, "TEMP="+tmp)
	}
	return cmd
}

// q — кавычки для cmd.exe.
func q(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

func quoteArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		// `<`, `>`, `|`, `&`, `^`, `%`, `!`, `"` и пробелы — спецсимволы cmd.exe
		if strings.ContainsAny(a, ` <>"|&^%!`) {
			out[i] = q(a)
		} else {
			out[i] = a
		}
	}
	return out
}
