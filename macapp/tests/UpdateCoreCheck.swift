import Foundation

// 单独编译的验签自检：macapp/Sources/UpdateCore.swift 不依赖 UI，
// 所以可以和这个文件一起用 swiftc 编成命令行程序，和 Go 端 qclip-release
// 生成的签名做交叉验证。scripts/update-selfcheck.sh 负责准备 fixture。
//
// 用法：UpdateCoreCheck <latest.json> <公钥 base64> <安装包> <架构>

func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data(("FAIL: " + message + "\n").utf8))
    exit(1)
}

func expect(_ condition: @autoclosure () -> Bool, _ message: String) {
    if !condition() { fail(message) }
}

@main
struct UpdateCoreCheck {
    static func main() {
        let args = CommandLine.arguments
        guard args.count == 5 else {
            FileHandle.standardError.write(Data("usage: UpdateCoreCheck <manifest> <pubkey> <artifact> <arch>\n".utf8))
            exit(2)
        }

        let manifestPath = args[1]
        let publicKey = args[2]
        let artifactPath = args[3]
        let arch = args[4]

        do {
            let data = try Data(contentsOf: URL(fileURLWithPath: manifestPath))
            let manifest = try UpdateCore.verify(manifestData: data, publicKeyBase64: publicKey)

            expect(manifest.product == "QClip", "product = \(manifest.product)")
            expect(manifest.schema == 1, "schema = \(manifest.schema)")

            let artifact = try UpdateCore.artifact(for: arch, in: manifest)
            try UpdateCore.verifyArtifact(artifact, at: URL(fileURLWithPath: artifactPath))

            // 1. 安装包被改动后必须拒绝。
            let original = try Data(contentsOf: URL(fileURLWithPath: artifactPath))
            var tampered = original
            tampered[0] = tampered[0] ^ 0xff
            let tamperedURL = FileManager.default.temporaryDirectory
                .appendingPathComponent("UpdateCoreCheck-\(UUID().uuidString).zip")
            try tampered.write(to: tamperedURL)
            defer { try? FileManager.default.removeItem(at: tamperedURL) }
            do {
                try UpdateCore.verifyArtifact(artifact, at: tamperedURL)
                fail("tampered artifact was accepted")
            } catch {
                // 预期：大小相同但哈希不同。
            }

            // 2. 清单被改动后必须拒绝（签名覆盖 version）。
            let text = String(decoding: data, as: UTF8.self)
            let mutated = text.replacingOccurrences(
                of: "\"version\": \"\(manifest.version)\"",
                with: "\"version\": \"\(manifest.version)-tampered\""
            )
            expect(mutated != text, "fixture does not contain the expected version field")
            do {
                _ = try UpdateCore.verify(manifestData: Data(mutated.utf8), publicKeyBase64: publicKey)
                fail("tampered manifest was accepted")
            } catch {
                // 预期：签名不匹配。
            }

            // 3. 发布说明也在签名范围内：改文案必须让验签失败。
            // 说明是 JSON 字符串（可能带 \n 转义），所以只在开头插入，不尝试还原原文。
            let notesMarker = "\"notes\": \""
            if manifest.notes?.isEmpty == false, let range = text.range(of: notesMarker) {
                let mutatedNotes = text.replacingCharacters(in: range, with: notesMarker + "TAMPERED ")
                do {
                    _ = try UpdateCore.verify(manifestData: Data(mutatedNotes.utf8), publicKeyBase64: publicKey)
                    fail("tampered notes were accepted")
                } catch {
                    // 预期：签名不匹配。
                }
            }

            // 4. 版本比较。
            expect(UpdateCore.compareVersions("0.10.0", "0.9.9") == 1, "0.10.0 should be newer than 0.9.9")
            expect(UpdateCore.compareVersions("1.0", "1.0.0") == 0, "1.0 should equal 1.0.0")
            expect(UpdateCore.compareVersions("0.2.0", "0.2.1") == -1, "0.2.0 should be older than 0.2.1")
            expect(UpdateCore.compareVersions("2.0.0", "10.0.0") == -1, "2.0.0 should be older than 10.0.0")
            expect(UpdateCore.compareVersions("0.3.0-rc.1", "0.3.0") == -1, "rc should be older than final")
            expect(UpdateCore.compareVersions("0.3.0", "0.3.0-rc.1") == 1, "final should be newer than rc")
            expect(UpdateCore.compareVersions("0.3.0-rc.2", "0.3.0-rc.1") == 1, "rc.2 should be newer than rc.1")
            expect(UpdateCore.compareVersions("0.3.0-rc.1", "0.3.0-rc.1") == 0, "same rc should compare equal")
            expect(UpdateCore.compareVersions("0.3.0-beta.1", "0.3.0-rc.1") == -1, "beta should be older than rc")
            expect(UpdateCore.compareVersions("0.3.0-rc.1", "0.3.0-rc.1+build.9") == 0, "build metadata is ignored")

            // 5. 最低系统版本判断。
            let modern = OperatingSystemVersion(majorVersion: 14, minorVersion: 0, patchVersion: 0)
            let legacy = OperatingSystemVersion(majorVersion: 12, minorVersion: 6, patchVersion: 0)
            expect(UpdateCore.isSystemCompatible(minOS: "13.0", current: modern), "macOS 14 should satisfy 13.0")
            expect(!UpdateCore.isSystemCompatible(minOS: "13.0", current: legacy), "macOS 12.6 should not satisfy 13.0")
            expect(
                UpdateCore.isSystemCompatible(
                    minOS: "13.0",
                    current: OperatingSystemVersion(majorVersion: 13, minorVersion: 0, patchVersion: 0)
                ),
                "macOS 13.0 should satisfy 13.0"
            )

            print("OK \(manifest.version) build=\(manifest.build) arch=\(arch)")
        } catch {
            fail(error.localizedDescription)
        }
    }
}
