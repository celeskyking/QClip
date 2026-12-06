import Cocoa

/// 详情预览。
///
/// 按下 → 展开，而不是直接粘——因为大多数时候你想先确认"这条到底是什么"。
/// 截图、长文、PDF 摘录都没法只靠一行标题判断。
///
/// 内容形态按 MIME/扩展名分流：图片可缩放，视频和语音直接播放，文本滚动阅读，
/// 其余文件显示卡片，不再把二进制硬解码成乱码。
final class PreviewView: NSView {

    private var onClose: (() -> Void)?
    private let item: Item
    private var mediaView: NSView?

    private var tile: NSView?
    private var iconView: NSImageView?
    private var title: NSTextField?
    private var meta: NSTextField?
    private var closeButton: NSButton?

    init(item: Item, content: Data, onClose: @escaping () -> Void) {
        self.item = item
        self.onClose = onClose
        super.init(frame: .zero)
        build(content: content)
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    // MARK: - 构建

    private func build(content: Data) {
        wantsLayer = true
        layer?.backgroundColor = NSColor.clear.cgColor

        let kind = item.previewKind
        let visual = visualStyle(for: kind)

        // 头部：类型色块 + 标题 + 元信息
        let tile = NSView(frame: .zero)
        tile.wantsLayer = true
        tile.layer?.cornerRadius = 7
        tile.layer?.backgroundColor = visual.tint.withAlphaComponent(0.18).cgColor

        let icon = NSImageView(frame: .zero)
        icon.image = NSImage(systemSymbolName: visual.symbol, accessibilityDescription: kind.label)?
            .withSymbolConfiguration(.init(pointSize: 12, weight: .medium))
        icon.contentTintColor = visual.tint
        icon.imageScaling = .scaleProportionallyDown
        tile.addSubview(icon)
        iconView = icon

        let title = NSTextField(labelWithString: item.title.isEmpty ? item.id : item.title)
        title.font = .systemFont(ofSize: 15, weight: .semibold)
        title.lineBreakMode = .byTruncatingTail

        let meta = NSTextField(labelWithString: "\(item.subtitle)  ·  \(kindLabel(for: kind))")
        meta.font = .systemFont(ofSize: 11)
        meta.textColor = .secondaryLabelColor
        meta.lineBreakMode = .byTruncatingTail

        let closeButton = NSButton(title: "← 返回", target: self, action: #selector(close))
        closeButton.isBordered = false
        closeButton.font = .monospacedSystemFont(ofSize: 11, weight: .medium)
        closeButton.contentTintColor = Theme.accent

        addSubview(tile)
        addSubview(title)
        addSubview(meta)
        addSubview(closeButton)

        let media = makeMediaView(content: content, kind: kind)
        media.frame = contentFrame
        media.autoresizingMask = []
        addSubview(media)
        mediaView = media

        self.tile = tile
        self.iconView = icon
        self.title = title
        self.meta = meta
        self.closeButton = closeButton

        relayout()
    }

    private func makeMediaView(content: Data, kind: PreviewMediaKind) -> NSView {
        switch kind {
        case .image:
            if let image = NSImage(data: content), image.size.width > 0, image.size.height > 0 {
                return ImagePreviewView(image: image)
            }
            return FilePreviewView(item: item, note: "这张图片无法解码，关闭后可复制原文件")

        case .video:
            if let view = VideoPreviewView(item: item, data: content) {
                return view
            }
            return FilePreviewView(item: item, note: "这段视频无法播放，关闭后可复制原文件")

        case .audio:
            if let view = AudioPreviewView(item: item, data: content) {
                return view
            }
            return FilePreviewView(item: item, note: "这段音频无法播放，关闭后可复制原文件")

        case .text:
            return makeTextScroll(content)

        case .file:
            return FilePreviewView(item: item)
        }
    }

    private func makeTextScroll(_ content: Data) -> NSScrollView {
        let scroll = NSScrollView(frame: .zero)
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true

        let textView = NSTextView(frame: NSRect(x: 0, y: 0,
                                                width: max(bounds.width - 32, 1),
                                                height: max(bounds.height - 76, 240)))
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
        textView.textContainer?.containerSize = NSSize(width: scroll.bounds.width,
                                                       height: CGFloat.greatestFiniteMagnitude)
        textView.textContainer?.widthTracksTextView = true
        textView.string = String(decoding: content.prefix(200_000), as: UTF8.self)

        scroll.documentView = textView
        return scroll
    }

    private func visualStyle(for kind: PreviewMediaKind) -> (symbol: String, tint: NSColor) {
        switch kind {
        case .video: return ("play.rectangle.fill", Theme.coral)
        case .audio: return ("waveform", Theme.butter)
        case .image: return ("photo", Theme.tint(for: "image"))
        case .file:  return ("doc.fill", Theme.tint(for: "file"))
        case .text:  return (Theme.symbol(for: item.kind), Theme.tint(for: item.kind))
        }
    }

    private func kindLabel(for kind: PreviewMediaKind) -> String {
        if kind == .text { return item.kind.uppercased() }
        return kind.label
    }

    // MARK: - 布局

    override func layout() {
        super.layout()
        relayout()
    }

    private var contentFrame: NSRect {
        let width = max(bounds.width - 32, 1)
        let height = max(bounds.height - 76, 1)
        return NSRect(x: 16, y: 12, width: width, height: height)
    }

    private func relayout() {
        let w = max(bounds.width, 1)
        let h = max(bounds.height, 1)

        tile?.frame = NSRect(x: 16, y: h - 50, width: 26, height: 26)
        iconView?.frame = NSRect(x: 6, y: 6, width: 14, height: 14)
        title?.frame = NSRect(x: 52, y: h - 34, width: max(80, w - 52 - 90), height: 18)
        meta?.frame = NSRect(x: 52, y: h - 52, width: max(80, w - 52 - 90), height: 14)
        closeButton?.frame = NSRect(x: max(0, w - 86), y: h - 36, width: 70, height: 18)

        guard let mediaView else { return }
        mediaView.frame = contentFrame
        if let scroll = mediaView as? NSScrollView,
           let textView = scroll.documentView as? NSTextView {
            textView.frame.size.width = contentFrame.width
            if let container = textView.textContainer, let layout = textView.layoutManager {
                layout.ensureLayout(for: container)
                let used = layout.usedRect(for: container)
                textView.frame.size.height = max(contentFrame.height,
                                                 ceil(used.height) + textView.textContainerInset.height * 2 + 8)
            }
        }
    }

    @objc private func close() {
        onClose?()
    }
}
