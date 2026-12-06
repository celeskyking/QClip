import Darwin
import Foundation
import Network

/// 本地 MCP 的最小端到端检查（不依赖 App / 服务端）。
///
/// 编译方式见 macapp/README 或 Makefile；手动：
///   swiftc -swift-version 5 -target arm64-apple-macos13.0 \
///     -framework Network -framework Security \
///     -o .cache/mcpcheck \
///     Sources/LocalCache.swift Sources/LocalMCPServer.swift Sources/CtxClient.swift \
///     Sources/ItemDisplay.swift Sources/FileLog.swift Sources/Keychain.swift \
///     tests/LocalMCPCheck.swift
@main
struct LocalMCPCheck {
    static func main() throws {
        let root = FileManager.default.currentDirectoryPath + "/.cache/mcpcheck-cache"
        try? FileManager.default.removeItem(atPath: root)
        setenv("QCLIP_CACHE_DIR", root, 1)
        var key = Data(count: 32)
        for index in key.indices { key[index] = UInt8(index + 1) }
        setenv("QCLIP_CACHE_KEY", key.base64EncodedString(), 1)
        // 测试进程不碰真实 Keychain，也就不会被本机已保存的令牌带进网络回源。
        setenv("QCLIP_DISABLE_KEYCHAIN", "1", 1)
        setenv("QCLIP_OFFLINE", "1", 1)
        setenv("QCLIP_MCP_REMOTE", "1", 1)

        // 测试不落磁盘 URL 缓存，避免在 CI / 受限环境写 ~/Library/Caches。
        URLCache.shared = URLCache(memoryCapacity: 0, diskCapacity: 0, diskPath: nil)

        let cache = LocalCache.shared
        cache.load()

        let now = Date()
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let stamp = formatter.string(from: now)

        func item(_ id: String, _ kind: String, _ title: String, content: String?,
                  sensitivity: String? = nil, expiresAt: String? = nil, sourceURL: String? = nil) -> Item {
            Item(
                id: id, kind: kind, title: title, mime: "text/plain",
                bytes: Int64(content?.utf8.count ?? 0), capturedAt: stamp,
                sourceApp: "Safari", sourceUrl: sourceURL, state: "transient",
                expiresAt: expiresAt, sensitivity: sensitivity, seenCount: 0
            )
        }

        let first = item("11111111-1111-1111-1111-111111111111", "text", "hello", content: "hello MCP world")
        let second = item("22222222-2222-2222-2222-222222222222", "link", "example", content: "see https://example.com", sourceURL: "https://example.com")
        let noContent = item("33333333-3333-3333-3333-333333333333", "text", "missing body", content: nil)
        let hidden = item("44444444-4444-4444-4444-444444444444", "text", "secret", content: "secret", sensitivity: "no_agent")
        let expired = item("55555555-5555-5555-5555-555555555555", "text", "old", content: "old",
                           expiresAt: formatter.string(from: now.addingTimeInterval(-60)))

        cache.upsert([first, second, noContent, hidden, expired])
        cache.storeContent(id: first.id, data: Data("hello MCP world".utf8), mime: "text/plain")
        cache.storeContent(id: second.id, data: Data("see https://example.com".utf8), mime: "text/plain")
        cache.storeContent(id: hidden.id, data: Data("secret".utf8), mime: "text/plain")
        cache.storeContent(id: expired.id, data: Data("old".utf8), mime: "text/plain")

        // 最近一页里消失的条目（服务端删除）要跟着从本地删掉，
        // 不能继续被 Agent 读到。
        let deleted = item("66666666-6666-6666-6666-666666666666", "text", "deleted", content: "gone")
        cache.upsert([deleted])
        cache.storeContent(id: deleted.id, data: Data("gone".utf8), mime: "text/plain")
        cache.replaceRecent([first, second, noContent, hidden])
        try check(cache.item(id: deleted.id) == nil, "recent-window prune")

        let server = LocalMCPServer(port: 18790)
        let ready = DispatchSemaphore(value: 0)
        server.onState = { state in
            switch state {
            case .ready: ready.signal()
            case .failed(let reason):
                FileLog.write("test: mcp failed \(reason)")
            default: break
            }
        }
        try server.start()
        guard ready.wait(timeout: .now() + 5) == .success else {
            fputs("FAIL: mcp listener did not become ready\n", stderr)
            exit(1)
        }
        defer { server.stop() }

        // initialize
        let initResult = try rpc(["jsonrpc": "2.0", "id": 1, "method": "initialize",
                                  "params": ["protocolVersion": "2025-06-18"]])
        try check(initResult["result"] != nil, "initialize has result")
        let serverInfo = (initResult["result"] as? [String: Any])?["serverInfo"] as? [String: Any]
        try check(serverInfo?["name"] as? String == "qclip", "serverInfo name")

        // 原始 HTTP：chunked 请求体（某些客户端不写 Content-Length）。
        let chunkBody = try JSONSerialization.data(withJSONObject: [
            "jsonrpc": "2.0", "id": 99, "method": "initialize",
            "params": ["protocolVersion": "2025-06-18"],
        ])
        var chunked = Data("""
        POST /mcp HTTP/1.1\r
        Host: 127.0.0.1:18790\r
        Content-Type: application/json\r
        Transfer-Encoding: chunked\r
        Connection: close\r
        \r

        """.utf8)
        let chunks = [chunkBody.prefix(7), chunkBody.dropFirst(7).prefix(11), chunkBody.dropFirst(18)]
        for chunk in chunks {
            chunked.append(Data(String(format: "%x\r\n", chunk.count).utf8))
            chunked.append(chunk)
            chunked.append(Data("\r\n".utf8))
        }
        chunked.append(Data("0\r\n\r\n".utf8))
        let rawResponse = try rawHTTP(chunked)
        let rawBody = try httpBody(rawResponse)
        let rawObject = try JSONSerialization.jsonObject(with: rawBody) as? [String: Any]
        let rawResult = rawObject?["result"] as? [String: Any]
        try check(rawResult?["protocolVersion"] as? String == "2025-06-18", "chunked request")

        // 并发 get：连接/缓存/工具处理都应该扛得住。
        let group = DispatchGroup()
        let lock = NSLock()
        var concurrentError: String?
        for i in 0..<8 {
            group.enter()
            DispatchQueue.global(qos: .userInitiated).async {
                defer { group.leave() }
                do {
                    let response = try call("get", ["id": first.id], id: 200 + i)
                    if toolPayload(response)["text"] as? String != "hello MCP world" {
                        lock.lock(); concurrentError = "wrong concurrent text"; lock.unlock()
                    }
                } catch {
                    lock.lock(); concurrentError = error.localizedDescription; lock.unlock()
                }
            }
        }
        group.wait()
        try check(concurrentError == nil, "concurrent get: \(concurrentError ?? "")")

        // tools/list
        let tools = try rpc(["jsonrpc": "2.0", "id": 2, "method": "tools/list"])
        let toolNames = ((tools["result"] as? [String: Any])?["tools"] as? [[String: Any]] ?? [])
            .compactMap { $0["name"] as? String }
        try check(toolNames == ["recent", "get", "search", "materialize", "mark_seen"], "tool list \(toolNames)")

        // recent：排除 no_agent / 已过期，且不含未缓存正文
        let recent = try call("recent", ["limit": 10], id: 3)
        let cards = (toolPayload(recent)["items"] as? [[String: Any]]) ?? []
        try check(cards.count == 3, "recent count \(cards.count)")
        try check(!cards.contains { $0["id"] as? String == hidden.id }, "no_agent hidden")
        try check(!cards.contains { $0["id"] as? String == expired.id }, "expired hidden")
        let firstCard = cards.first { $0["id"] as? String == first.id }
        try check(firstCard?["excerpt"] as? String == "hello MCP world", "excerpt from cached content")

        // get：正文分页 + 未缓存报错
        let got = try call("get", ["id": first.id], id: 4)
        let gotResult = toolPayload(got)
        try check(gotResult["text"] as? String == "hello MCP world", "get text")
        try check(gotResult["truncated"] as? Bool == false, "get not truncated")

        let missing = try call("get", ["id": noContent.id], id: 5)
        try check(missing["result"] != nil, "missing content returns tool result")
        try check((missing["result"] as? [String: Any])?["isError"] as? Bool == true, "missing content isError")

        let hiddenGet = try call("get", ["id": hidden.id], id: 6)
        try check((hiddenGet["result"] as? [String: Any])?["isError"] as? Bool == true, "no_agent get error")

        // search：命中缓存正文
        let search = try call("search", ["query": "MCP"], id: 7)
        let hits = (toolPayload(search)["items"] as? [[String: Any]]) ?? []
        try check(hits.count == 1 && hits.first?["id"] as? String == first.id, "search cached text")

        // materialize：本机 URL 能取回正文
        let materialized = try call("materialize", ["id": second.id], id: 8)
        let urlString = (toolPayload(materialized)["url"] as? String) ?? ""
        try check(urlString.hasPrefix("http://127.0.0.1:18790/content/"), "materialize url \(urlString)")
        if let url = URL(string: urlString) {
            let data = try fetch(url)
            try check(String(decoding: data, as: UTF8.self) == "see https://example.com", "materialize content")
        } else {
            throw Failure("bad materialize url")
        }

        // mark_seen
        let seen = try call("mark_seen", ["ids": [first.id]], id: 9)
        try check(toolPayload(seen)["ok"] as? Bool == true, "mark_seen ok")
        try check(cache.item(id: first.id)?.seen == true, "seen persisted")

        // healthz（IPv4）
        let health = try fetch(URL(string: "http://127.0.0.1:18790/healthz")!)
        let healthObject = try JSONSerialization.jsonObject(with: health) as? [String: Any]
        try check(healthObject?["ok"] as? Bool == true, "healthz")
        try check(healthObject?["items"] as? Int == 4, "healthz item count \(healthObject?["items"] ?? "nil")")

        // healthz（IPv6 loopback）
        let health6 = try fetch(URL(string: "http://[::1]:18790/healthz")!)
        let health6Object = try JSONSerialization.jsonObject(with: health6) as? [String: Any]
        try check(health6Object?["ok"] as? Bool == true, "IPv6 healthz")

        // 重新加载：加密索引 + 正文能跨进程/实例读回
        cache.load()
        try check(cache.content(id: second.id).map { String(decoding: $0, as: UTF8.self) } == "see https://example.com", "reload content")

        // 回源：本地没有的条目，由 MCP 通过注入的 remote 取回并回填缓存。
        let remoteItem = item("77777777-7777-7777-7777-777777777777", "text", "remote item", content: "remote content fetched via app")
        let remoteSearchItem = item("88888888-8888-8888-8888-888888888888", "text", "remote search hit", content: "zzz-remote-search")
        let fake = FakeRemote()
        fake.items = [remoteItem.id: remoteItem, remoteSearchItem.id: remoteSearchItem]
        fake.contents = [remoteItem.id: Data("remote content fetched via app".utf8),
                         remoteSearchItem.id: Data("zzz-remote-search".utf8)]
        fake.searchResults = [remoteSearchItem]
        server.remote = fake

        let remoteGot = try call("get", ["id": remoteItem.id], id: 10)
        try check(toolPayload(remoteGot)["text"] as? String == "remote content fetched via app", "remote get fallback")
        try check(cache.item(id: remoteItem.id)?.hasContent == true, "remote get cached locally")
        try check(fake.seenReports.contains { $0.action == "read" && $0.ids == [remoteItem.id] },
                  "read reported to remote")

        let remoteSearched = try call("search", ["query": "remote-search"], id: 11)
        let remoteHits = (toolPayload(remoteSearched)["items"] as? [[String: Any]]) ?? []
        try check(remoteHits.contains { $0["id"] as? String == remoteSearchItem.id }, "remote search fallback")

        let remoteMaterialized = try call("materialize", ["id": remoteSearchItem.id], id: 12)
        let remoteURL = (toolPayload(remoteMaterialized)["url"] as? String) ?? ""
        if let url = URL(string: remoteURL) {
            let fetched = try fetch(url)
            try check(String(decoding: fetched, as: UTF8.self) == "zzz-remote-search", "remote materialize fallback")
        } else {
            throw Failure("bad remote materialize url")
        }

        // 在线时 search 总是合并服务端结果：服务端结果优先，本地结果补在后面。
        let localMerge = item("99999999-9999-9999-9999-999999999999", "text", "merge-test local", content: "merge-test local")
        cache.upsert([localMerge])
        cache.storeContent(id: localMerge.id, data: Data("merge-test local".utf8), mime: "text/plain")
        let remoteMerge = item("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", "text", "merge-test remote", content: "merge-test remote")
        let fakeMerge = FakeRemote()
        fakeMerge.items = [remoteMerge.id: remoteMerge]
        fakeMerge.contents = [remoteMerge.id: Data("merge-test remote".utf8)]
        fakeMerge.searchResults = [remoteMerge]
        server.remote = fakeMerge
        let merged = try call("search", ["query": "merge-test"], id: 13)
        let mergedIDs = ((toolPayload(merged)["items"] as? [[String: Any]]) ?? []).compactMap { $0["id"] as? String }
        try check(mergedIDs.first == remoteMerge.id, "remote search result first")
        try check(mergedIDs.contains(localMerge.id), "local search result merged")

        server.remote = fake
        let remoteMark = try call("mark_seen", ["ids": [remoteItem.id]], id: 14)
        try check(toolPayload(remoteMark)["ok"] as? Bool == true, "remote mark_seen ok")
        try check(fake.seenReports.contains { $0.action == "mark_seen" && $0.ids == [remoteItem.id] },
                  "mark_seen reported to remote")

        // 关闭回源：即使 remote 可用，也不应该去取未缓存条目。
        let offlineItem = item("bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", "text", "blocked", content: "blocked")
        fake.items[offlineItem.id] = offlineItem
        fake.contents[offlineItem.id] = Data("blocked".utf8)
        setenv("QCLIP_MCP_REMOTE", "0", 1)
        let blocked = try call("get", ["id": offlineItem.id], id: 15)
        try check((blocked["result"] as? [String: Any])?["isError"] as? Bool == true, "remote-disabled get errors")
        setenv("QCLIP_MCP_REMOTE", "1", 1)

        // 缓存正文损坏：不能崩，也不能把坏数据当成正文。
        let corrupt = item("cccccccc-cccc-cccc-cccc-cccccccccccc", "text", "corrupt", content: "corrupt")
        cache.upsert([corrupt])
        cache.storeContent(id: corrupt.id, data: Data("corrupt".utf8), mime: "text/plain")
        let corruptPath = root + "/content/\(corrupt.id).enc"
        try Data("not encrypted".utf8).write(to: URL(fileURLWithPath: corruptPath))
        try check(cache.content(id: corrupt.id) == nil, "corrupt content is rejected")
        try check(cache.item(id: corrupt.id)?.hasContent == false, "corrupt content marked missing")

        print("ok: local MCP check passed (cache=\(root))")
    }

