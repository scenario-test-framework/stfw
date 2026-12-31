package secret

import (
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/scenario-test-framework/stfw/internal/repository"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// newProject は鍵と secret (h1-u / h2-u / h3-u.bak / .tmp-u) を持つプロジェクトを作る。
func newProject(t *testing.T) string {
	t.Helper()
	projDir := t.TempDir()
	if err := Keygen(discard, io.Discard, projDir, false); err != nil {
		t.Fatal(err)
	}
	for _, e := range [][2]string{{"h1", "u"}, {"h2", "u"}, {"h3", "u.bak"}, {".tmp", "u"}} {
		if err := Set(discard, projDir, e[0], e[1], "pw-"+e[0], false); err != nil {
			t.Fatal(err)
		}
	}
	return projDir
}

func assertRotated(t *testing.T, projDir string) {
	t.Helper()
	for name, want := range map[string]string{"h1-u": "pw-h1", "h2-u": "pw-h2", "h3-u.bak": "pw-h3", ".tmp-u": "pw-.tmp"} {
		if got, err := repository.LoadSecret(projDir, name); err != nil || got != want {
			t.Errorf("LoadSecret(%s) = %q, %v, want %q", name, got, err, want)
		}
	}
	key, err := os.ReadFile(repository.AgeKeyPath(projDir))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(key), "\nAGE-SECRET-KEY-"); n != 1 {
		t.Errorf("keys in key.txt = %d, want 1", n)
	}
}

func TestRotate(t *testing.T) {
	t.Run("Rotate_bakで終わるユーザーを含む場合_全件を変換し復号値を登録すること", func(t *testing.T) {
		// Arrange
		projDir := newProject(t)
		var registered []string

		// Act
		err := Rotate(discard, io.Discard, projDir, func(s string) { registered = append(registered, s) })

		// Assert
		if err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		assertRotated(t, projDir)
		if want := []string{"pw-.tmp", "pw-h1", "pw-h2", "pw-h3"}; !slices.Equal(registered, want) {
			t.Errorf("registered = %v, want %v", registered, want)
		}
	})

	t.Run("Rotate_途中で止まった後に再実行する場合_全件が最後の鍵だけで復号できること", func(t *testing.T) {
		// Arrange: 1 件だけ暗号化し直して止まった状態
		projDir := newProject(t)
		if _, err := repository.BeginAgeKeyRotation(projDir); err != nil {
			t.Fatal(err)
		}
		if err := repository.SaveSecret(projDir, "h1-u", "pw-h1"); err != nil {
			t.Fatal(err)
		}

		// Act
		err := Rotate(discard, io.Discard, projDir, func(string) {})

		// Assert
		if err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		assertRotated(t, projDir)
	})

	t.Run("Rotate_途中でsetが割り込む場合_setの更新が失われないこと", func(t *testing.T) {
		// Arrange: 入れ替えが旧い値を読んだ直後に、同じ secret を更新する
		projDir := newProject(t)
		done := make(chan error, 1)
		var once sync.Once
		interrupt := func(plain string) {
			if plain != "pw-h1" {
				return
			}
			once.Do(func() {
				go func() { done <- Set(discard, projDir, "h1", "u", "updated", true) }()
				// ロックが無ければ set はこの間に終わり、入れ替えが旧い値で上書きする
				time.Sleep(300 * time.Millisecond)
			})
		}

		// Act
		if err := Rotate(discard, io.Discard, projDir, interrupt); err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		setErr := <-done

		// Assert
		if setErr != nil {
			t.Fatalf("Set: %v", setErr)
		}
		if got, err := repository.LoadSecret(projDir, "h1-u"); err != nil || got != "updated" {
			t.Errorf("LoadSecret = %q, %v, want updated", got, err)
		}
	})
}

func TestMigrateKeyPairMismatch(t *testing.T) {
	t.Run("Migrate_公開鍵と秘密鍵が食い違う場合_移行元を退避せずエラーになること", func(t *testing.T) {
		// Arrange
		projDir := newProject(t)
		pub, err := os.ReadFile(repository.AgeRecipientPath(newProject(t)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(repository.AgeRecipientPath(projDir), pub, 0o644); err != nil {
			t.Fatal(err)
		}
		legacy := "-----BEGIN PKCS7-----\nMIIB\n-----END PKCS7-----\n"
		if err := os.WriteFile(repository.SecretPath(projDir, "old-u"), []byte(legacy), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		err = Migrate(discard, io.Discard, projDir, func(string) {})

		// Assert
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Errorf("Migrate = %v, want mismatch error", err)
		}
		if raw, err := repository.ReadSecretFile(projDir, "old-u"); err != nil || string(raw) != legacy {
			t.Errorf("legacy secret changed: %v", err)
		}
	})
}
