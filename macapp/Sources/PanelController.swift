import Cocoa

/// 唤起面板 → 选一条 → 粘进刚才那个 App。
///
/// 产品化体现在这些地方：分组、状态提示、失败可重试、键盘可达、
/// 点击外部自动收起、选中行滚动到可见区。
final class PanelController: NSObject, NSTextFieldDelegate, NSWindowDelegate {

    private let panel: Panel
    private let searchField = NSTextField()
    private let magnifier = NSImageView()
    private let countLabel = NSTextField(labelWithString: "")
    private let scrollView = NSScrollView()
    private let listView = ListView()
    private let hintLabel = NSTextField(labelWithString: "")
    private let statusDot = NSView()
    private let statusLabel = NSTextField(labelWithString: "")
    private let undoButton = NSButton()
    private let headerSeparator = NSBox()
    private let footerSeparator = NSBox()

    private var stateView: StateView?
    private var previewView: PreviewView?
    private var lastDeleted: Item?
    private var previousApp: NSRunningApplication?
    /// 上一次"非自己"的前台 App。从菜单栏点开面板时，前台可能已经是本 App，
    /// 直接取 frontmostApplication 会把 ⌘V 发给自己。
    private var lastTargetApp: NSRunningApplication?
    private var pendingNotice: String?
    private var searchWork: DispatchWorkItem?
    private var toastWork: DispatchWorkItem?
    private var undoWork: DispatchWorkItem?
    private var suppressResign = false

    private var allItems: [Item] = []
    private var isSearching = false

    override init() {
        panel = Panel(
            contentRect: NSRect(x: 0, y: 0, width: Theme.panelWidth, height: Theme.panelHeight),
            styleMask: [.borderless],
            backing: .buffered,
            defer: false
        )
        super.init()
        buildUI()
        panel.delegate = self
        panel.keyHandler = { [weak self] event in
            self?.handleShortcut(event) ?? false
        }
    }

    var isVisible: Bool { panel.isVisible }

    // MARK: - 生命周期

    func toggle() {
        isVisible ? hide() : show()
    }

    func show() {
        previousApp = captureTargetApp()
        searchField.stringValue = ""
        closePreview()
        listView.selectFirst()
        position()
        panel.alphaValue = 0
        panel.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        panel.makeFirstResponder(searchField)

        NSAnimationContext.runAnimationGroup { ctx in
            ctx.duration = 0.12
            panel.animator().alphaValue = 1
        }

        refreshTrustHint()
        if let notice = pendingNotice {
            pendingNotice = nil
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) { [weak self] in
                self?.showToast(notice, isError: true)
            }
        }

