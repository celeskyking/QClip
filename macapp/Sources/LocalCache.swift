import CryptoKit
import Foundation

/// App 本地的只读缓存，供内嵌 MCP 直接读取。
///
/// 设计取向：
///   - **只读派生**：它只是服务端数据的本地副本，权威仍在服务端；App 在列表/
///     正文经过时顺手写入，MCP 本地优先，未命中时由 App 回源。
///   - **加密落盘**：索引和每条正文都用 AES-GCM 加密，密钥在 Keychain
///     （Ad-hoc 签名导致 Keychain 不可用时退回 0600 的密钥文件，并打日志）。
///   - **有界**：最多 50 条元数据；正文按条限制大小、总量超限时从最旧的开始
///     丢正文（元数据保留，MCP 会明确提示"未缓存"）。
struct CachedItem: Codable {
    var id: String
    var kind: String
    var title: String
    var mime: String
    var bytes: Int64
    var capturedAt: String
    var sourceApp: String?
    var sourceURL: String?
    var expiresAt: String?
    var sensitivity: String?
    var state: String
    var seen: Bool
    var hasContent: Bool
    var contentBytes: Int

    init(item: Item) {
        id = item.id
        kind = item.kind
        title = item.title
        mime = item.mime
        bytes = item.bytes
        capturedAt = item.capturedAt
        sourceApp = item.sourceApp
        sourceURL = item.sourceUrl
        expiresAt = item.expiresAt
        sensitivity = item.sensitivity
        state = item.state
        seen = false
        hasContent = false
        contentBytes = 0
    }

    var isNoAgent: Bool { sensitivity == "no_agent" }

    var capturedDate: Date? {
        Item.fractional.date(from: capturedAt) ?? Item.plain.date(from: capturedAt)
    }

    var expiryDate: Date? {
        guard let expiresAt else { return nil }
        return Item.fractional.date(from: expiresAt) ?? Item.plain.date(from: expiresAt)
    }

    var isExpired: Bool {
        guard let expiryDate else { return false }
        return expiryDate <= Date()
    }

    /// 只有文本类内容适合走 MCP 的 `get`；图片/文件建议 `materialize`。
    var isTextLike: Bool {
        kind == "text" || kind == "link" || kind == "note" || mime.hasPrefix("text/")
    }
}

final class LocalCache {
    static let shared = LocalCache()

    static let maxItems = 50
    static let maxTextContent = 1 << 20          // 1 MiB / 条
    static let maxBinaryContent = 8 << 20        // 8 MiB / 条
    static let maxTotalContent = 128 << 20       // 128 MiB 总上限

    private let queue = DispatchQueue(label: "ai.ctx.inbox.localcache", qos: .utility)
    private let root: URL
    private let indexURL: URL
    private let contentDir: URL
    private var items: [CachedItem] = []
    private var loaded = false
    private var key: SymmetricKey?
    private var warnedNoKey = false

    private static let indexAAD = Data("qclip-cache-index-v1".utf8)
    private static let indexVersion = 1

    private struct IndexFile: Codable {
        var version: Int
        var items: [CachedItem]
    }

    private init() {
        if let custom = ProcessInfo.processInfo.environment["QCLIP_CACHE_DIR"], !custom.isEmpty {
            root = URL(fileURLWithPath: custom, isDirectory: true)
        } else {
            let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
                ?? URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("Library/Application Support")
            root = base.appendingPathComponent("QClip/LocalCache", isDirectory: true)
        }
        indexURL = root.appendingPathComponent("index.enc")
        contentDir = root.appendingPathComponent("content", isDirectory: true)
    }

    // MARK: - 读写入口

    /// App 启动时预热一次；其余入口也会惰性加载。
    func load() {
        queue.sync { ensureLoadedLocked() }
    }

    /// 用服务端返回的列表更新元数据；不覆盖本地已有的 seen / 正文。
    func upsert(_ newItems: [Item]) {
        queue.sync {
            ensureLoadedLocked()
            var byID = Dictionary(uniqueKeysWithValues: items.map { ($0.id, $0) })
            for item in newItems {
                guard isSafeID(item.id) else { continue }
                var cached = byID[item.id] ?? CachedItem(item: item)
                cached.kind = item.kind
                cached.title = item.title
                cached.mime = item.mime
                cached.bytes = item.bytes
                cached.capturedAt = item.capturedAt
                cached.sourceApp = item.sourceApp
                cached.sourceURL = item.sourceUrl
                cached.expiresAt = item.expiresAt
                cached.sensitivity = item.sensitivity
                cached.state = item.state
                byID[item.id] = cached
            }
            items = byID.values.sorted { lhs, rhs in
                (lhs.capturedDate ?? .distantPast) > (rhs.capturedDate ?? .distantPast)
            }
            trimLocked()
            saveIndexLocked()
        }
    }

