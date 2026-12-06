import Cocoa

final class AppDelegate: NSObject, NSApplicationDelegate {

    private var statusItem: NSStatusItem!
    private var panelController: PanelController!
    private var hotKey: HotKey?
    private var currentSpec = HotkeySpec.load()
    private var hotKeyLabel: NSMenuItem!
    private var watchItem: NSMenuItem!
    private var autoUpdateItem: NSMenuItem?
    private var cacheRefreshTimer: Timer?

    func applicationDidFinishLaunching(_ notification: Notification) {
        FileLog.write("launch bundle=\(Bundle.main.bundlePath) trusted=\(Paster.isTrusted ? 1 : 0)")
        buildMainMenu()
        panelController = PanelController()

        AppSettings.didSave = { [weak self] in
            self?.restartWatcherIfNeeded()
            self?.panelController.show()
            LocalBridge.shared.sync()
            self?.startCacheRefresh()
        }

        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        if let button = statusItem.button {
            let icon = StatusIcon.image()
            icon.accessibilityDescription = "QClip"
            button.image = icon
            button.image?.isTemplate = true
            button.imageScaling = .scaleProportionallyDown
            button.toolTip = "QClip  ·  ⌥⌘V"
        }
        statusItem.menu = buildStatusMenu()

        // 剪贴板监听：把捕获动作接到同一个上传通道上。
        // 图片/文件：客户端加密后走 blob 上传（服务器不接触明文）。
        ClipboardWatcher.shared.onBinaryCapture = { payload, app in
            guard CtxClient.shared.isConfigured else { return }
            switch payload {
            case .image(let data, let mime, let name):
                let kind = mime.hasPrefix("image/") ? "image" : "file"
                EncryptedUpload.upload(data: data, mime: mime, title: name, kind: kind) { result in
                    if case .failure(let error) = result {
                        FileLog.write("binary capture failed: \(error.localizedDescription)")
                    } else {
                        FileLog.write("captured \(kind): \(name) (\(data.count) bytes)")
                    }
                }
            default:
                break
            }
        }

        ClipboardWatcher.shared.onCapture = { [weak self] text, app in
            guard CtxClient.shared.isConfigured else { return }
            CtxClient.shared.capture(text: text, sourceApp: app) { result in
                if case .failure(let error) = result {
                    NSLog("ctx: auto-capture failed: %@", error.localizedDescription)
                }
                _ = self
            }
        }
        restartWatcherIfNeeded()
        LocalBridge.shared.sync()
        startCacheRefresh()

        registerHotkey()

        AppSettings.onHotkeyChange = { [weak self] spec in
            self?.applyHotkey(spec)
        }
        AppSettings.onWatchChange = { enabled in
            ClipboardWatcher.shared.isEnabled = enabled
        }

        // 首次启动的引导：
        //   1. 没配置 → 直接开设置窗口（面板空状态里也有入口，但先给最直接的）；
        //   2. 配置了但没授权 → 打开自检窗口，把"为什么点了没反应"讲清楚。
        if !CtxClient.shared.isConfigured {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { [weak self] in
                self?.panelController.show()
                AppSettings.open()
            }
        } else if !Paster.isTrusted {
            let key = "ctx.diagShownForVersion"
            let version = Bundle.main.appVersion
            if UserDefaults.standard.string(forKey: key) != version {
                UserDefaults.standard.set(version, forKey: key)
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                    Diagnostics.open()
                }
            }
        }

        // 更新检查在后台静默进行；没配置更新源的构建什么也不做。
        Updater.shared.scheduleAutoCheck()

