// Package auth 负责密码与会话令牌的加解密原语。
//
// 选 PBKDF2-HMAC-SHA256（标准库）而不是 argon2：少一个依赖，
// 在 60 万轮下对登录这种低频操作已经足够慢，能有效抬高离线爆破成本。
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	// 与 OWASP 对 PBKDF2-HMAC-SHA256 的建议一致。
	iterations = 600_000
	saltLen    = 16
	keyLen     = 32
	prefix     = "pbkdf2-sha256"
)

// HashPassword 返回可直接入库的编码串：pbkdf2-sha256$迭代次数$salt$hash。
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", fmt.Errorf("密码至少 8 位")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", prefix, iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword 做常数时间比较。任何解析失败都返回 false，
// 不区分"账号不存在"和"密码错误"——调用方也不该区分。
func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != prefix {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 || iter > 5_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// NewSessionToken 生成会话令牌，返回明文与入库用的哈希。
// 明文只存在于 cookie 里；库里只有哈希。
func NewSessionToken() (token, idHash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashSession(token), nil
}

// HashSession 计算会话令牌的存储形态。
func HashSession(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
