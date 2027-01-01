// Package secret は stfw secret (keygen / rotate / set / show / migrate) のビジネスフローを制御する。
package secret

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/scenario-test-framework/stfw/internal/domain/project"
	"github.com/scenario-test-framework/stfw/internal/repository"
)

// Keygen は age 暗号化キーペアを生成する。
// 既存キーの再生成抑止 (--force 必須) は v0.2 の gen-encrypt-key 互換の条件。
func Keygen(log *slog.Logger, out io.Writer, projDir string, force bool) error {
	unlock, err := repository.LockSecrets(projDir)
	if err != nil {
		return err
	}
	defer unlock()

	exists := repository.AgeKeyExists(projDir)
	if err := project.ValidateKeygen(exists, force); err != nil {
		return err
	}

	recipient, err := repository.GenerateAgeKey(projDir)
	if err != nil {
		return fmt.Errorf("keygen: %w", err)
	}

	fmt.Fprintln(out, recipient)
	log.Info("encrypt key generated",
		"key", repository.AgeKeyPath(projDir),
		"recipient", repository.AgeRecipientPath(projDir))
	return nil
}

// Rotate は新しい鍵を生成し、登録済みの age 形式のシークレットをすべて暗号化し直す。
// 途中で止まっても復号できなくならない順序で書き込む (AS-BUILT §9.3)。
// 復号値は register (Masker への登録) を経由させ、ログへの漏洩を防ぐ。
func Rotate(log *slog.Logger, out io.Writer, projDir string, register func(secret string)) error {
	unlock, err := repository.LockSecrets(projDir)
	if err != nil {
		return err
	}
	defer unlock()

	if !repository.AgeKeyExists(projDir) {
		return fmt.Errorf("age encrypt key is not generated (run `stfw secret keygen` first)")
	}
	all, err := repository.ListSecretNames(projDir)
	if err != nil {
		return fmt.Errorf("rotate: %w", err)
	}
	for _, name := range all {
		raw, err := repository.ReadSecretFile(projDir, name)
		if err != nil {
			return fmt.Errorf("rotate: %w", err)
		}
		if repository.IsLegacySecret(raw) {
			log.Warn("skip v0.2 format secret (run `stfw secret migrate`)", "file", name)
		}
	}
	names, err := repository.ListRotatableSecretNames(projDir)
	if err != nil {
		return fmt.Errorf("rotate: %w", err)
	}

	// 復号できないものがあれば、何も変えずに終える
	type entry struct{ name, plain string }
	var entries []entry
	for _, name := range names {
		plain, err := repository.LoadSecret(projDir, name)
		if err != nil {
			return fmt.Errorf("rotate: nothing was changed: %w", err)
		}
		register(plain)
		entries = append(entries, entry{name, plain})
	}

	rotation, err := repository.BeginAgeKeyRotation(projDir)
	if err != nil {
		return fmt.Errorf("rotate: %w", err)
	}
	// 以降で失敗しても退避した鍵は残るため、先に知らせる
	log.Warn("the previous private key was backed up: do not commit it, and delete it when it is no longer needed",
		"backup", rotation.BackupPath)
	for _, e := range entries {
		if err := repository.SaveSecret(projDir, e.name, e.plain); err != nil {
			return fmt.Errorf("rotate: %s (run `stfw secret rotate` again): %w", e.name, err)
		}
		log.Info("secret re-encrypted", "file", e.name)
	}
	if err := rotation.Finish(); err != nil {
		return fmt.Errorf("rotate: the previous key is kept in key.txt (run `stfw secret rotate` again): %w", err)
	}

	fmt.Fprintln(out, rotation.Recipient)
	log.Info("encrypt key rotated", "secrets", len(entries))
	return nil
}

