// Package sign 签发短时下载 URL。
//
// 用途：agent 的 materialize 工具需要把文件交给 CLI 去下载，
// 但它不该把明文或 bearer token 塞进参数里。所以签发一个
// 5 分钟有效的 HMAC 链接，撤销靠过期。
package sign

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// ErrBadSignature 表示签名不匹配或已过期。
var ErrBadSignature = errors.New("sign: bad or expired signature")

// Signer 持有签名密钥。密钥由 KEK 派生，避免再引入一个需要保管的秘密。
type Signer struct {
	secret []byte
}

// New 用给定的种子派生签名密钥（HKDF 的简化版：HMAC-SHA256）。
func New(seed []byte) *Signer {
	mac := hmac.New(sha256.New, seed)
	mac.Write([]byte("ctx/url-signing/v1"))
	return &Signer{secret: mac.Sum(nil)}
}

// URL 返回带 exp 与 sig 查询参数的完整地址。
func (s *Signer) URL(base, path string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	sig := s.sign(path, exp)
	return fmt.Sprintf("%s%s?exp=%d&sig=%s", base, path, exp, sig)
}

// Verify 校验查询参数里的 exp 与 sig。
func (s *Signer) Verify(path string, q url.Values) error {
	expRaw := q.Get("exp")
	sig := q.Get("sig")
	if expRaw == "" || sig == "" {
		return ErrBadSignature
	}
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	if time.Now().Unix() > exp {
		return ErrBadSignature
	}
	want := s.sign(path, exp)
	// 定长比较，避免时序侧信道。
	got, err := hex.DecodeString(sig)
	if err != nil {
		return ErrBadSignature
	}
	if !hmac.Equal(got, mustHexDecode(want)) {
		return ErrBadSignature
	}
	return nil
}

func (s *Signer) sign(path string, exp int64) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(path))
	mac.Write([]byte("|"))
	mac.Write([]byte(strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func mustHexDecode(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return b
}
