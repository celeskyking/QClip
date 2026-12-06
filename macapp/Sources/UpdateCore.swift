import CryptoKit
import Foundation

/// 更新清单的解析、验签与完整性校验。
///
/// 这里刻意不碰网络和 UI：所有"能不能信这个文件"的判断都在这个文件里，
/// 方便用 macapp/tests/UpdateCoreCheck.swift 单独编译跑一遍，
/// 和 Go 端 `qclip-release` 的签名做交叉验证。
enum UpdateError: LocalizedError {
    case invalidManifest(String)
    case badSignature
    case missingArtifact(String)
    case sizeMismatch(got: Int64, want: Int64)
    case hashMismatch
    case unsupportedOS(String)
    case installRejected(String)

    var errorDescription: String? {
        switch self {
        case .invalidManifest(let detail):
            return "更新清单无效：\(detail)"
        case .badSignature:
            return "更新清单签名校验失败，已放弃这次更新。"
        case .missingArtifact(let arch):
            return "这个版本没有 \(arch) 架构的安装包。"
        case .sizeMismatch(let got, let want):
            return "安装包大小不对（收到 \(got) 字节，期望 \(want)）。"
        case .hashMismatch:
            return "安装包校验失败（SHA-256 不匹配），可能下载不完整。"
        case .unsupportedOS(let minimum):
            return "这个版本需要 macOS \(minimum) 或更高。"
        case .installRejected(let detail):
            return "不能安装这个更新：\(detail)"
        }
    }
}

struct UpdateArtifact: Decodable {
    let url: String
    let sha256: String
    let size: Int64
}

struct UpdateManifest: Decodable {
    let schema: Int
    let product: String
    let version: String
    let build: Int64
    let minOS: String
    let notes: String?
    let publishedAt: String?
    let artifacts: [String: UpdateArtifact]
    let signature: String
}

enum UpdateCore {
    /// 签名文本的格式版本。改动它等于让所有旧 App 拒绝新清单，慎动。
    static let payloadPrefix = "qclip-update-v1"
    static let product = "QClip"
    static let schema = 1

    /// App 是按本机架构编译的（build.sh 只出本机架构），
    /// 所以运行时的架构就是安装包该选的架构。
    static var arch: String {
        #if arch(arm64)
        return "arm64"
        #else
        return "x86_64"
        #endif
    }

    /// 与 Go 的 release.Payload 逐字节一致（见 internal/release/manifest.go）。
    /// 两边都只做最简单的字符串拼接，避免 JSON 序列化顺序/空白差异。
    static func payload(for manifest: UpdateManifest) -> String {
        var lines = [
            payloadPrefix,
            "product=\(manifest.product)",
            "version=\(manifest.version)",
            "build=\(manifest.build)",
            "minOS=\(manifest.minOS)",
            "notesSHA256=\(sha256Hex(of: manifest.notes ?? ""))",
        ]
        for arch in manifest.artifacts.keys.sorted() {
            let artifact = manifest.artifacts[arch]!
            lines.append("\(arch)=\(artifact.sha256.lowercased()):\(artifact.size):\(artifact.url)")
        }
        return lines.joined(separator: "\n")
    }

