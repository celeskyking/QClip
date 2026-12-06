import Cocoa

/// 无法内联预览的条目：给出文件信息，避免把二进制直接解码成乱码文本。
final class FilePreviewView: NSView {

    private let card = NSView()
    private let iconTile = NSView()
    private let iconView = NSImageView()
    private let titleLabel = NSTextField(labelWithString: "")
    private let metaLabel = NSTextField(labelWithString: "")
    private let hintLabel = NSTextField(labelWithString: "")

    init(item: Item, note: String? = nil) {
        super.init(frame: .zero)
        build(item: item, note: note)
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    private func build(item: Item, note: String?) {
        wantsLayer = true

        card.wantsLayer = true
        card.layer?.cornerRadius = 20
        card.layer?.borderWidth = 1
        addSubview(card)

        iconTile.wantsLayer = true
        iconTile.layer?.cornerRadius = 16
        iconView.image = NSImage(systemSymbolName: "doc.fill", accessibilityDescription: "文件")
        iconView.contentTintColor = Theme.tint(for: "file")
        iconView.imageScaling = .scaleProportionallyDown
        iconTile.addSubview(iconView)
        card.addSubview(iconTile)

        titleLabel.stringValue = item.title.isEmpty ? item.id : item.title
        titleLabel.font = .systemFont(ofSize: 15, weight: .semibold)
        titleLabel.lineBreakMode = .byTruncatingMiddle
        card.addSubview(titleLabel)

        metaLabel.stringValue = "\(item.mime.isEmpty ? "未知类型" : item.mime)  ·  \(Item.humanBytes(item.bytes))"
        metaLabel.font = .systemFont(ofSize: 11)
        metaLabel.textColor = .secondaryLabelColor
        metaLabel.lineBreakMode = .byTruncatingMiddle
        card.addSubview(metaLabel)

        hintLabel.stringValue = note ?? "关闭预览后可复制原文件"
        hintLabel.font = .systemFont(ofSize: 11)
        hintLabel.textColor = .tertiaryLabelColor
        hintLabel.alignment = .center
        card.addSubview(hintLabel)

        applyTheme()
    }

    override func layout() {
        super.layout()
        guard bounds.width > 2, bounds.height > 2 else { return }

        let cardWidth = min(440, max(300, bounds.width - 56))
        let cardHeight: CGFloat = 176
        card.frame = NSRect(x: (bounds.width - cardWidth) / 2,
                            y: (bounds.height - cardHeight) / 2,
                            width: cardWidth, height: cardHeight)

        iconTile.frame = NSRect(x: 22, y: cardHeight - 78, width: 56, height: 56)
        iconView.frame = iconTile.bounds.insetBy(dx: 12, dy: 12)
        titleLabel.frame = NSRect(x: 92, y: cardHeight - 54, width: cardWidth - 114, height: 20)
        metaLabel.frame = NSRect(x: 92, y: cardHeight - 76, width: cardWidth - 114, height: 16)
        hintLabel.frame = NSRect(x: 22, y: 24, width: cardWidth - 44, height: 16)
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyTheme()
    }

    private func applyTheme() {
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        card.layer?.backgroundColor = Theme.surface(isDark: dark).cgColor
        card.layer?.borderColor = NSColor.separatorColor.withAlphaComponent(0.28).cgColor
        iconTile.layer?.backgroundColor = Theme.tint(for: "file").withAlphaComponent(dark ? 0.24 : 0.14).cgColor
    }
}
