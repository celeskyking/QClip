package release

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleManifest() *Manifest {
	return &Manifest{
		Schema:      Schema,
		Product:     Product,
		Version:     "0.3.0",
		Build:       202612050101,
		MinOS:       "13.0",
		Notes:       "修好了面板在副屏上的位置",
		PublishedAt: "2026-12-05T01:00:00Z",
		Artifacts: map[string]Artifact{
			"x86_64": {
				URL:    "https://example.com/QClip-0.3.0-x86_64.zip",
				SHA256: strings.Repeat("b", 64),
				Size:   2048,
			},
			"arm64": {
				URL:    "https://example.com/QClip-0.3.0-arm64.zip",
				SHA256: strings.Repeat("a", 64),
				Size:   1024,
			},
		},
	}
}

// Payload 的字节序列必须与 macapp/Sources/UpdateCore.swift 完全一致，
// 这个快照测试同时锁住了 Go 端和 Swift 端（Swift 端有对应自检脚本）。
func TestPayloadIsStable(t *testing.T) {
	want := strings.Join([]string{
		"qclip-update-v1",
		"product=QClip",
		"version=0.3.0",
		"build=202612050101",
		"minOS=13.0",
		"notesSHA256=725c2bab41cbce5d00f282086e3e67e8571de9354508cc6004b34c0949f08ffb",
		"arm64=" + strings.Repeat("a", 64) + ":1024:https://example.com/QClip-0.3.0-arm64.zip",
		"x86_64=" + strings.Repeat("b", 64) + ":2048:https://example.com/QClip-0.3.0-x86_64.zip",
	}, "\n")

	if got := Payload(sampleManifest()); got != want {
		t.Fatalf("payload mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestPayloadSortsArchitectures(t *testing.T) {
	m := sampleManifest()
	first := Payload(m)
	for i := 0; i < 20; i++ {
		if got := Payload(m); got != first {
			t.Fatalf("payload is not deterministic on iteration %d", i)
		}
	}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	pub, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m := sampleManifest()
	if err := Sign(m, priv); err != nil {
		t.Fatal(err)
	}
	if m.Signature == "" {
		t.Fatal("signature is empty")
	}
	if err := Verify(m, pub); err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	pub, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m := sampleManifest()
	if err := Sign(m, priv); err != nil {
		t.Fatal(err)
	}

	cases := map[string]func(*Manifest){
		"version": func(m *Manifest) { m.Version = "0.4.0" },
		"url": func(m *Manifest) {
			m.Artifacts["arm64"] = Artifact{URL: "https://evil.example/x.zip", SHA256: strings.Repeat("a", 64), Size: 1024}
		},
		"size": func(m *Manifest) {
			m.Artifacts["arm64"] = Artifact{URL: m.Artifacts["arm64"].URL, SHA256: strings.Repeat("a", 64), Size: 1}
		},
		"extra": func(m *Manifest) {
			m.Artifacts["arm64"] = Artifact{URL: "https://example.com/x.zip", SHA256: strings.Repeat("c", 64), Size: 1}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			clone := *m
			clone.Artifacts = map[string]Artifact{}
			for k, v := range m.Artifacts {
				clone.Artifacts[k] = v
			}
			mutate(&clone)
			if err := Verify(&clone, pub); err == nil {
				t.Fatal("tampered manifest verified")
			}
		})
	}
}

func TestVerifyRejectsWrongKey(t *testing.T) {
	_, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m := sampleManifest()
	if err := Sign(m, priv); err != nil {
		t.Fatal(err)
	}
	if err := Verify(m, otherPub); err == nil {
		t.Fatal("manifest verified with the wrong public key")
	}
}

func TestValidate(t *testing.T) {
	m := sampleManifest()
	if err := Validate(m); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}

	bad := sampleManifest()
	bad.Artifacts["arm64"] = Artifact{URL: "", SHA256: strings.Repeat("a", 64), Size: 1}
	if err := Validate(bad); err == nil {
		t.Fatal("empty url accepted")
	}

	bad = sampleManifest()
	bad.Artifacts["arm64"] = Artifact{URL: "https://example.com/x.zip", SHA256: "short", Size: 1}
	if err := Validate(bad); err == nil {
		t.Fatal("malformed sha256 accepted")
	}

	bad = sampleManifest()
	bad.Product = "Other"
	if err := Validate(bad); err == nil {
		t.Fatal("wrong product accepted")
	}
}

