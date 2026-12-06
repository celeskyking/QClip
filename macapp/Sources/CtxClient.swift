import Foundation

private struct ListResponse: Decodable {
    let items: [Item]
}

private struct ItemResponse: Decodable {
    let item: Item
}

enum CtxError: LocalizedError {
    case badConfig(String)
    case http(Int, String)
    case decode(String)

    var errorDescription: String? {
        switch self {
        case .badConfig(let s):
            return s
        case .http(let code, let body):
            // 把服务端的中文错误原样透出来，比 "HTTP 401" 有用得多。
            if let data = body.data(using: .utf8),
               let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
               let msg = obj["error"] as? String {
                return msg
            }
            return code == 401 ? "令牌无效或已撤销" : "HTTP \(code)"
        case .decode(let s):
            return "响应解析失败：\(s)"
        }
    }
}

/// 与服务端对话的最小客户端。
///
/// 所有请求走同一个 send()，好处是鉴权头、错误映射、超时只有一处实现；
/// 新增接口时不用重复写一遍错误处理。
final class CtxClient {
    static let shared = CtxClient()

    private let prefetchLock = NSLock()
    private var prefetching = false
    private var prefetchFailedAt: [String: Date] = [:]
    /// 启动预取只补最近几条；其余靠 MCP 的按需回源，别在打开 App 时拉 50 条全文。
    private static let prefetchLimit = 12

    private let recentLock = NSLock()
    private var recentInFlight = false
    private var recentWaiters: [(Result<[Item], Error>) -> Void] = []
    private var lastRecentSyncStorage: Date?

    /// 最近一次成功从服务端同步列表的时间（设置页展示用）。
    var lastRecentSyncAt: Date? {
        recentLock.lock()
        defer { recentLock.unlock() }
        return lastRecentSyncStorage
    }

