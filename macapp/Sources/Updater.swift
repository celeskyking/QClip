import Cocoa

/// 更新源的配置：优先环境变量（方便本地测试），其次 UserDefaults，最后是编译进 Info.plist 的值。
///
/// 公钥为空表示"这个构建没有开启自动更新"——菜单里不会出现检查更新的入口，
/// 也不会在后台发请求。自用构建不配置密钥是完全正常的。
enum UpdateConfig {
    static var feedURL: URL? {
        let candidates: [String?] = [
            ProcessInfo.processInfo.environment["QCLIP_UPDATE_FEED"],
            UserDefaults.standard.string(forKey: "ctx.updateFeed"),
            Bundle.main.object(forInfoDictionaryKey: "CtxUpdateFeedURL") as? String,
        ]
        for case let raw? in candidates {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty, let url = URL(string: trimmed) {
                return url
            }
        }
        return nil
    }

    static var publicKey: String {
        if let env = ProcessInfo.processInfo.environment["QCLIP_UPDATE_PUBKEY"],
           !env.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return env.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let embedded = Bundle.main.object(forInfoDictionaryKey: "CtxUpdatePublicKey") as? String ?? ""
        return embedded.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    static var isConfigured: Bool {
        feedURL != nil && !publicKey.isEmpty
    }

    /// 更新地址必须是 HTTPS；只有本机调试允许回落到 http。
    static func isAllowed(url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased() else { return false }
        if scheme == "https" { return true }
        guard scheme == "http" else { return false }
        let host = url.host?.lowercased() ?? ""
        return host == "127.0.0.1" || host == "localhost" || host == "::1"
    }
}

/// 自动更新：检查清单 → 下载安装包 → 校验 → 替换 bundle → 重启。
///
/// 安全边界：
///   * 清单必须带 Ed25519 签名，公钥编译进 App；
///   * 安装包必须匹配清单里的 SHA-256 和大小；
///   * 只接受比当前版本更新的版本；
///   * 新 bundle 的 CFBundleIdentifier 必须一致，带团队签名时 Team ID 也必须一致。
final class Updater {
    static let shared = Updater()

    private enum DefaultsKey {
        static let autoCheck = "ctx.update.autoCheck"
        static let lastCheck = "ctx.update.lastCheck"
        static let skippedVersion = "ctx.update.skippedVersion"
    }

    private let session: URLSession
    private var checkTask: URLSessionDataTask?
    private var downloadTask: URLSessionDownloadTask?
    private var progress: UpdateProgressWindow?
    private var policyBeforeUI: NSApplication.ActivationPolicy?
    private var timer: Timer?
    private var busy = false

    private init() {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 20
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        // 清单很短，但宁可等也不要拿缓存里的旧版本。
        config.urlCache = nil
        session = URLSession(configuration: config)
    }

    // MARK: - 状态

    var currentVersion: String { Bundle.main.appVersion }

    var currentBuild: Int64 {
        Int64((Bundle.main.infoDictionary?["CFBundleVersion"] as? String) ?? "0") ?? 0
    }

    /// 默认开启；用户关掉后只影响后台检查，手动"检查更新"仍然可用。
    var autoCheckEnabled: Bool {
        get {
            if let value = UserDefaults.standard.object(forKey: DefaultsKey.autoCheck) as? Bool {
                return value
            }
            return true
        }
        set {
            UserDefaults.standard.set(newValue, forKey: DefaultsKey.autoCheck)
        }
    }

    var lastCheckDate: Date? {
        UserDefaults.standard.object(forKey: DefaultsKey.lastCheck) as? Date
    }

    private var skippedVersion: String? {
        get { UserDefaults.standard.string(forKey: DefaultsKey.skippedVersion) }
        set { UserDefaults.standard.set(newValue, forKey: DefaultsKey.skippedVersion) }
    }

    // MARK: - 自动检查

