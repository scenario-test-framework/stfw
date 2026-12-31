package repository

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/smallstep/pkcs7"
)

// 暗号化キーの配置 (v0.2 の passwd_spec と同じ config/encrypt/ 配下)。
// v1.0 では age キーペアを key.txt / key.txt.pub として保存する。
const (
	secretKeyDirName     = "encrypt"
	ageKeyFileName       = "key.txt"
	ageRecipientFileName = "key.txt.pub"

	// v0.2 の openssl RSA キーペア (migrate の読込にのみ使用)
	legacyDecryptKeyName = "decrypt_key"
	legacyEncryptKeyName = "encrypt_key"

	secretDirName = "passwd"

	// 一時ファイルの接頭辞。secret の名前 ({host}-{user}) は必ず "-" を含むため、"-" を含めなければ衝突しない
	secretTempPrefix = ".stfwtmp"

	// legacyPKCS7Header は v0.2 の openssl smime -outform PEM 出力の先頭行。
	legacyPKCS7Header = "-----BEGIN PKCS7-----"
)

// SecretKeyDir は暗号化キーディレクトリのパスを返す。
func SecretKeyDir(projDir string) string {
	return filepath.Join(projDir, "config", secretKeyDirName)
}

// AgeKeyPath は age 秘密鍵ファイルのパスを返す。
func AgeKeyPath(projDir string) string {
	return filepath.Join(SecretKeyDir(projDir), ageKeyFileName)
}

// AgeRecipientPath は age 受信者公開鍵ファイルのパスを返す。
func AgeRecipientPath(projDir string) string {
	return filepath.Join(SecretKeyDir(projDir), ageRecipientFileName)
}

// AgeKeyExists は age 秘密鍵の存在を判定する。
// v0.2 はキーディレクトリの存在で判定していたが、v1.0 では migrate 時に
// 旧キーと共存させるため鍵ファイル単位で判定する。
func AgeKeyExists(projDir string) bool {
	_, err := os.Stat(AgeKeyPath(projDir))
	return err == nil
}

// LockSecrets は鍵と secret の更新をプロセス間で直列化する。返した関数で解放する。
// 鍵の入れ替え中に登録・更新された secret が失われるのを防ぐ。
// OS のファイルロックのため、プロセスが強制終了しても残らない。
func LockSecrets(projDir string) (func(), error) {
	dir := filepath.Join(projDir, ".stfw") // git 管理対象外の作業領域
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "secret.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("secret lock: %w", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("secret lock: %w", err)
	}
	return func() { _ = f.Close() }, nil // 閉じるとロックも外れる
}

// GenerateAgeKey は age (耐量子の MLKEM768-X25519) キーペアを生成して保存し、受信者公開鍵を返す。
// 秘密鍵 key.txt は 0600、公開鍵 key.txt.pub は 0644 で保存する。
func GenerateAgeKey(projDir string) (string, error) {
	key, recipient, err := newAgeKey()
	if err != nil {
		return "", err
	}
	if err := saveAgeKey(projDir, key, recipient); err != nil {
		return "", err
	}
	return recipient, nil
}

// newAgeKey は新しい鍵を生成し、key.txt の内容と受信者公開鍵を返す。
func newAgeKey() (key, recipient string, err error) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		return "", "", fmt.Errorf("generate age identity: %w", err)
	}
	recipient = identity.Recipient().String()

	// age-keygen と同じレイアウト (コメント行 + 秘密鍵 1 行)
	key = fmt.Sprintf("# created: %s\n# public key: %s\n%s\n",
		time.Now().Format(time.RFC3339), recipient, identity.String())
	return key, recipient, nil
}