    // MARK: - Helpers

    /// 用原始 TCP 发一个 HTTP/1.1 请求；用于测试 chunked 这类 URLSession 不方便构造的报文。
    static func rawHTTP(_ request: Data) throws -> Data {
        let queue = DispatchQueue(label: "mcp-raw-http")
        let connection = NWConnection(
            host: .ipv4(IPv4Address("127.0.0.1")!),
            port: NWEndpoint.Port(rawValue: 18790)!,
            using: .tcp
        )
        let semaphore = DispatchSemaphore(value: 0)
        var response = Data()
        var failure: Error?
        var finished = false

        func finish(_ error: Error?) {
            guard !finished else { return }
            finished = true
            failure = error
            connection.cancel()
            semaphore.signal()
        }

        func receive() {
            connection.receive(minimumIncompleteLength: 1, maximumLength: 64 << 10) { data, _, isComplete, error in
                if let data { response.append(data) }
                if let error { finish(error); return }
                if isComplete { finish(nil); return }
                receive()
            }
        }

        connection.stateUpdateHandler = { state in
            switch state {
            case .ready:
                connection.send(content: request, completion: .contentProcessed { error in
                    if let error { finish(error); return }
                    receive()
                })
            case .failed(let error):
                finish(error)
            default:
                break
            }
        }
        connection.start(queue: queue)
        guard semaphore.wait(timeout: .now() + 5) == .success else {
            throw Failure("raw HTTP timed out")
        }
        if let failure { throw failure }
        return response
    }

