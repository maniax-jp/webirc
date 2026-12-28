// Package password は、ログイン用パスワードのハッシュを作り、照合する。
//
// 設定ファイルに書く形は「argon2id:メモリ:回数:並列数:ソルト:ハッシュ」。
// docker compose や Ansible が特別扱いする「$」を使わないように、よくある形式とは区切りを変えてある。
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// OWASP が最小の構成として挙げている値。コンテナのメモリを 256 MB に抑えるため、メモリは大きくしない。
const (
	memoryKiB = 19 * 1024
	passes    = 2
	threads   = 1

	saltLen = 16
	keyLen  = 32
)

// ErrFormat は、ハッシュの形が正しくないことを示す。
var ErrFormat = errors.New("パスワードのハッシュの形が正しくありません")

type hash struct {
	memory  uint32
	passes  uint32
	threads uint8
	salt    []byte
	key     []byte
}

// Hash は、パスワードから設定ファイルに書くハッシュを作る。
func Hash(password string) string {
	h := hash{memory: memoryKiB, passes: passes, threads: threads, salt: make([]byte, saltLen)}
	rand.Read(h.salt) // Go 1.24 から、失敗すると処理を止める(エラーは返らない)
	h.key = h.derive(password)
	return h.String()
}

// Verify は、パスワードがハッシュと一致するかを調べる。1 回に 19 MB のメモリを使う。
func Verify(encoded, password string) (bool, error) {
	h, err := parse(encoded)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(h.key, h.derive(password)) == 1, nil
}

// Check は、ハッシュの形が正しいかだけを調べる。
func Check(encoded string) error {
	_, err := parse(encoded)
	return err
}

func (h hash) derive(password string) []byte {
	return argon2.IDKey([]byte(password), h.salt, h.passes, h.memory, h.threads, keyLen)
}

func (h hash) String() string {
	return strings.Join([]string{
		"argon2id",
		strconv.FormatUint(uint64(h.memory), 10),
		strconv.FormatUint(uint64(h.passes), 10),
		strconv.FormatUint(uint64(h.threads), 10),
		base64.RawURLEncoding.EncodeToString(h.salt),
		base64.RawURLEncoding.EncodeToString(h.key),
	}, ":")
}

func parse(encoded string) (hash, error) {
	f := strings.Split(encoded, ":")
	if len(f) != 6 || f[0] != "argon2id" {
		return hash{}, ErrFormat
	}
	memory, err1 := strconv.ParseUint(f[1], 10, 32)
	passes, err2 := strconv.ParseUint(f[2], 10, 32)
	threads, err3 := strconv.ParseUint(f[3], 10, 8)
	salt, err4 := base64.RawURLEncoding.DecodeString(f[4])
	key, err5 := base64.RawURLEncoding.DecodeString(f[5])
	if errors.Join(err1, err2, err3, err4, err5) != nil {
		return hash{}, ErrFormat
	}
	// 書き間違いで、メモリを使い切ったり終わらなくなったりしないようにする
	if memory < 8 || memory > 128*1024 || passes < 1 || passes > 20 || threads < 1 || len(salt) < 8 || len(key) != keyLen {
		return hash{}, ErrFormat
	}
	return hash{memory: uint32(memory), passes: uint32(passes), threads: uint8(threads), salt: salt, key: key}, nil
}