    /// 用服务端的"最近一页"替换缓存：页面窗口内、但服务端已经不再返回的条目
    /// （删除/过期）从本地移除；窗口外的旧条目保持不动，避免一次少页把历史删光。
    func replaceRecent(_ newItems: [Item]) {
        queue.sync {
            ensureLoadedLocked()
            guard !newItems.isEmpty else {
                wipeLocked()
                return
            }

            let freshIDs = Set(newItems.map { $0.id })
            let windowStart = newItems.compactMap { CachedItem(item: $0).capturedDate }.min()
            var byID = Dictionary(uniqueKeysWithValues: items.map { ($0.id, $0) })

            if let windowStart {
                let dropped = byID.filter { id, item in
                    !freshIDs.contains(id) && (item.capturedDate ?? .distantPast) >= windowStart
                }.keys
                for id in dropped { deleteContentLocked(id: id) }
                for id in dropped { byID.removeValue(forKey: id) }
            }

            for item in newItems where isSafeID(item.id) {
                var cached = byID[item.id] ?? CachedItem(item: item)
                cached.kind = item.kind
                cached.title = item.title
                cached.mime = item.mime
                cached.bytes = item.bytes
                cached.capturedAt = item.capturedAt
                cached.sourceApp = item.sourceApp
                cached.sourceURL = item.sourceUrl
                cached.expiresAt = item.expiresAt
                cached.sensitivity = item.sensitivity
                cached.state = item.state
                byID[item.id] = cached
            }

            items = byID.values.sorted { lhs, rhs in
                (lhs.capturedDate ?? .distantPast) > (rhs.capturedDate ?? .distantPast)
            }
            trimLocked()
            saveIndexLocked()
        }
    }

    /// 缓存一条正文。超过单条上限的直接跳过（元数据仍在，MCP 会提示未缓存）。
    func storeContent(id: String, data: Data, mime: String) {
        queue.sync {
            ensureLoadedLocked()
            guard isSafeID(id), let index = items.firstIndex(where: { $0.id == id }) else { return }
            let item = items[index]
            let limit = item.isTextLike ? Self.maxTextContent : Self.maxBinaryContent
            guard data.count <= limit else {
                FileLog.write("cache: skip content id=\(id) bytes=\(data.count) limit=\(limit)")
                return
            }
            guard let sealed = seal(data, aad: contentAAD(id)) else { return }
            do {
                try FileManager.default.createDirectory(at: contentDir, withIntermediateDirectories: true)
                setPermissions(contentDir, mode: 0o700)
                try sealed.write(to: contentURL(id), options: .atomic)
                setPermissions(contentURL(id))
            } catch {
                FileLog.write("cache: write content id=\(id) failed \(error.localizedDescription)")
                return
            }
            items[index].hasContent = true
            items[index].contentBytes = data.count
            if !mime.isEmpty { items[index].mime = mime }
            trimContentLocked()
            saveIndexLocked()
        }
    }

    func content(id: String) -> Data? {
        queue.sync { contentLocked(id: id) }
    }

    func markSeen(ids: [String]) {
        guard !ids.isEmpty else { return }
        queue.sync {
            ensureLoadedLocked()
            let set = Set(ids)
            var changed = false
            for index in items.indices where set.contains(items[index].id) && !items[index].seen {
                items[index].seen = true
                changed = true
            }
            if changed { saveIndexLocked() }
        }
    }

    func remove(id: String) {
        queue.sync {
            ensureLoadedLocked()
            guard let index = items.firstIndex(where: { $0.id == id }) else { return }
            deleteContentLocked(id: id)
            items.remove(at: index)
            saveIndexLocked()
        }
    }

    func updateState(id: String, state: String) {
        queue.sync {
            ensureLoadedLocked()
            guard let index = items.firstIndex(where: { $0.id == id }) else { return }
            items[index].state = state
            if state == "promoted" { items[index].expiresAt = nil }
            saveIndexLocked()
        }
    }

    func clear() {
        queue.sync {
            ensureLoadedLocked()
            wipeLocked()
        }
    }

    // MARK: - 查询（MCP 用）

    func recent(limit: Int, since: Date? = nil, kind: String? = nil) -> [CachedItem] {
        queue.sync {
            ensureLoadedLocked()
            var out: [CachedItem] = []
            for item in sortedLocked() {
                guard !item.isNoAgent, !item.isExpired else { continue }
                if let since, let date = item.capturedDate, date < since { continue }
                if let kind, !kind.isEmpty, item.kind != kind { continue }
                out.append(item)
                if out.count >= limit { break }
            }
            return out
        }
    }

