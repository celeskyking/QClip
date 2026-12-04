import Cocoa

/// 自检窗口。
///
/// 存在的理由：辅助功能权限和图标这类问题，用户只能看到"没效果"，
/// 拿不到任何可判断的信息。这里把结论直接摆出来：
///   - 我是从 .app 启动的，还是直接跑了二进制（后者图标和权限都会异常）；
///   - 系统到底认不认我有辅助功能权限；
///   - 发一条 ⌘V 能不能真的落到输入框里。
final class DiagnosticsWindowController: NSWindowController, NSWindowDelegate, NSTextFieldDelegate {

    private let pathLabel = NSTextField(labelWithString: "")
    private let launchLabel = NSTextField(labelWithString: "")
    private let axLabel = NSTextField(labelWithString: "")
    private let testField = NSTextField()
    private let pasteResult = NSTextField(labelWithString: "")

    init() {
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 520, height: 400),
            styleMask: [.titled, .closable],
            backing: .buffered,
            defer: false
        )
        window.title = "QClip 自检"
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self
        buildUI()
        refresh()
        window.center()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    // MARK: - UI

    private func buildUI() {
        guard let content = window?.contentView else { return }

        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 14
        stack.translatesAutoresizingMaskIntoConstraints = false
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 22),
            stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 24),
            stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -24),
        ])

        // 1. 运行环境
        stack.addArrangedSubview(sectionTitle("运行环境"))
        stack.addArrangedSubview(labeled("启动方式", launchLabel))
        let pathRow = labeled("程序位置", pathLabel)
        stack.addArrangedSubview(pathRow)
        pathLabel.lineBreakMode = .byTruncatingMiddle
        pathLabel.font = .monospacedSystemFont(ofSize: 10.5, weight: .regular)
        pathLabel.textColor = .secondaryLabelColor

        stack.addArrangedSubview(separator())

        // 2. 辅助功能
        let axTitle = sectionTitle("辅助功能权限")
        stack.addArrangedSubview(axTitle)

        let axRow = row([labeled("当前状态", axLabel), NSView(), restartButton(), refreshButton(), grantButton()])
        stack.addArrangedSubview(axRow)
        axRow.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        let hint = wrapping("""
        授权路径：系统设置 → 隐私与安全性 → 辅助功能 → 勾选 QClip。
        注意：如果你重新编译过 App，签名会变，macOS 会把旧授权作废——需要先点「−」移除旧条目再重新勾选。
        """)
        stack.addArrangedSubview(hint)
        hint.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        let logRow = labeled("日志文件", { let l = NSTextField(labelWithString: FileLog.path)
            l.font = .monospacedSystemFont(ofSize: 10.5, weight: .regular)
            l.textColor = .secondaryLabelColor
            l.isSelectable = true
            return l }())
        stack.addArrangedSubview(logRow)

        stack.addArrangedSubview(separator())

        // 3. 粘贴自检
        stack.addArrangedSubview(sectionTitle("粘贴自检"))
        let testRow = row([pasteTestButton(), testField])
        stack.addArrangedSubview(testRow)
        testRow.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true

        testField.placeholderString = "点左边的按钮，这里应该出现一行测试文字"
        testField.font = .monospacedSystemFont(ofSize: 11, weight: .regular)
        testField.isEditable = false
        testField.isBezeled = true
        testField.bezelStyle = .roundedBezel
        testField.setContentHuggingPriority(.defaultLow, for: .horizontal)

        stack.addArrangedSubview(pasteResult)
        let selfTestHint = wrapping("原理：把测试文字放进剪贴板，然后真的发一次 ⌘V 到这个输入框。\n收到 = 权限和事件模拟都正常；没收到 = 权限没生效。")
        stack.addArrangedSubview(selfTestHint)
        selfTestHint.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
    }

    private func sectionTitle(_ text: String) -> NSTextField {
        let l = NSTextField(labelWithString: text)
        l.font = .systemFont(ofSize: 12, weight: .semibold)
        return l
    }

    private func labeled(_ title: String, _ value: NSTextField) -> NSStackView {
        let key = NSTextField(labelWithString: title)
        key.font = .systemFont(ofSize: 11.5)
        key.textColor = .secondaryLabelColor
        key.widthAnchor.constraint(equalToConstant: 64).isActive = true
        key.alignment = .right
        value.font = value.font ?? .systemFont(ofSize: 11.5)
        return row([key, value])
    }

    private func row(_ views: [NSView], spacing: CGFloat = 8) -> NSStackView {
        let stack = NSStackView(views: views)
        stack.orientation = .horizontal
        stack.alignment = .centerY
        stack.spacing = spacing
        return stack
    }

    private func wrapping(_ text: String) -> NSTextField {
        let l = NSTextField(wrappingLabelWithString: text)
        l.font = .systemFont(ofSize: 10.5)
        l.textColor = .tertiaryLabelColor
        l.maximumNumberOfLines = 0
        return l
    }

    private func separator() -> NSBox {
        let box = NSBox()
        box.boxType = .separator
        box.translatesAutoresizingMaskIntoConstraints = false
        box.heightAnchor.constraint(equalToConstant: 1).isActive = true
        box.widthAnchor.constraint(equalToConstant: 472).isActive = true
        return box
    }

    private var refreshButtonRef: NSButton?
    private func refreshButton() -> NSButton {
        let b = NSButton(title: "重新检查", target: self, action: #selector(refreshAction))
        b.bezelStyle = .rounded
        b.controlSize = .small
        refreshButtonRef = b
        return b
    }

    /// 授权之后必须重启进程，AX 的信任结果才会重新读。
    /// 这是这类工具的标准动作，直接做成按钮省得用户去菜单里找退出。
    private func restartButton() -> NSButton {
        let b = NSButton(title: "重启 App", target: self, action: #selector(restartApp))
        b.bezelStyle = .rounded
        b.controlSize = .small
        return b
    }

    private func grantButton() -> NSButton {
        let b = NSButton(title: "打开系统设置", target: self, action: #selector(openSystemSettings))
        b.bezelStyle = .rounded
        b.controlSize = .small
        return b
    }

    private func pasteTestButton() -> NSButton {
        let b = NSButton(title: "运行自检", target: self, action: #selector(runPasteTest))
        b.bezelStyle = .rounded
        b.controlSize = .small
        return b
    }

    // MARK: - 状态

    func refresh() {
        pathLabel.stringValue = Bundle.main.bundlePath

        let isBundle = Bundle.main.bundleURL.pathExtension == "app"
        if isBundle {
            launchLabel.stringValue = "通过 .app 启动（正常）"
            launchLabel.textColor = .systemGreen
        } else {
            launchLabel.stringValue = "直接运行了二进制（图标与权限都会异常）"
            launchLabel.textColor = Theme.coral
        }

        updateAXStatus()
    }

    private func updateAXStatus() {
        if Paster.isTrusted {
            axLabel.stringValue = "已授权"
            axLabel.textColor = .systemGreen
        } else {
            axLabel.stringValue = "未授权"
            axLabel.textColor = Theme.coral
        }
    }

    // MARK: - 动作

    @objc private func refreshAction() {
        updateAXStatus()
        pasteResult.stringValue = ""
    }

    @objc private func restartApp() {
        FileLog.write("restart requested")
        let url = Bundle.main.bundleURL
        NSWorkspace.shared.openApplication(at: url, configuration: .init()) { _, _ in
            DispatchQueue.main.async { NSApp.terminate(nil) }
        }
    }

    @objc private func openSystemSettings() {
        // 直接跳到"隐私与安全性 → 辅助功能"这一页。
        let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")!
        NSWorkspace.shared.open(url)
    }

    @objc private func runPasteTest() {
        guard Paster.isTrusted else {
            updateAXStatus()
            pasteResult.stringValue = "未授权：先在上面的路径里勾选本 App，再回来点「重新检查」。"
            pasteResult.textColor = Theme.coral
            return
        }

        let expected = "ctx-paste-test-" + UUID().uuidString.prefix(4)
        testField.stringValue = ""
        window?.makeFirstResponder(testField)
        Paster.copyText(expected)

        DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) {
            let sent = Paster.paste()
            guard sent else {
                self.pasteResult.stringValue = "失败：⌘V 没有发出去（权限状态可能刚被撤销）"
                self.pasteResult.textColor = Theme.coral
                return
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                if self.testField.stringValue == expected {
                    self.pasteResult.stringValue = "通过：⌘V 已送达，自动粘贴可用。"
                    self.pasteResult.textColor = .systemGreen
                } else {
                    self.pasteResult.stringValue = "失败：权限显示已授权，但按键没有落到输入框。通常是授权绑定的是旧版本，移除后重新勾选。"
                    self.pasteResult.textColor = Theme.coral
                }
            }
        }
    }
}

/// 自检窗口的单例入口。
enum Diagnostics {
    private static var controller: DiagnosticsWindowController?

    static func open() {
        if controller == nil {
            controller = DiagnosticsWindowController()
        }
        controller?.refresh()
        NSApp.activate(ignoringOtherApps: true)
        controller?.showWindow(nil)
        controller?.window?.makeKeyAndOrderFront(nil)
    }
}