    /// 发布说明的 SHA-256。说明是自由文本，签哈希而不是正文，避免换行歧义。
    static func sha256Hex(of text: String) -> String {
        SHA256.hash(data: Data(text.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    /// 用内嵌公钥验证清单签名，返回可信的清单。
    static func verify(manifestData: Data, publicKeyBase64: String) throws -> UpdateManifest {
        let manifest: UpdateManifest
        do {
            manifest = try JSONDecoder().decode(UpdateManifest.self, from: manifestData)
        } catch {
            throw UpdateError.invalidManifest(error.localizedDescription)
        }
        guard manifest.schema == schema else {
            throw UpdateError.invalidManifest("schema=\(manifest.schema)")
        }
        guard manifest.product == product else {
            throw UpdateError.invalidManifest("product=\(manifest.product)")
        }
        guard !manifest.version.isEmpty, manifest.build > 0, !manifest.minOS.isEmpty else {
            throw UpdateError.invalidManifest("缺少 version/build/minOS")
        }
        guard !manifest.artifacts.isEmpty else {
            throw UpdateError.invalidManifest("没有 artifacts")
        }

        let keyData = Data(base64Encoded: publicKeyBase64) ?? Data()
        guard keyData.count == 32 else {
            throw UpdateError.invalidManifest("内置公钥格式不对")
        }
        guard let signature = Data(base64Encoded: manifest.signature) else {
            throw UpdateError.badSignature
        }

        let publicKey: Curve25519.Signing.PublicKey
        do {
            publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keyData)
        } catch {
            throw UpdateError.invalidManifest("内置公钥无法使用")
        }
        guard publicKey.isValidSignature(signature, for: Data(payload(for: manifest).utf8)) else {
            throw UpdateError.badSignature
        }
        return manifest
    }

    static func artifact(for arch: String, in manifest: UpdateManifest) throws -> UpdateArtifact {
        guard let artifact = manifest.artifacts[arch] else {
            throw UpdateError.missingArtifact(arch)
        }
        return artifact
    }

    /// 分块计算 SHA-256，避免把几十 MB 的安装包整个读进内存。
    static func sha256Hex(of url: URL) throws -> String {
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }

        var hasher = SHA256()
        while true {
            let chunk = try handle.read(upToCount: 1 << 20) ?? Data()
            if chunk.isEmpty { break }
            hasher.update(data: chunk)
        }
        return hasher.finalize().map { String(format: "%02x", $0) }.joined()
    }

    static func verifyArtifact(_ artifact: UpdateArtifact, at url: URL) throws {
        let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
        let size = (attributes[.size] as? NSNumber)?.int64Value ?? 0
        guard size == artifact.size else {
            throw UpdateError.sizeMismatch(got: size, want: artifact.size)
        }
        guard try sha256Hex(of: url).caseInsensitiveCompare(artifact.sha256) == .orderedSame else {
            throw UpdateError.hashMismatch
        }
    }

    /// 语义化版本比较：主版本数字段缺失按 0；同主版本时按 semver 规则比较
    /// 预发布标识（`0.3.0-rc.1` < `0.3.0`），build metadata 忽略。
    /// 返回 -1 / 0 / 1，和 strings.Compare 的直觉保持一致。
    static func compareVersions(_ lhs: String, _ rhs: String) -> Int {
        let left = splitVersion(lhs)
        let right = splitVersion(rhs)

        let count = max(left.core.count, right.core.count)
        for index in 0..<count {
            let a = index < left.core.count ? left.core[index] : 0
            let b = index < right.core.count ? right.core[index] : 0
            if a != b { return a < b ? -1 : 1 }
        }

        switch (left.pre, right.pre) {
        case (nil, nil):
            return 0
        case (nil, _):
            return 1
        case (_, nil):
            return -1
        case let (leftPre?, rightPre?):
            return comparePrerelease(leftPre, rightPre)
        }
    }

    private static func splitVersion(_ version: String) -> (core: [Int], pre: [String]?) {
        // build metadata（+ 之后）不参与比较。
        let withoutBuild = version.split(separator: "+", maxSplits: 1, omittingEmptySubsequences: false).first
            .map(String.init) ?? version
        let pieces = withoutBuild.split(separator: "-", maxSplits: 1, omittingEmptySubsequences: false)
        let core = String(pieces.first ?? "")
            .split(separator: ".", omittingEmptySubsequences: false)
            .map { Int($0) ?? 0 }
        let pre: [String]?
        if pieces.count == 2, !pieces[1].isEmpty {
            pre = pieces[1].split(separator: ".").map(String.init)
        } else {
            pre = nil
        }
        return (core, pre)
    }

    private static func comparePrerelease(_ lhs: [String], _ rhs: [String]) -> Int {
        let count = max(lhs.count, rhs.count)
        for index in 0..<count {
            guard index < lhs.count else { return -1 }
            guard index < rhs.count else { return 1 }
            let a = lhs[index]
            let b = rhs[index]
            let an = Int(a)
            let bn = Int(b)
            switch (an, bn) {
            case let (x?, y?):
                if x != y { return x < y ? -1 : 1 }
            case (_?, nil):
                // 数字标识低于字母标识。
                return -1
            case (nil, _?):
                return 1
            default:
                if a != b { return a < b ? -1 : 1 }
            }
        }
        return 0
    }

    /// 当前系统是否满足清单要求的最低版本。
    static func isSystemCompatible(minOS: String, current: OperatingSystemVersion) -> Bool {
        let parts = minOS.split(separator: ".").compactMap { Int($0) }
        let major = parts.count > 0 ? parts[0] : 0
        let minor = parts.count > 1 ? parts[1] : 0
        if current.majorVersion != major { return current.majorVersion > major }
        return current.minorVersion >= minor
    }
}
