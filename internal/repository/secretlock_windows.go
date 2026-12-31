//go:build windows

package repository

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile は排他ロックを取得できるまで待つ。
func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped))
}

// syncDir は何もしない (Windows ではディレクトリを同期できない)。
func syncDir(string) error { return nil }
