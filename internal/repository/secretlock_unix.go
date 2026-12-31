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

// syncDir はディレクトリを同期し、直前の名前の置き換えを電源断でも失われないようにする。
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}
