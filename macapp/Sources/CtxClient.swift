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
            return UserDefaults.standard.string(forKey: "ctx.token") ?? ""
        }
        set { UserDefaults.standard.set(newValue.trimmingCharacters(in: .whitespacesAndNewlines), forKey: "ctx.token") }
    }

    var isConfigured: Bool {
        !token.isEmpty && URL(string: baseURL) != nil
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
