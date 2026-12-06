import Foundation

/// App 内嵌的本地 MCP 服务。
///
/// 旧版本这里拉起一个 `qclip mcp listen` 子进程，把请求反向代理到服务端；
/// 现在 MCP 直接跑在 App 进程里：本地命中读 `LocalCache`（本机加密缓存），
/// 未命中由 App 用自己已登录的凭据回源；不再为桥另签只读令牌。
///
/// Agent 配置仍然只有 `http://127.0.0.1:8788/mcp`：没有 token、没有 PATH、
/// 没有 qclip 二进制路径。App 退出后服务停止。
final class LocalBridge {
    enum Status {
        case idle
        case starting
        case running
        case failed(String)

        var text: String {
            switch self {
            case .idle: return "未启动"
            case .starting: return "启动中…"
            case .running: return "运行中"
            case .failed(let reason): return "异常：\(reason)"
            }
        }
    }

    static let shared = LocalBridge()

    let address = "127.0.0.1:8788"
    var endpoint: String { "http://\(address)/mcp" }

    private(set) var status: Status = .idle
    var onChange: (() -> Void)?
    var statusText: String {
        let stats = LocalCache.shared.stats()
        let sync: String
        if let last = CtxClient.shared.lastRecentSyncAt {
            let formatter = DateFormatter()
            formatter.dateFormat = "HH:mm"
            sync = " · 同步 \(formatter.string(from: last))"
        } else {
            sync = ""
        }
        let remote = (UserDefaults.standard.object(forKey: "ctx.mcp.remote") as? Bool) ?? true
        let mode = remote ? "" : " · 仅本地"
        return "\(address) · \(status.text) · 缓存 \(stats.items) 条\(sync)\(mode)"
    }

    private var server: LocalMCPServer?
    private var shouldRun = false
    private var restartScheduled = false
    private var legacyRevoking = false
    private var identityInFlight = false
    private var generation = 0

    /// 根据当前设置启动/停止。App 启动和设置保存时调用。
    func sync() {
        LocalCache.shared.load()

        shouldRun = CtxClient.shared.isConfigured
        guard shouldRun else {
            FileLog.write("mcp: not configured, stopped")
            stop()
            return
        }
        revokeLegacyBridgeDeviceOnce()
        refreshCacheScope()
        guard server == nil else { return }
        startServer()
    }

    /// 退出 App 时停掉监听。
    func stop() {
        generation += 1
        shouldRun = false
        stopServer()
        setStatus(.idle)
    }

    private func startServer() {
        generation += 1
        let gen = generation
        setStatus(.starting)
        let server = LocalMCPServer(port: 8788)
        server.onState = { [weak self, weak server] state in
            DispatchQueue.main.async {
                guard let self, gen == self.generation else { return }
                switch state {
                case .ready:
                    self.setStatus(.running)
                case .failed(let reason):
                    if self.server === server { self.server = nil }
                    self.setStatus(.failed(reason))
                    self.scheduleRestart()
                case .stopped:
                    if self.server === server { self.server = nil }
                }
            }
        }
        do {
            try server.start()
            self.server = server
        } catch {
            FileLog.write("mcp: cannot start \(error.localizedDescription)")
            setStatus(.failed("端口 \(address) 不可用"))
            scheduleRestart()
        }
    }

    /// 缓存按「服务器 + tenant」划作用域：同一账号换令牌不清缓存，
    /// 换账号/换服务器才清。tenant 从 /v1/me 取；取不到（离线）时保留现有缓存。
    private func refreshCacheScope() {
        guard !identityInFlight else { return }
        identityInFlight = true
        CtxClient.shared.me { result in
            DispatchQueue.main.async {
                LocalBridge.shared.identityInFlight = false
                switch result {
                case .failure(let error):
                    FileLog.write("cache: tenant lookup failed: \(error.localizedDescription)")
                case .success(let me):
                    let scope = CtxClient.shared.baseURL + "|" + me.tenantID
                    let key = "ctx.cacheScope"
                    let previous = UserDefaults.standard.string(forKey: key)
                    if previous != scope {
                        if previous != nil {
                            LocalCache.shared.clear()
                            FileLog.write("cache: tenant changed (\(me.tenantID)), cleared local cache")
                        }
                        UserDefaults.standard.set(scope, forKey: key)
                    }
                }
            }
        }
    }

    private func stopServer() {
        server?.onState = nil
        server?.stop()
        server = nil
    }

    private func scheduleRestart() {
        guard !restartScheduled else { return }
        restartScheduled = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 5) { [weak self] in
            guard let self else { return }
            self.restartScheduled = false
            guard self.shouldRun, self.server == nil else { return }
            self.startServer()
        }
    }

    private func setStatus(_ next: Status) {
        status = next
        if Thread.isMainThread {
            onChange?()
        } else {
            DispatchQueue.main.async { [weak self] in self?.onChange?() }
        }
    }

    /// 旧版本会给桥签一枚 `mcp:bridge` 只读令牌并记在 UserDefaults。
    /// 升级后不再需要它，能撤销就撤销（App 令牌只读时会失败，忽略）。
    private func revokeLegacyBridgeDeviceOnce() {
        let key = "ctx.bridgeDeviceID"
        guard !legacyRevoking,
              let old = UserDefaults.standard.string(forKey: key), !old.isEmpty else { return }
        legacyRevoking = true
        CtxClient.shared.revokeDevice(old) { succeeded in
            DispatchQueue.main.async {
                LocalBridge.shared.legacyRevoking = false
                guard succeeded else {
                    FileLog.write("mcp: cannot revoke legacy bridge device \(old); will retry")
                    return
                }
                if UserDefaults.standard.string(forKey: key) == old {
                    UserDefaults.standard.removeObject(forKey: key)
                }
                FileLog.write("mcp: revoked legacy bridge device \(old)")
            }
        }
    }
}