        reload()
    }

    func hide() {
        closePreview()
        panel.orderOut(nil)
        clearToast()
        clearUndo()
    }

    func windowDidResignKey(_ notification: Notification) {
        guard !suppressResign else { return }
        hide()
    }

    private func captureTargetApp() -> NSRunningApplication? {
        let me = ProcessInfo.processInfo.processIdentifier
        if let app = NSWorkspace.shared.frontmostApplication, app.processIdentifier != me {
            lastTargetApp = app
        }
        return lastTargetApp
    }

    /// 底部常驻一行"是否具备自动粘贴能力"。
    /// 这类状态必须可见，否则用户只会觉得"点了没反应"。
    private func refreshTrustHint() {
        updateHints()
    }

    private func position() {
        let mouse = NSEvent.mouseLocation
        let screen = NSScreen.screens.first { NSMouseInRect(mouse, $0.frame, false) } ?? NSScreen.main
        guard let frame = screen?.frame else { return }
        let x = frame.midX - Theme.panelWidth / 2
        let topY = frame.maxY - frame.height * 0.22
        panel.setFrameOrigin(NSPoint(x: x, y: max(frame.minY, topY - Theme.panelHeight)))
    }

    // MARK: - UI

    private func buildUI() {
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        panel.level = .floating
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.animationBehavior = .none

        let container = NSView(frame: NSRect(x: 0, y: 0, width: Theme.panelWidth, height: Theme.panelHeight))
        panel.contentView = container

        let surface = SurfaceView(frame: container.bounds)
        surface.autoresizingMask = [.width, .height]
        surface.wantsLayer = true
        surface.layer?.cornerRadius = Theme.panelRadius
        surface.layer?.masksToBounds = true
        container.addSubview(surface)

        // 头部
        let searchBackground = SearchFieldBackground(frame: NSRect(
            x: 12, y: Theme.panelHeight - 47,
            width: Theme.panelWidth - 12 - 92, height: 32
        ))
        container.addSubview(searchBackground)

        magnifier.image = NSImage(systemSymbolName: "magnifyingglass", accessibilityDescription: nil)?
            .withSymbolConfiguration(.init(pointSize: 13, weight: .medium))
        magnifier.contentTintColor = .tertiaryLabelColor
        magnifier.frame = NSRect(x: 28, y: Theme.panelHeight - 39, width: 16, height: 16)
        container.addSubview(magnifier)

        searchField.frame = NSRect(x: 52, y: Theme.panelHeight - 43,
                                   width: Theme.panelWidth - 156, height: 24)
        searchField.placeholderString = "搜索标题、来源"
        searchField.font = Theme.searchFont
        searchField.isBordered = false
        searchField.drawsBackground = false
        searchField.focusRingType = .none
        searchField.delegate = self
        container.addSubview(searchField)

        countLabel.frame = NSRect(x: Theme.panelWidth - 72, y: Theme.panelHeight - 35, width: 56, height: 16)
        countLabel.font = Theme.hintFont
        countLabel.textColor = .tertiaryLabelColor
        countLabel.alignment = .right
        container.addSubview(countLabel)

        headerSeparator.boxType = .separator
        headerSeparator.frame = NSRect(x: 0, y: Theme.panelHeight - Theme.headerHeight,
                                       width: Theme.panelWidth, height: 1)
        container.addSubview(headerSeparator)

        // 列表
        scrollView.frame = NSRect(x: 0, y: Theme.footerHeight,
                                  width: Theme.panelWidth,
                                  height: Theme.panelHeight - Theme.headerHeight - Theme.footerHeight)
        scrollView.drawsBackground = false
        scrollView.hasVerticalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.scrollerStyle = .overlay
        scrollView.documentView = listView
        listView.onActivate = { [weak self] item in
            self?.activate(item, paste: true)
        }
        listView.onDelete = { [weak self] item in
            self?.delete(item)
        }
        container.addSubview(scrollView)

        // 底部
        footerSeparator.boxType = .separator
        footerSeparator.frame = NSRect(x: 0, y: Theme.footerHeight, width: Theme.panelWidth, height: 1)
        container.addSubview(footerSeparator)

        hintLabel.frame = NSRect(x: 16, y: 13, width: Theme.panelWidth - 180, height: 14)
        hintLabel.font = Theme.hintFont
        hintLabel.textColor = .tertiaryLabelColor
        container.addSubview(hintLabel)

        undoButton.attributedTitle = NSAttributedString(
            string: "撤销 ↩",
            attributes: [
                .foregroundColor: Theme.accent,
                .font: NSFont.systemFont(ofSize: 11, weight: .semibold),
            ]
        )
        undoButton.isBordered = false
        undoButton.alignment = .right
        undoButton.focusRingType = .none
        undoButton.target = self
        undoButton.action = #selector(undoTapped)
        undoButton.toolTip = "撤销刚才的删除（⌘Z）"
        undoButton.setAccessibilityLabel("撤销删除")
        undoButton.frame = NSRect(x: Theme.panelWidth - 154, y: 11, width: 54, height: 20)
        undoButton.isHidden = true
        container.addSubview(undoButton)

        statusDot.wantsLayer = true
        statusDot.layer?.cornerRadius = 3
        statusDot.frame = NSRect(x: Theme.panelWidth - 92, y: 18, width: 6, height: 6)
        container.addSubview(statusDot)

        statusLabel.frame = NSRect(x: Theme.panelWidth - 82, y: 12, width: 68, height: 14)
        statusLabel.font = Theme.hintFont
        statusLabel.textColor = .tertiaryLabelColor
        statusLabel.alignment = .right
        container.addSubview(statusLabel)

        updateHints()
        setStatus(.idle)
    }

    private func updateHints() {
        let base = "↑↓ 选择   ↩ 粘贴   → 预览   ⌘C 复制   ⌘P 保留   ⌘Z 撤销"
        if Paster.isTrusted {
            hintLabel.stringValue = base
            hintLabel.textColor = .tertiaryLabelColor
        } else {
            hintLabel.stringValue = base + " · 未授权粘贴"
            hintLabel.textColor = Theme.coral
        }
    }

    // MARK: - 删除与撤销

    @objc private func undoTapped() {
        undoDelete()
    }

    /// 删除后给一个 6 秒的"撤销"窗口；过期就清掉 lastDeleted，
    /// 避免面板关掉很久以后再按 ⌘Z 还能复活一条旧数据。
    private func showUndo() {
        undoWork?.cancel()
        undoButton.isHidden = false
        let work = DispatchWorkItem { [weak self] in
            self?.clearUndo()
        }
        undoWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 6.0, execute: work)
    }

    private func clearUndo() {
        undoWork?.cancel()
        undoButton.isHidden = true
        lastDeleted = nil
    }

    // MARK: - 状态

    private enum ConnState {
        case idle, loading, ok, error
    }

    private func setStatus(_ state: ConnState, text: String? = nil) {
        switch state {
        case .idle:
            statusDot.layer?.backgroundColor = NSColor.tertiaryLabelColor.cgColor
            statusLabel.stringValue = ""
        case .loading:
            statusDot.layer?.backgroundColor = NSColor.systemYellow.cgColor
            statusLabel.stringValue = "读取中"
        case .ok:
            statusDot.layer?.backgroundColor = NSColor.systemGreen.cgColor
            statusLabel.stringValue = text ?? "已连接"
        case .error:
            statusDot.layer?.backgroundColor = Theme.coral.cgColor
            statusLabel.stringValue = text ?? "连接失败"
        }
    }

    private func showToast(_ text: String, isError: Bool = false) {
        toastWork?.cancel()
        statusDot.layer?.backgroundColor = (isError ? Theme.coral : NSColor.systemGreen).cgColor
        statusLabel.stringValue = text

        let work = DispatchWorkItem { [weak self] in
            self?.setStatus(.ok)
        }
        toastWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 2.0, execute: work)
    }

    private func clearToast() {
        toastWork?.cancel()
    }

    // MARK: - 数据

    private func reload() {
        guard CtxClient.shared.isConfigured else {
            allItems = []
            showState(
                mood: .sleepy,
                title: "还没连接服务器",
                subtitle: "填上地址和令牌就能开始用。\n令牌用 `qclip token` 生成。",
                actionTitle: "打开设置"
            ) { [weak self] in
                self?.suppressResign = true
                AppSettings.open()
                self?.suppressResign = false
            }
            setStatus(.idle)
            return
        }

        setStatus(.loading)
        showList()
        CtxClient.shared.recent(limit: 60) { [weak self] result in
            DispatchQueue.main.async {
                guard let self else { return }
                switch result {
                case .success(let items):
                    self.allItems = items
                    self.apply(items)
                    self.setStatus(.ok, text: items.isEmpty ? "空" : "已连接")
                case .failure(let error):
                    self.showState(
                        mood: .worried,
                        title: "连不上服务器",
                        subtitle: error.localizedDescription,
                        actionTitle: "重试"
                    ) { [weak self] in self?.reload() }
                    self.setStatus(.error)
                }
            }
        }
    }

    private func apply(_ items: [Item]) {
        if items.isEmpty {
            showState(
                mood: .happy,
                title: "口袋还是空的",
                subtitle: "手机分享、或菜单栏「把剪贴板存入 inbox」，Q 宝会替你收好。"
            )
            countLabel.stringValue = ""
            return
        }
        let selectedID = listView.currentItem()?.id
        hideState()
        listView.update(items: items)
        if let selectedID, items.contains(where: { $0.id == selectedID }) {
            listView.select(id: selectedID)
        } else {
            listView.selectFirst()
        }
        countLabel.stringValue = isSearching ? "\(items.count) 条" : ""
        scrollToSelection()
    }

    private func showState(symbol: String = "", mood: MascotMood? = nil,
                           title: String, subtitle: String,
                           actionTitle: String? = nil, action: (() -> Void)? = nil) {
        stateView?.removeFromSuperview()
        listView.update(items: [])

        let view = StateView(symbol: symbol, mood: mood, title: title, subtitle: subtitle,
                             actionTitle: actionTitle, action: action)
        view.frame = scrollView.frame
        panel.contentView?.addSubview(view)
        stateView = view
    }

    private func hideState() {
        stateView?.removeFromSuperview()
        stateView = nil
    }

    private func showList() {
        hideState()
    }

    // MARK: - 搜索

    func controlTextDidChange(_ obj: Notification) {
        searchWork?.cancel()
        let query = searchField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)

        if query.isEmpty {
            isSearching = false
            apply(allItems)
            return
        }

        // 本地先过滤，保证"打字就有反应"；同时 220ms 后向服务端查一次，
        // 覆盖本地缓存之外的条目。两组结果按 id 去重合并。
        let local = allItems.filter {
            $0.title.lowercased().contains(query.lowercased())
                || ($0.sourceApp ?? "").lowercased().contains(query.lowercased())
        }
        isSearching = true
        apply(local)

        let work = DispatchWorkItem { [weak self] in
            CtxClient.shared.search(query: query) { result in
                DispatchQueue.main.async {
                    guard let self, case .success(let remote) = result else { return }
                    var merged = local
                    let existing = Set(local.map(\.id))
                    for item in remote where !existing.contains(item.id) {
                        merged.append(item)
                    }
                    self.apply(merged)
                }
            }
        }
        searchWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.22, execute: work)
    }

    // MARK: - 键盘

    func control(_ control: NSControl, textView: NSTextView, doCommandBy commandSelector: Selector) -> Bool {
        switch commandSelector {
        case #selector(NSResponder.moveUp(_:)):
            listView.move(by: -1)
            scrollToSelection()
            return true
        case #selector(NSResponder.moveDown(_:)):
            listView.move(by: 1)
            scrollToSelection()
            return true
        case #selector(NSResponder.insertNewline(_:)):
            if let item = listView.currentItem() { activate(item, paste: true) }
            return true
        case #selector(NSResponder.moveRight(_:)):
            openPreview()
            return true
        case #selector(NSResponder.moveLeft(_:)):
            closePreview()
            return true
        case #selector(NSResponder.cancelOperation(_:)):
            // 预览态下 esc 先退回列表，再按一次才关闭面板——和 Finder 一致。
            if previewView != nil {
                closePreview()
            } else {
                hide()
            }
            return true
        // 注意：这里刻意不接管 deleteBackward。退格只属于搜索框，
        // 删除内容必须点行尾的垃圾桶，避免"想删一个字，结果删了一条剪切板"。
        default:
            return false
        }
    }

    private func handleShortcut(_ event: NSEvent) -> Bool {
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        guard flags.contains(.command), let chars = event.charactersIgnoringModifiers?.lowercased() else {
            return false
        }
        switch chars {
        case "c":
            if let item = listView.currentItem() { activate(item, paste: false) }
            return true
        case "p":
            if let item = listView.currentItem() { promote(item) }
            return true
        case "r":
            reload()
            return true
        case "z":
            undoDelete()
            return true
        case ",":
            AppSettings.open()
            return true
        default:
            return false
        }
    }

    private func scrollToSelection() {
        guard let rect = listView.rectForSelection() else { return }
        let visible = scrollView.contentView.bounds
        if rect.minY < visible.minY {
            scrollView.contentView.scroll(to: NSPoint(x: 0, y: rect.minY - 48))
        } else if rect.maxY > visible.maxY {
            scrollView.contentView.scroll(to: NSPoint(x: 0, y: rect.maxY - visible.height + 8))
        }
        scrollView.reflectScrolledClipView(scrollView.contentView)
    }

    // MARK: - 动作

    private func activate(_ item: Item, paste: Bool) {
        let target = previousApp
        let canPaste = Paster.isTrusted
        // 这条日志是为了能在"点了没反应"时区分是没点到、没权限，还是粘贴发错了地方。
        FileLog.write("activate item=\(item.id) kind=\(item.kind) paste=\(paste ? 1 : 0) trusted=\(canPaste ? 1 : 0) target=\(target?.localizedName ?? "nil")")
        hide()

        CtxClient.shared.content(id: item.id) { result in
            DispatchQueue.main.async {
                switch result {
                case .success(let data):
                    if item.kind == "file" || item.kind == "image" {
                        guard let url = Paster.writeTempFile(name: item.title, mime: "", data: data) else {
                            NSSound.beep()
                            return
                        }
                        Paster.copyFile(url)
                    } else {
                        Paster.copyText(String(decoding: data, as: UTF8.self))
                    }

                    guard paste else { return }

                    FileLog.write("copied \(data.count) bytes")

                    // 没有辅助功能权限时，"静默不粘贴"是最糟的反馈：
                    // 用户点了一下，面板关了，什么也没发生。这里明确告诉他发生了什么。
                    guard canPaste else {
                        NSSound.beep()
                        self.pendingNotice = "已复制到剪贴板 · 未自动粘贴（缺少辅助功能权限，点菜单栏「辅助功能权限…」）"
                        self.askForAccessibilityOnce()
                        return
                    }

                    // 先激活目标 App，等焦点回去再发 Cmd+V。
                    // 120ms 不是玄学：App 激活是异步的，太早发键会打到面板自己身上。
                    target?.activate(options: [.activateIgnoringOtherApps])
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) {
                        let sent = Paster.paste()
                        FileLog.write("paste posted=\(sent ? 1 : 0)")
                        if !sent {
                            self.pendingNotice = "没有发出 ⌘V：辅助功能权限可能被重置了"
                        }
                    }

                case .failure(let error):
                    self.showToast("读取失败", isError: true)
                    self.show()
                    NSLog("ctx: content fetch failed: %@", error.localizedDescription)
                }
            }
        }
    }

    /// 第一次因为缺权限而没粘贴时，弹一次说明；之后只靠底部提示，不再打扰。
    private func askForAccessibilityOnce() {
        let key = "ctx.askedAccessibility"
        guard !UserDefaults.standard.bool(forKey: key) else { return }
        UserDefaults.standard.set(true, forKey: key)

        let alert = NSAlert()
        alert.messageText = "内容已复制，但需要授权才能自动粘贴"
        alert.informativeText = "系统设置 → 隐私与安全性 → 辅助功能，勾选 QClip。\n\n授权之前：内容会照常进剪贴板，你手动按 ⌘V 即可。"
        alert.addButton(withTitle: "去授权")
        alert.addButton(withTitle: "稍后")
        NSApp.activate(ignoringOtherApps: true)
        if alert.runModal() == .alertFirstButtonReturn {
            Paster.requestTrust()
        }
    }

    private func openPreview() {
        guard previewView == nil, let item = listView.currentItem() else { return }

        CtxClient.shared.content(id: item.id) { result in
            DispatchQueue.main.async {
                switch result {
                case .success(let data):
                    let view = PreviewView(item: item, content: data) { [weak self] in
                        self?.closePreview()
                    }
                    view.frame = self.scrollView.frame
                    self.panel.contentView?.addSubview(view)
                    self.previewView = view

                case .failure(let error):
                    self.showToast(error.localizedDescription, isError: true)
                }
            }
        }
    }

    private func closePreview() {
        previewView?.removeFromSuperview()
        previewView = nil
        panel.makeFirstResponder(searchField)
    }

    private func undoDelete() {
        guard let item = lastDeleted else {
            showToast("没有可撤销的删除", isError: true)
            return
        }
        CtxClient.shared.restore(id: item.id) { result in
            DispatchQueue.main.async {
                switch result {
                case .success:
                    LocalCache.shared.updateState(id: item.id, state: "transient")
                    self.clearUndo()
                    self.showToast("已恢复")
                    self.reload()
                case .failure(let error):
                    self.showToast(error.localizedDescription, isError: true)
                }
            }
        }
    }

    private func promote(_ item: Item) {
        CtxClient.shared.promote(id: item.id) { result in
            DispatchQueue.main.async {
                switch result {
                case .success:
                    LocalCache.shared.updateState(id: item.id, state: "promoted")
                    self.showToast("已保留，不再过期")
                    self.reload()
                case .failure(let error):
                    self.showToast(error.localizedDescription, isError: true)
                }
            }
        }
    }

    private func delete(_ item: Item) {
        CtxClient.shared.remove(id: item.id) { result in
            DispatchQueue.main.async {
                switch result {
                case .success:
                    LocalCache.shared.remove(id: item.id)
                    self.lastDeleted = item
                    self.allItems.removeAll { $0.id == item.id }
                    self.showToast("已删除")
                    self.showUndo()
                    if self.isSearching {
                        // 搜索态下删完继续用同一关键词查，避免把远端结果整页刷掉。
                        self.controlTextDidChange(Notification(
                            name: NSControl.textDidChangeNotification,
                            object: self.searchField
                        ))
                    } else {
                        self.apply(self.allItems)
                    }
                case .failure(let error):
                    self.showToast(error.localizedDescription, isError: true)
                }
            }
        }
    }
}