    func search(query: String, limit: Int) -> [CachedItem] {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !needle.isEmpty else { return [] }
        return queue.sync {
            ensureLoadedLocked()
            var out: [CachedItem] = []
            for item in sortedLocked() {
                guard !item.isNoAgent, !item.isExpired else { continue }
                var haystack = [item.title, item.sourceApp ?? "", item.sourceURL ?? ""]
                if item.isTextLike, item.hasContent, let data = contentLocked(id: item.id) {
                    haystack.append(String(decoding: data, as: UTF8.self))
                }
                if haystack.contains(where: { $0.range(of: needle, options: [.caseInsensitive, .diacriticInsensitive]) != nil }) {
                    out.append(item)
                    if out.count >= limit { break }
                }
            }
            return out
        }
    }

    func item(id: String) -> CachedItem? {
        queue.sync {
            ensureLoadedLocked()
            return items.first(where: { $0.id == id })
        }
    }

    func excerpt(id: String, maxLength: Int = 280) -> String? {
        queue.sync {
            ensureLoadedLocked()
            guard let item = items.first(where: { $0.id == id }), item.isTextLike,
                  let data = contentLocked(id: id) else { return nil }
            let text = String(decoding: data, as: UTF8.self)
                .split(whereSeparator: { $0.isWhitespace })
                .joined(separator: " ")
            guard text.count > maxLength else { return text.isEmpty ? nil : text }
            return String(text.prefix(maxLength)) + "…"
        }
    }

    /// 文本条目里还没有正文的，供 App 在列表刷新后补齐缓存。
    func pendingTextContent(limit: Int) -> [String] {
        queue.sync {
            ensureLoadedLocked()
            var out: [String] = []
            for item in sortedLocked() {
                guard item.isTextLike, !item.isNoAgent, !item.hasContent, !item.isExpired else { continue }
                guard item.bytes <= Int64(Self.maxTextContent) else { continue }
                out.append(item.id)
                if out.count >= limit { break }
            }
            return out
        }
    }

    func stats() -> (items: Int, withContent: Int) {
        queue.sync {
            ensureLoadedLocked()
            return (items.count, items.filter { $0.hasContent }.count)
        }
    }

    // MARK: - 内部

    private func sortedLocked() -> [CachedItem] {
        items.sorted { lhs, rhs in
            (lhs.capturedDate ?? .distantPast) > (rhs.capturedDate ?? .distantPast)
        }
    }

    private func ensureLoadedLocked() {
        guard !loaded else { return }
        loaded = true
        do {
            try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
            try FileManager.default.createDirectory(at: contentDir, withIntermediateDirectories: true)
            setPermissions(contentDir, mode: 0o700)
        } catch {
            FileLog.write("cache: create dir failed \(error.localizedDescription)")
        }
        setPermissions(root, mode: 0o700)
        key = loadKeyLocked()

        guard let sealed = try? Data(contentsOf: indexURL),
              let plain = open(sealed, aad: Self.indexAAD),
              let file = try? JSONDecoder().decode(IndexFile.self, from: plain),
              file.version == Self.indexVersion else {
            // 索引读不出来（首次运行 / 密钥变化 / 损坏）：旧密文已经无法对应，
            // 清掉避免留下永远解不开的孤儿文件。
            items = []
            try? FileManager.default.removeItem(at: contentDir)
            try? FileManager.default.createDirectory(at: contentDir, withIntermediateDirectories: true)
            setPermissions(contentDir, mode: 0o700)
            return
        }
        items = file.items
            .filter { isSafeID($0.id) }
            .sorted { ($0.capturedDate ?? .distantPast) > ($1.capturedDate ?? .distantPast) }
        trimLocked()
        // 索引里标记了正文但文件丢了（清缓存/异常退出），按未缓存处理。
        for index in items.indices where items[index].hasContent {
            if !FileManager.default.fileExists(atPath: contentURL(items[index].id).path) {
                items[index].hasContent = false
                items[index].contentBytes = 0
            }
        }
    }

    private func loadKeyLocked() -> SymmetricKey? {
        if let raw = ProcessInfo.processInfo.environment["QCLIP_CACHE_KEY"],
           let data = Data(base64Encoded: raw), data.count == 32 {
            return SymmetricKey(data: data)
        }
        if let data = Keychain.readData(account: "cache-key"), data.count == 32 {
            return SymmetricKey(data: data)
        }
        let generated = SymmetricKey(size: .bits256)
        let raw = generated.withUnsafeBytes { Data($0) }
        if Keychain.writeData(raw, account: "cache-key", label: "QClip 本地缓存密钥") {
            return generated
        }
        // Keychain 在部分企业策略/签名异常下会失败。退回 0600 密钥文件，
        // 至少保证缓存跨启动可读；安全性弱于 Keychain，日志里明确记一笔。
        let keyFile = root.appendingPathComponent("cache.key")
        if let existing = try? Data(contentsOf: keyFile), existing.count == 32 {
            FileLog.write("cache: using key file fallback")
            return SymmetricKey(data: existing)
        }
        do {
            try raw.write(to: keyFile, options: .atomic)
            setPermissions(keyFile)
            FileLog.write("cache: keychain unavailable, wrote key file fallback (0600)")
            return generated
        } catch {
            FileLog.write("cache: cannot persist key \(error.localizedDescription)")
            return nil
        }
    }

