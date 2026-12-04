import Cocoa

/// 设计令牌。
///
/// 所有尺寸、颜色、字号集中在这里，避免散落在各个视图里——
/// 那正是"看起来像 demo"的主要原因：每处都差 2px，整体就散了。
enum Theme {

    // MARK: 画布
    static let panelWidth: CGFloat = 620
    static let panelHeight: CGFloat = 540
    static let panelRadius: CGFloat = 16
    static let contentInset: CGFloat = 12

    // MARK: 行
    static let rowHeight: CGFloat = 56
    static let rowRadius: CGFloat = 9
    static let sectionHeight: CGFloat = 30
    static let iconTile: CGFloat = 32
    static let iconTileRadius: CGFloat = 8

    // MARK: 头部 / 底部
    static let headerHeight: CGFloat = 54
    static let footerHeight: CGFloat = 38

    // MARK: 字体
    static let titleFont = NSFont.systemFont(ofSize: 13.5, weight: .medium)
    static let subtitleFont = NSFont.systemFont(ofSize: 11, weight: .regular)
    static let sectionFont = NSFont.systemFont(ofSize: 10.5, weight: .semibold)
    static let hintFont = NSFont.monospacedSystemFont(ofSize: 10.5, weight: .regular)
    static let searchFont = NSFont.systemFont(ofSize: 14, weight: .regular)

    // MARK: 颜色
    static let accent = NSColor(srgbRed: 0.49, green: 0.42, blue: 1.00, alpha: 1)     // #7C6BFF
    static let accentSoft = NSColor(srgbRed: 0.49, green: 0.42, blue: 1.00, alpha: 0.16)
    static let coral = NSColor(srgbRed: 1.00, green: 0.44, blue: 0.39, alpha: 1)      // #FF6F61
    static let hairline = NSColor.separatorColor.withAlphaComponent(0.5)

    // MARK: 表面
    //
    // 之前面板用 NSVisualEffectView 的 .popover 材质 + behindWindow 混合，
    // 结果是把桌面亮度混了进来：浅色桌面上整块发白、深色模式下又不够深。
    // 现在改成由 View 在 updateLayer() 里按当前外观取实色，观感是确定的。
    static func surface(isDark: Bool) -> NSColor {
        isDark
            ? NSColor(srgbRed: 0.098, green: 0.094, blue: 0.122, alpha: 1)   // #191820
            : NSColor(srgbRed: 0.976, green: 0.975, blue: 0.988, alpha: 1)   // #F9F8FC
    }

    /// 悬停时叠在表面上的那一层，深色下要更亮、浅色下要更暗，否则看不出反馈。
    static func hover(isDark: Bool) -> NSColor {
        isDark
            ? NSColor(white: 1.0, alpha: 0.07)
            : NSColor(white: 0.0, alpha: 0.05)
    }

    /// 每种内容一个色，靠颜色而不是文字区分类型——
    /// 小尺寸下色块比 "LINK/FILE" 这几个字母更容易被扫到。
    static func tint(for kind: String) -> NSColor {
        switch kind {
        case "link":  return NSColor(srgbRed: 0.36, green: 0.56, blue: 0.94, alpha: 1) // #5B8DEF
        case "file":  return NSColor(srgbRed: 0.96, green: 0.65, blue: 0.14, alpha: 1) // #F5A623
        case "image": return NSColor(srgbRed: 0.20, green: 0.78, blue: 0.35, alpha: 1) // #34C759
        case "note":  return coral
        default:      return accent                                                     // text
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
}