        // 调试开关：启动即打开设置窗口，方便检查布局（约束冲突会打到 stderr）。
        if ProcessInfo.processInfo.environment["CTX_OPEN_SETTINGS"] == "1" {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) {
                AppSettings.open()
            }
        }

        // 调试开关：启动即展开面板，方便在没法按全局热键时验证链路。
        if ProcessInfo.processInfo.environment["CTX_SHOW_ON_LAUNCH"] == "1" {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) { [weak self] in
                self?.panelController.show()
            }
        }
    }

    func applicationSupportsSecureRestorableState(_ app: NSApplication) -> Bool { true }

    func applicationWillTerminate(_ notification: Notification) {
        cacheRefreshTimer?.invalidate()
        LocalBridge.shared.stop()
    }

    /// App 的后台同步：把最近的列表与文本正文补进本地缓存，供 MCP 直接读。
    /// 这只是 App 自己的同步节奏（MCP 工具本身不访问网络）；没配置服务器时不做。
    private func startCacheRefresh() {
        cacheRefreshTimer?.invalidate()
        cacheRefreshTimer = nil
        guard CtxClient.shared.isConfigured else { return }
        CtxClient.shared.recent(limit: 60) { _ in }
        let timer = Timer(timeInterval: 60, repeats: true) { _ in
            guard CtxClient.shared.isConfigured else { return }
            CtxClient.shared.recent(limit: 60) { _ in }
        }
        RunLoop.main.add(timer, forMode: .common)
        cacheRefreshTimer = timer
    }

    private func registerHotkey() {
        hotKey = HotKey(keyCode: currentSpec.keyCode, modifiers: currentSpec.modifiers) { [weak self] in
            self?.panelController.toggle()
        }
        if hotKey == nil {
            FileLog.write("hotkey register failed for \(currentSpec.display)")
            let alert = NSAlert()
            alert.messageText = "热键 \(currentSpec.display) 被占用"
            alert.informativeText = "换一个组合键：设置 → 全局热键。"
            alert.addButton(withTitle: "好")
            alert.runModal()
        }
        hotKeyLabel.title = "显示面板（\(currentSpec.display)）"
    }

    private func applyHotkey(_ spec: HotkeySpec) {
        currentSpec = spec
        spec.save()
        registerHotkey()
    }

    // MARK: - 主菜单

    /// 必须建主菜单，否则两件事会坏：
    ///   1. ⌘Q 不能退出；
    ///   2. 设置窗口里的文本框不能 ⌘V 粘贴令牌（Edit 菜单提供标准快捷键）。
    private func buildMainMenu() {
        let mainMenu = NSMenu()

        let appMenuItem = NSMenuItem()
        let appMenu = NSMenu()
        appMenu.addItem(withTitle: "关于 QClip", action: #selector(showAbout), keyEquivalent: "")
            .target = self
        if UpdateConfig.isConfigured {
            appMenu.addItem(withTitle: "检查更新…", action: #selector(checkForUpdates), keyEquivalent: "")
                .target = self
        }
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: "设置…", action: #selector(showSettings), keyEquivalent: ",")
            .target = self
        appMenu.addItem(withTitle: "连接新设备…", action: #selector(showDeviceLogin), keyEquivalent: "")
            .target = self
        appMenu.addItem(withTitle: "自检与权限…", action: #selector(showDiagnostics), keyEquivalent: "")
            .target = self
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: "退出 QClip", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appMenuItem.submenu = appMenu
        mainMenu.addItem(appMenuItem)

        let editMenuItem = NSMenuItem()
        let editMenu = NSMenu(title: "编辑")
        editMenu.addItem(withTitle: "撤销", action: Selector(("undo:")), keyEquivalent: "z")
        editMenu.addItem(withTitle: "重做", action: Selector(("redo:")), keyEquivalent: "Z")
        editMenu.addItem(.separator())
        editMenu.addItem(withTitle: "剪切", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        editMenu.addItem(withTitle: "复制", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        editMenu.addItem(withTitle: "粘贴", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        editMenu.addItem(withTitle: "全选", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        editMenuItem.submenu = editMenu
        mainMenu.addItem(editMenuItem)

        NSApp.mainMenu = mainMenu
    }

    private func buildStatusMenu() -> NSMenu {
        let menu = NSMenu()

        hotKeyLabel = NSMenuItem(title: "显示面板", action: #selector(showPanel), keyEquivalent: "")
        hotKeyLabel.target = self
        menu.addItem(hotKeyLabel)

        let capture = NSMenuItem(title: "把剪贴板存入 inbox", action: #selector(captureClipboard), keyEquivalent: "")
        capture.target = self
        menu.addItem(capture)

        watchItem = NSMenuItem(title: "自动捕获剪贴板", action: #selector(toggleWatch), keyEquivalent: "")
        watchItem.target = self
        watchItem.state = ClipboardWatcher.shared.isEnabled ? .on : .off
        menu.addItem(watchItem)

        menu.addItem(.separator())

        let settings = NSMenuItem(title: "设置…", action: #selector(showSettings), keyEquivalent: "")
        settings.target = self
        menu.addItem(settings)

        let connect = NSMenuItem(title: "连接新设备…", action: #selector(showDeviceLogin), keyEquivalent: "")
        connect.target = self
        menu.addItem(connect)

        let perm = NSMenuItem(title: "自检与权限…", action: #selector(showDiagnostics), keyEquivalent: "")
        perm.target = self
        menu.addItem(perm)

        if UpdateConfig.isConfigured {
            menu.addItem(.separator())

            let update = NSMenuItem(title: "检查更新…", action: #selector(checkForUpdates), keyEquivalent: "")
            update.target = self
            menu.addItem(update)

            let auto = NSMenuItem(title: "自动检查更新", action: #selector(toggleAutoUpdate), keyEquivalent: "")
            auto.target = self
            auto.state = Updater.shared.autoCheckEnabled ? .on : .off
            menu.addItem(auto)
            autoUpdateItem = auto
        }

        menu.addItem(.separator())

        menu.addItem(withTitle: "退出", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")

        return menu
    }

    // MARK: - 动作

    /// 只有在"已配置 + 用户没关"时才真的监听。
    /// 没配置就监听会不断产生失败请求，日志噪音毫无价值。
    private func restartWatcherIfNeeded() {
        let watcher = ClipboardWatcher.shared
        if watcher.isEnabled && CtxClient.shared.isConfigured {
            watcher.start()
        } else {
            watcher.stop()
        }
    }

    @objc private func toggleWatch() {
        let enabled = !ClipboardWatcher.shared.isEnabled
        ClipboardWatcher.shared.isEnabled = enabled
        watchItem.state = enabled ? .on : .off
        restartWatcherIfNeeded()
        AppSettings.refreshToggles()
    }

    @objc private func showPanel() {
        panelController.show()
    }

    @objc private func showSettings() {
        AppSettings.open()
    }

    @objc private func showAbout() {
        let alert = NSAlert()
        alert.messageText = "QClip"
        alert.informativeText = "版本 \(Bundle.main.appVersion)\n\n一个人和 TA 的 agent 共用的上下文收件箱。\n人写入，agent 只读。"
        alert.addButton(withTitle: "好")
        NSApp.activate(ignoringOtherApps: true)
        alert.runModal()
    }

    @objc private func captureClipboard() {
        guard let text = NSPasteboard.general.string(forType: .string),
              !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            NSSound.beep()
            return
        }
        let source = NSWorkspace.shared.frontmostApplication?.localizedName ?? "Mac"
        CtxClient.shared.capture(text: text, sourceApp: source) { result in
            DispatchQueue.main.async {
                switch result {
                case .success:
                    NSSound(named: "Pop")?.play()
                    self.panelController.show()
                case .failure(let error):
                    self.alert("存入失败", error.localizedDescription)
                }
            }
        }
    }

    @objc private func showDiagnostics() {
        Diagnostics.open()
    }

    @objc private func showDeviceLogin() {
        AppSettings.openDeviceLogin()
    }

    @objc private func checkForUpdates() {
        Updater.shared.check(userInitiated: true)
    }

    @objc private func toggleAutoUpdate() {
        Updater.shared.autoCheckEnabled.toggle()
        autoUpdateItem?.state = Updater.shared.autoCheckEnabled ? .on : .off
    }

    @objc private func openAccessibility() {
        if Paster.isTrusted {
            alert("权限正常", "已经可以模拟 ⌘V，直接在任意 App 里粘贴。")
            return
        }
        Paster.requestTrust()
        alert(
            "需要辅助功能权限",
            "系统设置 → 隐私与安全性 → 辅助功能，勾选 QClip。\n\n不授权也能用：面板照常弹出、内容照常进剪贴板，只是不会自动按 ⌘V——你手动按一下即可。"
        )
    }

    private func alert(_ title: String, _ body: String) {
        let a = NSAlert()
        a.messageText = title
        a.informativeText = body
        a.addButton(withTitle: "好")
        NSApp.activate(ignoringOtherApps: true)
        a.runModal()
    }
}
