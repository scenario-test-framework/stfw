//go:build !windows

package repository

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockFile は排他ロックを取得できるまで待つ。
func lockFile(f *os.File) error {
	for {
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != unix.EINTR {
			return err
		}
	}
}