// Set はシークレットを age で暗号化して config/passwd/{host}-{user} へ保存する。
// 重複登録禁止 (--force 必須) は v0.2 の passwd 互換の条件。
// シークレット値はログへ出力しない。
func Set(log *slog.Logger, projDir, host, user, secret string, force bool) error {
	if secret == "" {
		return fmt.Errorf("password must not be empty")
	}
	name, err := project.SecretFileName(host, user)
	if err != nil {
		return err
	}

	unlock, err := repository.LockSecrets(projDir)
	if err != nil {
		return err
	}
	defer unlock()

	exists := repository.SecretExists(projDir, name)
	if err := project.ValidateSecretSave(exists, force); err != nil {
		return fmt.Errorf("%s: %w", repository.SecretPath(projDir, name), err)
	}

	if err := repository.SaveSecret(projDir, name, secret); err != nil {
		return fmt.Errorf("secret save: %w", err)
	}
	log.Info("secret saved", "file", repository.SecretPath(projDir, name))
	if pq, err := repository.IsPostQuantumAgeKey(projDir); err == nil && !pq {
		log.Warn("encrypt key is X25519, which is not post-quantum (run `stfw secret rotate` to replace it)")
	}
	return nil
}

// Show はシークレットを復号して標準出力へ表示する (v0.2 の passwd --show 相当)。
// show は意図的な表示のため、復号値を Masker には登録しない。
func Show(out io.Writer, projDir, host, user string) error {
	name, err := project.SecretFileName(host, user)
	if err != nil {
		return err
	}
	plain, err := repository.LoadSecret(projDir, name)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, plain)
	return nil
}

// RegisterAll は config/passwd/ 配下の全シークレットを復号し、その値を
// register (Masker への登録) へ渡す。stfw run の開始時に呼び、プラグインが
// `stfw secret show` で取得したパスワードを万一 stdout/stderr へ漏らしても
// マスクされるようにする (プラグインは別プロセスのため、実行側で事前登録する)。
//
// 個別シークレットの復号失敗 (未移行の v0.2 形式等) は実行を止めず、
// ログに記録してスキップする。age キー未生成時は登録対象なしとして何もしない。
func RegisterAll(log *slog.Logger, projDir string, register func(secret string)) error {
	if !repository.AgeKeyExists(projDir) {
		return nil
	}
	names, err := repository.ListSecretNames(projDir)
	if err != nil {
		return fmt.Errorf("register secrets: %w", err)
	}
	registered := 0
	for _, name := range names {
		plain, err := repository.LoadSecret(projDir, name)
		if err != nil {
			// 未移行の v0.2 形式などは復号できない。実行は継続する。
			log.Debug("skip secret registration (decrypt failed)", "file", name, "err", err.Error())
			continue
		}
		register(plain)
		registered++
	}
	log.Debug("secrets registered for masking", "registered", registered, "total", len(names))
	return nil
}

// Migrate は config/passwd/ 配下の v0.2 形式 (S/MIME PEM) ファイルを
// 旧 RSA キーペアで復号し、age で再暗号化する。変換元は {name}.bak へ退避する。
// 復号値は register (Masker への登録) を経由させ、ログへの漏洩を防ぐ。
func Migrate(log *slog.Logger, out io.Writer, projDir string, register func(secret string)) error {
	unlock, err := repository.LockSecrets(projDir)
	if err != nil {
		return err
	}
	defer unlock()

	if !repository.AgeKeyExists(projDir) {
		return fmt.Errorf("age encrypt key is not generated (run `stfw secret keygen` first)")
	}

	// 退避した後で保存に失敗しないよう、鍵の組を先に確かめる
	if err := repository.ValidateAgeKeyPair(projDir); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	names, err := repository.ListSecretNames(projDir)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	migrated := 0
	for _, name := range names {
		raw, err := repository.ReadSecretFile(projDir, name)
		if err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		if !repository.IsLegacySecret(raw) {
			log.Debug("skip (not a v0.2 format secret)", "file", name)
			continue
		}

		plain, err := repository.DecryptLegacySecret(projDir, raw)
		if err != nil {
			return fmt.Errorf("migrate: %s: %w", name, err)
		}
		// v0.2 は `echo | openssl smime -encrypt` で保存するため末尾に改行が付く。
		// 再暗号化ではシークレット本体のみを保存する。
		plain = strings.TrimSuffix(plain, "\n")
		register(plain)

		if err := repository.BackupSecretFile(projDir, name); err != nil {
			return fmt.Errorf("migrate: %s: %w", name, err)
		}
		if err := repository.SaveSecret(projDir, name, plain); err != nil {
			return fmt.Errorf("migrate: %s: %w", name, err)
		}
		fmt.Fprintln(out, name)
		log.Info("secret migrated", "file", name, "backup", name+".bak")
		migrated++
	}

	log.Info("migrate completed", "migrated", migrated, "total", len(names))
	return nil
}