    /// 删除全部缓存文件（含索引里没登记的孤儿文件）。
    private func wipeLocked() {
        try? FileManager.default.removeItem(at: contentDir)
        try? FileManager.default.createDirectory(at: contentDir, withIntermediateDirectories: true)
        setPermissions(contentDir, mode: 0o700)
        items = []
        try? FileManager.default.removeItem(at: indexURL)
    }

    private func trimLocked() {
        // 过期内容直接清掉（包括磁盘上的密文）；MCP 与服务端的时间线语义保持一致。
        let expired = items.filter { $0.isExpired }
        for item in expired { deleteContentLocked(id: item.id) }
        items.removeAll { $0.isExpired }
        if items.count > Self.maxItems {
            let dropped = items.suffix(from: Self.maxItems)
            for item in dropped { deleteContentLocked(id: item.id) }
            items = Array(items.prefix(Self.maxItems))
        }
        trimContentLocked()
    }

    private func trimContentLocked() {
        var total = items.filter { $0.hasContent }.reduce(0) { $0 + $1.contentBytes }
        guard total > Self.maxTotalContent else { return }
        for index in items.indices.reversed() where items[index].hasContent && total > Self.maxTotalContent {
            total -= items[index].contentBytes
            deleteContentLocked(id: items[index].id)
        }
    }

    private func saveIndexLocked() {
        guard key != nil else {
            if !warnedNoKey {
                warnedNoKey = true
                FileLog.write("cache: no key, index stays in memory only")
            }
            return
        }
        let file = IndexFile(version: Self.indexVersion, items: items)
        guard let plain = try? JSONEncoder().encode(file),
              let sealed = seal(plain, aad: Self.indexAAD) else { return }
        do {
            try sealed.write(to: indexURL, options: .atomic)
            setPermissions(indexURL)
        } catch {
            FileLog.write("cache: save index failed \(error.localizedDescription)")
        }
    }

    private func contentLocked(id: String) -> Data? {
        guard let item = items.first(where: { $0.id == id }), item.hasContent else { return nil }
        guard let sealed = try? Data(contentsOf: contentURL(id)) else {
            markContentMissingLocked(id: id)
            return nil
        }
        guard let plain = open(sealed, aad: contentAAD(id)) else {
            FileLog.write("cache: decrypt content failed id=\(id)")
            markContentMissingLocked(id: id)
            return nil
        }
        return plain
    }

    private func markContentMissingLocked(id: String) {
        if let index = items.firstIndex(where: { $0.id == id }) {
            items[index].hasContent = false
            items[index].contentBytes = 0
            try? FileManager.default.removeItem(at: contentURL(id))
            saveIndexLocked()
        }
    }

    private func deleteContentLocked(id: String) {
        if let index = items.firstIndex(where: { $0.id == id }) {
            items[index].hasContent = false
            items[index].contentBytes = 0
        }
        try? FileManager.default.removeItem(at: contentURL(id))
    }

    private func contentURL(_ id: String) -> URL {
        contentDir.appendingPathComponent("\(id).enc")
    }

    private func contentAAD(_ id: String) -> Data {
        Data("qclip-cache-content-v1:\(id)".utf8)
    }

    private func seal(_ data: Data, aad: Data) -> Data? {
        guard let key else { return nil }
        return try? AES.GCM.seal(data, using: key, authenticating: aad).combined
    }

    private func open(_ sealed: Data, aad: Data) -> Data? {
        guard let key, let box = try? AES.GCM.SealedBox(combined: sealed) else { return nil }
        return try? AES.GCM.open(box, using: key, authenticating: aad)
    }

    private func setPermissions(_ url: URL, mode: Int = 0o600) {
        try? FileManager.default.setAttributes([.posixPermissions: mode], ofItemAtPath: url.path)
    }

    private func isSafeID(_ id: String) -> Bool {
        guard !id.isEmpty, id.count <= 64 else { return false }
        return id.allSatisfy { $0.isLetter || $0.isNumber || $0 == "-" || $0 == "_" }
    }
}
