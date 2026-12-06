import Cocoa
import CoreImage

/// 浏览器 / 扫码登录窗口。
///
/// 流程：
///   1. App 向 QClip 申请一对 device_code / user_code；
///   2. 用户用手机扫码或在浏览器打开确认页，登录后批准；
///   3. App 轮询到批准，把令牌写进 Keychain。
final class DeviceLoginWindowController: NSWindowController, NSWindowDelegate {
    private let baseURL: String
    private let completion: (String) -> Void

    private let codeLabel = NSTextField(labelWithString: "正在申请…")
    private let qrView = NSImageView()
    private let urlLabel = NSTextField(wrappingLabelWithString: "")
    private let statusLabel = NSTextField(wrappingLabelWithString: "")
    private let openButton = NSButton()
    private let copyButton = NSButton()

    private var grant: CtxClient.DeviceStart?
    private var timer: Timer?
    private var startedAt = Date()
    private var polling = false
    private var finished = false

    init(baseURL: String, completion: @escaping (String) -> Void) {
        self.baseURL = baseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        self.completion = completion

        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 460, height: 600),
            styleMask: [.titled, .closable],
            backing: .buffered,
            defer: false
        )
        window.title = "连接 QClip"
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self
        buildUI()
        window.center()
        startLogin()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    // MARK: - UI

    private func buildUI() {
        guard let content = window?.contentView else { return }

        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .centerX
        stack.spacing = 12
        stack.translatesAutoresizingMaskIntoConstraints = false
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 24),
            stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 28),
            stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -28),
        ])

        let title = NSTextField(labelWithString: "用浏览器连接 QClip")
        title.font = .systemFont(ofSize: 16, weight: .semibold)
        stack.addArrangedSubview(title)

        let subtitle = NSTextField(wrappingLabelWithString: "用手机扫码，或点「打开浏览器」，在已登录 QClip 的页面批准设备码。")
        subtitle.font = .systemFont(ofSize: 11.5)
        subtitle.textColor = .secondaryLabelColor
        subtitle.alignment = .center
        subtitle.maximumNumberOfLines = 0
        stack.addArrangedSubview(subtitle)
        subtitle.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        codeLabel.font = .monospacedSystemFont(ofSize: 30, weight: .semibold)
        codeLabel.alignment = .center
        codeLabel.isSelectable = true
        stack.addArrangedSubview(codeLabel)
        stack.setCustomSpacing(16, after: codeLabel)

        qrView.imageScaling = .scaleProportionallyUpOrDown
        qrView.translatesAutoresizingMaskIntoConstraints = false
        qrView.widthAnchor.constraint(equalToConstant: 190).isActive = true
        qrView.heightAnchor.constraint(equalToConstant: 190).isActive = true
        stack.addArrangedSubview(qrView)

        urlLabel.font = .systemFont(ofSize: 10.5)
        urlLabel.textColor = .tertiaryLabelColor
        urlLabel.alignment = .center
        urlLabel.maximumNumberOfLines = 2
        urlLabel.isSelectable = true
        stack.addArrangedSubview(urlLabel)
        urlLabel.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        statusLabel.font = .systemFont(ofSize: 11.5)
        statusLabel.textColor = .secondaryLabelColor
        statusLabel.alignment = .center
        statusLabel.maximumNumberOfLines = 0
        statusLabel.stringValue = "正在等待批准…"
        stack.addArrangedSubview(statusLabel)
        statusLabel.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        openButton.title = "打开浏览器"
        openButton.bezelStyle = .rounded
        openButton.keyEquivalent = "\r"
        openButton.target = self
        openButton.action = #selector(openBrowser)
        openButton.isEnabled = false

        copyButton.title = "复制链接"
        copyButton.bezelStyle = .rounded
        copyButton.target = self
        copyButton.action = #selector(copyLink)
        copyButton.isEnabled = false

        let cancel = NSButton(title: "取消", target: self, action: #selector(cancel))
        cancel.bezelStyle = .rounded

        let buttons = NSStackView(views: [cancel, NSView(), copyButton, openButton])
        buttons.orientation = .horizontal
        buttons.spacing = 8
        buttons.translatesAutoresizingMaskIntoConstraints = false
        content.addSubview(buttons)
        NSLayoutConstraint.activate([
            buttons.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 24),
            buttons.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -24),
            buttons.bottomAnchor.constraint(equalTo: content.bottomAnchor, constant: -18),
        ])
    }

    // MARK: - 流程

    private func startLogin() {
        let host = ProcessInfo.processInfo.hostName
        CtxClient.shared.startDeviceLogin(
            name: "QClip.app · \(host)",
            platform: "mac",
            baseURL: baseURL
        ) { [weak self] result in
            DispatchQueue.main.async {
                guard let self, !self.finished else { return }
                switch result {
                case .failure(let error):
                    FileLog.write("device login: start failed \(error.localizedDescription)")
                    self.statusLabel.stringValue = "申请失败：\(error.localizedDescription)"
                    self.statusLabel.textColor = Theme.coral
                case .success(let start):
                    FileLog.write("device login: started user_code=\(start.userCode)")
                    self.grant = start
                    self.startedAt = Date()
                    self.codeLabel.stringValue = start.userCode
                    self.urlLabel.stringValue = start.verificationURI
                    self.qrView.image = self.qrImage(for: start.verificationURI)
                    self.openButton.isEnabled = true
                    self.copyButton.isEnabled = true
                    self.statusLabel.stringValue = "等待浏览器确认…（\(start.expiresIn / 60) 分钟内有效）"
                    self.startTimer(interval: start.interval)
                }
            }
        }
    }

    private func startTimer(interval: Int) {
        timer?.invalidate()
        let t = Timer(timeInterval: TimeInterval(max(2, interval)), repeats: true) { [weak self] _ in
            self?.poll()
        }
        RunLoop.main.add(t, forMode: .common)
        timer = t
        poll()
    }

    private func poll() {
        guard let grant, !polling, !finished else { return }
        if Date().timeIntervalSince(startedAt) > TimeInterval(grant.expiresIn) {
            finish(error: "设备码已过期，请关闭后重新登录")
            return
        }
        polling = true
        CtxClient.shared.pollDeviceLogin(deviceCode: grant.deviceCode, baseURL: baseURL) { [weak self] result in
            DispatchQueue.main.async {
                guard let self, !self.finished else { return }
                self.polling = false
                switch result {
                case .success(.pending):
                    break
                case .success(.approved(let token)):
                    self.succeed(token: token)
                case .failure(let error):
                    self.finish(error: error.localizedDescription)
                }
            }
        }
    }

    private func succeed(token: CtxClient.DeviceTokenResult) {
        finished = true
        timer?.invalidate()
        timer = nil
        CtxClient.shared.baseURL = baseURL
        CtxClient.shared.token = token.token
        FileLog.write("device login: approved as \(token.handle)")
        statusLabel.stringValue = "已连接为 \(token.handle)，正在完成…"
        statusLabel.textColor = .systemGreen
        completion(token.handle)
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.7) { [weak self] in
            self?.close()
        }
    }

    private func finish(error message: String) {
        FileLog.write("device login: \(message)")
        finished = true
        timer?.invalidate()
        timer = nil
        statusLabel.stringValue = message
        statusLabel.textColor = Theme.coral
        openButton.isEnabled = false
        copyButton.isEnabled = false
    }

    private func qrImage(for text: String) -> NSImage? {
        guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
        filter.setValue(Data(text.utf8), forKey: "inputMessage")
        filter.setValue("M", forKey: "inputCorrectionLevel")
        guard let output = filter.outputImage, output.extent.width > 0 else { return nil }
        let scale = 190 / max(output.extent.width, output.extent.height)
        let scaled = output.transformed(by: CGAffineTransform(scaleX: scale, y: scale))
        let rep = NSCIImageRep(ciImage: scaled)
        let image = NSImage(size: rep.size)
        image.addRepresentation(rep)
        return image
    }

    // MARK: - 动作

    @objc private func openBrowser() {
        guard let grant, let url = URL(string: grant.verificationURI) else { return }
        NSWorkspace.shared.open(url)
    }

    @objc private func copyLink() {
        guard let grant else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(grant.verificationURI, forType: .string)
        statusLabel.stringValue = "链接已复制"
        statusLabel.textColor = .secondaryLabelColor
    }

    @objc private func cancel() {
        close()
    }

    func windowWillClose(_ notification: Notification) {
        finished = true
        timer?.invalidate()
        timer = nil
        DeviceLogin.clear(self)
    }
}

enum DeviceLogin {
    private static var controller: DeviceLoginWindowController?

    static func open(baseURL: String, completion: @escaping (String) -> Void) {
        controller?.close()
        let c = DeviceLoginWindowController(baseURL: baseURL, completion: completion)
        controller = c
        NSApp.activate(ignoringOtherApps: true)
        c.showWindow(nil)
        c.window?.makeKeyAndOrderFront(nil)
    }

    static func clear(_ c: DeviceLoginWindowController) {
        if controller === c { controller = nil }
    }
}
