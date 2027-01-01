//go:build !windows

package repository

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLoadSecretDuringRotation(t *testing.T) {
	t.Run("LoadSecret_暗号文を読んだ直後に鍵が入れ替わる場合_読み直して復号できること", func(t *testing.T) {
		// Arrange: 入れ替え後の鍵と secret を別のプロジェクトで用意し、いまの key.txt を名前付きパイプにする。
		// パイプの書き込み側は、読み手が暗号文を読み終えて key.txt を開いた時点で開ける
		projDir, rotated := rotationProject(t), rotationProject(t)
		if err := SaveSecret(rotated, "host1-user", "rotated"); err != nil {
			t.Fatal(err)
		}
		newKey, err := os.ReadFile(AgeKeyPath(rotated))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(AgeKeyPath(projDir)); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(AgeKeyPath(projDir), 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			done <- func() error {
				pipe, err := os.OpenFile(AgeKeyPath(projDir), os.O_WRONLY, 0)
				if err != nil {
					return err
				}
				defer func() { _ = pipe.Close() }()
				if err := os.Rename(SecretPath(rotated, "host1-user"), SecretPath(projDir, "host1-user")); err != nil {
					return err
				}
				if err := os.Rename(AgeKeyPath(rotated), AgeKeyPath(projDir)); err != nil {
					return err
				}
				_, err = pipe.Write(newKey) // 読み手は「旧い暗号文 + 新しい鍵」の組になる
				return err
			}()
		}()

		// Act
		got, err := LoadSecret(projDir, "host1-user")

		// Assert
		if swapErr := <-done; swapErr != nil {
			t.Fatal(swapErr)
		}
		if err != nil || got != "rotated" {
			t.Errorf("LoadSecret = %q, %v, want rotated", got, err)
		}
	})
}