func TestMergeKeepsOtherArchitectures(t *testing.T) {
	base := sampleManifest()
	next := sampleManifest()
	next.Version = "0.3.1"
	next.Artifacts = map[string]Artifact{
		"arm64": {URL: "https://example.com/new.zip", SHA256: strings.Repeat("c", 64), Size: 4096},
	}

	merged := Merge(base, next)
	if len(merged.Artifacts) != 2 {
		t.Fatalf("merged artifacts = %d, want 2", len(merged.Artifacts))
	}
	if got := merged.Artifacts["arm64"].URL; got != "https://example.com/new.zip" {
		t.Fatalf("merged arm64 url = %q, want the new one", got)
	}
	if got := merged.Artifacts["x86_64"].URL; got != base.Artifacts["x86_64"].URL {
		t.Fatalf("merged x86_64 url = %q, want inherited", got)
	}
	if merged.Version != "0.3.1" {
		t.Fatalf("merged version = %q", merged.Version)
	}
}

func TestMergeNilBase(t *testing.T) {
	next := sampleManifest()
	if got := Merge(nil, next); got != next {
		t.Fatal("Merge(nil, next) should return next")
	}
}

func TestHashAndVerifyArtifact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "QClip-0.3.0-arm64.zip")
	payload := []byte("not really a zip, but the bytes are what matter")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	sum, size, err := HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(payload)) {
		t.Fatalf("size = %d, want %d", size, len(payload))
	}

	m := sampleManifest()
	m.Artifacts["arm64"] = Artifact{
		URL:    "https://example.com/QClip-0.3.0-arm64.zip",
		SHA256: sum,
		Size:   size,
	}
	if err := VerifyArtifact(m, "arm64", path); err != nil {
		t.Fatalf("verify artifact: %v", err)
	}

	if err := VerifyArtifact(m, "x86_64", path); err == nil {
		t.Fatal("missing artifact accepted")
	}

	// 大小不对和内容不对都必须拒绝。
	bigger := sampleManifest()
	art := m.Artifacts["arm64"]
	art.Size = size + 1
	bigger.Artifacts["arm64"] = art
	if err := VerifyArtifact(bigger, "arm64", path); err == nil {
		t.Fatal("wrong size accepted")
	}

	wrong := sampleManifest()
	art = m.Artifacts["arm64"]
	art.SHA256 = strings.Repeat("0", 64)
	wrong.Artifacts["arm64"] = art
	if err := VerifyArtifact(wrong, "arm64", path); err == nil {
		t.Fatal("wrong hash accepted")
	}
}

func TestKeyEncoding(t *testing.T) {
	pub, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pub2, err := DecodePublicKey(EncodePublicKey(pub))
	if err != nil {
		t.Fatal(err)
	}
	if !pub2.Equal(pub) {
		t.Fatal("public key roundtrip mismatch")
	}
	priv2, err := DecodePrivateKey(EncodePrivateKey(priv))
	if err != nil {
		t.Fatal(err)
	}
	if !priv2.Equal(priv) {
		t.Fatal("private key roundtrip mismatch")
	}
	if _, err := DecodePublicKey(base64.StdEncoding.EncodeToString([]byte("too short"))); err == nil {
		t.Fatal("short public key accepted")
	}
}

func TestMarshalParseRoundTrip(t *testing.T) {
	pub, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m := sampleManifest()
	if err := Sign(m, priv); err != nil {
		t.Fatal(err)
	}
	data, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(parsed, pub); err != nil {
		t.Fatalf("verify parsed: %v", err)
	}
}

func TestSignatureIsDeterministic(t *testing.T) {
	_, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	a, b := sampleManifest(), sampleManifest()
	if err := Sign(a, priv); err != nil {
		t.Fatal(err)
	}
	if err := Sign(b, priv); err != nil {
		t.Fatal(err)
	}
	if a.Signature != b.Signature {
		t.Fatal("ed25519 signature should be deterministic")
	}
}