    /// 启动后延迟检查一次，之后每 6 小时醒一次；实际频率由 lastCheck 控制在 24 小时。
    func scheduleAutoCheck() {
        guard UpdateConfig.isConfigured else {
            FileLog.write("update: no feed/public key, auto-update disabled")
            return
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 20) { [weak self] in
            self?.autoCheckIfDue()
        }
        let timer = Timer(timeInterval: 6 * 3600, repeats: true) { [weak self] _ in
            self?.autoCheckIfDue()
        }
        timer.tolerance = 600
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
        FileLog.write("update: auto-check scheduled, feed=\(UpdateConfig.feedURL?.absoluteString ?? "?")")
    }

    private func autoCheckIfDue() {
        guard UpdateConfig.isConfigured, autoCheckEnabled, !busy else { return }
        if let last = lastCheckDate, Date().timeIntervalSince(last) < 24 * 3600 {
            return
        }
        check(userInitiated: false)
    }

    // MARK: - 检查

    func check(userInitiated: Bool) {
        guard UpdateConfig.isConfigured else {
            if userInitiated {
                alert(
                    "没有配置更新源",
                    "这个构建没有内置更新地址或公钥（CtxUpdateFeedURL / CtxUpdatePublicKey），只能手动安装新版本。"
                )
            }
            return
        }
        guard !busy else { return }
        guard let feed = UpdateConfig.feedURL else { return }
        guard UpdateConfig.isAllowed(url: feed) else {
            if userInitiated {
                alert("更新地址不安全", "只允许 https 的更新源：\(feed.absoluteString)")
            }
            return
        }

        busy = true
        if userInitiated {
            showProgress(title: "正在检查更新…", cancellable: true) { [weak self] in
                self?.cancelCheck()
            }
        }

        var request = URLRequest(url: feed)
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.timeoutInterval = 20
        request.setValue("no-cache", forHTTPHeaderField: "Cache-Control")
        request.setValue("no-cache", forHTTPHeaderField: "Pragma")

        checkTask = session.dataTask(with: request) { [weak self] data, response, error in
            DispatchQueue.main.async {
                self?.finishCheck(userInitiated: userInitiated, data: data, response: response as? HTTPURLResponse, error: error)
            }
        }
        checkTask?.resume()
    }

    private func finishCheck(userInitiated: Bool, data: Data?, response: HTTPURLResponse?, error: Error?) {
        checkTask = nil
        busy = false
        closeProgress()

        if let error {
            if (error as NSError).code == NSURLErrorCancelled { return }
            if userInitiated {
                alert("检查更新失败", error.localizedDescription)
            } else {
                FileLog.write("update: check failed: \(error.localizedDescription)")
            }
            return
        }
        guard let http = response, (200..<300).contains(http.statusCode), let data else {
            let code = response?.statusCode ?? -1
            if userInitiated {
                alert("检查更新失败", "更新源返回 HTTP \(code)。")
            } else {
                FileLog.write("update: check got HTTP \(code)")
            }
            return
        }

        do {
            let manifest = try UpdateCore.verify(manifestData: data, publicKeyBase64: UpdateConfig.publicKey)
            // 验签通过才算这次检查有效；否则 6 小时后重试，而不是等 24 小时。
            UserDefaults.standard.set(Date(), forKey: DefaultsKey.lastCheck)
            FileLog.write("update: manifest \(manifest.version) build=\(manifest.build)")
            try present(manifest, userInitiated: userInitiated)
        } catch {
            if userInitiated {
                alert("检查更新失败", error.localizedDescription)
            } else {
                FileLog.write("update: rejected manifest: \(error.localizedDescription)")
            }
        }
    }

    // MARK: - 展示新版本