// saveAgeKey は秘密鍵 → 公開鍵の順に保存する。
// 間で止まって組が食い違ったら、SaveSecret が登録を拒否する (checkAgeKeyPair)。
func saveAgeKey(projDir, key, recipient string) error {
	if err := os.MkdirAll(SecretKeyDir(projDir), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(AgeKeyPath(projDir), []byte(key), 0o600); err != nil {
		return err
	}
	return writeFileAtomic(AgeRecipientPath(projDir), []byte(recipient+"\n"), 0o644)
}

// AgeKeyRotation は鍵の入れ替え 1 回分の状態。
type AgeKeyRotation struct {
	Recipient  string // 新しい受信者公開鍵
	BackupPath string // 入れ替え前の秘密鍵の退避先

	projDir string
	key     string // 新しい鍵だけの key.txt の内容
}

// BeginAgeKeyRotation は新しい鍵を生成し、key.txt を「新しい鍵 + いまの鍵」にする。
// 再暗号化の途中で止まっても、すべての secret を復号できる状態を保つため。
func BeginAgeKeyRotation(projDir string) (*AgeKeyRotation, error) {
	current, err := os.ReadFile(AgeKeyPath(projDir))
	if err != nil {
		return nil, err
	}
	key, recipient, err := newAgeKey()
	if err != nil {
		return nil, err
	}

	// 同じ秒に再実行しても前の退避を上書きしないよう、名前が空くまで連番を付ける
	base := fmt.Sprintf("%s.%s", AgeKeyPath(projDir), time.Now().Format("20060102150405"))
	backup := base + ".bak"
	for n := 2; ; n++ {
		if _, err := os.Lstat(backup); os.IsNotExist(err) {
			break
		} else if err != nil {
			return nil, err
		}
		backup = fmt.Sprintf("%s-%d.bak", base, n)
	}
	if err := writeFileAtomic(backup, current, 0o600); err != nil {
		return nil, fmt.Errorf("backup age key: %w", err)
	}
	if err := saveAgeKey(projDir, key+string(current), recipient); err != nil {
		return nil, fmt.Errorf("the previous private key is also in %s: %w", backup, err)
	}
	return &AgeKeyRotation{Recipient: recipient, BackupPath: backup, projDir: projDir, key: key}, nil
}

// Finish は、すべての secret が新しい鍵だけで復号できることを確かめてから、key.txt を新しい鍵だけにする。
// 確かめられなければ key.txt に両方の鍵を残す。
func (r *AgeKeyRotation) Finish() error {
	identities, err := age.ParseIdentities(strings.NewReader(r.key))
	if err != nil {
		return err
	}
	names, err := ListRotatableSecretNames(r.projDir)
	if err != nil {
		return err
	}
	for _, name := range names {
		raw, err := ReadSecretFile(r.projDir, name)
		if err != nil {
			return err
		}
		if _, err := decryptAge(raw, identities); err != nil {
			return fmt.Errorf("%s: %w", SecretPath(r.projDir, name), err)
		}
	}
	return writeFileAtomic(AgeKeyPath(r.projDir), []byte(r.key), 0o600)
}

// IsPostQuantumAgeKey は、いまの受信者公開鍵が耐量子鍵かを判定する。
func IsPostQuantumAgeKey(projDir string) (bool, error) {
	recipient, err := loadAgeRecipient(projDir)
	if err != nil {
		return false, err
	}
	_, ok := recipient.(*age.HybridRecipient)
	return ok, nil
}

// writeFileAtomic は同じディレクトリの一時ファイルへ書いてから置き換える。
// 途中で止まったときに、既存の鍵や secret を壊さないため。
// シンボリックリンクはリンク先を置き換える (リンク自体は残す)。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		path = target
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), secretTempPrefix+"*.bak") // 残っても ListSecretNames が除外する名前
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // 置き換え後は存在しないため失敗してよい

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// SecretDir はシークレットファイルディレクトリのパスを返す。
func SecretDir(projDir string) string {
	return filepath.Join(projDir, "config", secretDirName)
}

// SecretPath はシークレットファイル (config/passwd/{host}-{user}) のパスを返す。
func SecretPath(projDir, name string) string {
	return filepath.Join(SecretDir(projDir), name)
}

// SecretExists はシークレットファイルの存在を判定する。
func SecretExists(projDir, name string) bool {
	_, err := os.Stat(SecretPath(projDir, name))
	return err == nil
}

// SaveSecret はシークレットを age で暗号化して保存する。
// 出力は ASCII armor 形式 (v0.2 の PEM 同様にテキストで扱えるようにする)。
func SaveSecret(projDir, name, secret string) error {
	recipient, err := loadAgeRecipient(projDir)
	if err != nil {
		return err
	}
	if err := checkAgeKeyPair(projDir, recipient); err != nil {
		return err
	}
	if err := os.MkdirAll(SecretDir(projDir), 0o755); err != nil {
		return err
	}

	var buf bytes.Buffer
	armorWriter := armor.NewWriter(&buf)
	encWriter, err := age.Encrypt(armorWriter, recipient)
	if err != nil {
		return fmt.Errorf("age encrypt: %w", err)
	}
	if _, err := io.WriteString(encWriter, secret); err != nil {
		return fmt.Errorf("age encrypt: %w", err)
	}
	if err := encWriter.Close(); err != nil {
		return fmt.Errorf("age encrypt: %w", err)
	}
	if err := armorWriter.Close(); err != nil {
		return fmt.Errorf("age encrypt: %w", err)
	}
	buf.WriteByte('\n')

	return writeFileAtomic(SecretPath(projDir, name), buf.Bytes(), 0o600)
}

