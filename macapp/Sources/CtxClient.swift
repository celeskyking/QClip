import Foundation

private struct ListResponse: Decodable {
    let items: [Item]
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
        !token.isEmpty && URL(string: baseURL) != nil
    }

    // MARK: - 本地桥令牌

    struct IssuedBridgeToken {
        let token: String
        let deviceID: String
    }

    /// 为本地桥签一枚只读设备令牌。App 自己的 token 需要写权限；
    /// 如果它本身就是只读的，调用方会退回使用 App token。
    func createReadOnlyToken(
        name: String,
        platform: String,
        completion: @escaping (Result<IssuedBridgeToken, Error>) -> Void
    ) {
        send("POST", path: "/v1/devices", body: [
            "name": name,
            "platform": platform,
            "read_only": true,
        ]) { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let data):
                struct Device: Decodable { let id: String }
                struct Resp: Decodable {
                    let token: String
                    let device: Device
                }
                do {
                    let r = try JSONDecoder().decode(Resp.self, from: data)
                    completion(.success(IssuedBridgeToken(token: r.token, deviceID: r.device.id)))
                } catch {
                    completion(.failure(CtxError.decode(error.localizedDescription)))
                }
            }
        }
    }

    /// 撤销上一次本地桥的令牌（best effort）。
    func revokeDevice(_ id: String) {
        let encoded = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        send("DELETE", path: "/v1/devices/" + encoded) { _ in }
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
        completion: @escaping (Result<Void, Error>) -> Void
    ) {
        let body: [String: Any] = [
            "id": id, "kind": kind, "title": title, "mime": mime,
            "cek": cek, "sha256": sha256, "bytes": bytes, "blob_key": blobKey,
        ]
        send("POST", path: "/v1/items", body: body) { result in
            completion(result.map { _ in () })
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

    func recent(limit: Int, completion: @escaping (Result<[Item], Error>) -> Void) {
        send("GET", path: "/v1/items?limit=\(limit)") { result in
            switch result {
            case .success(let data): self.decodeItems(data, completion: completion)
            case .failure(let error): completion(.failure(error))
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
            case .success(let data): self.decodeItems(data, completion: completion)
            case .failure(let error): completion(.failure(error))
            }
        }
    }

    func content(id: String, completion: @escaping (Result<Data, Error>) -> Void) {
        send("GET", path: "/v1/items/\(id)/content", completion: completion)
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
    func capture(text: String, sourceApp: String, completion: @escaping (Result<Void, Error>) -> Void) {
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
            completion(result.map { _ in () })
        }
    }
}
