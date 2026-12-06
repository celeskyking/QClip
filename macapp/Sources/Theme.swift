import Cocoa

/// 设计令牌。
///
/// 所有尺寸、颜色、字号集中在这里，避免散落在各个视图里——
/// 那正是"看起来像 demo"的主要原因：每处都差 2px，整体就散了。
///
/// 当前口径是 Q 版糖果贴纸：更大的圆角、更软的底色、圆体字，
/// 但行高和信息层级仍然按工具类产品来，不为了可爱牺牲可读性。
enum Theme {

    // MARK: 画布
    static let panelWidth: CGFloat = 620
    static let panelHeight: CGFloat = 540
    static let panelRadius: CGFloat = 22
    static let contentInset: CGFloat = 14

    // MARK: 行
    static let rowHeight: CGFloat = 58
    static let rowRadius: CGFloat = 16
    static let sectionHeight: CGFloat = 32
    static let iconTile: CGFloat = 34
    static let iconTileRadius: CGFloat = 12

    // MARK: 头部 / 底部
    static let headerHeight: CGFloat = 58
    static let footerHeight: CGFloat = 42

    // MARK: 字体
    static let titleFont = rounded(13.5, .semibold)
    static let subtitleFont = rounded(11, .regular)
    static let sectionFont = rounded(10.5, .semibold)
    static let hintFont = NSFont.monospacedSystemFont(ofSize: 10.5, weight: .regular)
    static let searchFont = rounded(14, .regular)

    // MARK: 颜色
    static let accent = NSColor(srgbRed: 0.486, green: 0.420, blue: 1.000, alpha: 1)     // #7C6BFF
    static let accentSoft = NSColor(srgbRed: 0.486, green: 0.420, blue: 1.000, alpha: 0.16)
    static let coral = NSColor(srgbRed: 1.000, green: 0.478, blue: 0.620, alpha: 1)      // #FF7A9E
    static let butter = NSColor(srgbRed: 1.000, green: 0.827, blue: 0.478, alpha: 1)     // #FFD37A
    static let mint = NSColor(srgbRed: 0.443, green: 0.859, blue: 0.769, alpha: 1)       // #71DBC4
    static let hairline = NSColor.separatorColor.withAlphaComponent(0.5)

    // MARK: 表面
    //
    // 不再用 NSVisualEffectView 的 vibrancy：桌面亮度会混进来，浅色下发白、
    // 深色下压不暗。这里取实色，并在 SurfaceView 里叠一层很淡的渐变，
    // 让面板看起来像一块软糖而不是一张纯色卡片。
    static func surface(isDark: Bool) -> NSColor {
        isDark
            ? NSColor(srgbRed: 0.137, green: 0.114, blue: 0.196, alpha: 1)   // #231D32
            : NSColor(srgbRed: 1.000, green: 0.980, blue: 0.957, alpha: 1)   // #FFFAF4
    }

    static func surfaceGradient(isDark: Bool) -> [NSColor] {
        isDark
            ? [NSColor(srgbRed: 0.165, green: 0.137, blue: 0.235, alpha: 1),   // #2A233C
               NSColor(srgbRed: 0.110, green: 0.094, blue: 0.157, alpha: 1)]   // #1C1828
            : [NSColor(srgbRed: 1.000, green: 0.992, blue: 0.973, alpha: 1),   // #FFFDF8
               NSColor(srgbRed: 0.961, green: 0.941, blue: 1.000, alpha: 1)]   // #F5F0FF
    }

    /// 悬停时叠在表面上的那一层，深色下要更亮、浅色下要更暗，否则看不出反馈。
    static func hover(isDark: Bool) -> NSColor {
        isDark
            ? NSColor(white: 1.0, alpha: 0.07)
            : NSColor(white: 0.0, alpha: 0.045)
    }

    /// 每种内容一个色，靠颜色而不是文字区分类型——
    /// 小尺寸下色块比 "LINK/FILE" 这几个字母更容易被扫到。
    static func tint(for kind: String) -> NSColor {
        switch kind {
        case "link":  return NSColor(srgbRed: 0.392, green: 0.573, blue: 1.000, alpha: 1) // #6492FF
        case "file":  return NSColor(srgbRed: 1.000, green: 0.725, blue: 0.353, alpha: 1) // #FFB95A
        case "image": return NSColor(srgbRed: 0.357, green: 0.812, blue: 0.706, alpha: 1) // #5BCFB4
        case "note":  return coral
        default:      return accent                                                       // text
        }
    }

    static func symbol(for kind: String) -> String {
        switch kind {
        case "link":  return "link"
        case "file":  return "doc"
        case "image": return "photo"
        case "note":  return "note.text"
        default:      return "text.alignleft"
        }
    }

    // MARK: - 工具

    /// 系统圆体；老系统没有 rounded design 时回落到普通系统字体。
    private static func rounded(_ size: CGFloat, _ weight: NSFont.Weight) -> NSFont {
        let base = NSFont.systemFont(ofSize: size, weight: weight)
        guard let descriptor = base.fontDescriptor.withDesign(.rounded) else { return base }
        return NSFont(descriptor: descriptor, size: size) ?? base
    }
}
