import Cocoa

/// 列表容器。
///
/// 没有用 NSTableView：这里的分组头 + 固定行高 + 单选，用普通视图手排更直接，
/// 也省掉 dataSource/delegate 那一层，行内布局可以完全自定义。
/// isFlipped = true，让"第一行在顶部"这件事符合直觉，滚动位置也对。
final class ListView: NSView {

    enum Entry {
        case section(String)
        case item(Item)
    }

    private(set) var entries: [Entry] = []
    private var rows: [RowView] = []
    /// entries 里属于 item 的下标，按显示顺序。
    private(set) var itemEntryIndices: [Int] = []

    var onActivate: ((Item) -> Void)?
    /// 行尾垃圾桶。删除必须是一次明确的点击，而不是键盘上的退格。
    var onDelete: ((Item) -> Void)?

    private var selectedItemIndex = 0

    override var isFlipped: Bool { true }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    // MARK: - 数据

    func update(items: [Item]) {
        entries = ListView.group(items)
        rebuild()
    }

    /// 按"今天 / 昨天 / 本周 / 更早"分组，保持服务端返回的时间顺序。
    static func group(_ items: [Item]) -> [Entry] {
        var out: [Entry] = []
        var currentSection: String?
        for item in items {
            let section = item.sectionTitle
            if section != currentSection {
                out.append(.section(section))
                currentSection = section
            }
            out.append(.item(item))
        }
        return out
    }

    private func rebuild() {
        subviews.forEach { $0.removeFromSuperview() }
        rows = []
        itemEntryIndices = []

        let width = bounds.width > 0 ? bounds.width : Theme.panelWidth
        var y: CGFloat = 6
        var itemIndex = 0

        for (entryIndex, entry) in entries.enumerated() {
            switch entry {
            case .section(let title):
                let header = SectionHeaderView(title: title)
                header.frame = NSRect(x: Theme.contentInset + 4, y: y,
                                      width: width - Theme.contentInset * 2, height: Theme.sectionHeight)
                addSubview(header)
                y += Theme.sectionHeight

            case .item(let item):
                itemEntryIndices.append(entryIndex)
                let row = RowView(item: item)
                row.frame = NSRect(x: Theme.contentInset, y: y,
                                   width: width - Theme.contentInset * 2, height: Theme.rowHeight)
                row.isSelected = itemIndex == selectedItemIndex
                row.onActivate = { [weak self] in
                    self?.selectedItemIndex = itemIndex
                    self?.updateSelection()
                    self?.onActivate?(item)
                }
                row.onDelete = { [weak self] in
                    self?.onDelete?(item)
                }
                addSubview(row)
                rows.append(row)
                y += Theme.rowHeight
                itemIndex += 1
            }
        }

        frame.size = NSSize(width: width, height: max(y + 8, 1))
        updateSelection()
    }

    // MARK: - 选中

    var itemCount: Int { rows.count }

    func currentItem() -> Item? {
        guard rows.indices.contains(selectedItemIndex) else { return nil }
        return rows[selectedItemIndex].item
    }

    func move(by delta: Int) {
        guard !rows.isEmpty else { return }
        selectedItemIndex = max(0, min(rows.count - 1, selectedItemIndex + delta))
        updateSelection()
    }

    func selectFirst() {
        selectedItemIndex = 0
        updateSelection()
    }

    /// 尽量在列表刷新后保留用户当前选中的条目，而不是每次跳回第一条。
    func select(id: String) {
        guard let index = rows.firstIndex(where: { $0.item.id == id }) else { return }
        selectedItemIndex = index
        updateSelection()
    }

    private func updateSelection() {
        for (index, row) in rows.enumerated() {
            row.isSelected = index == selectedItemIndex
        }
    }

    /// 供 PanelController 计算滚动目标。
    func rectForSelection() -> NSRect? {
        guard rows.indices.contains(selectedItemIndex) else { return nil }
        return rows[selectedItemIndex].frame
    }

    func row(at index: Int) -> RowView? {
        rows.indices.contains(index) ? rows[index] : nil
    }
}

// MARK: - 行

final class RowView: NSView {

    let item: Item
    var onActivate: (() -> Void)?
    var onDelete: (() -> Void)?

