// Command qclip-release 生成 QClip 的更新清单，并对清单签名。
//
// 它只做发布链路里"必须在本机做"的三件事：生成密钥、算哈希、签名。
// 打包和上传交给 scripts/release.sh，因为 upload 的目标（S3 / GitHub / 静态目录）
// 千差万别，用 shell 拼比在 Go 里堆一堆云厂商 SDK 更简单。
//
// 用法：
//
//	qclip-release keygen   -out keys
//	qclip-release manifest -key keys/update-ed25519.key -version 0.3.0 -build 202612050101 \
//	                       -arch arm64 -zip dist/QClip-0.3.0.zip -url https://... \
//	                       -out dist/releases/latest.json
//	qclip-release verify   -pub keys/update-ed25519.pub -manifest dist/releases/latest.json
package main

import (
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/release"
)

const usage = `qclip-release — build and sign the macOS app update manifest

usage:
  qclip-release keygen   -out DIR [-force]
  qclip-release pubkey   -key FILE
  qclip-release manifest -key FILE -version V -build N -arch ARCH -zip FILE -url URL -out FILE
                         [-minOS 13.0] [-notes TEXT | -notes-file FILE] [-merge FILE]
                         [-published-at RFC3339]
  qclip-release verify   -pub FILE -manifest FILE [-zip FILE -arch ARCH]

notes:
  -key/-pub accept either a file path or a base64 string.
  The private key must never be committed; .gitignore already covers *.key.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "keygen":
		err = runKeygen(os.Args[2:])
	case "pubkey":
		err = runPubkey(os.Args[2:])
	case "manifest":
		err = runManifest(os.Args[2:])
	case "verify":
		err = runVerify(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "qclip-release: %v\n", err)
		os.Exit(1)
	}
}

func runKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	out := fs.String("out", "keys", "directory to write the key pair into")
	force := fs.Bool("force", false, "overwrite an existing key pair (rotates the update signing key)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	keyPath := filepath.Join(*out, "update-ed25519.key")
	pubPath := filepath.Join(*out, "update-ed25519.pub")
	if !*force {
		if _, err := os.Stat(keyPath); err == nil {
			return fmt.Errorf("%s already exists (use -force to rotate, but existing apps will then reject new updates)", keyPath)
		}
	}

	pub, priv, err := release.GenerateKey()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, []byte(release.EncodePrivateKey(priv)+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(pubPath, []byte(release.EncodePublicKey(pub)+"\n"), 0o644); err != nil {
		return err
	}

	fmt.Printf("wrote %s (0600, keep it secret)\n", keyPath)
	fmt.Printf("wrote %s\n\n", pubPath)
	fmt.Println("public key to embed at build time:")
	fmt.Println(release.EncodePublicKey(pub))
	fmt.Println()
	fmt.Println("build the app with:")
	fmt.Printf("  CTX_UPDATE_PUBKEY=$(cat %s) ./macapp/build.sh\n", pubPath)
	fmt.Println()
	fmt.Println("back up the .key file now: if it is lost, already-installed apps")
	fmt.Println("cannot be updated to a build signed with a new key (they would")
	fmt.Println("reject it) — you would have to ship a new public key by hand.")
	return nil
}

// runPubkey 从私钥推导公钥。CI 里只存私钥 secret 时用它生成构建要注入的公钥，
// 避免维护两份互相可能写错的 secret。
func runPubkey(args []string) error {
	fs := flag.NewFlagSet("pubkey", flag.ContinueOnError)
	key := fs.String("key", "", "Ed25519 private key (file path or base64)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *key == "" {
		return errors.New("missing -key")
	}
	priv, err := readPrivateKey(*key)
	if err != nil {
		return err
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return errors.New("unexpected public key type")
	}
	fmt.Println(release.EncodePublicKey(pub))
	return nil
}

func runManifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	key := fs.String("key", "", "Ed25519 private key (file path or base64)")
	version := fs.String("version", "", "marketing version, e.g. 0.3.0")
	build := fs.Int64("build", 0, "CFBundleVersion, must increase with every release")
	minOS := fs.String("minOS", "13.0", "minimum macOS version")
	arch := fs.String("arch", "", "CPU architecture of this artifact: arm64 or x86_64")
	zipPath := fs.String("zip", "", "path to the .zip (or any regular file) being published")
	url := fs.String("url", "", "public download URL of the artifact")
	notes := fs.String("notes", "", "release notes (plain text)")
	notesFile := fs.String("notes-file", "", "read release notes from a file instead of -notes")
	out := fs.String("out", "", "where to write latest.json")
	merge := fs.String("merge", "", "merge artifacts from an existing manifest (for the other architecture)")
	publishedAt := fs.String("published-at", "", "RFC3339 timestamp; defaults to now")
	if err := fs.Parse(args); err != nil {
		return err
	}

	missing := []string{}
	for name, value := range map[string]string{
		"key": *key, "version": *version, "arch": *arch, "zip": *zipPath, "url": *url, "out": *out,
	} {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, "-"+name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required flags: %s", strings.Join(missing, ", "))
	}
	if *build <= 0 {
		return errors.New("-build must be a positive integer (it is CFBundleVersion)")
	}
	if *arch != "arm64" && *arch != "x86_64" {
		return fmt.Errorf("-arch must be arm64 or x86_64, got %q", *arch)
	}

	priv, err := readPrivateKey(*key)
	if err != nil {
		return err
	}

	sum, size, err := release.HashFile(*zipPath)
	if err != nil {
		return err
	}

	stamp := *publishedAt
	if stamp == "" {
		stamp = time.Now().UTC().Format(time.RFC3339)
	}
	m := &release.Manifest{
		Schema:      release.Schema,
		Product:     release.Product,
		Version:     *version,
		Build:       *build,
		MinOS:       *minOS,
		PublishedAt: stamp,
		Artifacts: map[string]release.Artifact{
			*arch: {URL: *url, SHA256: sum, Size: size},
		},
	}
	if *notesFile != "" {
		data, err := os.ReadFile(*notesFile)
		if err != nil {
			return err
		}
		m.Notes = strings.TrimSpace(string(data))
	} else {
		m.Notes = strings.TrimSpace(*notes)
	}

	if *merge != "" {
		data, err := os.ReadFile(*merge)
		if err != nil {
			return err
		}
		base, err := release.Parse(data)
		if err != nil {
			return err
		}
		m = release.Merge(base, m)
	}

	if err := release.Validate(m); err != nil {
		return err
	}
	if err := release.Sign(m, priv); err != nil {
		return err
	}
	data, err := release.Marshal(m)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(*out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}

	fmt.Printf("manifest: %s\n", *out)
	fmt.Printf("  version %s (build %d, minOS %s)\n", m.Version, m.Build, m.MinOS)
	for _, a := range sortedArches(m) {
		art := m.Artifacts[a]
		fmt.Printf("  %-6s %s  %d bytes  %s\n", a, art.SHA256[:16]+"…", art.Size, art.URL)
	}
	fmt.Println("  signed with ed25519")
	return nil
}

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	pub := fs.String("pub", "", "Ed25519 public key (file path or base64)")
	manifestPath := fs.String("manifest", "", "path to latest.json")
	zipPath := fs.String("zip", "", "optional artifact to check against the manifest")
	arch := fs.String("arch", "", "required when -zip is given")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *pub == "" || *manifestPath == "" {
		return errors.New("missing -pub or -manifest")
	}

	pubKey, err := readPublicKey(*pub)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*manifestPath)
	if err != nil {
		return err
	}
	m, err := release.Parse(data)
	if err != nil {
		return err
	}
	if err := release.Verify(m, pubKey); err != nil {
		return err
	}
	if err := release.Validate(m); err != nil {
		return err
	}
	if *zipPath != "" {
		if *arch == "" {
			return errors.New("-zip requires -arch")
		}
		if err := release.VerifyArtifact(m, *arch, *zipPath); err != nil {
			return err
		}
	}
	fmt.Printf("OK %s build=%d arches=%s\n", m.Version, m.Build, strings.Join(sortedArches(m), ","))
	return nil
}

func readPrivateKey(value string) (ed25519.PrivateKey, error) {
	raw, err := readKeyMaterial(value)
	if err != nil {
		return nil, err
	}
	return release.DecodePrivateKey(string(raw))
}

func readPublicKey(value string) (ed25519.PublicKey, error) {
	raw, err := readKeyMaterial(value)
	if err != nil {
		return nil, err
	}
	return release.DecodePublicKey(string(raw))
}

// readKeyMaterial 既接受文件路径，也接受直接粘贴的 base64，方便 CI 里用 secret 注入。
// base64 里本来就可能出现 "/"，所以不能靠字符判断，先看是不是文件，再交给解码器报错。
func readKeyMaterial(value string) ([]byte, error) {
	if info, err := os.Stat(value); err == nil && !info.IsDir() {
		return os.ReadFile(value)
	}
	return []byte(strings.TrimSpace(value)), nil
}

func sortedArches(m *release.Manifest) []string {
	arches := make([]string, 0, len(m.Artifacts))
	for a := range m.Artifacts {
		arches = append(arches, a)
	}
	sort.Strings(arches)
	return arches
}