    private func present(_ manifest: UpdateManifest, userInitiated: Bool) throws {
        guard UpdateCore.isSystemCompatible(minOS: manifest.minOS, current: ProcessInfo.processInfo.operatingSystemVersion) else {
            if userInitiated {
                alert("需要更新系统", "QClip \(manifest.version) 需要 macOS \(manifest.minOS) 或更高版本。")
            }
            return
        }

        let order = UpdateCore.compareVersions(manifest.version, currentVersion)
        let newer = order > 0 || (order == 0 && manifest.build > currentBuild)
        guard newer else {
            FileLog.write("update: up to date (\(currentVersion) build \(currentBuild))")
            if userInitiated {
                alert("已是最新版本", "当前版本 \(currentVersion)（build \(currentBuild)）。")
            }
            return
        }

        // 后台检查时，用户点过"跳过此版本"就安静地待着。
        if !userInitiated, skippedVersion == manifest.version {
            FileLog.write("update: \(manifest.version) is skipped by user")
            return
        }

        let artifact = try UpdateCore.artifact(for: UpdateCore.arch, in: manifest)

        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = "发现新版本 \(manifest.version)"
        var body = manifest.notes?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if body.isEmpty {
            body = "这个版本包含一些修复与改进。"
        }
        body += "\n\n当前版本 \(currentVersion)（build \(currentBuild)）。更新完成后 QClip 会自动重启，剪贴板历史和设置不受影响。"
        if !userInitiated {
            body += "\n\n（可以在菜单里关掉自动检查更新。）"
        }
        alert.informativeText = body
        alert.addButton(withTitle: "下载并安装")
        alert.addButton(withTitle: "稍后")
        alert.addButton(withTitle: "跳过此版本")

        switch runAlert(alert) {
        case .alertFirstButtonReturn:
            download(manifest: manifest, artifact: artifact)
        case .alertThirdButtonReturn:
            skippedVersion = manifest.version
            FileLog.write("update: skipped \(manifest.version)")
        default:
            break
        }
    }

    // MARK: - 下载

    private func download(manifest: UpdateManifest, artifact: UpdateArtifact) {
        guard let url = URL(string: artifact.url), UpdateConfig.isAllowed(url: url) else {
            alert("更新地址不可用", "清单里的安装包地址不是 https：\(artifact.url)")
            return
        }
        guard !busy else { return }
        busy = true
        showProgress(title: "正在下载 QClip \(manifest.version)…", cancellable: true) { [weak self] in
            self?.cancelDownload()
        }

        downloadTask = session.downloadTask(with: url) { [weak self] tempURL, response, error in
            guard let self else { return }

            if let error {
                DispatchQueue.main.async { self.failDownload(error) }
                return
            }
            guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
                let code = (response as? HTTPURLResponse)?.statusCode ?? -1
                DispatchQueue.main.async {
                    self.failDownload(NSError(domain: "QClipUpdate", code: code, userInfo: [
                        NSLocalizedDescriptionKey: "下载安装包失败（HTTP \(code)）。",
                    ]))
                }
                return
            }
            guard let tempURL else {
                DispatchQueue.main.async {
                    self.failDownload(NSError(domain: "QClipUpdate", code: -1, userInfo: [
                        NSLocalizedDescriptionKey: "下载完成但没有拿到文件。",
                    ]))
                }
                return
            }

            // 系统给的临时文件在回调返回后会被删除，先搬走。
            let destination: URL
            do {
                let dir = try self.updateCacheDirectory()
                destination = dir.appendingPathComponent("QClip-\(manifest.version)-\(UpdateCore.arch).zip")
                try? FileManager.default.removeItem(at: destination)
                try FileManager.default.moveItem(at: tempURL, to: destination)
            } catch {
                DispatchQueue.main.async { self.failDownload(error) }
                return
            }

            self.setProgressMessage("正在校验 QClip \(manifest.version)…")
            DispatchQueue.global(qos: .userInitiated).async {
                do {
                    try UpdateCore.verifyArtifact(artifact, at: destination)
                    let staged = try self.unpackAndValidate(zip: destination, manifest: manifest)
                    DispatchQueue.main.async {
                        self.readyToInstall(staged: staged, manifest: manifest)
                    }
                } catch {
                    DispatchQueue.main.async { self.failDownload(error) }
                }
            }
        }
        downloadTask?.resume()
    }