    private let background = NSView()
    private let selectionBar = NSView()
    private let tile = NSView()
    private let icon = NSImageView()
    private let titleLabel = NSTextField(labelWithString: "")
    private let subtitleLabel = NSTextField(labelWithString: "")
    private let timeLabel = NSTextField(labelWithString: "")
    private let pinIcon = NSImageView()
    private let enterHint = NSTextField(labelWithString: "↩")
    private let deleteButton = NSButton()

    private var hovered = false { didSet { restyle() } }

    var isSelected = false {
        didSet { restyle() }
    }

    init(item: Item) {
        self.item = item
        super.init(frame: .zero)
        wantsLayer = true
        build()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    private func build() {
        background.wantsLayer = true
        background.layer?.cornerRadius = Theme.rowRadius
        background.layer?.borderWidth = 1
        addSubview(background)

        selectionBar.wantsLayer = true
        selectionBar.layer?.cornerRadius = 2
        selectionBar.layer?.backgroundColor = Theme.accent.cgColor
        selectionBar.isHidden = true
        addSubview(selectionBar)

        let tint = Theme.tint(for: item.kind)
        tile.wantsLayer = true
        tile.layer?.cornerRadius = Theme.iconTileRadius
        tile.layer?.backgroundColor = tint.withAlphaComponent(0.15).cgColor
        addSubview(tile)

        let config = NSImage.SymbolConfiguration(pointSize: 14, weight: .medium)
        icon.image = NSImage(systemSymbolName: Theme.symbol(for: item.kind), accessibilityDescription: item.kind)?
            .withSymbolConfiguration(config)
        icon.contentTintColor = tint
        icon.imageScaling = .scaleProportionallyUpOrDown
        addSubview(icon)

        titleLabel.stringValue = item.title.isEmpty ? item.id : item.title
        titleLabel.font = Theme.titleFont
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.textColor = .labelColor
        addSubview(titleLabel)

        subtitleLabel.stringValue = item.subtitle
        subtitleLabel.font = Theme.subtitleFont
        subtitleLabel.textColor = .secondaryLabelColor
        subtitleLabel.lineBreakMode = .byTruncatingTail
        addSubview(subtitleLabel)

        timeLabel.stringValue = item.expiryLabel
        timeLabel.font = Theme.subtitleFont
        timeLabel.textColor = .tertiaryLabelColor
        timeLabel.alignment = .right
        addSubview(timeLabel)

        if item.isPromoted {
            pinIcon.image = NSImage(systemSymbolName: "pin.fill", accessibilityDescription: "已保留")?
                .withSymbolConfiguration(.init(pointSize: 8, weight: .semibold))
            pinIcon.contentTintColor = Theme.coral
            addSubview(pinIcon)
        }

        enterHint.font = Theme.hintFont
        enterHint.textColor = Theme.accent
        enterHint.alignment = .right
        enterHint.isHidden = true
        addSubview(enterHint)

        // 删除入口：永远可见的小垃圾桶。退格键不再删除任何东西，
        // 想删必须点到这条明确的按钮上，减少误触。
        deleteButton.isBordered = false
        deleteButton.bezelStyle = .regularSquare
        deleteButton.imagePosition = .imageOnly
        deleteButton.image = NSImage(systemSymbolName: "trash", accessibilityDescription: "删除")?
            .withSymbolConfiguration(.init(pointSize: 12, weight: .semibold))
        deleteButton.contentTintColor = .tertiaryLabelColor
        deleteButton.focusRingType = .none
        deleteButton.wantsLayer = true
        deleteButton.layer?.cornerRadius = 13
        deleteButton.target = self
        deleteButton.action = #selector(deleteTapped)
        deleteButton.toolTip = "删除这一条（⌘Z 撤销）"
        deleteButton.setAccessibilityLabel("删除这一条")
        addSubview(deleteButton)

        restyle()
    }

    override func layout() {
        super.layout()
        background.frame = bounds

        let h = bounds.height
        let pad: CGFloat = 11
        tile.frame = NSRect(x: pad, y: (h - Theme.iconTile) / 2,
                            width: Theme.iconTile, height: Theme.iconTile)
        icon.frame = tile.frame.insetBy(dx: 9, dy: 9)

        let textX = pad + Theme.iconTile + 12
        // 行尾固定留出垃圾桶的位置；时间标签放在它左边，避免悬停时布局跳动。
        let actionSize: CGFloat = 26
        let actionRight: CGFloat = 10
        let actionX = bounds.width - actionRight - actionSize
        deleteButton.frame = NSRect(x: actionX, y: (h - actionSize) / 2,
                                    width: actionSize, height: actionSize)

        let timeWidth: CGFloat = 88
        let timeX = actionX - 8 - timeWidth
        let textWidth = max(80, timeX - textX - 10)

        titleLabel.frame = NSRect(x: textX, y: h / 2 + 2, width: textWidth, height: 17)
        subtitleLabel.frame = NSRect(x: textX, y: h / 2 - 16, width: textWidth, height: 14)
        timeLabel.frame = NSRect(x: timeX, y: h / 2 - 7, width: timeWidth, height: 14)
        enterHint.frame = NSRect(x: timeX + timeWidth - 14, y: h / 2 - 8, width: 14, height: 16)
        selectionBar.frame = NSRect(x: 4, y: 13, width: 3, height: h - 26)

        if !pinIcon.isHidden || item.isPromoted {
            pinIcon.frame = NSRect(x: timeX - 14, y: h / 2 - 5, width: 10, height: 10)
        }
    }

    private func restyle() {
        selectionBar.isHidden = !isSelected
        background.layer?.borderColor = NSColor.clear.cgColor

        if isSelected {
            background.layer?.backgroundColor = Theme.accentSoft.cgColor
            background.layer?.borderColor = Theme.accent.withAlphaComponent(0.38).cgColor
            enterHint.isHidden = false
            timeLabel.isHidden = true
            titleLabel.textColor = .labelColor
        } else {
            let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            background.layer?.backgroundColor = hovered
                ? Theme.hover(isDark: dark).cgColor
                : NSColor.clear.cgColor
            background.layer?.borderColor = hovered
                ? Theme.hairline.cgColor
                : NSColor.clear.cgColor
            enterHint.isHidden = true
            timeLabel.isHidden = false
        }

        let active = hovered || isSelected
        deleteButton.contentTintColor = active ? Theme.coral : .tertiaryLabelColor
        deleteButton.layer?.backgroundColor = active
            ? Theme.coral.withAlphaComponent(0.14).cgColor
            : NSColor.clear.cgColor
        needsLayout = true
    }

    @objc private func deleteTapped() {
        onDelete?()
    }

    // MARK: 交互

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(
            rect: bounds,
            options: [.mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect],
            owner: self,
            userInfo: nil
        ))
    }

    override func mouseEntered(with event: NSEvent) { hovered = true }
    override func mouseExited(with event: NSEvent) { hovered = false }

    /// 整行可点，但垃圾桶要优先拿到点击。
    ///
    /// 默认的 hitTest 会把点击交给子视图（标题、副标题这些 NSTextField），
    /// 而它们不会把事件转回行本身 —— 结果就是"点文字没反应、点空白才有反应"。
    /// 注意 AppKit 传进来的 point 是"父视图坐标系"，不是自己的 bounds，
    /// 所以这里必须先 convert 再判断。
    override func hitTest(_ point: NSPoint) -> NSView? {
        guard let parent = superview else { return nil }
        let local = convert(point, from: parent)
        guard bounds.contains(local) else { return nil }
        if !deleteButton.isHidden, deleteButton.frame.contains(local) {
            return deleteButton
        }
        return self
    }

    override func mouseDown(with event: NSEvent) {
        onActivate?()
    }
}

// MARK: - 分组头

final class SectionHeaderView: NSView {

    private let dot = NSView()

    init(title: String) {
        super.init(frame: .zero)

        dot.wantsLayer = true
        dot.layer?.cornerRadius = 3
        dot.layer?.backgroundColor = Theme.accent.withAlphaComponent(0.55).cgColor
        addSubview(dot)

        let label = NSTextField(labelWithString: "")
        label.attributedStringValue = NSAttributedString(
            string: title,
            attributes: [
                .font: Theme.sectionFont,
                .foregroundColor: NSColor.tertiaryLabelColor,
                .kern: 0.6,
            ]
        )
        label.frame = NSRect(x: 12, y: 8, width: 200, height: 16)
        addSubview(label)
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    override func layout() {
        super.layout()
        dot.frame = NSRect(x: 0, y: 13, width: 6, height: 6)
    }
}
