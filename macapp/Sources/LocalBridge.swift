import Foundation

/// 托管 QClip.app 内置的 qclip 本地桥。
///
/// App 常驻菜单栏，启动时拉起：
///
///     QClip.app/Contents/MacOS/qclip mcp listen --addr 127.0.0.1:8788
///
/// 桥只绑 loopback，使用 App 现签的只读设备令牌；Agent 配置里
/// 只需要 `http://127.0.0.1:8788/mcp`，没有 token / PATH / 二进制路径。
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
    var statusText: String { "\(address) · \(status.text)" }

    private var process: Process?
    private var pipe: Pipe?
    private var stdinPipe: Pipe?
    private var token = ""
    private var deviceID = ""
    private var shouldRun = false
    private var restartScheduled = false
    private var healthRetryScheduled = false
    private var generation = 0

    /// 根据当前设置启动/重启桥。App 启动和设置保存时调用。
    func sync() {
        generation += 1
        let gen = generation
        shouldRun = CtxClient.shared.isConfigured
        stopProcess()
        guard shouldRun else {
            FileLog.write("bridge: not configured, skip")
            setStatus(.idle)
            return
        }
        setStatus(.starting)
        // 给 Agent 用的桥只发 read:self；签发失败时退回 App 自己的令牌，
        // 至少保证 MCP 只读工具可用。
        CtxClient.shared.createReadOnlyToken(name: "本地桥 · app", platform: "mcp:bridge") { [weak self] result in
            DispatchQueue.main.async {
                guard let self, self.shouldRun, gen == self.generation else { return }
                switch result {
                case .success(let issued):
                    self.revokePrevious(issued.deviceID)
                    self.token = issued.token
                    self.deviceID = issued.deviceID
                    FileLog.write("bridge: minted read-only device \(issued.deviceID)")
                case .failure(let error):
                    FileLog.write("bridge: mint failed (\(error.localizedDescription)); using app token")
                    self.token = CtxClient.shared.token
                }
                self.startProcess()
            }
        }
    }

    /// 退出 App 时停掉子进程。
    func stop() {
        generation += 1
        shouldRun = false
        stopProcess()
        setStatus(.idle)
    }

    private func revokePrevious(_ newID: String) {
        let old = UserDefaults.standard.string(forKey: "ctx.bridgeDeviceID") ?? ""
        if !old.isEmpty && old != newID {
            CtxClient.shared.revokeDevice(old)
            FileLog.write("bridge: revoked previous device \(old)")
        }
        UserDefaults.standard.set(newID, forKey: "ctx.bridgeDeviceID")
    }

    private func startProcess() {
        guard shouldRun, process == nil, !token.isEmpty else { return }
        let binary = Bundle.main.bundlePath + "/Contents/MacOS/qclip"
        guard FileManager.default.isExecutableFile(atPath: binary) else {
            FileLog.write("bridge: bundled qclip missing at \(binary)")
            return
        }

        let p = Process()
        p.executableURL = URL(fileURLWithPath: binary)
        p.arguments = ["mcp", "listen", "--addr", address, "--exit-on-stdin-eof"]
        var env = ProcessInfo.processInfo.environment
        env["CTX_URL"] = CtxClient.shared.baseURL
        env["CTX_TOKEN"] = token
        p.environment = env

        let pipe = Pipe()
        self.pipe = pipe
        p.standardOutput = pipe
        p.standardError = pipe
        // 父进程死亡时写端关闭，桥读到 EOF 后自行退出，避免孤儿进程占端口。
        let stdin = Pipe()
        self.stdinPipe = stdin
        p.standardInput = stdin
        pipe.fileHandleForReading.readabilityHandler = { handle in
            let data = handle.availableData
            guard !data.isEmpty, let text = String(data: data, encoding: .utf8) else { return }
            FileLog.write("bridge: " + text.trimmingCharacters(in: .whitespacesAndNewlines))
        }

        p.terminationHandler = { [weak self] proc in
            DispatchQueue.main.async {
                guard let self else { return }
                FileLog.write("bridge: exited status=\(proc.terminationStatus)")
                self.process = nil
                self.pipe?.fileHandleForReading.readabilityHandler = nil
                self.pipe = nil
                self.stdinPipe?.fileHandleForWriting.closeFile()
                self.stdinPipe = nil
                if self.shouldRun {
                    self.setStatus(.failed("桥已退出"))
                    self.scheduleRestart()
                } else {
                    self.setStatus(.idle)
                }
            }
        }

        do {
            try p.run()
            process = p
            FileLog.write("bridge: listening on \(address)")
            setStatus(.starting)
            checkHealth()
        } catch {
            FileLog.write("bridge: launch failed \(error.localizedDescription)")
            setStatus(.failed("启动失败"))
            scheduleRestart()
        }
    }

    private func scheduleRestart() {
        guard !restartScheduled else { return }
        restartScheduled = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 2) { [weak self] in
            guard let self else { return }
            self.restartScheduled = false
            if self.shouldRun { self.startProcess() }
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

    private func checkHealth(attempt: Int = 0) {
        guard shouldRun, process != nil else { return }
        guard let url = URL(string: "http://\(address)/healthz") else { return }
        var req = URLRequest(url: url)
        req.timeoutInterval = 1
        URLSession.shared.dataTask(with: req) { [weak self] _, response, _ in
            DispatchQueue.main.async {
                guard let self, self.shouldRun else { return }
                if let http = response as? HTTPURLResponse, http.statusCode == 200 {
                    self.healthRetryScheduled = false
                    self.setStatus(.running)
                } else if attempt < 8 {
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) {
                        self.checkHealth(attempt: attempt + 1)
                    }
                } else {
                    self.setStatus(.failed("健康检查失败"))
                    self.scheduleHealthRetry()
                }
            }
        }.resume()
    }

    private func scheduleHealthRetry() {
        guard !healthRetryScheduled else { return }
        healthRetryScheduled = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 10) { [weak self] in
            guard let self else { return }
            self.healthRetryScheduled = false
            if self.shouldRun, self.process != nil {
                self.setStatus(.starting)
                self.checkHealth()
            }
        }
    }

    private func stopProcess() {
        process?.terminationHandler = nil
        process?.terminate()
        process = nil
        pipe?.fileHandleForReading.readabilityHandler = nil
        pipe = nil
        stdinPipe?.fileHandleForWriting.closeFile()
        stdinPipe = nil
    }
}