    static func httpBody(_ response: Data) throws -> Data {
        guard let separator = response.range(of: Data("\r\n\r\n".utf8)) else {
            throw Failure("no HTTP header separator")
        }
        return response.subdata(in: separator.upperBound..<response.endIndex)
    }

    struct Failure: Error, CustomStringConvertible {
        let message: String
        init(_ message: String) { self.message = message }
        var description: String { message }
    }

    static func check(_ condition: @autoclosure () -> Bool, _ message: String) throws {
        guard condition() else { throw Failure(message) }
    }

    static func rpc(_ body: [String: Any]) throws -> [String: Any] {
        var request = URLRequest(url: URL(string: "http://127.0.0.1:18790/mcp")!)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONSerialization.data(withJSONObject: body)
        let data = try fetch(request)
        return (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
    }

    static func call(_ name: String, _ arguments: [String: Any], id: Int) throws -> [String: Any] {
        try rpc(["jsonrpc": "2.0", "id": id, "method": "tools/call",
                 "params": ["name": name, "arguments": arguments]])
    }

    /// MCP 工具结果统一包在 result.content[0].text 的 JSON 字符串里。
    static func toolPayload(_ response: [String: Any]) -> [String: Any] {
        guard let result = response["result"] as? [String: Any],
              let content = result["content"] as? [[String: Any]],
              let text = content.first?["text"] as? String,
              let data = text.data(using: .utf8),
              let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            return [:]
        }
        return object
    }