    private func failDownload(_ error: Error) {
        downloadTask = nil
        busy = false
        closeProgress()
        FileLog.write("update: download failed: \(error.localizedDescription)")
        alert("更新失败", error.localizedDescription)
    }

    private func cancelCheck() {
        checkTask?.cancel()
        checkTask = nil
        busy = false
        closeProgress()
    }

    private func cancelDownload() {
        downloadTask?.cancel()
        downloadTask = nil
        busy = false
        closeProgress()
    }

    private func updateCacheDirectory() throws -> URL {
        let base = try FileManager.default.url(for: .cachesDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        let dir = base.appendingPathComponent("ai.ctx.inbox/updates", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    // MARK: - 解包与校验

    /// 解压到临时目录，校验 bundle 身份。返回暂存的 .app 路径。
    private func unpackAndValidate(zip: URL, manifest: UpdateManifest) throws -> URL {
        let staging = FileManager.default.temporaryDirectory
            .appendingPathComponent("QClipUpdate-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: staging, withIntermediateDirectories: true)

        let result = try runProcess("/usr/bin/ditto", ["-x", "-k", zip.path, staging.path])
        guard result.status == 0 else {
            throw UpdateError.installRejected("解压失败：\(result.output.suffix(300))")
        }

        let entries = try FileManager.default.contentsOfDirectory(at: staging, includingPropertiesForKeys: nil)
        guard let app = entries.first(where: { $0.pathExtension == "app" }) else {
            throw UpdateError.installRejected("安装包里没有 .app。")
        }

        let infoURL = app.appendingPathComponent("Contents/Info.plist")
        guard let info = NSDictionary(contentsOf: infoURL) as? [String: Any] else {
            throw UpdateError.installRejected("读取不到新版本的信息。")
        }
        guard info["CFBundleIdentifier"] as? String == Bundle.main.bundleIdentifier else {
            throw UpdateError.installRejected("Bundle ID 不一致，拒绝替换。")
        }
        guard info["CFBundleShortVersionString"] as? String == manifest.version else {
            throw UpdateError.installRejected("版本号与清单不一致。")
        }
        guard let buildString = info["CFBundleVersion"] as? String, Int64(buildString) == manifest.build else {
            throw UpdateError.installRejected("构建号与清单不一致。")
        }

        // 当前实例带开发者签名时，更新包必须来自同一个 Team，避免被替换成别人的构建。
        if let currentTeam = teamIdentifier(of: Bundle.main.bundleURL), !currentTeam.isEmpty {
            guard let newTeam = teamIdentifier(of: app), newTeam == currentTeam else {
                throw UpdateError.installRejected("代码签名 Team ID 不一致。")
            }
        }

        FileLog.write("update: staged \(app.path) for \(manifest.version)")
        return app
    }

    private func teamIdentifier(of bundle: URL) -> String? {
        guard let result = try? runProcess("/usr/bin/codesign", ["-dv", "--verbose=2", bundle.path]),
              result.status == 0 else {
            return nil
        }
        for line in result.output.split(separator: "\n") {
            let text = line.trimmingCharacters(in: .whitespaces)
            guard text.hasPrefix("TeamIdentifier=") else { continue }
            let value = String(text.dropFirst("TeamIdentifier=".count))
            return value == "not set" ? nil : value
        }
        return nil
    }

    // MARK: - 安装

    private func readyToInstall(staged: URL, manifest: UpdateManifest) {
        downloadTask = nil
        busy = false
        closeProgress()

        let prompt = NSAlert()
        prompt.alertStyle = .informational
        prompt.messageText = "更新已下载"
        prompt.informativeText = "QClip 会退出，替换为 \(manifest.version) 后自动重新启动。"
        prompt.addButton(withTitle: "重启并安装")
        prompt.addButton(withTitle: "稍后")

        guard runAlert(prompt) == .alertFirstButtonReturn else {
            try? FileManager.default.removeItem(at: staged.deletingLastPathComponent())
            FileLog.write("update: user postponed install of \(manifest.version)")
            return
        }

        do {
            try install(staged: staged)
        } catch {
            try? FileManager.default.removeItem(at: staged.deletingLastPathComponent())
            alert("无法安装更新", error.localizedDescription)
        }
    }

    private func install(staged: URL) throws {
        let appURL = Bundle.main.bundleURL
        guard appURL.pathExtension == "app" else {
            throw UpdateError.installRejected("当前不是以 .app 形式运行，无法替换。")
        }
        if appURL.path.contains("/AppTranslocation/") {
            throw UpdateError.installRejected("App 正被 Gatekeeper 隔离运行，请先把它拖进 /Applications。")
        }
        let parent = appURL.deletingLastPathComponent()
        guard FileManager.default.isWritableFile(atPath: parent.path) else {
            throw UpdateError.installRejected("没有写入 \(parent.path) 的权限，请把 QClip 放到 /Applications。")
        }

        let logPath = "/tmp/qclip-update.log"
        let script = """
        #!/bin/bash
        # 由 QClip 更新器生成：等旧进程退出 → 替换 bundle → 失败回滚 → 重启。
        set -u
        APP="$1"; NEW="$2"; PID="$3"
        echo "[$(date '+%F %T')] install app=$APP new=$NEW pid=$PID"

        for _ in $(seq 1 150); do
          kill -0 "$PID" 2>/dev/null || break
          sleep 0.2
        done
        if kill -0 "$PID" 2>/dev/null; then
          echo "old process still alive; aborting"
          /usr/bin/open "$APP"
          exit 1
        fi

        BACKUP="${APP}.backup-$$"
        rm -rf "$BACKUP"
        if ! mv "$APP" "$BACKUP"; then
          echo "move old bundle failed"
          /usr/bin/open "$APP" 2>/dev/null
          exit 1
        fi
        if /usr/bin/ditto "$NEW" "$APP"; then
          /usr/bin/xattr -dr com.apple.quarantine "$APP" 2>/dev/null || true
          rm -rf "$BACKUP"
          echo "installed; relaunching"
          /usr/bin/open "$APP"
          rm -rf "$(dirname "$NEW")"
          exit 0
        fi
        echo "copy failed; rolling back"
        rm -rf "$APP"
        mv "$BACKUP" "$APP"
        /usr/bin/open "$APP"
        exit 1
        """

        let scriptURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("qclip-update-\(UUID().uuidString).sh")
        try script.write(to: scriptURL, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: scriptURL.path)

        FileManager.default.createFile(atPath: logPath, contents: nil)
        let logHandle = try FileHandle(forWritingTo: URL(fileURLWithPath: logPath))
        logHandle.seekToEndOfFile()

        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/bash")
        process.arguments = [scriptURL.path, appURL.path, staged.path, String(ProcessInfo.processInfo.processIdentifier)]
        process.standardOutput = logHandle
        process.standardError = logHandle
        try process.run()

        FileLog.write("update: installer started, pid=\(process.processIdentifier), log=\(logPath)")

        // 留一点时间让脚本记录日志，然后退出；脚本会等我们真正退出后再替换文件。
        busy = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
            NSApp.terminate(nil)
        }
    }

    // MARK: - 进程与 UI 辅助

    @discardableResult
    private func runProcess(_ path: String, _ arguments: [String]) throws -> (status: Int32, output: String) {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: path)
        process.arguments = arguments
        let pipe = Pipe()
        process.standardOutput = pipe
        process.standardError = pipe
        try process.run()
        process.waitUntilExit()
        let data = pipe.fileHandleForReading.readDataToEndOfFile()
        return (process.terminationStatus, String(data: data, encoding: .utf8) ?? "")
    }

    private func showProgress(title: String, cancellable: Bool, onCancel: @escaping () -> Void) {
        closeProgress()
        let window = UpdateProgressWindow(title: title, cancellable: cancellable)
        window.onCancel = onCancel
        progress = window

        if policyBeforeUI == nil, NSApp.activationPolicy() != .regular {
            policyBeforeUI = NSApp.activationPolicy()
            NSApp.setActivationPolicy(.regular)
        }
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    private func setProgressMessage(_ text: String) {
        progress?.message = text
    }

    private func closeProgress() {
        progress?.orderOut(nil)
        progress = nil
        if let policy = policyBeforeUI {
            policyBeforeUI = nil
            NSApp.setActivationPolicy(policy)
        }
    }

    private func runAlert(_ alert: NSAlert) -> NSApplication.ModalResponse {
        let previous = NSApp.activationPolicy()
        NSApp.setActivationPolicy(.regular)
        NSApp.activate(ignoringOtherApps: true)
        let response = alert.runModal()
        NSApp.setActivationPolicy(previous)
        return response
    }

    private func alert(_ title: String, _ body: String) {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = body
        alert.addButton(withTitle: "好")
        _ = runAlert(alert)
    }
}

/// 下载/校验期间的小窗口。隐藏了 Dock 图标的菜单栏 App 需要一个可见的载体，
/// 否则用户点完"下载并安装"会觉得什么都没发生。
final class UpdateProgressWindow: NSWindow {
    var onCancel: (() -> Void)?
    var message: String {
        get { label.stringValue }
        set { label.stringValue = newValue }
    }

    private let label = NSTextField(labelWithString: "")
    private let spinner = NSProgressIndicator()
    private let cancellable: Bool

    init(title: String, cancellable: Bool) {
        self.cancellable = cancellable
        super.init(
            contentRect: NSRect(x: 0, y: 0, width: 380, height: 130),
            styleMask: [.titled],
            backing: .buffered,
            defer: false
        )
        self.title = "QClip 更新"
        isReleasedWhenClosed = false
        level = .floating
        buildContent(title: title)
        center()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func makeKeyAndOrderFront(_ sender: Any?) {
        super.makeKeyAndOrderFront(sender)
        spinner.startAnimation(nil)
    }

    private func buildContent(title: String) {
        let content = NSView()
        contentView = content

        spinner.style = .spinning
        spinner.controlSize = .regular
        spinner.translatesAutoresizingMaskIntoConstraints = false
        spinner.isIndeterminate = true

        label.stringValue = title
        label.font = .systemFont(ofSize: 13)
        label.lineBreakMode = .byTruncatingMiddle
        label.translatesAutoresizingMaskIntoConstraints = false

        let stack = NSStackView(views: [spinner, label])
        stack.orientation = .horizontal
        stack.spacing = 12
        stack.alignment = .centerY
        stack.translatesAutoresizingMaskIntoConstraints = false
        content.addSubview(stack)

        var constraints = [
            stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 20),
            stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -20),
            stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 24),
            label.widthAnchor.constraint(greaterThanOrEqualToConstant: 250),
        ]

        if cancellable {
            let button = NSButton(title: "取消", target: self, action: #selector(cancelClicked))
            button.bezelStyle = .rounded
            button.translatesAutoresizingMaskIntoConstraints = false
            content.addSubview(button)
            constraints += [
                button.topAnchor.constraint(equalTo: stack.bottomAnchor, constant: 18),
                button.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -20),
                button.bottomAnchor.constraint(equalTo: content.bottomAnchor, constant: -16),
            ]
        } else {
            constraints.append(stack.bottomAnchor.constraint(equalTo: content.bottomAnchor, constant: -24))
        }
        NSLayoutConstraint.activate(constraints)
    }

    @objc private func cancelClicked() {
        onCancel?()
    }
}
