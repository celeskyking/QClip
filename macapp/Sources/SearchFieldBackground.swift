import Cocoa

/// 搜索框背后的圆角胶囊。
///
/// Q 版面板里如果搜索框直接浮在渐变底上，会显得"少了一层"；
/// 加一枚软软的胶囊，层级立刻清楚，也和大圆角、柔阴影的语言一致。
final class SearchFieldBackground: NSView {

    override var wantsUpdateLayer: Bool { true }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
        layer?.cornerRadius = frameRect.height / 2
        layer?.borderWidth = 1
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    override func updateLayer() {
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        layer?.backgroundColor = (dark
            ? NSColor.white.withAlphaComponent(0.065)
            : NSColor.white.withAlphaComponent(0.66)).cgColor
        layer?.borderColor = NSColor.separatorColor.withAlphaComponent(0.42).cgColor
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        needsDisplay = true
    }
}