    static func fetch(_ url: URL) throws -> Data {
        try fetch(URLRequest(url: url))
    }

    static func fetch(_ request: URLRequest) throws -> Data {
        let semaphore = DispatchSemaphore(value: 0)
        var output: Data?
        var failure: Error?
        URLSession.shared.dataTask(with: request) { data, _, error in
            output = data
            failure = error
            semaphore.signal()
        }.resume()
        guard semaphore.wait(timeout: .now() + 5) == .success else {
            throw Failure("request timed out")
        }
        if let failure { throw failure }
        guard let output else { throw Failure("empty response") }
        return output
    }
}

/// 模拟 App 的远程客户端：本地未命中时由 MCP 调用。
private final class FakeRemote: MCPRemote {
    var isConfigured = true
    var items: [String: Item] = [:]
    var contents: [String: Data] = [:]
    var searchResults: [Item] = []
    var seenReports: [(ids: [String], action: String)] = []

    func item(id: String, completion: @escaping (Result<Item, Error>) -> Void) {
        if let item = items[id] {
            completion(.success(item))
        } else {
            completion(.failure(NSError(domain: "FakeRemote", code: 404)))
        }
    }

    func content(id: String, completion: @escaping (Result<Data, Error>) -> Void) {
        if let data = contents[id] {
            completion(.success(data))
        } else {
            completion(.failure(NSError(domain: "FakeRemote", code: 404)))
        }
    }

    func search(query: String, limit: Int, completion: @escaping (Result<[Item], Error>) -> Void) {
        completion(.success(Array(searchResults.prefix(limit))))
    }

    func recent(limit: Int, completion: @escaping (Result<[Item], Error>) -> Void) {
        completion(.success(Array(items.values.prefix(limit))))
    }

    func reportSeen(ids: [String], action: String) {
        seenReports.append((ids, action))
    }
}

extension Bundle {
    var appVersion: String { "test" }
}