// LoadSecret はシークレットを復号して返す。
// v0.2 形式 (S/MIME PEM) のファイルは復号できないため migrate を促す。
//
// 暗号文と鍵を読む間に鍵が入れ替わると組が合わず復号できないため、失敗したら読み直す。
// 読み取り専用の環境でも使えるよう、ロックは取らない。
func LoadSecret(projDir, name string) (string, error) {
	const attempts = 3
	var plain string
	var err error
	for range attempts {
		if plain, err = loadSecretOnce(projDir, name); err == nil {
			return plain, nil
		}
	}
	return "", err
}

func loadSecretOnce(projDir, name string) (string, error) {
	path := SecretPath(projDir, name)
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if IsLegacySecret(raw) {
		return "", fmt.Errorf("%s is a v0.2 format secret (run `stfw secret migrate` first)", path)
	}

	identities, err := loadAgeIdentities(projDir)
	if err != nil {
		return "", err
	}
	plain, err := decryptAge(raw, identities)
	if err != nil {
		return "", fmt.Errorf("age decrypt: %s: %w", path, err)
	}
	return plain, nil
}

// decryptAge は ASCII armor 形式の age データを復号する。
func decryptAge(raw []byte, identities []age.Identity) (string, error) {
	decReader, err := age.Decrypt(armor.NewReader(bytes.NewReader(raw)), identities...)
	if err != nil {
		return "", err
	}
	plain, err := io.ReadAll(decReader)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// ListSecretNames は config/passwd/ 配下のシークレット名一覧を昇順で返す。
// 退避済みの *.bak は除外する。ディレクトリが無い場合は空を返す。
func ListSecretNames(projDir string) ([]string, error) {
	entries, err := os.ReadDir(SecretDir(projDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".bak") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// ListRotatableSecretNames は鍵の入れ替えの対象 (age 形式の secret) の一覧を昇順で返す。
// 名前が .bak で終わるユーザーの secret も含める。migrate が退避した .bak は v0.2 形式のため含まれない。
func ListRotatableSecretNames(projDir string) ([]string, error) {
	entries, err := os.ReadDir(SecretDir(projDir)) // 名前の昇順で返る
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || isSecretTempFile(e.Name()) {
			continue
		}
		raw, err := ReadSecretFile(projDir, e.Name())
		if err != nil {
			return nil, err
		}
		// .bak でないものは、壊れていても対象に含めて復号エラーで気付けるようにする
		if IsLegacySecret(raw) || (strings.HasSuffix(e.Name(), ".bak") && !bytes.HasPrefix(bytes.TrimSpace(raw), []byte(armor.Header))) {
			continue
		}
		names = append(names, e.Name())
	}
	return names, nil
}

// isSecretTempFile は writeFileAtomic の一時ファイル (中断時の残り) かを判定する。
func isSecretTempFile(name string) bool {
	return strings.HasPrefix(name, secretTempPrefix) && !strings.Contains(name, "-")
}

// IsLegacySecret は v0.2 形式 (openssl smime の PKCS7 PEM) かを判定する。
func IsLegacySecret(raw []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(raw), []byte(legacyPKCS7Header))
}

// ReadSecretFile はシークレットファイルの生データを読み込む。
func ReadSecretFile(projDir, name string) ([]byte, error) {
	return os.ReadFile(SecretPath(projDir, name))
}

// BackupSecretFile はシークレットファイルを {name}.bak へ退避する。
func BackupSecretFile(projDir, name string) error {
	path := SecretPath(projDir, name)
	return os.Rename(path, path+".bak")
}

// DecryptLegacySecret は v0.2 形式 (S/MIME CMS EnvelopedData, PEM) のデータを
// 旧 RSA キーペア (config/encrypt/{encrypt_key,decrypt_key}) で復号する。
// v0.2 の `openssl smime -decrypt -binary -inform PEM -inkey decrypt_key` 相当。
func DecryptLegacySecret(projDir string, raw []byte) (string, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return "", fmt.Errorf("legacy secret: PEM decode failed")
	}
	p7, err := pkcs7.Parse(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("legacy secret: pkcs7 parse: %w", err)
	}

	cert, key, err := loadLegacyKeyPair(projDir)
	if err != nil {
		return "", err
	}
	plain, err := p7.Decrypt(cert, key)
	if err != nil {
		return "", fmt.Errorf("legacy secret: pkcs7 decrypt: %w", err)
	}
	return string(plain), nil
}

