//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
)

func hideWindow(cmd *exec.Cmd) {}

func shortPath(p string) string { return p }

// killProcess — на Unix убивает только сам процесс (детей нет).
func killProcess(p *os.Process) { _ = p.Kill() }

// newYtDlpCmd — прямой запуск yt-dlp на Linux/macOS (cmd.exe-обёртка нужна только
// для Windows); TEMP направляем в каталог приложения.
func newYtDlpCmd(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, ytdlpBin, args...)
	if tmp := appTempDir(); tmp != "" {
		cmd.Env = append(os.Environ(), "TMP="+tmp, "TEMP="+tmp)
	}
	return cmd
}
