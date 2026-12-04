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

    private let background = NSView()
    private let tile = NSView()
    private let icon = NSImageView()
    private let titleLabel = NSTextField(labelWithString: "")
    private let subtitleLabel = NSTextField(labelWithString: "")
    private let timeLabel = NSTextField(labelWithString: "")
    private let pinIcon = NSImageView()
    private let enterHint = NSTextField(labelWithString: "↩")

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
        addSubview(background)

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

        restyle()
    }

    override func layout() {
        super.layout()
        background.frame = bounds

        let h = bounds.height
        let pad: CGFloat = 10
        tile.frame = NSRect(x: pad, y: (h - Theme.iconTile) / 2,
                            width: Theme.iconTile, height: Theme.iconTile)
        icon.frame = tile.frame.insetBy(dx: 8, dy: 8)

        let textX = pad + Theme.iconTile + 12
        let rightPad: CGFloat = 12
        // 从"时间"改成"到期"后需要更宽：如「3 天后遗忘」「永久」
        let timeWidth: CGFloat = 88
        let textWidth = bounds.width - textX - rightPad - timeWidth - 8

        titleLabel.frame = NSRect(x: textX, y: h / 2 + 2, width: textWidth, height: 17)
        subtitleLabel.frame = NSRect(x: textX, y: h / 2 - 16, width: textWidth, height: 14)
        timeLabel.frame = NSRect(x: bounds.width - rightPad - timeWidth - 6, y: h / 2 - 7,
                                 width: timeWidth, height: 14)
        enterHint.frame = NSRect(x: bounds.width - rightPad - 14, y: h / 2 - 8, width: 14, height: 16)

        if !pinIcon.isHidden || item.isPromoted {
            pinIcon.frame = NSRect(x: bounds.width - rightPad - timeWidth - 20, y: h / 2 - 5,
                                   width: 10, height: 10)
        }
    }

    private func restyle() {
        if isSelected {
            background.layer?.backgroundColor = Theme.accentSoft.cgColor
            enterHint.isHidden = false
            timeLabel.isHidden = true
            titleLabel.textColor = .labelColor
        } else {
            let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            background.layer?.backgroundColor = hovered
                ? Theme.hover(isDark: dark).cgColor
                : NSColor.clear.cgColor
            enterHint.isHidden = true
            timeLabel.isHidden = false
        }
        needsLayout = true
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

    /// 整行可点。
    ///
    /// 默认的 hitTest 会把点击交给子视图（标题、副标题这些 NSTextField），
    /// 而它们不会把事件转回行本身 —— 结果就是"点文字没反应、点空白才有反应"。
    /// 这里强制把行内任何位置的点击都算成点这一行。
    override func hitTest(_ point: NSPoint) -> NSView? {
        bounds.contains(point) ? self : nil
    }

    override func mouseDown(with event: NSEvent) {
        onActivate?()
    }
}

// MARK: - 分组头

final class SectionHeaderView: NSView {

    init(title: String) {
        super.init(frame: .zero)
        let label = NSTextField(labelWithString: "")
        label.attributedStringValue = NSAttributedString(
            string: title,
            attributes: [
                .font: Theme.sectionFont,
                .foregroundColor: NSColor.tertiaryLabelColor,
                .kern: 0.6,
            ]
        )
        label.frame = NSRect(x: 0, y: 8, width: 200, height: 16)
        addSubview(label)
    }

    required init?(coder: NSCoder) { fatalError("not supported") }
}