    private let session: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 10
        cfg.waitsForConnectivity = false
        return URLSession(configuration: cfg)
    }()

    /// 环境变量优先于 UserDefaults：方便脚本化启动和本地调试。
    var baseURL: String {
        get {
            if let env = ProcessInfo.processInfo.environment["CTX_URL"], !env.isEmpty { return env }
            return UserDefaults.standard.string(forKey: "ctx.url") ?? "http://127.0.0.1:8787"
        }
        set { UserDefaults.standard.set(newValue.trimmingCharacters(in: .whitespacesAndNewlines), forKey: "ctx.url") }
    }

    var token: String {
        get {
            if let env = ProcessInfo.processInfo.environment["CTX_TOKEN"], !env.isEmpty { return env }
            if let stored = Keychain.read() { return stored }
            // 从旧版本迁移：以前 token 存在 UserDefaults。
            if let legacy = UserDefaults.standard.string(forKey: "ctx.token"), !legacy.isEmpty {
                if Keychain.write(legacy) {
                    UserDefaults.standard.removeObject(forKey: "ctx.token")
                }
                return legacy
            }
            return ""
        }
        set {
            let value = newValue.trimmingCharacters(in: .whitespacesAndNewlines)
            UserDefaults.standard.removeObject(forKey: "ctx.token")
            if value.isEmpty {
                Keychain.delete()
            } else if !Keychain.write(value) {
                // Keychain 在极少数企业策略/签名异常下会写失败；宁可退回
                // UserDefaults 也不要把用户锁在"配置不保存"的状态里。
                FileLog.write("keychain: write failed, falling back to UserDefaults")
                UserDefaults.standard.set(value, forKey: "ctx.token")
            }
        }
    }

    var isConfigured: Bool {
        // 自检/CI 可以显式断网，避免继承开发机上的 CTX_TOKEN。
        if ProcessInfo.processInfo.environment["QCLIP_OFFLINE"] == "1" { return false }
        return !token.isEmpty && URL(string: baseURL) != nil
    }

    /// 撤销旧版本为本地桥签发的令牌（best effort）。
    /// 404 视为已经不存在；其他失败返回 false，让调用方下次重试。
    func revokeDevice(_ id: String, completion: ((Bool) -> Void)? = nil) {
        let encoded = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        send("DELETE", path: "/v1/devices/" + encoded) { result in
            switch result {
            case .success:
                completion?(true)
            case .failure(let error):
                if case CtxError.http(let code, _) = error, code == 404 {
                    completion?(true)
                } else {
                    completion?(false)
                }
            }
        }
    }

    // MARK: - 设备码登录（浏览器批准）

    struct DeviceStart {
        let deviceCode: String
        let userCode: String
        let verificationURI: String
        let interval: Int
        let expiresIn: Int
    }

    struct DeviceTokenResult {
        let token: String
        let handle: String
    }

    enum DevicePoll {
        case pending
        case approved(DeviceTokenResult)
    }

    /// 开始一次设备登录。不需要现有 token；用户会在浏览器里批准。
    func startDeviceLogin(
        name: String,
        platform: String,
        baseURL: String? = nil,
        completion: @escaping (Result<DeviceStart, Error>) -> Void
    ) {
        postUnauthenticated("/v1/device/start", body: ["name": name, "platform": platform], baseURL: baseURL) { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let (status, data)):
                guard status == 201 || status == 200 else {
                    completion(.failure(CtxError.http(status, String(decoding: data, as: UTF8.self))))
                    return
                }
                struct Resp: Decodable {
                    let device_code: String
                    let user_code: String
                    let verification_uri: String
                    let interval: Int
                    let expires_in: Int
                }
                do {
                    let r = try JSONDecoder().decode(Resp.self, from: data)
                    completion(.success(DeviceStart(
                        deviceCode: r.device_code,
                        userCode: r.user_code,
                        verificationURI: r.verification_uri,
                        interval: max(2, r.interval),
                        expiresIn: r.expires_in
                    )))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    /// 轮询设备码是否已被批准。400 + authorization_pending 视为"还没批"。
    func pollDeviceLogin(
        deviceCode: String,
        baseURL: String? = nil,
        completion: @escaping (Result<DevicePoll, Error>) -> Void
    ) {
        postUnauthenticated("/v1/device/token", body: ["device_code": deviceCode], baseURL: baseURL) { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let (status, data)):
                if status == 200 {
                    struct Resp: Decodable {
                        let token: String
                        let handle: String
                    }
                    do {
                        let r = try JSONDecoder().decode(Resp.self, from: data)
                        completion(.success(.approved(DeviceTokenResult(token: r.token, handle: r.handle))))
                    } catch {
                        completion(.failure(CtxError.decode(error.localizedDescription)))
                    }
                    return
                }
                var message: String?
                if let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                   let err = obj["error"] as? String {
                    message = err
                }
                if status == 400 && message == "authorization_pending" {
                    completion(.success(.pending))
                    return
                }
                let text: String
                switch message {
                case "expired_token": text = "设备码已过期，请重新发起登录"
                case "invalid_grant": text = "设备码无效或已经使用过"
                default: text = message ?? "HTTP \(status)"
                }
                completion(.failure(CtxError.badConfig(text)))
            }
        }
    }

    /// 不带 Authorization 头的请求，只用于设备登录的两个公开端点。
    private func postUnauthenticated(
        _ path: String,
        body: [String: Any],
        baseURL: String? = nil,
        completion: @escaping (Result<(Int, Data), Error>) -> Void
    ) {
        let base = (baseURL ?? self.baseURL).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: base + path) else {
            completion(.failure(CtxError.badConfig("服务器地址不合法：\(base)")))
            return
        }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        session.dataTask(with: req) { data, response, error in
            if let error {
                completion(.failure(error))
                return
            }
            guard let http = response as? HTTPURLResponse else {
                completion(.failure(CtxError.http(0, "空响应")))
                return
            }
            completion(.success((http.statusCode, data ?? Data())))
        }.resume()
    }

    // MARK: - 通用请求

    private func send(
        _ method: String,
        path: String,
        body: [String: Any]? = nil,
        completion: @escaping (Result<Data, Error>) -> Void
    ) {
        guard let url = URL(string: baseURL + path) else {
            completion(.failure(CtxError.badConfig("服务器地址不合法：\(baseURL)")))
            return
        }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        }

        session.dataTask(with: req) { data, response, error in
            if let error {
                completion(.failure(error))
                return
            }
            guard let http = response as? HTTPURLResponse else {
                completion(.failure(CtxError.http(0, "空响应")))
                return
            }
            let payload = data ?? Data()
            guard (200..<300).contains(http.statusCode) else {
                completion(.failure(CtxError.http(http.statusCode, String(decoding: payload, as: UTF8.self))))
                return
            }
            completion(.success(payload))
        }.resume()
    }

    /// 原始体请求（二进制上传用）。
    private func sendRaw(
        _ method: String,
        path: String,
        body: Data,
        contentType: String,
        completion: @escaping (Result<Data, Error>) -> Void
    ) {
        guard let url = URL(string: baseURL + path) else {
            completion(.failure(CtxError.badConfig("服务器地址不合法：\(baseURL)")))
            return
        }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue(contentType, forHTTPHeaderField: "Content-Type")
        req.httpBody = body
        session.dataTask(with: req) { data, response, error in
            if let error { completion(.failure(error)); return }
            guard let http = response as? HTTPURLResponse else {
                completion(.failure(CtxError.http(0, "空响应"))); return
            }
            let payload = data ?? Data()
            guard (200..<300).contains(http.statusCode) else {
                completion(.failure(CtxError.http(http.statusCode, String(decoding: payload, as: UTF8.self))))
                return
            }
            completion(.success(payload))
        }.resume()
    }

    /// 上传密文，返回 blob_key。
    func uploadBlob(_ ciphertext: Data, completion: @escaping (Result<String, Error>) -> Void) {
        sendRaw("POST", path: "/v1/blobs", body: ciphertext, contentType: "application/octet-stream") { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let data):
                struct Resp: Decodable { let blob_key: String }
                do {
                    let r = try JSONDecoder().decode(Resp.self, from: data)
                    completion(.success(r.blob_key))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    /// 用"客户端已加密"的方式创建条目（与 CLI 同一套信封）。
    func createEncryptedItem(
        id: String, kind: String, title: String, mime: String,
        cek: String, sha256: String, bytes: Int, blobKey: String,
        completion: @escaping (Result<Item, Error>) -> Void
    ) {
        let body: [String: Any] = [
            "id": id, "kind": kind, "title": title, "mime": mime,
            "cek": cek, "sha256": sha256, "bytes": bytes, "blob_key": blobKey,
        ]
        send("POST", path: "/v1/items", body: body) { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let data):
                do {
                    let item = try Self.decoder.decode(ItemResponse.self, from: data).item
                    LocalCache.shared.upsert([item])
                    completion(.success(item))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    private func decodeItems(_ data: Data, completion: @escaping (Result<[Item], Error>) -> Void) {
        do {
            let decoded = try Self.decoder.decode(ListResponse.self, from: data)
            completion(.success(decoded.items))
        } catch {
            completion(.failure(CtxError.decode(error.localizedDescription)))
        }
    }

    private static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()

    // MARK: - 读

    /// 单飞：App 定时器、面板刷新、MCP 的 recent 刷新可能同时发生，
    /// 只发一次请求，结果分发给所有等待者。
    func recent(limit: Int, completion: @escaping (Result<[Item], Error>) -> Void) {
        recentLock.lock()
        recentWaiters.append(completion)
        if recentInFlight {
            recentLock.unlock()
            return
        }
        recentInFlight = true
        recentLock.unlock()

        send("GET", path: "/v1/items?limit=\(limit)") { result in
            var final: Result<[Item], Error>
            switch result {
            case .failure(let error):
                final = .failure(error)
            case .success(let data):
                final = self.decodeItemsResult(data)
            }
            if case .success(let items) = final {
                LocalCache.shared.replaceRecent(items)
                self.recentLock.lock()
                self.lastRecentSyncStorage = Date()
                self.recentLock.unlock()
                self.prefetchCachedContent()
            }

            self.recentLock.lock()
            let waiters = self.recentWaiters
            self.recentWaiters.removeAll()
            self.recentInFlight = false
            self.recentLock.unlock()
            for waiter in waiters { waiter(final) }
        }
    }

    private func decodeItemsResult(_ data: Data) -> Result<[Item], Error> {
        do {
            return .success(try Self.decoder.decode(ListResponse.self, from: data).items)
        } catch {
            return .failure(CtxError.decode(error.localizedDescription))
        }
    }

    struct Me {
        let tenantID: String
        let handle: String
        let scopes: [String]
    }

    /// 拉当前设备所属的 tenant，用于给缓存划作用域（token 轮换不清缓存）。
    func me(completion: @escaping (Result<Me, Error>) -> Void) {
        send("GET", path: "/v1/me") { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let data):
                struct Resp: Decodable {
                    let tenantId: String
                    let handle: String
                    let scopes: [String]
                }
                do {
                    let r = try Self.decoder.decode(Resp.self, from: data)
                    completion(.success(Me(tenantID: r.tenantId, handle: r.handle, scopes: r.scopes)))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    /// 服务端关键词检索。目前只匹配 title / source_url，
    /// 对"内容里包含这个词"的检索要等 M2 的向量索引。
    func search(query: String, limit: Int = 20, completion: @escaping (Result<[Item], Error>) -> Void) {
        guard let escaped = query.addingPercentEncoding(withAllowedCharacters: .alphanumerics) else {
            completion(.success([]))
            return
        }
        send("GET", path: "/v1/items?q=\(escaped)&limit=\(limit)") { result in
            switch result {
            case .success(let data):
                self.decodeItems(data) { decoded in
                    if case .success(let items) = decoded { LocalCache.shared.upsert(items) }
                    completion(decoded)
                }
            case .failure(let error): completion(.failure(error))
            }
        }
    }

    /// 把本地 MCP 的读取/标记上报给服务端（更新 seen_count + 审计）。
    /// 只是元数据写，fire-and-forget，失败不影响 Agent。
    func reportSeen(ids: [String], action: String) {
        guard !ids.isEmpty else { return }
        let capped = Array(ids.prefix(50))
        send("POST", path: "/v1/items/seen", body: ["ids": capped, "action": action]) { _ in }
    }

    /// 按 id 取单条元数据。MCP 的本地缓存未命中时用它回源。
    func item(id: String, completion: @escaping (Result<Item, Error>) -> Void) {
        send("GET", path: "/v1/items/\(id)") { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let data):
                do {
                    let item = try Self.decoder.decode(ItemResponse.self, from: data).item
                    LocalCache.shared.upsert([item])
                    completion(.success(item))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    func content(id: String, completion: @escaping (Result<Data, Error>) -> Void) {
        send("GET", path: "/v1/items/\(id)/content") { result in
            if case .success(let data) = result, let item = LocalCache.shared.item(id: id) {
                // 顺手落进本地缓存：MCP 之后读的就是这一份，不再回源。
                LocalCache.shared.storeContent(id: id, data: data, mime: item.mime)
            }
            completion(result)
        }
    }

    // MARK: - 写

    func promote(id: String, completion: @escaping (Result<Void, Error>) -> Void) {
        send("POST", path: "/v1/items/\(id)/promote") { result in
            completion(result.map { _ in () })
        }
    }

    func restore(id: String, completion: @escaping (Result<Void, Error>) -> Void) {
        send("POST", path: "/v1/items/\(id)/restore") { result in
            completion(result.map { _ in () })
        }
    }

    func remove(id: String, completion: @escaping (Result<Void, Error>) -> Void) {
        send("DELETE", path: "/v1/items/\(id)") { result in
            completion(result.map { _ in () })
        }
    }

    /// 把当前剪贴板内容存进 inbox。走明文通道：App 在用户自己的机器上，
    /// 传输有 TLS，服务端收到即加密。
    func capture(text: String, sourceApp: String, completion: @escaping (Result<Item, Error>) -> Void) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let firstLine = trimmed.split(separator: "\n").first.map(String.init) ?? "剪贴板"
        let isLink = trimmed.hasPrefix("http://") || trimmed.hasPrefix("https://")
        let body: [String: Any] = [
            "kind": isLink ? "link" : "text",
            "title": String(firstLine.prefix(120)),
            "source_app": sourceApp,
            "text": text,
            "source_url": isLink ? trimmed : "",
        ]
        send("POST", path: "/v1/items", body: body) { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let data):
                do {
                    let item = try Self.decoder.decode(ItemResponse.self, from: data).item
                    LocalCache.shared.upsert([item])
                    LocalCache.shared.storeContent(id: item.id, data: Data(text.utf8), mime: item.mime)
                    completion(.success(item))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    // MARK: - 本地缓存补齐

    /// 列表拿到后，把最近还没缓存正文的文本条目补进本地缓存。
    /// 预取只覆盖最近 12 条；更旧的条目由 MCP 的按需回源补齐。
    private func prefetchCachedContent() {
        prefetchLock.lock()
        if prefetching { prefetchLock.unlock(); return }
        prefetching = true
        let now = Date()
        // 只看最近 12 条，避免几轮同步之后把 50 条历史正文也慢慢全拉下来。
        let ids = LocalCache.shared.recent(limit: Self.prefetchLimit)
            .filter { $0.isTextLike && !$0.hasContent && $0.bytes <= Int64(LocalCache.maxTextContent) }
            .map { $0.id }
            .filter { id in
                if let failedAt = prefetchFailedAt[id], now.timeIntervalSince(failedAt) < 600 {
                    return false
                }
                return true
            }
        prefetchLock.unlock()

        guard !ids.isEmpty else {
            finishPrefetch()
            return
        }
        let group = DispatchGroup()
        let semaphore = DispatchSemaphore(value: 2)
        for id in ids {
            group.enter()
            DispatchQueue.global(qos: .utility).async { [weak self] in
                guard let self else { group.leave(); return }
                semaphore.wait()
                self.content(id: id) { result in
                    if case .failure = result {
                        self.prefetchLock.lock()
                        self.prefetchFailedAt[id] = Date()
                        self.prefetchLock.unlock()
                    }
                    semaphore.signal()
                    group.leave()
                }
            }
        }
        group.notify(queue: .global(qos: .utility)) { [weak self] in
            self?.finishPrefetch()
        }
    }

    private func finishPrefetch() {
        prefetchLock.lock()
        prefetching = false
        prefetchLock.unlock()
    }
}
