// Package release 生成并校验 macOS App 的更新清单。
//
// 更新链路刻意保持"静态文件 + 一个签名"：
// 清单（latest.json）和安装包可以放在 S3、任意静态文件服务器或 GitHub Release，
// App 端只需要一个 URL 和一把 Ed25519 公钥，不需要额外的服务端接口。
//
// 签名覆盖版本号、最低系统版本和每个安装包的 sha256/大小/下载地址，
// 因此改了清单里的任何一项都必须在发布机器上重新签名。
package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const (
	// PayloadPrefix 是签名文本的第一行，带版本号以便将来改格式时能分辨。
	PayloadPrefix = "qclip-update-v1"
	// Product 必须与 App 的 CFBundleName 一致，防止拿别的产品的清单来更新。
	Product = "QClip"
	// Schema 是 latest.json 的结构版本。
	Schema = 1
)

// Artifact 是某个 CPU 架构对应的安装包。
type Artifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest 是 App 拉取的 latest.json。
type Manifest struct {
	Schema      int                 `json:"schema"`
	Product     string              `json:"product"`
	Version     string              `json:"version"`
	Build       int64               `json:"build"`
	MinOS       string              `json:"minOS"`
	Notes       string              `json:"notes,omitempty"`
	PublishedAt string              `json:"publishedAt,omitempty"`
	Artifacts   map[string]Artifact `json:"artifacts"`
	Signature   string              `json:"signature"`
}

// Payload 返回被签名的规范文本。
//
// 故意不用 JSON：Go 和 Swift 对 JSON 的空白、转义、键顺序处理不同，
// 用这种逐行格式，两边各写十行拼字符串就能保证字节完全一致。
// 架构按字典序排列，避免 map 遍历顺序带来的不确定性。
func Payload(m *Manifest) string {
	lines := []string{
		PayloadPrefix,
		"product=" + m.Product,
		"version=" + m.Version,
		fmt.Sprintf("build=%d", m.Build),
		"minOS=" + m.MinOS,
		// 发布说明会显示在更新弹窗里，必须一起签；否则更新源被攻破后
		// 虽然换不掉安装包，却能在"可信"的弹窗里塞任意文案。
		"notesSHA256=" + NotesHash(m.Notes),
	}
	arches := make([]string, 0, len(m.Artifacts))
	for arch := range m.Artifacts {
		arches = append(arches, arch)
	}
	sort.Strings(arches)
	for _, arch := range arches {
		art := m.Artifacts[arch]
		lines = append(lines, fmt.Sprintf("%s=%s:%d:%s", arch, strings.ToLower(art.SHA256), art.Size, art.URL))
	}
	return strings.Join(lines, "\n")
}

// NotesHash 返回发布说明的 sha256（小写 hex）。
//
// 说明是自由文本，直接拼进签名文本会引入换行/转义歧义，所以签它的哈希。
func NotesHash(notes string) string {
	sum := sha256.Sum256([]byte(notes))
	return hex.EncodeToString(sum[:])
}

// Sign 为清单计算 Ed25519 签名并写回 Signature 字段。
func Sign(m *Manifest, priv ed25519.PrivateKey) error {
	if len(priv) != ed25519.PrivateKeySize {
		return errors.New("release: invalid ed25519 private key")
	}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(Payload(m))))
	return nil
}

// Verify 校验清单的签名。只验签名，不校验安装包内容。
func Verify(m *Manifest, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("release: invalid ed25519 public key")
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return fmt.Errorf("release: signature is not base64: %w", err)
	}
	if !ed25519.Verify(pub, []byte(Payload(m)), sig) {
		return errors.New("release: bad signature")
	}
	return nil
}

// Validate 检查清单字段是否完整。签名正确不代表字段可用，
// 比如手工拼出来的清单可能没有 url。
func Validate(m *Manifest) error {
	if m.Schema != Schema {
		return fmt.Errorf("release: unsupported schema %d", m.Schema)
	}
	if m.Product != Product {
		return fmt.Errorf("release: product %q, want %q", m.Product, Product)
	}
	if strings.TrimSpace(m.Version) == "" {
		return errors.New("release: missing version")
	}
	if m.Build <= 0 {
		return errors.New("release: build must be positive")
	}
	if strings.TrimSpace(m.MinOS) == "" {
		return errors.New("release: missing minOS")
	}
	if len(m.Artifacts) == 0 {
		return errors.New("release: no artifacts")
	}
	for arch, art := range m.Artifacts {
		if strings.TrimSpace(art.URL) == "" {
			return fmt.Errorf("release: artifact %s has no url", arch)
		}
		if len(art.SHA256) != 64 {
			return fmt.Errorf("release: artifact %s has malformed sha256", arch)
		}
		if _, err := hex.DecodeString(art.SHA256); err != nil {
			return fmt.Errorf("release: artifact %s has malformed sha256", arch)
		}
		if art.Size <= 0 {
			return fmt.Errorf("release: artifact %s has non-positive size", arch)
		}
		if arch == "" {
			return errors.New("release: empty arch name")
		}
	}
	return nil
}

// HashFile 返回文件的 sha256（小写 hex）和字节数。
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// VerifyArtifact 校验下载下来的安装包与清单一致。
func VerifyArtifact(m *Manifest, arch, path string) error {
	art, ok := m.Artifacts[arch]
	if !ok {
		return fmt.Errorf("release: manifest has no artifact for %s", arch)
	}
	sum, size, err := HashFile(path)
	if err != nil {
		return err
	}
	if size != art.Size {
		return fmt.Errorf("release: size mismatch for %s: got %d, want %d", arch, size, art.Size)
	}
	if !strings.EqualFold(sum, art.SHA256) {
		return fmt.Errorf("release: sha256 mismatch for %s", arch)
	}
	return nil
}

// Merge 把 next 里没有的架构从 base 继承过来。
//
// 用途：在 Apple Silicon 和 Intel 机器上各构建一次，第二次合并出同时带两个架构的清单。
// next 的版本号等元数据优先。
func Merge(base, next *Manifest) *Manifest {
	if base == nil || base.Artifacts == nil {
		return next
	}
	if next.Artifacts == nil {
		next.Artifacts = map[string]Artifact{}
	}
	for arch, art := range base.Artifacts {
		if _, ok := next.Artifacts[arch]; !ok {
			next.Artifacts[arch] = art
		}
	}
	return next
}

// EncodePublicKey 返回给 App 内嵌用的 base64 公钥。
func EncodePublicKey(pub ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(pub)
}

// DecodePublicKey 解析 base64 公钥。
func DecodePublicKey(s string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("release: public key is not base64: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("release: public key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// EncodePrivateKey 把私钥编码为 base64 的 32 字节种子。
// 私钥文件由发布者自己保管（权限 0600），不要提交进仓库。
func EncodePrivateKey(priv ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(priv.Seed())
}

// DecodePrivateKey 解析 base64 私钥种子。
func DecodePrivateKey(s string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("release: private key is not base64: %w", err)
	}
	if len(raw) != ed25519.SeedSize {
		return nil, fmt.Errorf("release: private key seed is %d bytes, want %d", len(raw), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(raw), nil
}

// GenerateKey 生成一对新的签名密钥。
func GenerateKey() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// Marshal 把清单写成人类可读的 JSON。
func Marshal(m *Manifest) ([]byte, error) {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Parse 解析清单 JSON，不校验签名。
func Parse(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
