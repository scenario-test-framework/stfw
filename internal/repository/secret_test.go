package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateAgeKeyAndSecretRoundTrip(t *testing.T) {
	t.Run("GenerateAgeKey_鍵生成から保存・復号する場合_ラウンドトリップが成立すること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()

		// Act
		if AgeKeyExists(projDir) {
			t.Fatal("AgeKeyExists = true before keygen")
		}
		recipient, err := GenerateAgeKey(projDir)

		// Assert
		if err != nil {
			t.Fatalf("GenerateAgeKey: %v", err)
		}
		if !strings.HasPrefix(recipient, "age1pq1") {
			t.Errorf("recipient = %q, want age1pq1... prefix", recipient)
		}
		if !AgeKeyExists(projDir) {
			t.Error("AgeKeyExists = false after keygen")
		}

		// 秘密鍵は 0600 で保存される
		info, err := os.Stat(AgeKeyPath(projDir))
		if err != nil {
			t.Fatalf("stat key: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("key perm = %o, want 600", perm)
		}

		// 保存 → 復号のラウンドトリップ
		const secret = "p@ssw0rd!"
		if err := SaveSecret(projDir, "127.0.0.1-some_user", secret); err != nil {
			t.Fatalf("SaveSecret: %v", err)
		}
		got, err := LoadSecret(projDir, "127.0.0.1-some_user")
		if err != nil {
			t.Fatalf("LoadSecret: %v", err)
		}
		if got != secret {
			t.Errorf("LoadSecret = %q, want %q", got, secret)
		}

		// 暗号化ファイルは armor 形式 (テキスト) で、平文を含まない
		raw, err := ReadSecretFile(projDir, "127.0.0.1-some_user")
		if err != nil {
			t.Fatalf("ReadSecretFile: %v", err)
		}
		if !strings.HasPrefix(string(raw), "-----BEGIN AGE ENCRYPTED FILE-----") {
			t.Errorf("secret file is not armored: %q", raw[:40])
		}
		if strings.Contains(string(raw), secret) {
			t.Error("secret file contains plaintext")
		}
	})
}

func TestLoadSecretRejectsLegacyFormat(t *testing.T) {
	t.Run("LoadSecret_レガシーPKCS7形式の場合_migrate誘導エラーになること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		if _, err := GenerateAgeKey(projDir); err != nil {
			t.Fatalf("GenerateAgeKey: %v", err)
		}
		if err := os.MkdirAll(SecretDir(projDir), 0o755); err != nil {
			t.Fatal(err)
		}
		legacy := "-----BEGIN PKCS7-----\nMIIB\n-----END PKCS7-----\n"
		if err := os.WriteFile(SecretPath(projDir, "host-user"), []byte(legacy), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err := LoadSecret(projDir, "host-user")

		// Assert
		if err == nil || !strings.Contains(err.Error(), "stfw secret migrate") {
			t.Errorf("LoadSecret legacy = %v, want migrate guidance error", err)
		}
	})
}

func TestIsLegacySecret(t *testing.T) {
	t.Run("IsLegacySecret_PKCS7_PEMの場合_trueであること", func(t *testing.T) {
		// Act & Assert
		if !IsLegacySecret([]byte("-----BEGIN PKCS7-----\nAAA\n-----END PKCS7-----\n")) {
			t.Error("IsLegacySecret(PKCS7 PEM) = false, want true")
		}
	})

	t.Run("IsLegacySecret_age_armorの場合_falseであること", func(t *testing.T) {
		// Act & Assert
		if IsLegacySecret([]byte("-----BEGIN AGE ENCRYPTED FILE-----\nAAA\n-----END AGE ENCRYPTED FILE-----\n")) {
			t.Error("IsLegacySecret(age armor) = true, want false")
		}
	})
}

func TestListSecretNames(t *testing.T) {
	t.Run("ListSecretNames_ディレクトリが無い場合_空を返すこと", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()

		// Act
		// ディレクトリが無い場合は空
		names, err := ListSecretNames(projDir)

		// Assert
		if err != nil {
			t.Fatalf("ListSecretNames: %v", err)
		}
		if len(names) != 0 {
			t.Errorf("ListSecretNames = %v, want empty", names)
		}
	})

	t.Run("ListSecretNames_bakを含む複数ファイルがある場合_bak除外・昇順で返ること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		if err := os.MkdirAll(SecretDir(projDir), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"host2-user", "host1-user", "host1-user.bak"} {
			if err := os.WriteFile(SecretPath(projDir, name), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		// Act
		names, err := ListSecretNames(projDir)

		// Assert
		if err != nil {
			t.Fatalf("ListSecretNames: %v", err)
		}
		// *.bak は除外され昇順で返る
		want := []string{"host1-user", "host2-user"}
		if len(names) != len(want) || names[0] != want[0] || names[1] != want[1] {
			t.Errorf("ListSecretNames = %v, want %v", names, want)
		}
	})
}

func TestBackupSecretFile(t *testing.T) {
	t.Run("BackupSecretFile_既存ファイルがある場合_元を消しbakへ退避すること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		if err := os.MkdirAll(SecretDir(projDir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(SecretPath(projDir, "host-user"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		err := BackupSecretFile(projDir, "host-user")

		// Assert
		if err != nil {
			t.Fatalf("BackupSecretFile: %v", err)
		}
		if _, err := os.Stat(SecretPath(projDir, "host-user")); !os.IsNotExist(err) {
			t.Error("original file still exists")
		}
		if _, err := os.Stat(SecretPath(projDir, "host-user") + ".bak"); err != nil {
			t.Errorf("backup file: %v", err)
		}
	})
}