// loadLegacyKeyPair は v0.2 の openssl キーペアを読み込む
// (encrypt_key = X.509 証明書, decrypt_key = PKCS#8 RSA 秘密鍵)。
func loadLegacyKeyPair(projDir string) (*x509.Certificate, any, error) {
	certPath := filepath.Join(SecretKeyDir(projDir), legacyEncryptKeyName)
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, fmt.Errorf("legacy encrypt key: %w", err)
	}
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil {
		return nil, nil, fmt.Errorf("legacy encrypt key: %s: PEM decode failed", certPath)
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("legacy encrypt key: %s: %w", certPath, err)
	}

	keyPath := filepath.Join(SecretKeyDir(projDir), legacyDecryptKeyName)
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("legacy decrypt key: %w", err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, nil, fmt.Errorf("legacy decrypt key: %s: PEM decode failed", keyPath)
	}
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		// openssl のバージョンによっては PKCS#1 (BEGIN RSA PRIVATE KEY) の場合がある
		if rsaKey, rsaErr := x509.ParsePKCS1PrivateKey(keyBlock.Bytes); rsaErr == nil {
			return cert, rsaKey, nil
		}
		return nil, nil, fmt.Errorf("legacy decrypt key: %s: %w", keyPath, err)
	}
	return cert, key, nil
}

// loadAgeRecipient は key.txt.pub から受信者公開鍵を読み込む。
func loadAgeRecipient(projDir string) (age.Recipient, error) {
	raw, err := os.ReadFile(AgeRecipientPath(projDir))
	if err != nil {
		return nil, fmt.Errorf("encrypt key is not generated (run `stfw secret keygen` first): %w", err)
	}
	recipients, err := age.ParseRecipients(bytes.NewReader(raw)) //nolint:staticcheck // SA1019: v1.11 以前が作った X25519 公開鍵も使えるようにする
	if err != nil {
		return nil, fmt.Errorf("%s: %w", AgeRecipientPath(projDir), err)
	}
	if len(recipients) == 0 {
		return nil, fmt.Errorf("%s: no recipients", AgeRecipientPath(projDir))
	}
	return recipients[0], nil
}

// ValidateAgeKeyPair は、保存されている公開鍵と秘密鍵の組を確かめる。
func ValidateAgeKeyPair(projDir string) error {
	recipient, err := loadAgeRecipient(projDir)
	if err != nil {
		return err
	}
	return checkAgeKeyPair(projDir, recipient)
}

// checkAgeKeyPair は、公開鍵に対応する秘密鍵が key.txt にあるかを確かめる。
// 鍵の生成が途中で止まるなどして食い違ったまま、復号できない secret を保存しないため。
// 秘密鍵を置かず公開鍵だけで登録する環境では確かめられないため、そのまま通す。
func checkAgeKeyPair(projDir string, recipient age.Recipient) error {
	if !AgeKeyExists(projDir) {
		return nil
	}
	identities, err := loadAgeIdentities(projDir)
	if err != nil {
		return err
	}
	want := fmt.Sprint(recipient)
	for _, identity := range identities {
		switch i := identity.(type) {
		case *age.HybridIdentity:
			if i.Recipient().String() == want {
				return nil
			}
		case *age.X25519Identity:
			if i.Recipient().String() == want {
				return nil
			}
		}
	}
	return fmt.Errorf("%s does not match %s (restore the public key: it is written in the \"# public key:\" line of the private key file)",
		AgeRecipientPath(projDir), AgeKeyPath(projDir))
}

// loadAgeIdentities は key.txt から秘密鍵を読み込む。
func loadAgeIdentities(projDir string) ([]age.Identity, error) {
	raw, err := os.ReadFile(AgeKeyPath(projDir))
	if err != nil {
		return nil, fmt.Errorf("encrypt key is not generated (run `stfw secret keygen` first): %w", err)
	}
	identities, err := age.ParseIdentities(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", AgeKeyPath(projDir), err)
	}
	return identities, nil
}
