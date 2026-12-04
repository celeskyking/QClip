// Package envelope 实现三层信封加密：
//
//	KEK（服务端主密钥）包裹 DEK（每租户）包裹 CEK（每条内容）
//
// 内容本身用 CEK 做 AES-256-GCM。这样做的收益是：
//   - 拖库拿到 items 表也读不到正文；
//   - 删租户 = 删 DEK，密文立刻变成永久垃圾（crypto-shredding）；
//   - 换存储、迁移、备份都不用担心明文扩散。
//
// 注意：这不是端到端加密。服务端持有 KEK，因此能解密——
// 这是为了让服务端做索引与摘要，是 v1.1 明确接受的口径。
package envelope

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// KeySize 是所有对称密钥的长度（AES-256 的 32 字节）。
const KeySize = 32

var (
	// ErrKeySize 表示传入的密钥长度不是 32 字节。
	ErrKeySize = errors.New("envelope: key must be 32 bytes")
	// ErrMalformed 表示密文长度不足或结构不对。
	ErrMalformed = errors.New("envelope: malformed ciphertext")
	// ErrOpen 表示认证失败：密钥不对、AAD 不匹配，或密文被篡改。
	ErrOpen = errors.New("envelope: authentication failed")
)

// NewKey 生成一把随机对称密钥。
func NewKey() ([]byte, error) {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("envelope: generate key: %w", err)
	}
	return k, nil
}

// NewToken 生成一个给设备/agent 用的不透明令牌（32 字节随机，base64url 编码）。
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("envelope: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken 返回令牌的存储形态。数据库里只存哈希，泄漏也换不回令牌。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Seal 用 key 加密 plaintext，AAD 参与认证。
// 输出格式为 nonce(12) || ciphertext || tag(16)。
func Seal(key, plaintext, aad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("envelope: nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, aad), nil
}

// Open 解开 Seal 的输出。任何一位被改动都会返回 ErrOpen。
func Open(key, sealed, aad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrMalformed
	}
	nonce, body := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	out, err := gcm.Open(nil, nonce, body, aad)
	if err != nil {
		return nil, ErrOpen
	}
	return out, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, ErrKeySize
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("envelope: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("envelope: gcm: %w", err)
	}
	return gcm, nil
}

// ParseKey 接受 hex（64 字符）或 base64（标准或 url 变体）形式的 32 字节密钥。
// 让运维可以用 `openssl rand -hex 32` 或 `openssl rand -base64 32` 任一种生成。
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("envelope: empty key")
	}
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == KeySize {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == KeySize {
			return b, nil
		}
	}
	return nil, fmt.Errorf("envelope: cannot parse key of length %d", len(s))
}

// SHA256Hex 返回十六进制摘要，用于内容寻址与去重。
func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