// rotationProject は鍵と secret 2 件 (host1-user / host2-user) を持つプロジェクトを作る。
func rotationProject(t *testing.T) string {
	t.Helper()
	projDir := t.TempDir()
	if _, err := GenerateAgeKey(projDir); err != nil {
		t.Fatalf("GenerateAgeKey: %v", err)
	}
	for _, name := range []string{"host1-user", "host2-user"} {
		if err := SaveSecret(projDir, name, "pw-"+name); err != nil {
			t.Fatalf("SaveSecret: %v", err)
		}
	}
	return projDir
}

func TestSaveSecretKeyPairMismatch(t *testing.T) {
	t.Run("SaveSecret_公開鍵と秘密鍵が食い違う場合_保存せずエラーになること", func(t *testing.T) {
		// Arrange: keygen --force が秘密鍵だけを替えて止まった状態
		projDir := t.TempDir()
		if _, err := GenerateAgeKey(projDir); err != nil {
			t.Fatal(err)
		}
		oldPub, err := os.ReadFile(AgeRecipientPath(projDir))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := GenerateAgeKey(projDir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(AgeRecipientPath(projDir), oldPub, 0o644); err != nil {
			t.Fatal(err)
		}

		// Act
		err = SaveSecret(projDir, "host-user", "pw")

		// Assert
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Errorf("SaveSecret = %v, want mismatch error", err)
		}
		if SecretExists(projDir, "host-user") {
			t.Error("unreadable secret was saved")
		}
	})
}

func TestSaveSecretSymlink(t *testing.T) {
	t.Run("SaveSecret_シンボリックリンクの場合_リンクを残してリンク先を更新すること", func(t *testing.T) {
		// Arrange
		projDir := rotationProject(t)
		shared := filepath.Join(t.TempDir(), "shared")
		if err := os.Rename(SecretPath(projDir, "host1-user"), shared); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(shared, SecretPath(projDir, "host1-user")); err != nil {
			t.Skipf("symlink: %v", err)
		}

		// Act
		err := SaveSecret(projDir, "host1-user", "updated")

		// Assert
		if err != nil {
			t.Fatalf("SaveSecret: %v", err)
		}
		if target, err := os.Readlink(SecretPath(projDir, "host1-user")); err != nil || target != shared {
			t.Errorf("symlink = %q, %v, want %q", target, err, shared)
		}
		if got, err := LoadSecret(projDir, "host1-user"); err != nil || got != "updated" {
			t.Errorf("LoadSecret = %q, %v", got, err)
		}
	})
}

func countAgeKeys(t *testing.T, projDir string) int {
	t.Helper()
	raw, err := os.ReadFile(AgeKeyPath(projDir))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(raw), "\nAGE-SECRET-KEY-")
}

func assertReadable(t *testing.T, projDir string) {
	t.Helper()
	for _, name := range []string{"host1-user", "host2-user"} {
		got, err := LoadSecret(projDir, name)
		if err != nil || got != "pw-"+name {
			t.Errorf("LoadSecret(%s) = %q, %v", name, got, err)
		}
	}
}

func TestAgeKeyRotation(t *testing.T) {
	t.Run("AgeKeyRotation_再暗号化の途中で止まった場合_全secretを復号できること", func(t *testing.T) {
		// Arrange
		projDir := rotationProject(t)

		// Act: 1 件だけ暗号化し直して止まる
		if _, err := BeginAgeKeyRotation(projDir); err != nil {
			t.Fatalf("BeginAgeKeyRotation: %v", err)
		}
		if err := SaveSecret(projDir, "host1-user", "pw-host1-user"); err != nil {
			t.Fatalf("SaveSecret: %v", err)
		}

		// Assert
		assertReadable(t, projDir)
	})

	t.Run("AgeKeyRotation_未変換のsecretが残る場合_Finishは失敗し両方の鍵を残すこと", func(t *testing.T) {
		// Arrange
		projDir := rotationProject(t)
		rotation, err := BeginAgeKeyRotation(projDir)
		if err != nil {
			t.Fatalf("BeginAgeKeyRotation: %v", err)
		}

		// Act
		err = rotation.Finish()

		// Assert
		if err == nil {
			t.Error("Finish = nil, want error")
		}
		if n := countAgeKeys(t, projDir); n != 2 {
			t.Errorf("keys in key.txt = %d, want 2", n)
		}
		assertReadable(t, projDir)
	})

	t.Run("AgeKeyRotation_全secretを変換した場合_新しい鍵だけになり旧鍵を退避すること", func(t *testing.T) {
		// Arrange
		projDir := rotationProject(t)
		before, err := os.ReadFile(AgeKeyPath(projDir))
		if err != nil {
			t.Fatal(err)
		}

		// Act
		rotation, err := BeginAgeKeyRotation(projDir)
		if err != nil {
			t.Fatalf("BeginAgeKeyRotation: %v", err)
		}
		for _, name := range []string{"host1-user", "host2-user"} {
			if err := SaveSecret(projDir, name, "pw-"+name); err != nil {
				t.Fatalf("SaveSecret: %v", err)
			}
		}
		err = rotation.Finish()

		// Assert
		if err != nil {
			t.Fatalf("Finish: %v", err)
		}
		if n := countAgeKeys(t, projDir); n != 1 {
			t.Errorf("keys in key.txt = %d, want 1", n)
		}
		assertReadable(t, projDir)
		backup, err := os.ReadFile(rotation.BackupPath)
		if err != nil || string(backup) != string(before) {
			t.Errorf("backup differs from the previous key (err = %v)", err)
		}
		for _, path := range []string{AgeKeyPath(projDir), rotation.BackupPath} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Errorf("%s perm = %o, want 600", path, perm)
			}
		}
	})
}
