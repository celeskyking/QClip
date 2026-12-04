import Cocoa

/// 详情预览。
///
/// 按下 → 展开，而不是直接粘——因为大多数时候你想先确认"这条到底是什么"。
/// 截图、长文、PDF 摘录都没法只靠一行标题判断。
final class PreviewView: NSView {

    private var onClose: (() -> Void)?

    init(item: Item, content: Data, onClose: @escaping () -> Void) {
        self.onClose = onClose
        super.init(frame: .zero)
        build(item: item, content: content)
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    private func build(item: Item, content: Data) {
        wantsLayer = true
        layer?.backgroundColor = NSColor.clear.cgColor

        // 头部：类型色块 + 标题 + 元信息
        let tile = NSView(frame: NSRect(x: 16, y: bounds.height - 52, width: 26, height: 26))
        tile.wantsLayer = true
        tile.layer?.cornerRadius = 7
        tile.layer?.backgroundColor = Theme.tint(for: item.kind).withAlphaComponent(0.18).cgColor

        let icon = NSImageView(frame: tile.bounds.insetBy(dx: 6, dy: 6))
        icon.image = NSImage(systemSymbolName: Theme.symbol(for: item.kind), accessibilityDescription: nil)?
            .withSymbolConfiguration(.init(pointSize: 12, weight: .medium))
        icon.contentTintColor = Theme.tint(for: item.kind)
        tile.addSubview(icon)

        let title = NSTextField(labelWithString: item.title.isEmpty ? item.id : item.title)
        title.font = .systemFont(ofSize: 15, weight: .semibold)
        title.lineBreakMode = .byTruncatingTail

        let meta = NSTextField(labelWithString: item.subtitle + "  ·  \(item.kind.uppercased())")
        meta.font = .systemFont(ofSize: 11)
        meta.textColor = .secondaryLabelColor

        let closeButton = NSButton(title: "← 返回", target: self, action: #selector(close))
        closeButton.isBordered = false
        closeButton.font = .monospacedSystemFont(ofSize: 11, weight: .medium)
        closeButton.contentTintColor = Theme.accent

        addSubview(tile)
        addSubview(title)
        addSubview(meta)
        addSubview(closeButton)

        // 内容区
        let isImage = item.mime.hasPrefix("image/") || item.kind == "image"
        let contentTop: CGFloat = 64
        // 构建时 bounds 可能还是零，负数高度会让 NSScrollView 抛异常，
        // 所以先给一个保守的占位高度，真正的尺寸在 relayout() 里设置。
        let contentHeight = max(bounds.height - contentTop - 12, 240)

        if isImage, let image = NSImage(data: content) {
            let scroll = NSScrollView(frame: NSRect(x: 16, y: 12, width: bounds.width - 32, height: contentHeight))
            scroll.drawsBackground = false
            scroll.hasVerticalScroller = true

            let imageView = NSImageView(frame: NSRect(x: 0, y: 0, width: bounds.width - 32, height: contentHeight))
            imageView.image = image
            imageView.imageScaling = .scaleProportionallyDown
            imageView.wantsLayer = true
            imageView.layer?.cornerRadius = 8
            imageView.layer?.masksToBounds = true

            scroll.documentView = imageView
            addSubview(scroll)
        } else {
            let scroll = NSScrollView(frame: NSRect(x: 16, y: 12, width: bounds.width - 32, height: contentHeight))
            scroll.drawsBackground = false
            scroll.hasVerticalScroller = true
            scroll.autohidesScrollers = true

            let textView = NSTextView(frame: NSRect(x: 0, y: 0,
                                                    width: bounds.width - 32,
                                                    height: contentHeight))
            textView.isEditable = false
            textView.isSelectable = true
            textView.drawsBackground = false
            textView.font = .systemFont(ofSize: 12.5)
            textView.textColor = .labelColor
            textView.textContainerInset = NSSize(width: 4, height: 8)
            // 让文本视图随内容纵向增长，否则长文只能看到一屏。
            textView.minSize = NSSize(width: 0, height: 0)
            textView.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude,
                                      height: CGFloat.greatestFiniteMagnitude)
            textView.isVerticallyResizable = true
            textView.isHorizontallyResizable = false
            textView.autoresizingMask = [.width]
            textView.textContainer?.containerSize = NSSize(width: bounds.width - 32,
                                                           height: CGFloat.greatestFiniteMagnitude)
            textView.textContainer?.widthTracksTextView = true
            textView.string = String(decoding: content.prefix(200_000), as: UTF8.self)

            scroll.documentView = textView
            addSubview(scroll)
        }

        // 布局（bounds 在 init 时可能还是零，这里用 autoresizing 兜住）
        for view in subviews { view.autoresizingMask = [] }
        self.tile = tile
        self.title = title
        self.meta = meta
        self.closeButton = closeButton
        relayout()
    }

    private var tile: NSView?
    private var title: NSTextField?
    private var meta: NSTextField?
    private var closeButton: NSButton?

    override func layout() {
        super.layout()
        relayout()
    }

    private func relayout() {
        let w = bounds.width
        let h = bounds.height
        tile?.frame = NSRect(x: 16, y: h - 50, width: 26, height: 26)
        title?.frame = NSRect(x: 52, y: h - 34, width: w - 52 - 90, height: 18)
        meta?.frame = NSRect(x: 52, y: h - 52, width: w - 52 - 90, height: 14)
        closeButton?.frame = NSRect(x: w - 86, y: h - 36, width: 70, height: 18)

        // 内容区跟随尺寸
        for view in subviews where view is NSScrollView {
            view.frame = NSRect(x: 16, y: 12, width: w - 32, height: h - 76)
            (view as? NSScrollView)?.documentView?.frame.size.width = w - 32
        }
    }

    @objc private func close() {
        onClose?()
    }
}
