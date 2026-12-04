import Cocoa
import ServiceManagement

/// 设置窗口。
///
/// 之前用手写 frame 布局，结果就是元素互相压、间距靠猜。
/// 这里改用 NSStackView + Auto Layout：行高、间距、换行都由布局系统算，
/// 文案变长也不会压到下一个控件上。
final class SettingsWindowController: NSWindowController, NSWindowDelegate {

    private let urlField = NSTextField()
    private let tokenField = NSTextField()
    private let testButton = NSButton()
    private let resultLabel = NSTextField(labelWithString: "")
    private let launchCheckbox = NSButton(checkboxWithTitle: "登录时自动启动", target: nil, action: nil)
    private let watchCheckbox = NSButton(checkboxWithTitle: "自动捕获剪贴板", target: nil, action: nil)
    private lazy var recorder = HotkeyRecorderView(spec: HotkeySpec.load())

    private static let labelWidth: CGFloat = 76

    init() {
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 500, height: 470),
            styleMask: [.titled, .closable],
            backing: .buffered,
            defer: false
        )
        window.title = "QClip 设置"
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self
        buildUI()
        reloadValues()
        window.center()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    // MARK: - 布局工具

    private func row(_ views: [NSView], spacing: CGFloat = 10) -> NSStackView {
        let stack = NSStackView(views: views)
        stack.orientation = .horizontal
        stack.alignment = .centerY
        stack.spacing = spacing
        return stack
    }

    private func label(_ text: String, width: CGFloat? = nil) -> NSTextField {
        let l = NSTextField(labelWithString: text)
        l.font = .systemFont(ofSize: 12)
        l.textColor = .secondaryLabelColor
        l.alignment = .right
        if let width {
            l.widthAnchor.constraint(equalToConstant: width).isActive = true
        }
        return l
    }

    private func separator() -> NSBox {
        let box = NSBox()
        box.boxType = .separator
        box.heightAnchor.constraint(equalToConstant: 1).isActive = true
        return box
    }

    /// 分隔线必须显式给宽度：在 alignment = .leading 的栈里，
    /// NSBox 的固有宽度接近 0，不约束的话它根本看不见。
    private func addSeparator(to stack: NSStackView) {
        let sep = separator()
        stack.addArrangedSubview(sep)
        sep.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
    }

    private func hint(_ text: String) -> NSTextField {
        let l = NSTextField(wrappingLabelWithString: text)
        l.font = .systemFont(ofSize: 10.5)
        l.textColor = .tertiaryLabelColor
        l.maximumNumberOfLines = 0
        l.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        return l
    }

    // MARK: - UI

    private func buildUI() {
        guard let content = window?.contentView else { return }

        // ---- 底部操作栏（先固定，保证永远在底部）----
        let version = NSTextField(labelWithString: "版本 \(Bundle.main.appVersion)")
        version.font = .systemFont(ofSize: 10.5)
        version.textColor = .tertiaryLabelColor

        let cancel = NSButton(title: "取消", target: self, action: #selector(cancelBtn))
        cancel.bezelStyle = .rounded

        let save = NSButton(title: "保存", target: self, action: #selector(save))
        save.bezelStyle = .rounded
        save.keyEquivalent = "\r"

        let footer = row([version, NSView(), cancel, save], spacing: 8)
        footer.translatesAutoresizingMaskIntoConstraints = false
        content.addSubview(footer)
        NSLayoutConstraint.activate([
            footer.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 24),
            footer.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -24),
            footer.bottomAnchor.constraint(equalTo: content.bottomAnchor, constant: -16),
        ])

        // ---- 主体 ----
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 12
        stack.translatesAutoresizingMaskIntoConstraints = false
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 22),
            stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 24),
            stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -24),
        ])

        let title = NSTextField(labelWithString: "连接到你的 qclip 服务")
        title.font = .systemFont(ofSize: 13, weight: .semibold)

        let subtitle = NSTextField(labelWithString: "令牌在服务器上执行 qclip token 生成")
        subtitle.font = .systemFont(ofSize: 11)
        subtitle.textColor = .secondaryLabelColor

        let titleBlock = NSStackView(views: [title, subtitle])
        titleBlock.orientation = .vertical
        titleBlock.alignment = .leading
        titleBlock.spacing = 3
        stack.addArrangedSubview(titleBlock)

        stack.setCustomSpacing(18, after: titleBlock)

        // 服务器地址
        style(urlField, placeholder: "http://127.0.0.1:8787", mono: false)
        let urlRow = row([label("服务器地址", width: Self.labelWidth), urlField])
        stack.addArrangedSubview(urlRow)

        // 访问令牌
        style(tokenField, placeholder: "从 qclip token 复制", mono: true)
        let tokenRow = row([label("访问令牌", width: Self.labelWidth), tokenField])
        stack.addArrangedSubview(tokenRow)

        // 测试连接
        testButton.title = "测试连接"
        testButton.bezelStyle = .rounded
        testButton.target = self
        testButton.action = #selector(testConnection)
        resultLabel.font = .systemFont(ofSize: 11)
        resultLabel.textColor = .secondaryLabelColor
        resultLabel.lineBreakMode = .byTruncatingTail
        let testIndent = NSView()
        testIndent.widthAnchor.constraint(equalToConstant: Self.labelWidth).isActive = true
        let testRow = row([testIndent, testButton, resultLabel])
        stack.addArrangedSubview(testRow)
        testRow.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        addSeparator(to: stack)
        stack.setCustomSpacing(18, after: stack.arrangedSubviews.last!)

        // 行为开关
        launchCheckbox.target = self
        launchCheckbox.action = #selector(toggleLaunchAtLogin)
        launchCheckbox.font = .systemFont(ofSize: 12)
        stack.addArrangedSubview(launchCheckbox)

        watchCheckbox.target = self
        watchCheckbox.action = #selector(toggleWatch)
        watchCheckbox.font = .systemFont(ofSize: 12)
        stack.addArrangedSubview(watchCheckbox)

        let watchHint = hint("验证码、卡号、私钥、密码管理器写入的内容会在本地被丢弃，不会上传。")
        let hintIndent = NSView()
        hintIndent.widthAnchor.constraint(equalToConstant: 20).isActive = true
        let hintRow = row([hintIndent, watchHint], spacing: 0)
        stack.addArrangedSubview(hintRow)
        hintRow.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        // 提示缩进到复选框文字下方
        stack.setCustomSpacing(2, after: watchCheckbox)

        stack.setCustomSpacing(16, after: hintRow)
        addSeparator(to: stack)
        stack.setCustomSpacing(16, after: stack.arrangedSubviews.last!)

        // 热键
        recorder.translatesAutoresizingMaskIntoConstraints = false
        recorder.widthAnchor.constraint(equalToConstant: 150).isActive = true
        recorder.heightAnchor.constraint(equalToConstant: 28).isActive = true
        recorder.onCapture = { [weak self] spec in
            AppSettings.onHotkeyChange?(spec)
            self?.resultLabel.stringValue = "热键已改为 \(spec.display)"
            self?.resultLabel.textColor = .secondaryLabelColor
        }
        let hotkeyRow = row([label("全局热键", width: Self.labelWidth), recorder, hint("点一下后按下新组合键")])
        stack.addArrangedSubview(hotkeyRow)
        hotkeyRow.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        // 表单控件宽度：跟随容器
        for view in [urlField, tokenField] {
            view.widthAnchor.constraint(greaterThanOrEqualToConstant: 260).isActive = true
        }
        NSLayoutConstraint.activate([
            urlRow.widthAnchor.constraint(equalTo: stack.widthAnchor),
            tokenRow.widthAnchor.constraint(equalTo: stack.widthAnchor),
        ])
        urlField.setContentHuggingPriority(.defaultLow, for: .horizontal)
        tokenField.setContentHuggingPriority(.defaultLow, for: .horizontal)
    }

    private func style(_ field: NSTextField, placeholder: String, mono: Bool) {
        field.placeholderString = placeholder
        field.font = mono ? .monospacedSystemFont(ofSize: 11.5, weight: .regular) : .systemFont(ofSize: 12)
        field.isBezeled = true
        field.bezelStyle = .roundedBezel
        field.focusRingType = .default
        field.translatesAutoresizingMaskIntoConstraints = false
    }

    // MARK: - 状态

    private func reloadValues() {
        urlField.stringValue = CtxClient.shared.baseURL
        tokenField.stringValue = CtxClient.shared.token

        if #available(macOS 13.0, *) {
            launchCheckbox.state = SMAppService.mainApp.status == .enabled ? .on : .off
        } else {
            launchCheckbox.isEnabled = false
        }
        watchCheckbox.state = ClipboardWatcher.shared.isEnabled ? .on : .off
    }

    func refreshFromStore() {
        reloadValues()
    }

    // MARK: - 动作

    @objc private func save() {
        CtxClient.shared.baseURL = urlField.stringValue
        CtxClient.shared.token = tokenField.stringValue
        window?.close()
        AppSettings.didSave?()
    }

    @objc private func cancelBtn() {
        window?.close()
    }

    @objc private func toggleWatch() {
        let enabled = watchCheckbox.state == .on
        AppSettings.onWatchChange?(enabled)
        resultLabel.stringValue = enabled ? "已开启自动捕获" : "已关闭自动捕获"
        resultLabel.textColor = .secondaryLabelColor
    }

    @objc private func testConnection() {
        let urlText = urlField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        let tokenText = tokenField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)

        guard let base = URL(string: urlText), !tokenText.isEmpty else {
            resultLabel.stringValue = "地址或令牌为空"
            resultLabel.textColor = Theme.coral
            return
        }

        testButton.isEnabled = false
        resultLabel.stringValue = "连接中…"
        resultLabel.textColor = .secondaryLabelColor

        var req = URLRequest(url: base.appendingPathComponent("v1/me"))
        req.setValue("Bearer \(tokenText)", forHTTPHeaderField: "Authorization")
        req.timeoutInterval = 6

        URLSession.shared.dataTask(with: req) { _, response, error in
            DispatchQueue.main.async {
                self.testButton.isEnabled = true
                if let error {
                    self.resultLabel.stringValue = "连不上：\(error.localizedDescription)"
                    self.resultLabel.textColor = Theme.coral
                    return
                }
                guard let http = response as? HTTPURLResponse else {
                    self.resultLabel.stringValue = "无响应"
                    self.resultLabel.textColor = Theme.coral
                    return
                }
                switch http.statusCode {
                case 200:
                    self.resultLabel.stringValue = "连接正常"
                    self.resultLabel.textColor = .systemGreen
                case 401:
                    self.resultLabel.stringValue = "令牌无效"
                    self.resultLabel.textColor = Theme.coral
                default:
                    self.resultLabel.stringValue = "HTTP \(http.statusCode)"
                    self.resultLabel.textColor = Theme.coral
                }
            }
        }.resume()
    }

    @objc private func toggleLaunchAtLogin() {
        guard #available(macOS 13.0, *) else { return }
        let service = SMAppService.mainApp
        do {
            if launchCheckbox.state == .on {
                try service.register()
            } else {
                try service.unregister()
            }
        } catch {
            resultLabel.stringValue = "开机启动失败：\(error.localizedDescription)"
            resultLabel.textColor = Theme.coral
            launchCheckbox.state = launchCheckbox.state == .on ? .off : .on
        }
    }
}

/// 设置窗口的单例入口与跨模块回调。
enum AppSettings {
    static var didSave: (() -> Void)?
    static var onHotkeyChange: ((HotkeySpec) -> Void)?
    static var onWatchChange: ((Bool) -> Void)?

    private static var controller: SettingsWindowController?

    static func open() {
        if controller == nil {
            controller = SettingsWindowController()
        }
        NSApp.activate(ignoringOtherApps: true)
        controller?.showWindow(nil)
        controller?.window?.makeKeyAndOrderFront(nil)
    }

    static func close() {
        controller?.window?.close()
    }

    static func refreshToggles() {
        controller?.refreshFromStore()
    }
}

extension Bundle {
    var appVersion: String {
        (infoDictionary?["CFBundleShortVersionString"] as? String) ?? "0.0.0"
    }
}
